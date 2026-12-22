package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// 内置页面截图：由浏览器内核直接渲染取图（Playwright page/locator screenshot），
// 不依赖桌面截屏——浏览器窗口最小化、被遮挡或在后台也能拍到；
// 浏览器尚未启动时会自动拉起常驻有头窗口再截取。

// ScreenshotOptions 描述一次截图请求。
type ScreenshotOptions struct {
	FullPage bool   `json:"full_page,omitempty"` // 截整页（含滚动区域），默认只截当前视口
	Selector string `json:"selector,omitempty"`  // 只截某个 CSS 选择器对应的元素
	Format   string `json:"format,omitempty"`    // png（默认）或 jpeg
	Quality  int    `json:"quality,omitempty"`   // jpeg 质量 1-100（仅 jpeg 生效）
	Path     string `json:"path,omitempty"`      // 可选：同时保存到本地文件
}

// ScreenshotResult 是截图结果。image_base64 为图片内容，可直接交给多模态模型查看。
type ScreenshotResult struct {
	URL      string `json:"url"`
	Title    string `json:"title"`
	MimeType string `json:"mime"`
	Base64   string `json:"image_base64,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Bytes    int    `json:"bytes"`
	Path     string `json:"path,omitempty"`
}

// CaptureScreenshot 对当前活动页面截图。与 Execute 共用 execMu，避免与任务执行并发冲突。
func (e *Engine) CaptureScreenshot(sid string, opts ScreenshotOptions) (*ScreenshotResult, error) {
	e.execMu.Lock()
	defer e.execMu.Unlock()
	sess := e.session(sid)
	res, err := e.driver.Screenshot(sess.page, opts)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.Path) != "" {
		if err := saveScreenshotFile(res, opts.Path); err != nil {
			return res, err
		}
	}
	return res, nil
}

func saveScreenshotFile(res *ScreenshotResult, path string) error {
	p := strings.TrimSpace(path)
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if dir := filepath.Dir(p); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	data, err := base64.StdEncoding.DecodeString(res.Base64)
	if err != nil {
		return fmt.Errorf("解码截图数据失败: %w", err)
	}
	if err := os.WriteFile(p, data, 0644); err != nil {
		return fmt.Errorf("保存截图失败: %w", err)
	}
	res.Path = p
	return nil
}

// MockDriver.Screenshot：返回 1x1 PNG 占位图，供无真实浏览器的单测/演示使用。
func (d *MockDriver) Screenshot(page *Page, opts ScreenshotOptions) (*ScreenshotResult, error) {
	data := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
		0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0xf8, 0xcf, 0xc0, 0xf0,
		0x1f, 0x00, 0x05, 0x00, 0x01, 0xff, 0x89, 0x99, 0x3d, 0x1d, 0x00, 0x00,
		0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}
	res := &ScreenshotResult{
		MimeType: "image/png",
		Base64:   base64.StdEncoding.EncodeToString(data),
		Width:    1, Height: 1, Bytes: len(data),
	}
	if page != nil {
		res.URL, res.Title = page.URL, page.Title
	}
	return res, nil
}

// PwGoDriver.Screenshot：通过 Playwright 直接从浏览器内核取图。
func (d *PwGoDriver) Screenshot(page *Page, opts ScreenshotOptions) (*ScreenshotResult, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.page == nil || d.page.IsClosed() {
		return nil, fmt.Errorf("浏览器页面不可用，请先 navigate 或检查窗口是否已被关闭")
	}

	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" {
		format = "png"
	}
	if format == "jpg" {
		format = "jpeg"
	}
	var mime string
	var typ *playwright.ScreenshotType
	var quality *int
	switch format {
	case "png":
		mime, typ = "image/png", playwright.ScreenshotTypePng
	case "jpeg":
		mime, typ = "image/jpeg", playwright.ScreenshotTypeJpeg
		q := opts.Quality
		if q <= 0 {
			q = 80
		}
		if q > 100 {
			q = 100
		}
		quality = playwright.Int(q)
	default:
		return nil, fmt.Errorf("不支持的截图格式 %q（可选 png / jpeg）", opts.Format)
	}

	var data []byte
	var err error
	if sel := strings.TrimSpace(opts.Selector); sel != "" {
		loc := d.page.Locator(sel)
		data, err = loc.Screenshot(playwright.LocatorScreenshotOptions{
			Type: typ, Quality: quality, Timeout: playwright.Float(10000),
		})
	} else {
		data, err = d.page.Screenshot(playwright.PageScreenshotOptions{
			Type: typ, Quality: quality,
			FullPage: playwright.Bool(opts.FullPage),
			Timeout:  playwright.Float(15000),
		})
	}
	if err != nil {
		return nil, fmt.Errorf("截图失败: %w", err)
	}

	res := &ScreenshotResult{
		URL:      d.page.URL(),
		MimeType: mime,
		Base64:   base64.StdEncoding.EncodeToString(data),
		Bytes:    len(data),
	}
	if t, err := d.page.Title(); err == nil {
		res.Title = t
	}
	if cfg, _, derr := image.DecodeConfig(bytes.NewReader(data)); derr == nil {
		res.Width, res.Height = cfg.Width, cfg.Height
	}
	return res, nil
}

// screenshotOptsFromValues 把 REST query / CLI 常见参数解析为截图选项。
func screenshotOptsFromValues(get func(string) string) ScreenshotOptions {
	opts := ScreenshotOptions{
		FullPage: parseBoolValue(get("full_page")),
		Selector: strings.TrimSpace(get("selector")),
		Format:   strings.TrimSpace(get("format")),
		Path:     strings.TrimSpace(get("path")),
	}
	if opts.Path == "" {
		opts.Path = strings.TrimSpace(get("save"))
	}
	if q, err := strconv.Atoi(strings.TrimSpace(get("quality"))); err == nil {
		opts.Quality = q
	}
	return opts
}

func parseBoolValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// handleScreenshot：GET/POST /api/screenshot，返回 JSON（含 base64 图片与尺寸）。
// 需要主令牌（withAuth 保护），审批页 scoped token 无权调用。
func handleScreenshot(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	get := func(k string) string { return q.Get(k) }
	if r.Method == http.MethodPost {
		var body ScreenshotOptions
		if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&body); err == nil {
			if body.Format != "" {
				q.Set("format", body.Format)
			}
			if body.Selector != "" {
				q.Set("selector", body.Selector)
			}
			if body.Path != "" {
				q.Set("path", body.Path)
			}
			if body.Quality > 0 {
				q.Set("quality", strconv.Itoa(body.Quality))
			}
			if body.FullPage {
				q.Set("full_page", "1")
			}
		}
	}
	sid := q.Get("session_id")
	if sid == "" {
		sid = envOr("BF_SESSION", "default")
	}
	res, err := engine.CaptureScreenshot(sid, screenshotOptsFromValues(get))
	if err != nil {
		writeJSON(w, map[string]interface{}{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, struct {
		OK bool `json:"ok"`
		*ScreenshotResult
	}{OK: true, ScreenshotResult: res})
}

// cmdScreenshot：sight-browse screenshot [输出路径] [--full] [--selector CSS]
// [--format png|jpeg] [--quality N] [--session ID]
// 通过本地常驻服务调用内置截图；浏览器没打开时服务会自动拉起窗口再截。
func cmdScreenshot() {
	args := os.Args[2:]
	outPath := ""
	opts := ScreenshotOptions{}
	sid := envOr("BF_SESSION", "default")
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch a {
		case "--full", "-full", "--full-page":
			opts.FullPage = true
		case "--selector", "-selector":
			opts.Selector = next()
		case "--format", "-format":
			opts.Format = next()
		case "--quality", "-quality":
			opts.Quality, _ = strconv.Atoi(next())
		case "--session", "-session":
			sid = next()
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(os.Stderr, "未知参数: %s\n", a)
				os.Exit(2)
			}
			if outPath == "" {
				outPath = a
			}
		}
	}

	port, _ := resolvePort()
	u := fmt.Sprintf("http://127.0.0.1:%d/api/screenshot?%s", port, screenshotQuery(opts, sid))
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if tok := localToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法连接 sight-browse 常驻服务（%v）。请先启动：sight-browse desktop 或 sight-browse serve\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	var result struct {
		OK bool `json:"ok"`
		ScreenshotResult
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		fmt.Fprintln(os.Stderr, "解析截图响应失败:", err)
		os.Exit(1)
	}
	if !result.OK {
		fmt.Fprintln(os.Stderr, "截图失败:", result.Error)
		os.Exit(1)
	}
	if outPath == "" {
		ext := ".png"
		if result.MimeType == "image/jpeg" {
			ext = ".jpg"
		}
		outPath = filepath.Join(os.TempDir(), "sight-browse-screenshot"+ext)
	}
	if err := saveScreenshotFile(&result.ScreenshotResult, outPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("已截图: %s\n页面: %s\n尺寸: %dx%d  %d bytes\n", result.Path, result.URL, result.Width, result.Height, result.Bytes)
}

// executeMCPScreenshot 执行 MCP browse_screenshot：返回标准 MCP 内容块
// （一段文字说明 + 一张图片 image block），让多模态 Agent 直接看到页面。
func executeMCPScreenshot(args map[string]interface{}) ([]map[string]interface{}, bool) {
	sid := strArg(args, "session_id")
	if sid == "" {
		sid = envOr("BF_SESSION", "default")
	}
	opts := ScreenshotOptions{
		FullPage: boolArg(args, "full_page"),
		Selector: strings.TrimSpace(strArg(args, "selector")),
		Format:   strings.TrimSpace(strArg(args, "format")),
		Quality:  intArg(args, "quality"),
		Path:     strings.TrimSpace(strArg(args, "path")),
	}
	res, err := engine.CaptureScreenshot(sid, opts)
	if err != nil {
		return []map[string]interface{}{{"type": "text", "text": "截图失败: " + err.Error()}}, true
	}
	summary := fmt.Sprintf("已截取页面: %s", res.URL)
	if res.Title != "" {
		summary += "（" + res.Title + "）"
	}
	if res.Width > 0 && res.Height > 0 {
		summary += fmt.Sprintf(" | %dx%d | %.1f KB | %s", res.Width, res.Height, float64(res.Bytes)/1024, res.MimeType)
	}
	if res.Path != "" {
		summary += " | 已保存: " + res.Path
	}
	return []map[string]interface{}{
		{"type": "text", "text": summary},
		{"type": "image", "data": res.Base64, "mimeType": res.MimeType},
	}, false
}

func screenshotQuery(opts ScreenshotOptions, sid string) string {
	v := url.Values{}
	if opts.FullPage {
		v.Set("full_page", "1")
	}
	if opts.Selector != "" {
		v.Set("selector", opts.Selector)
	}
	if opts.Format != "" {
		v.Set("format", opts.Format)
	}
	if opts.Quality > 0 {
		v.Set("quality", strconv.Itoa(opts.Quality))
	}
	if sid != "" {
		v.Set("session_id", sid)
	}
	return v.Encode()
}
