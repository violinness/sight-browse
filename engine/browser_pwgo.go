package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// PwGoDriver 用 playwright-go 直接驱动 Chromium，无需外部 Node 进程。
// 这是"零依赖单文件"方案的核心：编译进二进制，运行时只需浏览器（init 自动下载）。
type PwGoDriver struct {
	pw      *playwright.Playwright
	context playwright.BrowserContext
	page    playwright.Page
	mu      sync.Mutex
	started bool
	profile string // 持久化 profile 名，登录态存于此目录
	persist bool   // 是否用持久化上下文（保存登录态）

	dialogMu     sync.Mutex
	dialogNote   string      // 自上次读取以来的对话框记录
	acceptDialog atomic.Bool // 下一次对话框是否接受（任务步骤显式指定）

	netMu    sync.Mutex
	netLog   []NetworkEntry
	netBytes int
	netSeq   int
	netJobs  chan netJob
	netOnce  sync.Once

	sessionTabs   map[string]playwright.Page // 会话 -> 专属标签页
	activeSession string                     // 最近一次激活的会话，用于页面切换时同步其标签绑定

	// 标签稳定标识：tab-close 后索引会重排，用 t1/t2 这类 ID 指代标签可避免误关。
	tabIDs map[playwright.Page]string
	tabSeq int

	// userPages 记录任务开始前已存在的用户标签页（copy-on-write 原子映射）：
	// 任务期间新出现或被驱动操作的页面一律视为 Agent 页受导航守卫约束，
	// 避免新标签/弹窗在 agentPage 切换前绕过守卫；用户原有标签不受拦截。
	userPages atomic.Value // map[playwright.Page]struct{}

	blockedMu  sync.Mutex
	blockedNav string // 最近一次被导航守卫中止的地址
}

// usePage 切换当前活动页面，并把该页从用户页快照中移出、纳入导航守卫（调用方持有 d.mu）。
func (d *PwGoDriver) usePage(p playwright.Page) {
	d.page = p
	d.markGuarded(p)
}

// markGuarded 把页面从“用户标签页”快照中移除（copy-on-write，可在守卫回调中无锁读取）。
func (d *PwGoDriver) markGuarded(p playwright.Page) {
	if p == nil {
		return
	}
	v := d.userPages.Load()
	m, _ := v.(map[playwright.Page]struct{})
	if m == nil {
		return
	}
	if _, ok := m[p]; !ok {
		return
	}
	cp := make(map[playwright.Page]struct{}, len(m))
	for k := range m {
		if k != p {
			cp[k] = struct{}{}
		}
	}
	d.userPages.Store(cp)
}

// isGuardedPage 判断页面是否受导航守卫约束：只有任务开始前存在且未被驱动操作的用户标签页免检。
func (d *PwGoDriver) isGuardedPage(p playwright.Page) bool {
	if p == nil {
		return true
	}
	v := d.userPages.Load()
	if v == nil {
		return true
	}
	m, _ := v.(map[playwright.Page]struct{})
	if _, isUser := m[p]; isUser {
		return false
	}
	return true
}

// BeginAgentScope 在任务开始时快照已存在的标签页为用户页（由执行器调用）。
func (d *PwGoDriver) BeginAgentScope() {
	m := map[playwright.Page]struct{}{}
	d.mu.Lock()
	if d.context != nil {
		for _, p := range d.context.Pages() {
			if p != nil {
				m[p] = struct{}{}
			}
		}
	}
	d.mu.Unlock()
	d.userPages.Store(m)
}

// EndAgentScope 结束任务作用域：清空用户页快照。
func (d *PwGoDriver) EndAgentScope() {
	d.userPages.Store(map[playwright.Page]struct{}{})
}

// noteBlockedNavigation 记录被导航守卫中止的地址（由请求回调调用）。
func (d *PwGoDriver) noteBlockedNavigation(url string) {
	d.blockedMu.Lock()
	d.blockedNav = url
	d.blockedMu.Unlock()
}

// TakeBlockedNavigation 取出并清除最近一次被拦截的导航地址。
func (d *PwGoDriver) TakeBlockedNavigation() string {
	d.blockedMu.Lock()
	defer d.blockedMu.Unlock()
	u := d.blockedNav
	d.blockedNav = ""
	return u
}

// navGuardHooks 返回当前驱动对应的导航守卫回调。
func (d *PwGoDriver) navGuardHooks() navGuardHooks {
	return navGuardHooks{IsGuardedPage: d.isGuardedPage, OnBlocked: d.noteBlockedNavigation}
}

// bindActivePageLocked 让当前活动会话跟随新的活动页面（点击开新标签、切换/关闭标签后）。
// 调用方必须持有 d.mu。
func (d *PwGoDriver) bindActivePageLocked(p playwright.Page) {
	if p == nil || d.activeSession == "" || d.sessionTabs == nil {
		return
	}
	d.sessionTabs[d.activeSession] = p
}

// SetActiveSession 记录当前会话，使后续新开/切换的标签绑定到它。
// 只记录会话名，不预先创建标签（避免仅列表/新开标签的任务留下 about:blank）。
func (d *PwGoDriver) SetActiveSession(key string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.activeSession = key
}

