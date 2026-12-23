//go:build e2e

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestRealBrowserStartupHygiene 验证启动不再留下 about:blank、标签有稳定 ID，
// 且纯标签管理任务不会凭空创建空白会话标签。
func TestRealBrowserStartupHygiene(t *testing.T) {
	requireE2E(t)
	t.Setenv("BF_CONFIG_DIR", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><head><title>起始页</title></head><body><button>起始页按钮</button></body></html>`)
	}))
	defer srv.Close()
	t.Setenv("BF_START_PAGE", srv.URL+"/start")
	oldTrust := globalTrust
	globalTrust = &TrustStore{config: defaultTrustConfig(), client: &http.Client{Timeout: 3 * time.Second}}
	defer func() { globalTrust = oldTrust }()

	d := &PwGoDriver{}
	defer d.Close()
	if err := d.EnsureStarted(); err != nil {
		t.Skipf("无法启动浏览器: %v", err)
	}
	tabs, err := d.Tabs()
	if err != nil {
		t.Fatal(err)
	}
	if len(tabs) != 1 {
		t.Fatalf("启动后应只有 1 个起始页标签，实际 %d: %+v", len(tabs), tabs)
	}
	if tabs[0].URL == "" || tabs[0].URL == "about:blank" {
		t.Fatalf("启动页不应是 about:blank: %+v", tabs[0])
	}
	if tabs[0].ID == "" {
		t.Fatalf("标签应有稳定 ID: %+v", tabs[0])
	}

	// 仅列标签的新会话不应创建 about:blank 会话标签。
	eng := NewEngine(d)
	res := eng.Execute(Task{Name: "tabs", SessionID: "tabs-only",
		Steps: []Step{{Action: "tabs"}}, Options: DefaultOptions()})
	if !res.Success {
		t.Fatalf("tabs 任务失败: %s", res.Error)
	}
	after, _ := d.Tabs()
	if len(after) != 1 {
		t.Fatalf("仅列标签的任务不应新建标签，实际 %d: %+v", len(after), after)
	}
	if after[0].ID != tabs[0].ID {
		t.Fatalf("标签稳定 ID 不应变化: %q -> %q", tabs[0].ID, after[0].ID)
	}

	// tab_open 空 URL 拒绝，而不是创建空白页。
	if _, err := d.NewTab(""); err == nil {
		t.Fatal("tab_open 空 URL 应报错")
	}
	after2, _ := d.Tabs()
	if len(after2) != 1 {
		t.Fatalf("空 URL tab_open 不得新增标签: %+v", after2)
	}
}

// TestRealBrowserSPASnapshotAndTabClosing 验证：
// - keep-alive 隐藏页/aria-hidden/opacity:0/离屏抽屉不进入快照；
// - hash 切换后等待渲染完成，快照是当前视图而不是上一页；
// - 按稳定 tab_id 关闭标签不会误关，且截图遵循会话绑定标签。
func TestRealBrowserSPASnapshotAndTabClosing(t *testing.T) {
	requireE2E(t)
	t.Setenv("BF_CONFIG_DIR", t.TempDir())
	mux := http.NewServeMux()
	mux.HandleFunc("/spa", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>SPA</title>
<style>
#view-b{display:none}
#drawer{position:fixed;top:0;right:0;width:200px;height:100vh;transform:translateX(100%);background:#eee}
</style></head><body>
<div id="view-a"><h1>首页</h1><button>首页操作</button></div>
<div id="view-b"><h1>详情</h1><button>详情操作</button></div>
<div id="drawer"><button>离屏抽屉按钮</button></div>
<div aria-hidden="true"><button>无障碍隐藏按钮</button></div>
<div style="display:none"><button>隐藏旧页面按钮</button></div>
<div style="opacity:0"><button>透明隐藏按钮</button></div>
<script>
function render(){
  const detail = location.hash === '#detail';
  const a = document.getElementById('view-a'), b = document.getElementById('view-b');
  if (detail) { a.style.display='none'; b.style.display='block'; }
  else { a.style.display='block'; b.style.display='none'; }
}
window.addEventListener('hashchange', () => setTimeout(render, 150));
render();
</script></body></html>`)
	})
	page := func(title, btn string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<html><head><title>%s</title></head><body><button>%s</button></body></html>`, title, btn)
		}
	}
	mux.HandleFunc("/a", page("A 页", "A按钮"))
	mux.HandleFunc("/b", page("B 页", "B按钮"))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("BF_START_PAGE", srv.URL+"/a")
	oldTrust := globalTrust
	globalTrust = &TrustStore{config: defaultTrustConfig(), client: &http.Client{Timeout: 3 * time.Second}}
	defer func() { globalTrust = oldTrust }()

	d := &PwGoDriver{}
	defer d.Close()
	if err := d.EnsureStarted(); err != nil {
		t.Skipf("无法启动浏览器: %v", err)
	}
	eng := NewEngine(d)
	run := func(sid string, steps ...Step) TaskResult {
		t.Helper()
		res := eng.Execute(Task{Name: "e2e", SessionID: sid, Steps: steps, Options: DefaultOptions()})
		if !res.Success {
			t.Fatalf("步骤失败: %s trace=%+v", res.Error, res.Trace)
		}
		return res
	}
	names := func(snap PageSnapshot) string {
		var out []string
		for _, e := range snap.Elements {
			if e.Name != "" {
				out = append(out, e.Name)
			}
		}
		return strings.Join(out, "|")
	}

	res := run("spa", Step{Action: "navigate", URL: srv.URL + "/spa"})
	if got := names(res.Final); !strings.Contains(got, "首页操作") {
		t.Fatalf("首页快照缺 首页操作: %s", got)
	}
	for _, hidden := range []string{"详情操作", "离屏抽屉按钮", "无障碍隐藏按钮", "隐藏旧页面按钮", "透明隐藏按钮"} {
		if strings.Contains(names(res.Final), hidden) {
			t.Fatalf("隐藏/离屏元素不应进入快照 (%s): %s", hidden, names(res.Final))
		}
	}

	// hash 切换：页面延迟 150ms 才渲染，引擎应等到新视图稳定。
	res2 := run("spa", Step{Action: "navigate", URL: srv.URL + "/spa#detail"})
	got2 := names(res2.Final)
	if !strings.Contains(got2, "详情操作") || strings.Contains(got2, "首页操作") {
		t.Fatalf("hash 切换后快照应为详情页: %s", got2)
	}

	// 多会话标签：按稳定 ID 关闭 /a 标签，不能误关 /b。
	run("s1", Step{Action: "navigate", URL: srv.URL + "/a"})
	run("s2", Step{Action: "navigate", URL: srv.URL + "/b"})
	tabs, err := d.Tabs()
	if err != nil {
		t.Fatal(err)
	}
	var aID string
	ids := map[string]bool{}
	for _, tb := range tabs {
		if tb.ID == "" || ids[tb.ID] {
			t.Fatalf("标签 ID 必须唯一非空: %+v", tabs)
		}
		ids[tb.ID] = true
		if strings.HasSuffix(tb.URL, "/a") && !strings.Contains(tb.URL, "/spa") {
			aID = tb.ID
		}
		if tb.URL == "about:blank" {
			t.Fatalf("不应残留 about:blank: %+v", tabs)
		}
	}
	if aID == "" {
		t.Fatalf("找不到 /a 标签: %+v", tabs)
	}
	closeRes := run("s2", Step{Action: "tab_close", TabID: aID})
	last := closeRes.Trace[len(closeRes.Trace)-1]
	if !last.OK || !strings.Contains(last.Detail, "剩余标签") {
		t.Fatalf("tab_close 结果应报告剩余标签: %+v", last)
	}
	tabsAfter, _ := d.Tabs()
	for _, tb := range tabsAfter {
		if tb.ID == aID {
			t.Fatalf("按 ID 关闭后 %s 应已消失: %+v", aID, tabsAfter)
		}
		if strings.HasSuffix(tb.URL, "/b") {
			if !tb.Bound {
				t.Fatalf("/b 标签应为当前会话绑定标签: %+v", tb)
			}
		}
	}

	// 截图遵循会话绑定标签；已被关闭标签的会话截图应报错而不是新建空白页/截错。
	shot, err := eng.CaptureScreenshot("s2", ScreenshotOptions{})
	if err != nil || shot == nil || !strings.HasSuffix(shot.URL, "/b") {
		t.Fatalf("s2 截图应命中 /b: %+v err=%v", shot, err)
	}
	if _, err := eng.CaptureScreenshot("s1", ScreenshotOptions{}); err == nil {
		t.Fatal("s1 标签已关闭，截图应报错")
	}
	tabsEnd, _ := d.Tabs()
	for _, tb := range tabsEnd {
		if tb.URL == "about:blank" {
			t.Fatalf("截图失败后不应新增 about:blank: %+v", tabsEnd)
		}
	}
}

// TestRealBrowserWideTableAndNewSessionGuard 回归：
// - 宽表格横向滚动区域里的操作按钮（在视口右侧外）不能被当作离屏抽屉过滤，必须出现在快照里；
// - 已有会话绑定标签时，新会话直接 click 不应凭空创建 about:blank 标签，而是提示先 navigate。
func TestRealBrowserWideTableAndNewSessionGuard(t *testing.T) {
	requireE2E(t)
	t.Setenv("BF_CONFIG_DIR", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>宽表</title></head><body style="margin:0">
<div style="width:3000px;white-space:nowrap">
  <span style="display:inline-block;width:2600px">很宽的表格内容</span>
  <button>删除</button>
</div></body></html>`)
	}))
	defer srv.Close()
	oldTrust := globalTrust
	globalTrust = &TrustStore{config: defaultTrustConfig(), client: &http.Client{Timeout: 3 * time.Second}}
	defer func() { globalTrust = oldTrust }()

	d := &PwGoDriver{}
	defer d.Close()
	if err := d.EnsureStarted(); err != nil {
		t.Skipf("无法启动浏览器: %v", err)
	}
	eng := NewEngine(d)
	res := eng.Execute(Task{Name: "nav", SessionID: "wide",
		Steps: []Step{{Action: "navigate", URL: srv.URL + "/wide"}}, Options: DefaultOptions()})
	if !res.Success {
		t.Fatalf("navigate 失败: %s", res.Error)
	}
	if !strings.Contains(res.Final.CompactJSON, "删除") {
		t.Fatalf("宽表右侧按钮应出现在快照中: %s", res.Final.CompactJSON)
	}

	before, _ := d.Tabs()
	other := eng.Execute(Task{Name: "other", SessionID: "other",
		Steps: []Step{{Action: "click", Target: "删除"}}, Options: DefaultOptions()})
	if other.Success || other.Trust == nil || other.Trust.Status != "session_isolation" {
		t.Fatalf("新会话直接 click 应被拒绝: success=%v trust=%+v err=%s", other.Success, other.Trust, other.Error)
	}
	after, _ := d.Tabs()
	if len(after) != len(before) {
		t.Fatalf("新会话直接 click 不应新建 about:blank 标签: before=%d after=%d %+v", len(before), len(after), after)
	}
}

