package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureScreenshotMockAndSave(t *testing.T) {
	e := NewEngine(&MockDriver{})
	res, err := e.CaptureScreenshot("s1", ScreenshotOptions{})
	if err != nil {
		t.Fatalf("CaptureScreenshot: %v", err)
	}
	if res.MimeType != "image/png" {
		t.Fatalf("mime=%q, want image/png", res.MimeType)
	}
	raw, err := base64.StdEncoding.DecodeString(res.Base64)
	if err != nil || len(raw) == 0 {
		t.Fatalf("base64 解码失败: %v", err)
	}
	if res.Width != 1 || res.Height != 1 {
		t.Fatalf("尺寸=%dx%d, want 1x1", res.Width, res.Height)
	}

	dir := t.TempDir()
	out := filepath.Join(dir, "shot.png")
	res2, err := e.CaptureScreenshot("s1", ScreenshotOptions{Path: out})
	if err != nil {
		t.Fatalf("CaptureScreenshot with path: %v", err)
	}
	if res2.Path != out {
		t.Fatalf("path=%q, want %q", res2.Path, out)
	}
	info, err := os.Stat(out)
	if err != nil || info.Size() == 0 {
		t.Fatalf("截图文件未保存: %v", err)
	}
}

func TestScreenshotREST(t *testing.T) {
	old := engine
	engine = NewEngine(&MockDriver{})
	defer func() { engine = old }()

	const tok = "full-local-token"
	mux := http.NewServeMux()
	mux.HandleFunc("/api/screenshot", handleScreenshot)
	srv := httptest.NewServer(withAuth(mux, tok))
	defer srv.Close()

	// 无令牌必须拒绝
	resp, err := http.Get(srv.URL + "/api/screenshot")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未带令牌应 401, got %d", resp.StatusCode)
	}

	outPath := filepath.Join(t.TempDir(), "page.png")
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/screenshot?format=png&path="+outPath, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		OK bool `json:"ok"`
		ScreenshotResult
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if !body.OK || body.Base64 == "" || body.MimeType != "image/png" {
		t.Fatalf("截图响应异常: %+v", body)
	}
	if info, err := os.Stat(outPath); err != nil || info.Size() == 0 {
		t.Fatalf("REST 截图未保存文件: %v", err)
	}
}

func TestMCPBrowseScreenshotReturnsImageBlock(t *testing.T) {
	old := engine
	engine = NewEngine(&MockDriver{})
	defer func() { engine = old }()

	params, _ := json.Marshal(map[string]interface{}{
		"name":      "browse_screenshot",
		"arguments": map[string]interface{}{"format": "png", "session_id": "s1"},
	})
	resp := handleMCP(mcpRequest{JSONRPC: "2.0", ID: float64(1), Method: "tools/call", Params: params})
	res, ok := resp.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("MCP result 类型异常: %#v", resp.Result)
	}
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("browse_screenshot 返回错误: %+v", res)
	}
	content, ok := res["content"].([]map[string]interface{})
	if !ok || len(content) < 2 {
		t.Fatalf("content 应包含文字+图片两块, got %#v", res["content"])
	}
	hasImage := false
	for _, block := range content {
		if block["type"] == "image" {
			hasImage = true
			if block["mimeType"] != "image/png" || block["data"] == "" {
				t.Fatalf("图片块异常: %+v", block)
			}
		}
	}
	if !hasImage {
		t.Fatalf("缺少 image 内容块: %+v", content)
	}
}

// wait-only 任务不应在传统模拟路径触发空指针 panic，应正常返回失败。
func TestWaitOnlyTaskDoesNotPanic(t *testing.T) {
	e := NewEngine(&MockDriver{})
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("wait-only task panicked: %v", r)
		}
	}()
	res := e.Execute(Task{Name: "wait-only", SessionID: "w", Options: DefaultOptions(),
		Steps: []Step{{Action: "wait", Target: "anything"}}})
	if res.Success {
		t.Fatal("wait-only 任务不应成功")
	}
}

