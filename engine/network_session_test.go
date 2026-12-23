package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// sessionTabMock 在 MockDriver 上增加「每会话独立标签页」能力，用于验证引擎的会话绑定逻辑。
type sessionTabMock struct {
	MockDriver
	tabs  map[string]*Page
	calls []string
}

func (m *sessionTabMock) ActivateSessionTab(key string) (*Page, error) {
	if m.tabs == nil {
		m.tabs = map[string]*Page{}
	}
	m.calls = append(m.calls, key)
	if p, ok := m.tabs[key]; ok {
		return p, nil
	}
	p := &Page{}
	m.tabs[key] = p
	return p, nil
}

func TestSessionTabBinding(t *testing.T) {
	d := &sessionTabMock{}
	e := NewEngine(d)

	// 会话 A 建立页面
	r := e.Execute(Task{SessionID: "A", Options: DefaultOptions(),
		Steps: []Step{{Action: "navigate", URL: "http://localhost/"}}})
	if !r.Success {
		t.Fatalf("A navigate 失败: %s", r.Error)
	}

	// 会话 B 拿到自己的标签页：它是一张空白页，点击只会因"页面上没有该元素"失败，
	// 而不会触发跨会话隔离错误（不会操作 A 的页面）。
	r = e.Execute(Task{SessionID: "B", Options: DefaultOptions(),
		Steps: []Step{{Action: "click", Target: "搜索"}}})
	if r.Success {
		t.Fatal("B 在空白标签页上点击不应成功")
	}
	if r.Trust != nil && r.Trust.Status == "session_isolation" {
		t.Fatal("有独立标签页时不应再触发跨会话隔离")
	}

	// 切回 A：直接激活 A 的标签，不重新导航，页面仍在
	r = e.Execute(Task{SessionID: "A", Options: DefaultOptions(), Steps: []Step{{Action: "extract"}}})
	if !r.Success {
		t.Fatalf("A extract 失败: %s", r.Error)
	}

	if len(d.tabs) != 2 {
		t.Fatalf("每个会话应有自己的标签页, got %d", len(d.tabs))
	}
	if strings.Join(d.calls, ",") != "A,A,B,A" && strings.Join(d.calls, ",") != "A,B,A" {
		t.Fatalf("会话标签激活顺序异常: %v", d.calls)
	}
}

func TestRefOrderFrames(t *testing.T) {
	f, n, ok := refOrder("f2:e5")
	if !ok || f != 2 || n != 5 {
		t.Fatalf("f2:e5 解析错误: %d %d %v", f, n, ok)
	}
	for _, bad := range []string{"f:e1", "f2:x", "f2:", "e", "2:e5"} {
		if looksLikeRef(bad) {
			t.Fatalf("%q 不应是合法引用", bad)
		}
	}
	els := []Element{{ID: "f1:e2"}, {ID: "e10"}, {ID: "e2"}, {ID: "f0:e1"}}
	sortElements(els)
	want := []string{"f0:e1", "e2", "e10", "f1:e2"}
	for i := range want {
		if els[i].ID != want[i] {
			t.Fatalf("排序 = %v, want %v", []string{els[0].ID, els[1].ID, els[2].ID, els[3].ID}, want)
		}
	}
}

func TestEngineNetworkListAndClear(t *testing.T) {
	d := &MockDriver{network: []NetworkEntry{
		{Seq: 1, URL: "http://localhost/api/items", Status: 200, Type: "xhr", Body: `{"items":[1,2]}`},
		{Seq: 2, URL: "http://localhost/api/orders", Status: 200, Type: "fetch", Body: `[]`},
	}}
	e := NewEngine(d)
	v, err := e.Network("list", "orders", 10)
	if err != nil {
		t.Fatal(err)
	}
	entries := v.(map[string]interface{})["entries"].([]NetworkEntry)
	if len(entries) != 1 || entries[0].Seq != 2 {
		t.Fatalf("URL 过滤失败: %+v", entries)
	}
	if _, err := e.Network("clear", "", 0); err != nil {
		t.Fatal(err)
	}
	v, _ = e.Network("list", "", 10)
	if n := len(v.(map[string]interface{})["entries"].([]NetworkEntry)); n != 0 {
		t.Fatalf("清空后仍有 %d 条", n)
	}
}

func TestAsyncTaskQueue(t *testing.T) {
	e := NewEngine(&MockDriver{})
	id := e.Submit(Task{Name: "bg", SessionID: "bg", Options: DefaultOptions(),
		Steps: []Step{{Action: "navigate", URL: "http://localhost/"}}})
	if id == "" {
		t.Fatal("缺少 task_id")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		at, ok := e.AsyncTaskStatus(id)
		if !ok {
			t.Fatal("任务不存在")
		}
		if at.Status == "done" || at.Status == "failed" {
			if at.Status != "done" || at.Result == nil || !at.Result.Success {
				t.Fatalf("后台任务失败: %+v", at)
			}
			if at.FinishedAt == "" {
				t.Fatal("缺少完成时间")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("后台任务超时: %+v", at)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if list := e.AsyncTasks(); len(list) != 1 || list[0].ID != id {
		t.Fatalf("任务列表异常: %+v", list)
	}
}

func TestMCPBrowseNetwork(t *testing.T) {
	old := engine
	engine = NewEngine(&MockDriver{network: []NetworkEntry{
		{Seq: 1, URL: "http://localhost/api/items", Status: 200, Type: "xhr", Body: `{"ok":true}`},
	}})
	defer func() { engine = old }()

	params, _ := json.Marshal(map[string]interface{}{
		"name":      "browse_network",
		"arguments": map[string]interface{}{"op": "list", "filter": "items"},
	})
	resp := handleMCP(mcpRequest{JSONRPC: "2.0", ID: float64(1), Method: "tools/call", Params: params})
	res, ok := resp.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("MCP result 类型异常: %#v", resp.Result)
	}
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("browse_network 返回错误: %+v", res)
	}
	content, _ := res["content"].([]map[string]interface{})
	if len(content) == 0 || !strings.Contains(content[0]["text"].(string), "api/items") {
		t.Fatalf("网络记录未返回: %+v", res["content"])
	}
}