// ActivateExistingSessionTab 只切换到该会话已存在且未关闭的标签；
// 标签已被关闭/从未创建时返回 false，不会新建空白标签（供截图/观察使用）。
func (d *PwGoDriver) ActivateExistingSessionTab(key string) (*Page, bool) {
	if err := d.EnsureStarted(); err != nil {
		return nil, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if p, ok := d.sessionTabs[key]; ok && p != nil && !p.IsClosed() {
		_ = p.BringToFront()
		d.usePage(p)
		d.activeSession = key
		pg, err := d.buildPageFrom(p)
		if err != nil {
			return nil, false
		}
		return pg, true
	}
	return nil, false
}

// tabIDLocked 返回标签的稳定 ID（t1/t2…），关闭其它标签后也不变。
// 调用方必须持有 d.mu。
func (d *PwGoDriver) tabIDLocked(p playwright.Page) string {
	if d.tabIDs == nil {
		d.tabIDs = map[playwright.Page]string{}
	}
	for pg := range d.tabIDs {
		if pg == nil || pg.IsClosed() {
			delete(d.tabIDs, pg)
		}
	}
	if id, ok := d.tabIDs[p]; ok {
		return id
	}
	d.tabSeq++
	id := fmt.Sprintf("t%d", d.tabSeq)
	d.tabIDs[p] = id
	return id
}

// SessionTabStatus 返回该会话是否已绑定标签，以及是否已有会话绑定了标签。
func (d *PwGoDriver) SessionTabStatus(key string) (bound bool, hasAny bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, p := range d.sessionTabs {
		if p == nil || p.IsClosed() {
			delete(d.sessionTabs, k)
			continue
		}
		hasAny = true
		if k == key {
			bound = true
		}
	}
	return bound, hasAny
}

// ActivateSessionTab 激活（必要时创建）某会话专属标签页，返回该标签页的页面模型。
// 第一个会话复用当前活动标签，保持单 Agent 时的原有体验（不会多开标签）。
func (d *PwGoDriver) ActivateSessionTab(key string) (*Page, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sessionTabs == nil {
		d.sessionTabs = map[string]playwright.Page{}
	}
	bound := map[playwright.Page]struct{}{}
	for k, p := range d.sessionTabs {
		if p == nil || p.IsClosed() {
			delete(d.sessionTabs, k)
			continue
		}
		bound[p] = struct{}{}
	}
	if p, ok := d.sessionTabs[key]; ok {
		_ = p.BringToFront()
		d.usePage(p)
		d.activeSession = key
		return d.buildPageFrom(p)
	}
	if len(d.sessionTabs) == 0 && d.page != nil && !d.page.IsClosed() {
		d.sessionTabs[key] = d.page
		d.activeSession = key
		d.markGuarded(d.page) // 首个会话复用当前标签时，它从用户页转为 Agent 受控页
		return d.buildPageFrom(d.page)
	}
	// 复用尚未绑定任何会话的 about:blank 标签，避免每开一个会话就多留一个空白页。
	var p playwright.Page
	for _, cand := range d.context.Pages() {
		if cand == nil || cand.IsClosed() {
			continue
		}
		if _, used := bound[cand]; used {
			continue
		}
		if strings.TrimSpace(cand.URL()) == "about:blank" {
			p = cand
			break
		}
	}
	if p == nil {
		var err error
		p, err = d.context.NewPage()
		if err != nil {
			return nil, err
		}
		d.installDialogHandler(p)
	}
	d.sessionTabs[key] = p
	_ = p.BringToFront()
	d.usePage(p)
	d.activeSession = key
	return &Page{}, nil
}

// activePage 在锁内返回当前活动页面，供其它 goroutine 安全探测窗口状态
// （直接读 d.page / d.started 会与 EnsureStarted / Close 产生数据竞争）。
func (d *PwGoDriver) activePage() (playwright.Page, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.started || d.page == nil {
		return nil, false
	}
	return d.page, true
}

// SetDialogPolicy 设置下一次对话框的默认决策（true=接受）。
// 每个动作前由执行器显式设置，避免上一次的策略残留。
func (d *PwGoDriver) SetDialogPolicy(accept bool) { d.acceptDialog.Store(accept) }

// TakeDialogNote 取走并清空自上次调用以来的对话框记录。
func (d *PwGoDriver) TakeDialogNote() string {
	d.dialogMu.Lock()
	defer d.dialogMu.Unlock()
	n := d.dialogNote
	d.dialogNote = ""
	return n
}

// installDialogHandler 自动处理 alert/confirm/prompt/beforeunload：
// 默认取消（最安全，不会替用户确认删除/付款），任务步骤可显式要求接受；
// beforeunload 总是接受，否则页面永远无法离开。
func (d *PwGoDriver) installDialogHandler(page playwright.Page) {
	if page == nil {
		return
	}
	page.OnDialog(func(dlg playwright.Dialog) {
		accept := d.acceptDialog.Load() || dlg.Type() == "beforeunload"
		verdict := "已取消"
		if accept {
			verdict = "已接受"
		}
		note := fmt.Sprintf("%s(%q) %s", dlg.Type(), dlg.Message(), verdict)
		var err error
		if accept {
			err = dlg.Accept()
		} else {
			err = dlg.Dismiss()
		}
		if err != nil {
			note += " [处理失败: " + err.Error() + "]"
		}
		d.dialogMu.Lock()
		if d.dialogNote != "" {
			d.dialogNote += "；"
		}
		d.dialogNote += note
		d.dialogMu.Unlock()
	})
}

// profileDir 返回 profile 存储目录。
func profileDir(name string) (string, error) {
	if name == "" {
		name = "default"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".sight-browse", "profiles")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

// profileStateFile 返回某个 profile 的登录态文件路径。
func profileStateFile(name string) (string, error) {
	dir, err := profileDir(name)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name+".json"), nil
}

// EnsureStarted 惰性启动浏览器（首次使用时）。
func (d *PwGoDriver) EnsureStarted() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.started && d.page != nil {
		if !d.page.IsClosed() {
			return nil
		}
		// 用户手动关闭浏览器窗口后，Agent 再次调用时重新打开窗口。
		if d.context != nil {
			_ = d.context.Close()
		}
		if d.pw != nil {
			_ = d.pw.Stop()
		}
		d.started = false
		d.page = nil
	}
	pw, err := playwright.Run()
	if err != nil {
		return fmt.Errorf("启动 playwright: %w", err)
	}
	// 始终以有头模式启动：浏览器窗口常驻可见，用户能随时看到自动化的全过程。
	engineKind := activeBrowserEngine()
	var exe string
	if engineKind != "msedge" {
		// macOS 品牌化副本（显示名称与图标为 Sight Browse）；Edge 内核直接使用系统 Edge。
		exe = ensureBrandedBrowser()
	}

	if !d.persist {
		// 默认模式使用持久化 profile（非无痕上下文）：
		// 1) 只有真实 profile 才能渲染原生新标签页（无痕上下文里 chrome://newtab 是白屏）；
		// 2) 像普通浏览器一样保留 Cookie / 登录态 / 历史记录，下次打开继续使用。
		// 默认品牌化 Chromium（项目图标 + Bing 启动页）；显式 BF_BROWSER=edge 时用系统 Edge。
		if engineKind == "msedge" {
			ctx, page, err := launchEdgePersistent(pw, d.navGuardHooks())
			if err == nil {
				d.startNetworkCapture(ctx)
				d.installDialogHandler(page)
				d.pw, d.context, d.started = pw, ctx, true
				d.usePage(page)
				return nil
			}
			fmt.Fprintln(os.Stderr, "Edge 内核启动失败，回退到内置 Chromium:", err)
		}
		dataDir := filepath.Join(configDir(), "chromium-profile")
		_ = os.MkdirAll(dataDir, 0700)
		opts := playwright.BrowserTypeLaunchPersistentContextOptions{
			Headless:   playwright.Bool(false),
			NoViewport: playwright.Bool(true),
		}
		if runtime.GOOS == "darwin" {
			// macOS 沙箱可用；去掉 --no-sandbox 以消除 Edge/Chrome 顶部的“不受支持的命令行标志”提示条。
			opts.IgnoreDefaultArgs = []string{"--no-sandbox"}
		}
		if exe != "" {
			opts.ExecutablePath = playwright.String(exe)
		}
		// 诚实身份：在真实 Chromium UA 后追加 SightBrowse 标识。
		if ua := chromiumReducedUA(exe); ua != "" {
			opts.UserAgent = playwright.String(globalTrust.UserAgent(ua))
		}
		ctx, err := pw.Chromium.LaunchPersistentContext(dataDir, opts)
		if err != nil {
			// Chromium 不可用（未下载/被清理/启动失败）时，若本机有 Edge 且用户未强制 chromium，自动回退 Edge。
			if !browserForcedChromium() && edgeAvailable() {
				fmt.Fprintln(os.Stderr, "Chromium 内核启动失败，自动回退到系统 Edge:", err)
				if ectx, epage, eerr := launchEdgePersistent(pw, d.navGuardHooks()); eerr == nil {
					d.startNetworkCapture(ectx)
					d.installDialogHandler(epage)
					d.pw, d.context, d.started = pw, ectx, true
					d.usePage(epage)
					return nil
				} else {
					fmt.Fprintln(os.Stderr, "Edge 回退也失败:", eerr)
				}
			}
			pw.Stop()
			return fmt.Errorf("启动 Chromium: %w (可先运行 sight-browse init 下载浏览器)", err)
		}
		page, err := prepareInitialBrowserPage(ctx, resolveStartPage(engineKind))
		if err != nil {
			ctx.Close()
			pw.Stop()
			return err
		}
		// 导航请求层前置拦截：初始新标签页加载后再挂载。
		installNavigationGuard(ctx, d.navGuardHooks())
		d.startNetworkCapture(ctx)
		d.installDialogHandler(page)
		d.pw, d.context, d.started = pw, ctx, true
		d.usePage(page)
		return nil
	}

	// 显式 BF_PROFILE 模式：临时上下文 + 登录态文件（cookies + localStorage）恢复。
	launchOpts := playwright.BrowserTypeLaunchOptions{
		Headless: playwright.Bool(false),
	}
	if engineKind == "msedge" {
		launchOpts.Channel = playwright.String("msedge")
	} else if exe != "" {
		launchOpts.ExecutablePath = playwright.String(exe)
	}
	browser, err := pw.Chromium.Launch(launchOpts)
	if err != nil && engineKind != "msedge" && !browserForcedChromium() && edgeAvailable() {
		fmt.Fprintln(os.Stderr, "Chromium 内核启动失败，自动回退到系统 Edge:", err)
		launchOpts.Channel = playwright.String("msedge")
		launchOpts.ExecutablePath = nil
		browser, err = pw.Chromium.Launch(launchOpts)
	}
	if err != nil {
		pw.Stop()
		return fmt.Errorf("启动 Chromium: %w (可先运行 sight-browse init 下载浏览器)", err)
	}

	// NoViewport=true：页面视口跟随窗口实际大小，用户拖动窗口时页面同步重排，
	// 不再固定 1280x720（这正是"调窗口大小页面不变"的根因）。
	ctxOpts := playwright.BrowserNewContextOptions{NoViewport: playwright.Bool(true)}
	// 与 GPT 对齐的诚实身份：读取真实 Chromium UA 后追加 SightBrowse 标识，不伪造平台/版本。
	if probe, e := browser.NewContext(); e == nil {
		if p, e := probe.NewPage(); e == nil {
			if raw, e := p.Evaluate("() => navigator.userAgent"); e == nil {
				if realUA, ok := raw.(string); ok {
					ctxOpts.UserAgent = playwright.String(globalTrust.UserAgent(realUA))
				}
			}
		}
		probe.Close()
	}
	if d.persist {
		// 加载登录态（cookies + localStorage）
		if stateFile, err := profileStateFile(d.profile); err == nil {
			if _, statErr := os.Stat(stateFile); statErr == nil {
				ctxOpts.StorageStatePath = playwright.String(stateFile)
			}
		}
	}
	ctx, err := browser.NewContext(ctxOpts)
	if err != nil {
		browser.Close()
		pw.Stop()
		return err
	}
	// 临时上下文（显式 BF_PROFILE 模式）：同样打开起始页，不保留 about:blank。
	// 起始页加载完成后再挂载导航守卫，避免把用户配置的起始页误拦。
	page, err := prepareInitialBrowserPage(ctx, resolveStartPage(engineKind))
	if err != nil {
		ctx.Close()
		browser.Close()
		pw.Stop()
		return err
	}
	// 导航请求层前置拦截：覆盖重定向/链接点击/新窗口等 Navigate() 之外的跳转路径。
	installNavigationGuard(ctx, d.navGuardHooks())
	d.startNetworkCapture(ctx)
	d.installDialogHandler(page)
	d.pw, d.context, d.started = pw, ctx, true
	d.usePage(page)
	return nil
}

