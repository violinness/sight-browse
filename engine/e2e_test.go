//go:build e2e

package main

// 真实浏览器端到端测试：验证快照 / ref 定位 / 动作 / 对话框 / 网络捕获 / 会话标签页。
//
// 运行（需要已执行过 sight-browse init 下载运行时；Linux 无显示器时用 xvfb）：
//   SIGHT_BROWSE_E2E=1 xvfb-run -a go test -tags e2e -run TestRealBrowserEndToEnd -v .
//
// 未设置 SIGHT_BROWSE_E2E=1 时自动跳过，不影响普通 go test。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func requireE2E(t *testing.T) {
	t.Helper()
	if os.Getenv("SIGHT_BROWSE_E2E") != "1" {
		t.Skip("设置 SIGHT_BROWSE_E2E=1 以运行真实浏览器测试（需要已安装运行时；Linux 还需要 DISPLAY 或 xvfb）")
	}
}

func e2eServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>E2E 测试页</title></head><body>
<h1>测试页</h1>
<label for="q">搜索</label><input id="q" placeholder="关键词">
<button onclick="document.getElementById('out').textContent='clicked-1'">重复按钮</button>
<button onclick="document.getElementById('out').textContent='clicked-2'">重复按钮</button>
<select id="sel"><option value="a">选项A</option><option value="b">选项B</option></select>
<input type="checkbox" aria-label="同意条款">
<input id="ctl" aria-label="受控输入" oninput="document.getElementById('out').textContent='input-'+this.value" onchange="document.getElementById('out').textContent='change-'+this.value">
<button onclick="document.getElementById('out').textContent = confirm('确定删除?') ? 'accepted' : 'cancelled'">危险操作</button>
<div id="out" role="status">初始</div>
<iframe src="/frame"></iframe>
<div id="host"></div>
<script>
  document.getElementById('host').attachShadow({mode:'open'}).innerHTML = '<button>影子按钮</button>';
  fetch('/api/items').then(r => r.json());
