package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// slowDriver 在 Navigate 里阻塞一段时间，用于验证后台队列与取消。
type slowDriver struct {
	MockDriver
	delay  time.Duration
	called int32
}

func (d *slowDriver) Navigate(url string) (*Page, error) {
	atomic.AddInt32(&d.called, 1)
	time.Sleep(d.delay)
	return d.MockDriver.Navigate(url)
}

func waitTaskStatus(t *testing.T, e *Engine, id string, want ...string) AsyncTask {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		at, ok := e.AsyncTaskStatus(id)
		if ok {
			for _, w := range want {
				if at.Status == w {
					return at
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待任务 %s 状态 %v 超时，当前 %+v", id, want, at)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAsyncQueueStatusAndCancel(t *testing.T) {
	d := &slowDriver{delay: 300 * time.Millisecond}
	e := NewEngine(d)

	id1 := e.Submit(Task{Name: "slow", SessionID: "q1", Options: DefaultOptions(),
		Steps: []Step{{Action: "navigate", URL: "http://localhost/"}}})
	waitTaskStatus(t, e, id1, "running")

	// 第二个任务在排队期间应显示 queued，而不是 running。
	id2 := e.Submit(Task{Name: "queued", SessionID: "q2", Options: DefaultOptions(),
		Steps: []Step{{Action: "navigate", URL: "http://localhost/"}}})
	if at, _ := e.AsyncTaskStatus(id2); at.Status != "queued" {
		t.Fatalf("排队任务状态应为 queued，得到 %q", at.Status)
	}
	if st, ok := e.CancelTask(id2); !ok || st != "cancelling" {
		t.Fatalf("取消排队任务失败: %q %v", st, ok)
	}
	if st, ok := e.CancelTask(id1); !ok || st != "cancelling" {
		t.Fatalf("取消运行中任务失败: %q %v", st, ok)
	}

	at1 := waitTaskStatus(t, e, id1, "cancelled")
	at2 := waitTaskStatus(t, e, id2, "cancelled")
	if at1.Result == nil || at1.Result.Success || !strings.Contains(at1.Result.Error, "取消") {
		t.Fatalf("任务1应以取消结束: %+v", at1.Result)
	}
	if at2.Result == nil || at2.Result.Success {
		t.Fatalf("排队的任务2不应成功执行: %+v", at2.Result)
	}
	if n := atomic.LoadInt32(&d.called); n != 1 {
		t.Fatalf("已取消的排队任务不应再执行 Navigate，调用次数=%d", n)
	}
	if _, ok := e.CancelTask("not-exist"); ok {
		t.Fatal("不存在的任务应返回 not found")
	}
}

func TestExecuteContextCanceledBeforeStart(t *testing.T) {
	e := NewEngine(&MockDriver{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := e.ExecuteContext(ctx, Task{SessionID: "c", Options: DefaultOptions(),
		Steps: []Step{{Action: "navigate", URL: "http://localhost/"}}})
	if res.Success || !strings.Contains(res.Error, "取消") {
		t.Fatalf("已取消的上下文不应执行任务: %+v", res)
	}
}

func mcpInitialize(t *testing.T, version string) mcpResponse {
	t.Helper()
	params, _ := json.Marshal(map[string]interface{}{"protocolVersion": version})
	return handleMCP(mcpRequest{JSONRPC: "2.0", ID: float64(1), Method: "initialize", Params: params})
}

func mcpToolCall(name string, args map[string]interface{}) map[string]interface{} {
	params, _ := json.Marshal(map[string]interface{}{"name": name, "arguments": args})
	resp := handleMCP(mcpRequest{JSONRPC: "2.0", ID: float64(2), Method: "tools/call", Params: params})
	res, _ := resp.Result.(map[string]interface{})
	return res
}

func TestMCPStructuredContentNegotiation(t *testing.T) {
	oldEngine := engine
	oldVersion := mcpNegotiatedVersion
	engine = NewEngine(&MockDriver{network: []NetworkEntry{
		{Seq: 1, URL: "http://localhost/api/items", Status: 200, Type: "xhr", Body: `{"ok":true}`},
	}})
	defer func() {
		engine = oldEngine
		mcpNegotiatedVersion = oldVersion
	}()

	// 旧协议客户端：保持原样，不返回 structuredContent。
	initRes := mcpInitialize(t, "2024-11-05")
	ir, _ := initRes.Result.(map[string]interface{})
	if ir["protocolVersion"] != "2024-11-05" {
		t.Fatalf("旧客户端协议版本应保持 2024-11-05: %v", ir["protocolVersion"])
	}
	legacy := mcpToolCall("browse_network", map[string]interface{}{"op": "list"})
	if _, has := legacy["structuredContent"]; has {
		t.Fatal("2024-11-05 客户端不应返回 structuredContent")
	}

	// 新协议客户端：协商到 2025-06-18，返回 structuredContent。
	initRes = mcpInitialize(t, "2025-06-18")
	ir, _ = initRes.Result.(map[string]interface{})
	if ir["protocolVersion"] != "2025-06-18" {
		t.Fatalf("应协商为 2025-06-18: %v", ir["protocolVersion"])
	}
	modern := mcpToolCall("browse_network", map[string]interface{}{"op": "list"})
	sc, ok := modern["structuredContent"].(map[string]interface{})
	if !ok {
		t.Fatalf("新客户端应返回 structuredContent: %+v", modern)
	}
	if okVal, _ := sc["ok"].(bool); !okVal {
		t.Fatalf("structuredContent.ok 应为 true: %+v", sc)
	}
	data, _ := sc["data"].(map[string]interface{})
	entries, _ := data["entries"].([]interface{})
	if len(entries) != 1 {
		t.Fatalf("structuredContent 缺少网络记录: %+v", sc)
	}

	// 错误应带稳定 code，同时保留 isError 与可读文本。
	bad := mcpToolCall("browse_task_cancel", map[string]interface{}{})
	if isErr, _ := bad["isError"].(bool); !isErr {
		t.Fatalf("缺少 task_id 应返回 isError: %+v", bad)
	}
	sc, _ = bad["structuredContent"].(map[string]interface{})
	errObj, _ := sc["error"].(map[string]interface{})
	if errObj["code"] != "INVALID_ARGUMENT" {
		t.Fatalf("错误码应为 INVALID_ARGUMENT: %+v", sc)
	}
	nf := mcpToolCall("browse_task_cancel", map[string]interface{}{"task_id": "nope"})
	sc, _ = nf["structuredContent"].(map[string]interface{})
	errObj, _ = sc["error"].(map[string]interface{})
	if errObj["code"] != "TASK_NOT_FOUND" {
		t.Fatalf("不存在任务应返回 TASK_NOT_FOUND: %+v", sc)
	}
}

func TestMCPTaskCancelTool(t *testing.T) {
	oldEngine := engine
	oldVersion := mcpNegotiatedVersion
	d := &slowDriver{delay: 250 * time.Millisecond}
	engine = NewEngine(d)
	defer func() {
		engine = oldEngine
		mcpNegotiatedVersion = oldVersion
	}()
	mcpInitialize(t, "2025-06-18")

	// 通过 MCP 后台提交，再用 browse_task_cancel 取消。
	res := mcpToolCall("browse_run_task", map[string]interface{}{
		"task": "slow", "async": true, "session_id": "mcp-cancel",
		"steps": []interface{}{map[string]interface{}{"action": "navigate", "url": "http://localhost/"}},
	})
	sc, _ := res["structuredContent"].(map[string]interface{})
	data, _ := sc["data"].(map[string]interface{})
	id, _ := data["task_id"].(string)
	if id == "" {
		t.Fatalf("未返回 task_id: %+v", res)
	}
	waitTaskStatus(t, engine, id, "running")
	cancelRes := mcpToolCall("browse_task_cancel", map[string]interface{}{"task_id": id})
	csc, _ := cancelRes["structuredContent"].(map[string]interface{})
	if okVal, _ := csc["ok"].(bool); !okVal {
		t.Fatalf("取消请求应被接受: %+v", cancelRes)
	}
	at := waitTaskStatus(t, engine, id, "cancelled")
	if at.Status != "cancelled" {
		t.Fatalf("任务应取消: %+v", at)
	}
}

func TestTrustReloadKeepsConfigOnBrokenJSON(t *testing.T) {
	p := filepath.Join(t.TempDir(), "trust.json")
	if err := os.WriteFile(p, []byte(`{"allow":{"example.org":{"scope":"always"}},"skip_robots":{"example.org":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BF_TRUST_FILE", p)
	s, err := LoadTrust()
	if err != nil {
		t.Fatal(err)
	}
	if d := s.CheckAccess("https://example.org/x"); !d.Allowed {
		t.Fatalf("初始授权应放行: %+v", d)
	}
	// 外部写坏文件（模拟写到一半）：热加载失败时不能清空已有授权。
	if err := os.WriteFile(p, []byte(`{"allow":{`), 0600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(p, future, future)
	if d := s.CheckAccess("https://example.org/x"); !d.Allowed {
		t.Fatalf("损坏的 trust.json 不应重置内存授权: %+v", d)
	}
}