// launchEdgePersistent 用系统 Microsoft Edge 内核启动持久化有头窗口，
// 并打开 Edge 自己的默认新标签页（按地区自动切换到 Bing/MSN 本地页面）。
func launchEdgePersistent(pw *playwright.Playwright, hooks navGuardHooks) (playwright.BrowserContext, playwright.Page, error) {
	dataDir := filepath.Join(configDir(), "msedge-profile")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, nil, err
	}
	opts := playwright.BrowserTypeLaunchPersistentContextOptions{
		Channel:    playwright.String("msedge"),
		Headless:   playwright.Bool(false),
		NoViewport: playwright.Bool(true),
	}
	if runtime.GOOS == "darwin" {
		// macOS 沙箱可用；去掉 --no-sandbox 以消除 Edge 顶部“不受支持的命令行标志”提示条。
		opts.IgnoreDefaultArgs = []string{"--no-sandbox"}
	}
	// 诚实身份：按 Edge 真实 UA 追加 SightBrowse 标识。
	if ua := edgeReducedUA(); ua != "" {
		opts.UserAgent = playwright.String(globalTrust.UserAgent(ua))
	}
	ctx, err := pw.Chromium.LaunchPersistentContext(dataDir, opts)
	if err != nil {
		return nil, nil, err
	}
	page, err := prepareInitialBrowserPage(ctx, resolveStartPage("msedge"))
	if err != nil {
		ctx.Close()
		return nil, nil, err
	}
	// Edge 的默认新标签页按地区自动跳转（国内为 ntp.msn.cn / Bing；海外为对应地区 MSN），
	// 因此把导航守卫放在默认页加载之后挂载；后续 Agent 导航仍受域名黑名单约束。
	installNavigationGuard(ctx, hooks)
	return ctx, page, nil
}

