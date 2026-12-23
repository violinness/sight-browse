package main

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mxschmitt/playwright-go"
)

// 网络捕获：把页面发出的 XHR/fetch/document 响应记录下来，
// Agent 可以直接读取页面背后的 API 数据，而不必从 DOM 里猜。
// 这是一个差异化能力：拿到 JSON 往往比抓取渲染后的 DOM 更准、更省 token。

const (
	maxNetworkEntries = 200      // 环形缓冲最多保留的响应条数
	maxNetworkBytes   = 2 << 20  // 正文总字节上限
	maxNetworkBody    = 64 << 10 // 单条正文上限
)

// NetworkEntry 是一次被记录的网络响应。
type NetworkEntry struct {
	Seq       int    `json:"seq"`
	Time      string `json:"time"`
	Method    string `json:"method"`
	URL       string `json:"url"`
	Status    int    `json:"status"`
	Type      string `json:"type"`
	Body      string `json:"body,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// NetworkDriver 是可选能力：记录并可查询网络响应。
type NetworkDriver interface {
	NetworkEntries(filter string, limit int) []NetworkEntry
	ClearNetworkEntries()
}

// Network 读取或清空网络捕获记录（op: list | clear）。
func (e *Engine) Network(op, filter string, limit int) (interface{}, error) {
	e.execMu.Lock()
	defer e.execMu.Unlock()
	nd, ok := e.driver.(NetworkDriver)
	if !ok {
		return nil, fmt.Errorf("当前驱动不支持网络捕获")
	}
	switch op {
	case "", "list":
		return map[string]interface{}{"entries": nd.NetworkEntries(filter, limit)}, nil
	case "clear":
		nd.ClearNetworkEntries()
		return map[string]bool{"ok": true}, nil
	default:
		return nil, fmt.Errorf("未知网络操作: %s", op)
	}
}

type netJob struct {
	seq  int
	resp playwright.Response
}

// startNetworkCapture 在浏览器上下文上挂响应监听（worker 只启动一次）。
func (d *PwGoDriver) startNetworkCapture(ctx playwright.BrowserContext) {
	// 隐私/性能开关：设置 BF_NETWORK_CAPTURE=0 可完全关闭响应正文捕获。
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("BF_NETWORK_CAPTURE"))); v == "0" || v == "false" || v == "off" {
		return
	}
	d.netOnce.Do(func() {
		d.netJobs = make(chan netJob, 64)
		for i := 0; i < 2; i++ {
			go d.netWorker()
		}
	})
	ctx.OnResponse(func(resp playwright.Response) {
		req := resp.Request()
		if req == nil {
			return
		}
		typ := req.ResourceType()
		if typ != "xhr" && typ != "fetch" && typ != "document" {
			return
		}
		d.netMu.Lock()
		d.netSeq++
		entry := NetworkEntry{
			Seq: d.netSeq, Time: time.Now().Format("15:04:05"),
			Method: req.Method(), URL: resp.URL(), Status: resp.Status(), Type: typ,
		}
		d.netLog = append(d.netLog, entry)
		d.trimNetworkLocked()
		seq := entry.Seq
		d.netMu.Unlock()
		// 正文在独立 worker 里读取：Body() 可能阻塞，绝不能卡住浏览器事件循环。
		if typ == "xhr" || typ == "fetch" {
			select {
			case d.netJobs <- netJob{seq: seq, resp: resp}:
			default: // 队列满则放弃正文，保留元数据
			}
		}
	})
}

func (d *PwGoDriver) netWorker() {
	for job := range d.netJobs {
		body, truncated := readResponseBody(job.resp)
		if body == "" {
			continue
		}
		d.netMu.Lock()
		for i := range d.netLog {
			if d.netLog[i].Seq == job.seq {
				d.netLog[i].Body = body
				d.netLog[i].Truncated = truncated
				d.netBytes += len(body)
				break
			}
		}
		d.trimNetworkLocked()
		d.netMu.Unlock()
	}
}

// readResponseBody 只读取文本类响应（JSON/文本/XML/JS），并做大小截断。
func readResponseBody(resp playwright.Response) (string, bool) {
	ct, _ := resp.HeaderValue("content-type")
	ct = strings.ToLower(ct)
	if !strings.Contains(ct, "json") && !strings.Contains(ct, "text") &&
		!strings.Contains(ct, "xml") && !strings.Contains(ct, "javascript") {
		return "", false
	}
	b, err := resp.Body()
	if err != nil || len(b) == 0 {
		return "", false
	}
	if len(b) > maxNetworkBody {
		return string(truncateUTF8Bytes(b, maxNetworkBody)), true
	}
	return string(b), false
}

// truncateUTF8Bytes 按字节上限截断，同时避免把一个多字节字符切成非法 UTF-8。
func truncateUTF8Bytes(b []byte, max int) []byte {
	if len(b) <= max {
		return b
	}
	b = b[:max]
	// UTF-8 一个字符最多 4 字节，最多回退 3 字节即可恢复合法编码。
	for i := 0; i < 4 && len(b) > 0 && !utf8.Valid(b); i++ {
		b = b[:len(b)-1]
	}
	return b
}

// trimNetworkLocked 按条数与总字节裁剪最旧的记录。调用方必须持有 netMu。
func (d *PwGoDriver) trimNetworkLocked() {
	for len(d.netLog) > maxNetworkEntries || d.netBytes > maxNetworkBytes {
		if len(d.netLog) == 0 {
			d.netBytes = 0
			return
		}
		d.netBytes -= len(d.netLog[0].Body)
		if d.netBytes < 0 {
			d.netBytes = 0
		}
		d.netLog = d.netLog[1:]
	}
}

// NetworkEntries 按 URL 子串过滤，返回最新在前的记录。
func (d *PwGoDriver) NetworkEntries(filter string, limit int) []NetworkEntry {
	d.netMu.Lock()
	defer d.netMu.Unlock()
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	f := strings.ToLower(strings.TrimSpace(filter))
	out := make([]NetworkEntry, 0, limit)
	for i := len(d.netLog) - 1; i >= 0 && len(out) < limit; i-- {
		if f != "" && !strings.Contains(strings.ToLower(d.netLog[i].URL), f) {
			continue
		}
		out = append(out, d.netLog[i])
	}
	return out
}

// ClearNetworkEntries 清空捕获缓冲。
func (d *PwGoDriver) ClearNetworkEntries() {
	d.netMu.Lock()
	d.netLog = nil
	d.netBytes = 0
	d.netMu.Unlock()
}