</script>
</body></html>`)
	})
	mux.HandleFunc("/frame", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><button>框架按钮</button></body></html>`)
	})
	mux.HandleFunc("/api/items", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"items":["alpha","beta"]}`)
	})
	return httptest.NewServer(mux)
}

func elementBy(t *testing.T, snap PageSnapshot, name string) Element {
	t.Helper()
	for _, el := range snap.Elements {
		if el.Name == name {
			return el
		}
	}
	t.Fatalf("快照里找不到名称 %q: %s", name, snap.CompactJSON)
	return Element{}
}

func elementsBy(snap PageSnapshot, name string) []Element {
	var out []Element
	for _, el := range snap.Elements {
		if el.Name == name {
			out = append(out, el)
		}
	}
	return out
}

func elementByRole(t *testing.T, snap PageSnapshot, role string) Element {
	t.Helper()
	for _, el := range snap.Elements {
		if el.Role == role {
			return el
		}
	}
	t.Fatalf("快照里找不到 role=%q: %s", role, snap.CompactJSON)
	return Element{}
}

// statusName 返回 role=status 元素的当前文本（通过可访问名）。
func statusName(snap PageSnapshot) string {
	for _, el := range snap.Elements {
		if el.Role == "status" {
			return el.Name
		}
	}
	return ""
}

func TestRealBrowserEndToEnd(t *testing.T) {
	requireE2E(t)
	t.Setenv("BF_CONFIG_DIR", t.TempDir())
	oldTrust := globalTrust
	globalTrust = &TrustStore{config: defaultTrustConfig(), client: &http.Client{Timeout: 3 * time.Second}}
	defer func() { globalTrust = oldTrust }()

	srv := e2eServer(t)
	defer srv.Close()

	d := &PwGoDriver{}
	defer d.Close()
	eng := NewEngine(d)

	run := func(steps ...Step) TaskResult {
		t.Helper()
		res := eng.Execute(Task{Name: "e2e", SessionID: "e2e", Steps: steps, Options: DefaultOptions()})
		if !res.Success {
			t.Fatalf("步骤失败: %s trace=%+v", res.Error, res.Trace)
		}
		return res
	}

	res := run(Step{Action: "navigate", URL: srv.URL + "/"})

	// 1. 语义快照：label 关联、重复按钮、下拉框、勾选框、shadow DOM、iframe 都要在
	search := elementBy(t, res.Final, "搜索")
	if search.Role != "textbox" {
		t.Fatalf("搜索框 role=%q", search.Role)
	}
	dups := elementsBy(res.Final, "重复按钮")
	if len(dups) != 2 || dups[0].ID == dups[1].ID {
		t.Fatalf("重复按钮应有 2 个不同 ref: %+v", dups)
	}
	elementByRole(t, res.Final, "combobox")
	elementByRole(t, res.Final, "checkbox")
	elementBy(t, res.Final, "影子按钮")
	frameBtn := elementBy(t, res.Final, "框架按钮")
	if !strings.HasPrefix(frameBtn.ID, "f") || !strings.Contains(frameBtn.ID, ":") {
		t.Fatalf("iframe 内元素应带 frame 前缀 ref: %q", frameBtn.ID)
	}

	// 编号截图：叠加 ref 标签，截完立即移除
	shot, err := d.Screenshot(nil, ScreenshotOptions{Mark: true})
	if err != nil || shot.Bytes == 0 {
		t.Fatalf("编号截图失败: %v", err)
	}
	if left, _ := d.page.Evaluate("() => !!document.getElementById('__sb_mark_overlay')"); left == true {
		t.Fatal("编号覆盖层没有在截图后移除")
	}

	// 2. 按 ref 点击两个同名按钮中的第一个，再按 ref 点击第二个
	run(Step{Action: "click", Target: dups[0].ID})
	if got := statusName(run(Step{Action: "extract"}).Final); got != "clicked-1" {
		t.Fatalf("点击第一个重复按钮后 status=%q", got)
	}
	run(Step{Action: "click", Target: dups[1].ID})
	if got := statusName(run(Step{Action: "extract"}).Final); got != "clicked-2" {
		t.Fatalf("点击第二个重复按钮后 status=%q", got)
	}

	// 3. 输入（按 ref）、下拉选择、勾选框
	run(Step{Action: "input", Target: search.ID, Value: "hello"})
	if v := elementBy(t, run(Step{Action: "extract"}).Final, "搜索").Value; v != "hello" {
		t.Fatalf("输入框值 = %q", v)
	}
	// 受控表单：input 之后必须补发 change 事件（Vue/React/antd 常在 change 时同步模型）。
	ctl := elementBy(t, run(Step{Action: "extract"}).Final, "受控输入")
	run(Step{Action: "input", Target: ctl.ID, Value: "abc"})
	if got := statusName(run(Step{Action: "extract"}).Final); got != "change-abc" {
		t.Fatalf("受控输入应触发 change 事件, status=%q", got)
	}
	sel := elementByRole(t, res.Final, "combobox")
	run(Step{Action: "select", Target: sel.ID, Value: "b"})
	if v := elementByRole(t, run(Step{Action: "extract"}).Final, "combobox").Value; v != "b" {
		t.Fatalf("下拉框值 = %q", v)
	}
	cb := elementByRole(t, res.Final, "checkbox")
	run(Step{Action: "click", Target: cb.ID})
	if ck := elementByRole(t, run(Step{Action: "extract"}).Final, "checkbox").Checked; ck == nil || !*ck {
		t.Fatal("勾选框应已选中")
	}

	// 4. 按键与滚动
	run(Step{Action: "press", Target: search.ID, Value: "Enter"})
	run(Step{Action: "scroll"})

	// 5. 对话框：默认取消，显式 accept_dialog 时接受
	danger := elementBy(t, res.Final, "危险操作")
	run(Step{Action: "click", Target: danger.ID})
	if got := statusName(run(Step{Action: "extract"}).Final); got != "cancelled" {
		t.Fatalf("默认应取消 confirm, status=%q", got)
	}
	run(Step{Action: "click", Target: danger.ID, AcceptDialog: true})
	if got := statusName(run(Step{Action: "extract"}).Final); got != "accepted" {
		t.Fatalf("accept_dialog 应接受 confirm, status=%q", got)
	}

	// 6. 网络捕获
	time.Sleep(300 * time.Millisecond)
	v, err := eng.Network("list", "/api/items", 5)
	if err != nil {
		t.Fatal(err)
	}
	entries := v.(map[string]interface{})["entries"].([]NetworkEntry)
	if len(entries) == 0 || !strings.Contains(entries[0].Body, "alpha") {
		t.Fatalf("网络捕获失败: %+v", entries)
	}

	// 7. 增量快照
	if _, delta, ok := eng.ObserveSnapshotDelta("e2e"); !ok || delta == nil {
		t.Fatal("增量快照失败")
	}

	// 8. 每会话独立标签页：第二个会话用自己的标签，切回来不重新导航
	res2 := eng.Execute(Task{Name: "e2e-2", SessionID: "e2e-2", Options: DefaultOptions(),
		Steps: []Step{{Action: "navigate", URL: srv.URL + "/frame"}}})
	if !res2.Success {
		t.Fatalf("第二个会话导航失败: %s", res2.Error)
	}
	res3 := eng.Execute(Task{Name: "back", SessionID: "e2e", Options: DefaultOptions(),
		Steps: []Step{{Action: "extract"}}})
	if !res3.Success {
		t.Fatalf("切回第一个会话失败: %s", res3.Error)
	}
	if res3.Final.URL != srv.URL+"/" {
		t.Fatalf("会话页面被其它会话切走: %s", res3.Final.URL)
	}
	if tabs, err := d.Tabs(); err != nil || len(tabs) < 2 {
		t.Fatalf("应有至少 2 个标签页: %v %v", tabs, err)
	}
}

// TestNavigationGuardScopesToAgentTab 验证任务期间的导航守卫作用域：
// - 任务开始前已存在的用户标签页不受拦截；
// - Agent 活动页与任务期间新出现的页面（弹窗/新标签）即使尚未切为活动页也受守卫约束。
func TestNavigationGuardScopesToAgentTab(t *testing.T) {
	requireE2E(t)
	t.Setenv("BF_CONFIG_DIR", t.TempDir())
	oldTrust := globalTrust
	globalTrust = &TrustStore{config: defaultTrustConfig(), client: &http.Client{Timeout: 3 * time.Second}}
	defer func() { globalTrust = oldTrust }()

	d := &PwGoDriver{}
	defer d.Close()
	if err := d.EnsureStarted(); err != nil {
		t.Skipf("无法启动浏览器: %v", err)
	}
	// 任务开始前用户已有的标签页：不受守卫约束。
	userPage, err := d.context.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	defer userPage.Close()

	d.BeginAgentScope()
	defer d.EndAgentScope()
	agentNavigationActive.Store(true)
	defer agentNavigationActive.Store(false)
	// 当前页作为首个会话的 Agent 标签页，应被纳入受控范围。
	if _, err := d.ActivateSessionTab("e2e"); err != nil {
		t.Fatal(err)
	}

	// 显式 deny 的域名：能区分「被守卫拦截」与「网络失败」。
	const target = "https://navguard-scope-test.invalid/"
	if _, err := globalTrust.SetGrant("navguard-scope-test.invalid", "deny"); err != nil {
		t.Fatal(err)
	}

	// Agent 标签页：被拒绝的导航被中止，并记录被拦截的地址。
	_, _ = d.page.Goto(target)
	if got := d.TakeBlockedNavigation(); !strings.Contains(got, "navguard-scope-test.invalid") {
		t.Fatalf("Agent 标签页的被拒绝导航应被拦截并记录, got %q", got)
	}

	// 用户原有标签页：不受守卫约束（导航会真正发出，只是域名无法解析）。
	_, _ = userPage.Goto(target)
	if got := d.TakeBlockedNavigation(); got != "" {
		t.Fatalf("用户原有标签页不应被守卫拦截, got %q", got)
	}

	// 任务期间新打开的页面（模拟 Agent 触发的弹窗/新标签，未调用 usePage）：必须受控。
	popup, err := d.context.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	defer popup.Close()
	_, _ = popup.Goto(target)
	if got := d.TakeBlockedNavigation(); !strings.Contains(got, "navguard-scope-test.invalid") {
		t.Fatalf("任务期间新出现的页面必须受守卫约束, got %q", got)
	}
}