// initialPageURL 返回启动时的页面：
//   - Edge 内核打开 Edge 自带新标签页（按地区展示 Bing/MSN）；
//   - Chromium 内核（macOS 默认，项目图标）打开 Bing 首页（国内外均可访问，非自写页面），
//     避免 Chromium 自带新标签页跳到国内无法访问的 Google。
func initialPageURL(engineKind string) string {
	if engineKind == "msedge" {
		return "chrome://newtab/"
	}
	return "https://www.bing.com/"
}

// prepareInitialBrowserPage 复用/创建页面并打开浏览器自己的默认新标签页
// （Edge 会按地区跳转到对应默认页；Chromium 为内置新标签页）。
// 优先复用已有业务页，其次才用 about:blank；其余标签（含旧会话恢复的多个标签）
// 一律关闭，保证启动后只有一个干净的起始页，不留下空白标签。
func prepareInitialBrowserPage(ctx playwright.BrowserContext, startURL string) (playwright.Page, error) {
	pages := ctx.Pages()
	var page playwright.Page
	for _, p := range pages {
		if p == nil || p.IsClosed() {
			continue
		}
		if page == nil {
			page = p
		}
		if u := strings.TrimSpace(p.URL()); u != "" && u != "about:blank" {
			page = p
			break
		}
	}
	if page == nil {
		var err error
		page, err = ctx.NewPage()
		if err != nil {
			return nil, err
		}
	}
	// 只保留一个页面：关闭其余标签（包括 profile 恢复的多余标签/空白页）。
	for _, extra := range ctx.Pages() {
		if extra != nil && extra != page && !extra.IsClosed() {
			_ = extra.Close()
		}
	}
	if strings.TrimSpace(startURL) != "" {
		if _, err := page.Goto(startURL, playwright.PageGotoOptions{
			WaitUntil: playwright.WaitUntilStateDomcontentloaded,
			Timeout:   playwright.Float(10000),
		}); err != nil {
			// 起始页加载失败（离线/超时）时尽量回退默认页，避免停在 about:blank。
			if fallback := initialPageURL(activeBrowserEngine()); fallback != "" && fallback != startURL {
				_, _ = page.Goto(fallback, playwright.PageGotoOptions{
					WaitUntil: playwright.WaitUntilStateDomcontentloaded,
					Timeout:   playwright.Float(5000),
				})
			}
		}
	}
	_ = page.BringToFront()
	return page, nil
}

// chromiumReducedUA 按 Chromium 的 UA 缩减规则拼出有头模式真实 UA（版本号来自浏览器本体）。
// 用于持久化上下文：Playwright 的 LaunchPersistentContext 必须在启动前给出 UserAgent。
func chromiumReducedUA(exe string) string {
	major := probeBrowserMajor(exe)
	if major == "" {
		return ""
	}
	var platform string
	switch runtime.GOOS {
	case "darwin":
		platform = "Macintosh; Intel Mac OS X 10_15_7"
	case "windows":
		platform = "Windows NT 10.0; Win64; x64"
	default:
		platform = "X11; Linux x86_64"
	}
	return fmt.Sprintf("Mozilla/5.0 (%s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%s.0.0.0 Safari/537.36", platform, major)
}

// Close 释放浏览器资源（持久化 profile 的数据已自动落盘）。
func (d *PwGoDriver) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.context != nil {
		d.context.Close()
	}
	if d.pw != nil {
		d.pw.Stop()
	}
	d.started = false
}

// KeepWindowOpen 让有头浏览器窗口保持打开，直到用户手动关闭窗口。
// 用于 CLI 短命令场景：任务执行完后不再立即退出，方便用户查看自动化过程。
// 注意：MCP / serve 是常驻进程，本来就不需要调用这个方法。
func (d *PwGoDriver) KeepWindowOpen() {
	if _, ok := d.activePage(); !ok {
		return
	}
	fmt.Println("浏览器窗口保持打开中，关闭窗口或按 Ctrl+C 结束...")
	for {
		time.Sleep(2 * time.Second)
		p, ok := d.activePage()
		if !ok || p.IsClosed() {
			fmt.Println("窗口已关闭，退出。")
			break
		}
	}
}