func TestComputeDeltaAndFormat(t *testing.T) {
	prev := map[string]Element{
		elementKey(Element{Role: "link", Name: "首页", Text: "首页"}):   {Role: "link", Name: "首页", Text: "首页"},
		elementKey(Element{Role: "button", Name: "提交", Text: "提交"}): {Role: "button", Name: "提交", Text: "提交"},
		elementKey(Element{Role: "link", Name: "旧入口"}):              {Role: "link", Name: "旧入口"},
	}
	snap := PageSnapshot{
		URL: "https://example.com/next",
		Elements: []Element{
			{Role: "link", Name: "首页", Text: "首页"},
			{Role: "button", Name: "提交", Text: "提交中"},
			{Role: "link", Name: "新入口"},
		},
	}
	d := computeDelta(prev, "https://example.com/", snap)
	if d.First {
		t.Fatal("非首次不应标记 First")
	}
	if !d.URLChanged {
		t.Fatal("URL 变化未识别")
	}
	if len(d.Added) != 1 || d.Added[0].Name != "新入口" {
		t.Fatalf("Added=%+v", d.Added)
	}
	if len(d.Changed) != 1 || d.Changed[0].Name != "提交" {
		t.Fatalf("Changed=%+v", d.Changed)
	}
	if len(d.Removed) != 1 || d.Removed[0].Name != "旧入口" {
		t.Fatalf("Removed=%+v", d.Removed)
	}
	if d.Unchanged != 1 {
		t.Fatalf("Unchanged=%d, want 1", d.Unchanged)
	}
	// URL 变化：不能只回 "+ 元素"（没有新 ref 且更费 token），应给地址变化 + 新页面完整结构。
	changed := snap
	changed.CompactJSON = `{"u":"https://example.com/next","f":"i,r,n,p,t,v,c","e":[["e1","link","首页"]]}`
	text := formatSnapshotDelta(changed, d)
	for _, want := range []string{"地址变化: https://example.com/ -> https://example.com/next",
		"新页面完整结构", `"u":"https://example.com/next"`, "元素 3 个"} {
		if !strings.Contains(text, want) {
			t.Fatalf("换页增量文本缺少 %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "+ [link]") {
		t.Fatalf("换页后不应再逐条输出 + 元素行:\n%s", text)
	}

	// 同页增量：仍输出新增/变化/移除行。
	d.URLChanged = false
	text = formatSnapshotDelta(snap, d)
	for _, want := range []string{"新增 1", "变化 1", "移除 1", "+ [link] 新入口", "~ [button] 提交", "- [link] 旧入口"} {
		if !strings.Contains(text, want) {
			t.Fatalf("增量文本缺少 %q:\n%s", want, text)
		}
	}

	// 无变化时只返回一行提示
	same := computeDelta(map[string]Element{
		elementKey(snap.Elements[0]): snap.Elements[0],
	}, snap.URL, PageSnapshot{URL: snap.URL, Elements: snap.Elements[:1]})
	sameText := formatSnapshotDelta(PageSnapshot{URL: snap.URL, Elements: snap.Elements[:1]}, same)
	if !strings.Contains(sameText, "无重要变化") {
		t.Fatalf("无变化提示缺失:\n%s", sameText)
	}

	// 首次
	first := computeDelta(nil, "", snap)
	if !first.First || first.Summary == "" {
		t.Fatalf("首次快照异常: %+v", first)
	}
}

func TestCompilerGenericIntents(t *testing.T) {
	c := NewCompiler()
	c.book = map[string]CompiledGoal{}

	cases := []struct {
		goal       string
		url        string
		wantIntent string
		wantSteps  int
		check      func(t *testing.T, cg CompiledGoal)
	}{
		{
			goal: "点击登录按钮", wantIntent: "click", wantSteps: 1,
			check: func(t *testing.T, cg CompiledGoal) {
				if cg.Task.Steps[0].Action != "click" || cg.Task.Steps[0].Target != "登录按钮" {
					t.Fatalf("click 步骤异常: %+v", cg.Task.Steps)
				}
			},
		},
		{
			goal: "点击搜索按钮", wantIntent: "click", wantSteps: 1,
			check: func(t *testing.T, cg CompiledGoal) {
				if cg.Task.Steps[0].Target != "搜索按钮" {
					t.Fatalf("应识别为点击而非搜索: %+v", cg.Task.Steps)
				}
			},
		},
		{
			goal: "在搜索框输入 MacBook", wantIntent: "input", wantSteps: 1,
			check: func(t *testing.T, cg CompiledGoal) {
				s := cg.Task.Steps[0]
				if s.Action != "input" || s.Target != "搜索框" || s.Value != "MacBook" {
					t.Fatalf("input 步骤异常: %+v", s)
				}
			},
		},
		{
			goal: "输入 MacBook 到搜索框", wantIntent: "input", wantSteps: 1,
			check: func(t *testing.T, cg CompiledGoal) {
				s := cg.Task.Steps[0]
				if s.Target != "搜索框" || s.Value != "MacBook" {
					t.Fatalf("input 步骤异常: %+v", s)
				}
			},
		},
		{
			goal: "点击登录", url: "https://example.com/", wantIntent: "click", wantSteps: 2,
			check: func(t *testing.T, cg CompiledGoal) {
				if cg.Task.Steps[0].Action != "navigate" || cg.Task.Steps[1].Action != "click" {
					t.Fatalf("带 URL 的点击应先导航: %+v", cg.Task.Steps)
				}
			},
		},
		{
			goal: "打开 https://example.com/", wantIntent: "open", wantSteps: 1,
			check: func(t *testing.T, cg CompiledGoal) {
				if cg.Task.Steps[0].Action != "navigate" || cg.Task.Steps[0].URL != "https://example.com/" {
					t.Fatalf("open 步骤异常: %+v", cg.Task.Steps)
				}
			},
		},
		{
			goal: "打开 https://example.com/ 并读取内容", wantIntent: "extract", wantSteps: 2,
			check: func(t *testing.T, cg CompiledGoal) {
				if cg.Task.Steps[0].Action != "navigate" || cg.Task.Steps[1].Action != "extract" {
					t.Fatalf("extract 步骤异常: %+v", cg.Task.Steps)
				}
			},
		},
		{
			// 既有搜索意图不受泛化影响
			goal: "搜索 MacBook 并点击登录", wantIntent: "search", wantSteps: 4,
		},
	}
	for _, tc := range cases {
		c.book = map[string]CompiledGoal{}
		cg := c.Compile(GoalRequest{Goal: tc.goal, URL: tc.url, SessionID: "t"})
		if cg.Intent != tc.wantIntent {
			t.Fatalf("goal=%q intent=%q, want %q (steps=%+v)", tc.goal, cg.Intent, tc.wantIntent, cg.Task.Steps)
		}
		if tc.wantSteps > 0 && len(cg.Task.Steps) != tc.wantSteps {
			t.Fatalf("goal=%q steps=%d, want %d: %+v", tc.goal, len(cg.Task.Steps), tc.wantSteps, cg.Task.Steps)
		}
		if tc.check != nil {
			tc.check(t, cg)
		}
	}
}