// TestRealBrowserAntDesignControls 回归：Ant Design Vue 的 Select 输入框是 opacity:0 的，
// 快照应把可见的外层 select 容器识别为 combobox（带标签名/当前值），下拉选项作为 option（选中态 c=true），
// 全局 message 提示（如「请填写标题」）作为 alert 文本可见。
func TestRealBrowserAntDesignControls(t *testing.T) {
	requireE2E(t)
	t.Setenv("BF_CONFIG_DIR", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>antd</title></head><body>
<div class="ant-form-item">
  <div class="ant-form-item-label"><label>标题</label></div>
  <div class="ant-input-affix-wrapper"><input class="ant-input" value="临时标题"></div>
</div>
<div class="ant-form-item">
  <div class="ant-form-item-label"><label>类型</label></div>
  <div class="ant-select ant-select-single">
    <div class="ant-select-selector">
      <span class="ant-select-selection-search"><input type="search" role="combobox" readonly style="opacity:0"></span>
      <span class="ant-select-selection-item">弹窗</span>
    </div>
  </div>
</div>
<div class="ant-select-dropdown">
  <div class="ant-select-item ant-select-item-option" title="启用" aria-selected="false">启用</div>
  <div class="ant-select-item ant-select-item-option ant-select-item-option-selected" title="停用" aria-selected="true">停用</div>
</div>
<div class="ant-message"><div class="ant-message-notice"><div class="ant-message-notice-content">请填写标题</div></div></div>
</body></html>`)
	}))
	defer srv.Close()
	oldTrust := globalTrust
	globalTrust = &TrustStore{config: defaultTrustConfig(), client: &http.Client{Timeout: 3 * time.Second}}
	defer func() { globalTrust = oldTrust }()

	d := &PwGoDriver{}
	defer d.Close()
	if err := d.EnsureStarted(); err != nil {
		t.Skipf("无法启动浏览器: %v", err)
	}
	eng := NewEngine(d)
	res := eng.Execute(Task{Name: "nav", SessionID: "antd",
		Steps: []Step{{Action: "navigate", URL: srv.URL + "/antd"}}, Options: DefaultOptions()})
	if !res.Success {
		t.Fatalf("navigate 失败: %s", res.Error)
	}
	jsonStr := res.Final.CompactJSON
	if !strings.Contains(jsonStr, `"combobox","类型"`) || !strings.Contains(jsonStr, `"弹窗"`) {
		t.Fatalf("AntD Select 应识别为带标签与当前值的 combobox: %s", jsonStr)
	}
	if !strings.Contains(jsonStr, `"textbox","标题"`) || !strings.Contains(jsonStr, `"临时标题"`) {
		t.Fatalf("AntD 表单输入框应带 Form.Item 标签名与当前值: %s", jsonStr)
	}
	if !strings.Contains(jsonStr, `"option"`) || !strings.Contains(jsonStr, `"启用"`) || !strings.Contains(jsonStr, `"停用"`) {
		t.Fatalf("下拉选项应作为 option 出现在快照: %s", jsonStr)
	}
	if !strings.Contains(jsonStr, `"alert"`) || !strings.Contains(jsonStr, `"请填写标题"`) {
		t.Fatalf("message 提示文本应出现在快照: %s", jsonStr)
	}
}

// TestRealBrowserDialogScopedSemanticAndLiveSnapshot 回归：
// - 弹窗打开时，语义目标「标题」应命中弹窗内的表单字段，而不是背景筛选栏的同名输入框；
// - 单步 input 后立即 observe/再次快照应看到新值（不能复用输入前的页面模型）；
// - 正在退场的弹窗（ant-*-leave）不进入快照。
func TestRealBrowserDialogScopedSemanticAndLiveSnapshot(t *testing.T) {
	requireE2E(t)
	t.Setenv("BF_CONFIG_DIR", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>dialog</title></head><body>
<div class="search-bar">
  <div class="ant-form-item">
    <div class="ant-form-item-label"><label>标题</label></div>
    <input id="bg-title" placeholder="标题" value="">
  </div>
</div>
<div role="dialog" aria-modal="true" style="width:400px;height:300px">
  <div class="ant-form-item">
    <div class="ant-form-item-label"><label>标题</label></div>
    <input id="dlg-title" value="">
  </div>
  <button>确 定</button>
</div>
<div class="ant-zoom-leave"><button>退场弹窗按钮</button></div>
</body></html>`)
	}))
	defer srv.Close()
	oldTrust := globalTrust
	globalTrust = &TrustStore{config: defaultTrustConfig(), client: &http.Client{Timeout: 3 * time.Second}}
	defer func() { globalTrust = oldTrust }()

	d := &PwGoDriver{}
	defer d.Close()
	if err := d.EnsureStarted(); err != nil {
		t.Skipf("无法启动浏览器: %v", err)
	}
	eng := NewEngine(d)
	res := eng.Execute(Task{Name: "nav", SessionID: "dlg",
		Steps: []Step{{Action: "navigate", URL: srv.URL + "/dlg"}}, Options: DefaultOptions()})
	if !res.Success {
		t.Fatalf("navigate 失败: %s", res.Error)
	}
	if strings.Contains(res.Final.CompactJSON, "退场弹窗按钮") {
		t.Fatalf("退场动画中的弹窗不应进入快照: %s", res.Final.CompactJSON)
	}
	in := eng.Execute(Task{Name: "in", SessionID: "dlg",
		Steps: []Step{{Action: "input", Target: "标题", Value: "弹窗标题值"}}, Options: DefaultOptions()})
	if !in.Success {
		t.Fatalf("input 失败: %s", in.Error)
	}
	if !strings.Contains(in.Final.CompactJSON, "弹窗标题值") {
		t.Fatalf("input 任务的最终快照应包含新值: %s", in.Final.CompactJSON)
	}
	// 背景筛选栏（placeholder 标题）不应被误填。
	snap, ok := eng.ObserveSnapshot("dlg")
	if !ok || !strings.Contains(snap.CompactJSON, "弹窗标题值") {
		t.Fatalf("紧接着的 observe 应看到新值，不能读取旧页面模型: %+v", snap.CompactJSON)
	}
	if strings.Count(snap.CompactJSON, "弹窗标题值") != 1 {
		t.Fatalf("值应只出现在弹窗输入框一处: %s", snap.CompactJSON)
	}
}