// domSettleJS 等待 DOM 在 short quiet 窗口内不再变化（最多 max 毫秒），
// 专门解决 SPA / hash 路由切换后框架尚未渲染完、快照仍读到上一页结构的问题。
const domSettleJS = `(arg) => new Promise((resolve) => {
  const quiet = (arg && arg.quiet) || 120;
  const max = (arg && arg.max) || 1200;
  let timer = null;
  let done = false;
  let obs = null;
  const finish = () => {
    if (done) return;
    done = true;
    clearTimeout(timer);
    try { if (obs) obs.disconnect(); } catch (e) {}
    resolve(true);
  };
  const arm = () => {
    if (done) return;
    clearTimeout(timer);
    timer = setTimeout(finish, quiet);
  };
  try {
    obs = new MutationObserver(arm);
    obs.observe(document.documentElement || document, { subtree: true, childList: true, attributes: true, characterData: true });
  } catch (e) { finish(); return; }
  arm();
  setTimeout(finish, max);
})`

// sameDocumentURL 判断两个地址是否只在 hash 上不同（同文档导航）。
func sameDocumentURL(a, b string) bool {
	if a == b {
		return true
	}
	strip := func(s string) string {
		if i := strings.IndexByte(s, '#'); i >= 0 {
			return s[:i]
		}
		return s
	}
	return strip(a) == strip(b)
}

// waitForDOMSettle 等待页面 DOM 稳定后再采集快照；超时后继续，不阻塞失败。
func (d *PwGoDriver) waitForDOMSettle(p playwright.Page, quietMS, maxMS int) {
	if p == nil || p.IsClosed() {
		return
	}
	_, _ = p.Evaluate(domSettleJS, map[string]interface{}{"quiet": quietMS, "max": maxMS})
}

func (d *PwGoDriver) Navigate(url string) (*Page, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	beforeURL := d.page.URL()
	target := url
	waitUntil := playwright.WaitUntilState("domcontentloaded")
	resp, err := d.page.Goto(target, playwright.PageGotoOptions{
		WaitUntil: &waitUntil,
	})
	if err != nil {
		return nil, err
	}
	if resp != nil {
		if reason := DetectChallenge("", "", resp.Status()); reason != "" {
			return nil, fmt.Errorf("%s；引擎已暂停，请到可见浏览器窗口人工处理（不自动绕过）", reason)
		}
	}
	// 同文档（hash/history）导航：Goto 会立即返回，等网络安静并等 SPA 把新视图渲染稳定后再取快照；
	// 整页导航：同样等网络安静与 DOM 静默，避免读到水合前的旧骨架。
	if resp == nil || sameDocumentURL(beforeURL, d.page.URL()) {
		_ = d.page.WaitForLoadState(playwright.PageWaitForLoadStateOptions{
			State: playwright.LoadStateNetworkidle, Timeout: playwright.Float(600)})
		d.waitForDOMSettle(d.page, 180, 1500)
	} else {
		_ = d.page.WaitForLoadState(playwright.PageWaitForLoadStateOptions{
			State: playwright.LoadStateNetworkidle, Timeout: playwright.Float(700)})
		d.waitForDOMSettle(d.page, 150, 1000)
	}
	pg, err := d.buildPage()
	if err != nil {
		return nil, err
	}
	if reason := DetectChallenge(pg.Title, pageText(pg), 0); reason != "" {
		return nil, fmt.Errorf("%s；引擎已暂停，请到可见浏览器窗口人工处理（不自动绕过）", reason)
	}
	return pg, nil
}

// buildPage 从真实 DOM 提取语义元素（见 snapshotJS），转成统一 Node 模型。
// 每个节点的 ID 是页面内的稳定引用（data-sb-ref），Agent 可以在后续调用里直接按 ref 操作。
// 主 frame 与所有子 frame（含跨域 iframe）都会读取，子 frame 的引用带 f<索引>: 前缀。
func (d *PwGoDriver) buildPage() (*Page, error) {
	url := d.page.URL()
	title, _ := d.page.Title()
	nodes := []*Node{}
	mainFrame := d.page.MainFrame()
	for fi, fr := range d.page.Frames() {
		if len(nodes) >= maxSnapshotNodes {
			break
		}
		prefix := ""
		if fr != mainFrame {
			prefix = fmt.Sprintf("f%d:", fi) // 跨 frame 唯一，且能反解回 frame 索引
		}
		raw, err := fr.Evaluate(snapshotJS, prefix)
		if err != nil {
			continue // 个别 frame 可能正在导航或已销毁，不影响其它 frame
		}
		arr, ok := raw.([]interface{})
		if !ok {
			continue
		}
		for _, item := range arr {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			nd := &Node{
				ID:          str(m, "r"),
				Tag:         str(m, "tag"),
				Role:        str(m, "ro"),
				Name:        str(m, "n"),
				Text:        str(m, "tx"),
				Placeholder: str(m, "ph"),
				Type:        str(m, "ty"),
				Href:        str(m, "href"),
				Value:       str(m, "v"),
				Visible:     true,
				Enabled:     !boolean(m, "dis"),
			}
			if ck, ok := m["ck"].(bool); ok {
				nd.Checked = &ck
			}
			nodes = append(nodes, nd)
			if len(nodes) >= maxSnapshotNodes {
				break
			}
		}
	}
	return &Page{URL: url, Title: title, Nodes: nodes}, nil
}

// str / boolean 从 Evaluate 返回的 map 里安全取值。
func str(m map[string]interface{}, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func boolean(m map[string]interface{}, k string) bool {
	v, _ := m[k].(bool)
	return v
}

// Find 语义定位：稳定 ref 优先，其次 placeholder → name → 文本 → 模糊，与内置模型共享同一逻辑。
// 页面有可见模态框时，先在模态框内查找同名控件（弹窗里的「标题 / 状态 / 类型」不会和背景筛选栏混淆），
// 找不到再回退整页查找。
func (d *PwGoDriver) Find(page *Page, target, selector string, smart bool) (*Node, *LocateInfo, error) {
	if looksLikeRef(target) {
		return &Node{ID: target},
			&LocateInfo{Target: target, Strategy: "ref", Matched: target, Attempts: 1}, nil
	}
	if dialogPage, ok := d.buildDialogScopedPage(); ok {
		if n, info, err := (&MockDriver{}).Find(dialogPage, target, selector, smart); err == nil {
			return n, info, nil
		}
	}
	return (&MockDriver{}).Find(page, target, selector, smart)
}

// buildDialogScopedPage 只提取最上层可见模态框内的元素（带 data-sb-ref，可被 refLocator 精确命中）。
func (d *PwGoDriver) buildDialogScopedPage() (*Page, bool) {
	if d.page == nil || d.page.IsClosed() {
		return nil, false
	}
	raw, err := d.page.MainFrame().Evaluate(snapshotJS, map[string]interface{}{"prefix": "", "dialogOnly": true})
	if err != nil {
		return nil, false
	}
	arr, ok := raw.([]interface{})
	if !ok || len(arr) == 0 {
		return nil, false
	}
	nodes := make([]*Node, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		nd := &Node{
			ID: str(m, "r"), Tag: str(m, "tag"), Role: str(m, "ro"),
			Name: str(m, "n"), Text: str(m, "tx"), Placeholder: str(m, "ph"),
			Type: str(m, "ty"), Href: str(m, "href"), Value: str(m, "v"),
			Visible: true, Enabled: !boolean(m, "dis"),
		}
		if ck, ok := m["ck"].(bool); ok {
			nd.Checked = &ck
		}
		nodes = append(nodes, nd)
	}
	if len(nodes) == 0 {
		return nil, false
	}
	title, _ := d.page.Title()
	return &Page{URL: d.page.URL(), Title: title, Nodes: nodes}, true
}

// refLocator 用快照分配的 data-sb-ref 精确定位元素：O(1)，且不受同名元素歧义影响。
// 引用形如 e12（主 frame）或 f2:e5（第 2 个 iframe 内），后者会切到对应 frame 再定位。
// 属性理应唯一；若页面复制了节点导致重复，取第一个（它们通常是同一个控件）。
func (d *PwGoDriver) refLocator(p playwright.Page, ref string) (playwright.Locator, error) {
	frameIdx, _, ok := refOrder(ref)
	if !ok {
		return nil, fmt.Errorf("非法引用 %q", ref)
	}
	selector := fmt.Sprintf("[data-sb-ref=%q]", ref)
	var loc playwright.Locator
	if frameIdx == 0 {
		loc = p.Locator(selector)
	} else {
		frames := p.Frames()
		if frameIdx >= len(frames) {
			return nil, fmt.Errorf("ref %s 所属 iframe 已不存在，请重新获取快照", ref)
		}
		loc = frames[frameIdx].Locator(selector)
	}
	cnt, err := loc.Count()
	if err != nil {
		return nil, err
	}
	if cnt == 0 {
		return nil, fmt.Errorf("ref %s 已失效（页面可能已重新渲染），请重新获取快照", ref)
	}
	return loc.First(), nil
}

func (d *PwGoDriver) Input(page *Page, node *Node, value string) error {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	if node.Placeholder == "" && node.Name == "" && !looksLikeRef(node.ID) {
		return fmt.Errorf("无法定位输入框 %q", node.Name)
	}
	loc, err := d.locateWithHeal(d.page, node)
	if err != nil {
		return err
	}
	if node.Tag == "select" {
		return d.selectOption(loc, value)
	}
	if err := loc.Fill(value); err != nil {
		return err
	}
	// 受控表单（Vue/React/antd 等）有的只在 change 或失焦时同步模型：
	// Fill 只保证 input 事件，这里补发 change 并移出焦点，
	// 避免「DOM 里已有值、前端表单模型仍为空」，导致必填校验报错或被误判为验证码挑战页。
	// 不主动 blur：保持焦点和联想下拉（自动补全/下拉候选下一步还要点击），
	// 也避免手动 change 与 blur 原生 change 双触发。
	_, _ = loc.Evaluate(`el => {
		el.dispatchEvent(new Event('change', {bubbles: true}));
		// 普通输入框/数字框：补一次 blur，触发组件库（如 antd InputNumber）在失焦时提交模型；
		// 搜索框/自动补全/展开中的 combobox 保持焦点，避免下拉候选被关掉。
		const role = (el.getAttribute('role') || '').toLowerCase();
		const auto = (el.getAttribute('aria-autocomplete') || '') !== '' ||
			el.getAttribute('aria-expanded') === 'true' || el.getAttribute('aria-haspopup') === 'listbox';
		if (!auto && role !== 'combobox' && role !== 'searchbox' && !(el.tagName === 'INPUT' && el.type === 'search')) {
			try { el.blur(); } catch (e) {}
		}
	}`, nil)
	// 受控表单（Vue/antd）在 input/change 后可能异步回写模型并重渲染，
	// 等重渲染落定并等 DOM 静默再返回，避免本次任务快照读到的还是旧值。
	d.page.WaitForTimeout(150)
	d.waitForDOMSettle(d.page, 80, 700)
	node.Text = value
	return nil
}

// selectOption 在 <select> 上按 value 选择，失败再按可见文本选择。
func (d *PwGoDriver) selectOption(loc playwright.Locator, value string) error {
	if _, err := loc.SelectOption(playwright.SelectOptionValues{Values: &[]string{value}}); err == nil {
		return nil
	}
	_, err := loc.SelectOption(playwright.SelectOptionValues{Labels: &[]string{value}})
	return err
}

// Select 在 <select> 上选择选项（先按 value，再按可见文本）。
func (d *PwGoDriver) Select(page *Page, node *Node, value string) error {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	loc, err := d.locateWithHeal(d.page, node)
	if err != nil {
		return err
	}
	return d.selectOption(loc, value)
}

// Press 在元素上（node 为空时在页面上）按下按键，如 Enter / Escape / Control+A。
func (d *PwGoDriver) Press(page *Page, node *Node, key string) error {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	if key == "" {
		return fmt.Errorf("press 需要按键名（如 Enter / Escape / Control+A）")
	}
	if node == nil {
		return d.page.Keyboard().Press(key)
	}
	loc, err := d.locateWithHeal(d.page, node)
	if err != nil {
		return err
	}
	return loc.Press(key)
}

// Hover 把鼠标移到元素上（触发悬浮菜单/提示）。
func (d *PwGoDriver) Hover(page *Page, node *Node) error {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	loc, err := d.locateWithHeal(d.page, node)
	if err != nil {
		return err
	}
	return loc.Hover()
}

// locatorCandidates 返回某节点按优先级排列的多种定位策略：
// 稳定 ref → placeholder → 原语义定位 → role+name → textbox → 文本 → href，供自愈重试使用。
func (d *PwGoDriver) locatorCandidates(p playwright.Page, node *Node) []func() (playwright.Locator, error) {
	var cands []func() (playwright.Locator, error)
	// 稳定 ref 是最精确的定位方式，优先尝试。
	if looksLikeRef(node.ID) {
		ref := node.ID
		cands = append(cands, func() (playwright.Locator, error) { return d.refLocator(p, ref) })
	}
	name := node.Name
	if node.Placeholder != "" {
		cands = append(cands, func() (playwright.Locator, error) {
			return uniqueLocator(p.GetByPlaceholder(node.Placeholder), "placeholder "+node.Placeholder)
		})
	}
	if name != "" {
		// 首选策略与原实现保持一致。
		cands = append(cands, func() (playwright.Locator, error) { return d.locatorFor(p, node) })
		if node.Role != "" && node.Role != "textbox" {
			cands = append(cands, func() (playwright.Locator, error) {
				return uniqueLocator(p.GetByRole(playwright.AriaRole(node.Role), playwright.PageGetByRoleOptions{Name: name}),
					fmt.Sprintf("[%s] %s", node.Role, name))
			})
		}
		cands = append(cands,
			func() (playwright.Locator, error) {
				return uniqueLocator(p.GetByRole(playwright.AriaRole("textbox"), playwright.PageGetByRoleOptions{Name: name}), "textbox "+name)
			},
			func() (playwright.Locator, error) {
				return uniqueLocator(p.GetByPlaceholder(name), "placeholder "+name)
			},
			func() (playwright.Locator, error) {
				return uniqueLocator(p.GetByText(name, playwright.PageGetByTextOptions{Exact: playwright.Bool(false)}), "text "+name)
			},
		)
	}
	if node.Href != "" {
		cands = append(cands, func() (playwright.Locator, error) {
			return uniqueLocator(p.Locator(fmt.Sprintf("a[href=%q]", node.Href)), "href "+node.Href)
		})
	}
	return cands
}

// locateWithHeal 定位失败时自动轮换多种策略并短暂重试，应对 SPA 重渲染/懒加载/快照轻微过期；
// 仍失败时给出可操作的提示（歧义优先报歧义；否则建议截图确认）。
func (d *PwGoDriver) locateWithHeal(p playwright.Page, node *Node) (playwright.Locator, error) {
	cands := d.locatorCandidates(p, node)
	if len(cands) == 0 {
		return nil, fmt.Errorf("无法定位元素 %q", node.Name)
	}
	deadline := time.Now().Add(2 * time.Second)
	var firstErr, ambErr error
	for {
		for _, makeLoc := range cands {
			loc, err := makeLoc()
			if err == nil {
				return loc, nil
			}
			if firstErr == nil {
				firstErr = err
			}
			if strings.Contains(err.Error(), "定位歧义") {
				ambErr = err
			}
		}
		if ambErr != nil {
			// 歧义是确定性的，重试不会变唯一，立即报错让调用方换更具体的语义或 selector。
			return nil, ambErr
		}
		if time.Now().After(deadline) {
			break
		}
		p.WaitForTimeout(150)
	}
	return nil, fmt.Errorf("%w；已自动重试多种定位策略（语义/角色/文本/placeholder/href）。可调用 browse_screenshot 查看当前页面后重试", firstErr)
}

func (d *PwGoDriver) Click(page *Page, node *Node, inputs map[string]string) (*Page, error) {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	loc, err := d.locateWithHeal(d.page, node)
	if err != nil {
		return nil, err
	}
	before := len(d.context.Pages())
	if err := loc.Click(); err != nil {
		return nil, err
	}
	// 点击可能打开新标签/弹窗：先立即跟随后者，再做加载等待。
	// 这样等待作用于正确的页面，导航守卫也在弹窗首次导航前就把作用域切到新页面。
	if pages := d.context.Pages(); len(pages) > before {
		if np := pages[len(pages)-1]; !np.IsClosed() {
			_ = np.BringToFront()
			d.usePage(np)
			d.installDialogHandler(np)
			d.bindActivePageLocked(np)
		}
	}
	// 智能等待：有导航时等新文档加载，SPA 时等网络安静与 DOM 静默，避免读到半渲染的旧 DOM。
	_ = d.page.WaitForLoadState(playwright.PageWaitForLoadStateOptions{
		State: playwright.LoadStateDomcontentloaded, Timeout: playwright.Float(2000)})
	_ = d.page.WaitForLoadState(playwright.PageWaitForLoadStateOptions{
		State: playwright.LoadStateNetworkidle, Timeout: playwright.Float(800)})
	d.waitForDOMSettle(d.page, 120, 900)
	return d.buildPage()
}

func (d *PwGoDriver) Wait(page *Page, target string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	loc := d.page.GetByText(target, playwright.PageGetByTextOptions{Exact: playwright.Bool(false)})
	// 等待"任一匹配文本可见"即视为目标达成：动态加载页面要等到状态真正出现，
	// 且对多匹配场景（如列表里的重复文本）显式遍历每个索引，不盲取 .First()。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if n, err := loc.Count(); err == nil {
			for i := 0; i < n; i++ {
				if visible, err := loc.Nth(i).IsVisible(); err == nil && visible {
					return nil
				}
			}
		}
		d.page.WaitForTimeout(100)
	}
	return fmt.Errorf("等待超时（5s）：页面上未出现可见的 %q（可调用 browse_screenshot 查看当前页面实际内容）", target)
}

// Scroll 滚动当前页面视口；给出 target 时先把该元素滚动到可见区域。
func (d *PwGoDriver) Scroll(page *Page, target string) error {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.page == nil || d.page.IsClosed() {
		return fmt.Errorf("浏览器页面不可用，请先 navigate")
	}
	if strings.TrimSpace(target) != "" {
		if loc, err := d.locateWithHeal(d.page, &Node{Name: target}); err == nil {
			return loc.ScrollIntoViewIfNeeded()
		}
	}
	_, err := d.page.Evaluate("() => { window.scrollBy(0, Math.max(300, Math.round(window.innerHeight * 0.85))); return true }")
	return err
}

// Snapshot 每次从真实 DOM 重新采集（不能用上一次动作缓存的 Page.Nodes）：
// input/select/press 等步骤不会重建 Page，若读取旧模型，单步输入后的快照和下一次
// observe 会一直看到输入前的旧值，直到下一次 click/navigate 才刷新。
func (d *PwGoDriver) Snapshot(page *Page, compact bool) PageSnapshot {
	if d.started && d.page != nil && !d.page.IsClosed() {
		if fresh, err := d.buildPage(); err == nil && fresh != nil {
			return (&MockDriver{}).Snapshot(fresh, compact)
		}
	}
	return (&MockDriver{}).Snapshot(page, compact)
}

// Evaluate 在当前页面执行只读表达式，用于调试与读取页面细节（本地工具，能力等同于浏览器控制台）。
func (d *PwGoDriver) Evaluate(js string) (interface{}, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.page.Evaluate(js)
}

// uniqueLocator 验证定位结果的唯一性：0 个报错，多个返回歧义信息，禁止 .First() 盲点。
func uniqueLocator(loc playwright.Locator, desc string) (playwright.Locator, error) {
	cnt, err := loc.Count()
	if err != nil {
		return nil, err
	}
	if cnt == 0 {
		return nil, fmt.Errorf("未找到可交互元素: %s", desc)
	}
	if cnt > 1 {
		return nil, fmt.Errorf("定位歧义: %s 匹配到 %d 个元素，请使用更具体的语义目标或 selector", desc, cnt)
	}
	return loc.First(), nil
}

// locatorFor 按语义节点构造并验证唯一性的定位器，供点击 / 下载复用。
func (d *PwGoDriver) locatorFor(p playwright.Page, node *Node) (playwright.Locator, error) {
	if looksLikeRef(node.ID) {
		return d.refLocator(p, node.ID)
	}
	var loc playwright.Locator
	switch node.Role {
	case "button":
		loc = p.GetByRole(*playwright.AriaRoleButton, playwright.PageGetByRoleOptions{Name: node.Name})
	case "link":
		loc = p.GetByRole(*playwright.AriaRoleLink, playwright.PageGetByRoleOptions{Name: node.Name})
	default:
		loc = p.GetByText(node.Name, playwright.PageGetByTextOptions{Exact: playwright.Bool(false)})
	}
	return uniqueLocator(loc, fmt.Sprintf("[%s] %s", node.Role, node.Name))
}

// Download 点击触发下载并把文件保存到本地目录（默认 ~/Downloads）。
func (d *PwGoDriver) Download(page *Page, node *Node, dir string) (string, error) {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, "Downloads")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	loc, err := d.locatorFor(d.page, node)
	if err != nil {
		return "", err
	}
	dl, err := d.page.ExpectDownload(func() error { return loc.Click() })
	if err != nil {
		return "", err
	}
	name := dl.SuggestedFilename()
	if name == "" {
		name = "download"
	}
	name = filepath.Base(name)
	dest := filepath.Join(dir, name)
	if _, err := os.Stat(dest); err == nil {
		ext := filepath.Ext(name)
		base := strings.TrimSuffix(name, ext)
		dest = filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, time.Now().Unix(), ext))
	}
	if err := dl.SaveAs(dest); err != nil {
		return "", err
	}
	return dest, nil
}

// Upload 把本地文件设置到文件输入框（对标 ChatGPT 代填表单中的附件上传）。
// 定位优先级：显式 selector > 语义节点（placeholder/name）> 唯一的 input[type=file]。
// 不再为任何站点硬编码 selector；多个候选且未指定 selector 时报歧义，由调用方明确选择。
func (d *PwGoDriver) Upload(page *Page, node *Node, selector, filePath string) error {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	if filePath == "" {
		return fmt.Errorf("缺少本地文件路径")
	}
	// 多个文件用英文逗号分隔，一次设置。
	rawPaths := strings.Split(filePath, ",")
	paths := make([]string, 0, len(rawPaths))
	for _, p := range rawPaths {
		abs, err := filepath.Abs(strings.TrimSpace(p))
		if err != nil {
			return err
		}
		if _, err := os.Stat(abs); err != nil {
			return fmt.Errorf("本地文件不可用: %w", err)
		}
		paths = append(paths, abs)
	}

	var loc playwright.Locator
	desc := "文件输入框"
	sel := strings.TrimSpace(selector)
	switch {
	case sel != "":
		// 调用方显式给出 CSS selector（如 input#releases-upload），精确匹配。
		loc = d.page.Locator(sel)
		desc = "selector " + sel
	case node != nil && node.Placeholder != "":
		loc = d.page.GetByPlaceholder(node.Placeholder)
		desc = "placeholder " + node.Placeholder
	case node != nil && node.Name != "":
		var err error
		loc, err = d.locatorFor(d.page, node)
		if err != nil {
			return err
		}
		desc = fmt.Sprintf("[%s] %s", node.Role, node.Name)
	default:
		// 未给 selector 也未识别到语义节点：退回唯一的 file input。
		loc = d.page.Locator("input[type=file]")
	}
	target, err := uniqueLocator(loc, desc)
	if err != nil {
		return err
	}
	return target.SetInputFiles(paths)
}
