package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// PwGoDriver 用 playwright-go 直接驱动 Chromium，无需外部 Node 进程。
// 这是"零依赖单文件"方案的核心：编译进二进制，运行时只需浏览器（init 自动下载）。
type PwGoDriver struct {
	pw      *playwright.Playwright
	browser playwright.Browser // 保留浏览器实例，供运行时更换 Dock 图标等
	context playwright.BrowserContext
	page    playwright.Page
	mu      sync.Mutex
	started bool
	profile string // 持久化 profile 名，登录态存于此目录
	persist bool   // 是否用持久化上下文（保存登录态）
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
			ctx, page, err := launchEdgePersistent(pw)
			if err == nil {
				d.pw, d.browser, d.context, d.page, d.started = pw, nil, ctx, page, true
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
				if ectx, epage, eerr := launchEdgePersistent(pw); eerr == nil {
					d.pw, d.browser, d.context, d.page, d.started = pw, nil, ectx, epage, true
					return nil
				} else {
					fmt.Fprintln(os.Stderr, "Edge 回退也失败:", eerr)
				}
			}
			pw.Stop()
			return fmt.Errorf("启动 Chromium: %w (可先运行 sight-browse init 下载浏览器)", err)
		}
		page, err := prepareInitialBrowserPage(ctx, initialPageURL(engineKind))
		if err != nil {
			ctx.Close()
			pw.Stop()
			return err
		}
		// 导航请求层前置拦截：初始新标签页加载后再挂载。
		installNavigationGuard(ctx)
		d.pw, d.browser, d.context, d.page, d.started = pw, nil, ctx, page, true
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
	// 导航请求层前置拦截：覆盖重定向/链接点击/新窗口等 Navigate() 之外的跳转路径。
	installNavigationGuard(ctx)
	page, err := ctx.NewPage()
	if err != nil {
		ctx.Close()
		browser.Close()
		pw.Stop()
		return err
	}
	// 无痕上下文里内置新标签页不可用；保留 about:blank，不额外注入自定义起始页。
	d.pw, d.browser, d.context, d.page, d.started = pw, browser, ctx, page, true
	return nil
}

// launchEdgePersistent 用系统 Microsoft Edge 内核启动持久化有头窗口，
// 并打开 Edge 自己的默认新标签页（按地区自动切换到 Bing/MSN 本地页面）。
func launchEdgePersistent(pw *playwright.Playwright) (playwright.BrowserContext, playwright.Page, error) {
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
	page, err := prepareInitialBrowserPage(ctx, initialPageURL("msedge"))
	if err != nil {
		ctx.Close()
		return nil, nil, err
	}
	// Edge 的默认新标签页按地区自动跳转（国内为 ntp.msn.cn / Bing；海外为对应地区 MSN），
	// 因此把导航守卫放在默认页加载之后挂载；后续 Agent 导航仍受逐站授权保护。
	installNavigationGuard(ctx)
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
func prepareInitialBrowserPage(ctx playwright.BrowserContext, startURL string) (playwright.Page, error) {
	pages := ctx.Pages()
	var page playwright.Page
	var err error
	if len(pages) > 0 {
		page = pages[0]
	} else {
		page, err = ctx.NewPage()
		if err != nil {
			return nil, err
		}
	}
	_, _ = page.Goto(startURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(10000),
	})
	return page, nil
}

// chromiumReducedUA 按 Chromium 的 UA 缩减规则拼出有头模式真实 UA（版本号来自浏览器本体）。
// 用于持久化上下文：Playwright 的 LaunchPersistentContext 必须在启动前给出 UserAgent。
func chromiumReducedUA(exe string) string {
	if exe == "" {
		return ""
	}
	out, err := exec.Command(exe, "--version").Output()
	if err != nil {
		return ""
	}
	major := ""
	for _, f := range strings.Fields(string(out)) {
		if i := strings.IndexByte(f, '.'); i > 0 {
			if _, err := strconv.Atoi(f[:i]); err == nil {
				major = f[:i]
				break
			}
		}
	}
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
	d.browser = nil
}

// KeepWindowOpen 让有头浏览器窗口保持打开，直到用户手动关闭窗口。
// 用于 CLI 短命令场景：任务执行完后不再立即退出，方便用户查看自动化过程。
// 注意：MCP / serve 是常驻进程，本来就不需要调用这个方法。
func (d *PwGoDriver) KeepWindowOpen() {
	if !d.started || d.page == nil {
		return
	}
	fmt.Println("浏览器窗口保持打开中，关闭窗口或按 Ctrl+C 结束...")
	for {
		time.Sleep(2 * time.Second)
		if d.page.IsClosed() {
			fmt.Println("窗口已关闭，退出。")
			break
		}
	}
}

func (d *PwGoDriver) Navigate(url string) (*Page, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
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
	pg, err := d.buildPage()
	if err != nil {
		return nil, err
	}
	if reason := DetectChallenge(pg.Title, pageText(pg), 0); reason != "" {
		return nil, fmt.Errorf("%s；引擎已暂停，请到可见浏览器窗口人工处理（不自动绕过）", reason)
	}
	return pg, nil
}

// buildPage 从真实 DOM 提取交互元素（DOM 精简），转成统一 Node 模型。
func (d *PwGoDriver) buildPage() (*Page, error) {
	url := d.page.URL()
	title, _ := d.page.Title()
	js := `() => {
		const re = /noise|ad|advert|recommend|footer|推荐|广告/i;
		const sel = 'a,button,input,h1,h2,h3,[role],textarea,select';
		const out = [];
		document.querySelectorAll(sel).forEach((n) => {
			const cs = getComputedStyle(n);
			if (cs.display === 'none' || cs.visibility === 'hidden') return;
			const tag = n.tagName.toLowerCase();
			let role = n.getAttribute('role') || '';
			if (!role) {
				if (tag === 'a') role = 'link';
				else if (tag === 'button') role = 'button';
				else if (tag === 'h1'||tag === 'h2'||tag === 'h3') role = 'heading';
				else if (tag === 'input'||tag === 'textarea') role = n.type === 'number' ? 'spinbutton' : 'textbox';
				else if (tag === 'select') role = 'combobox';
			}
			out.push({
				tag, role,
				name: n.getAttribute('aria-label') || (n.getAttribute('placeholder')||'') || (n.textContent||'').trim().slice(0,60),
				text: (n.textContent||'').trim().slice(0,100),
				placeholder: n.getAttribute('placeholder')||'',
				type: n.getAttribute('type')||'',
				href: n.getAttribute('href')||'',
				visible: true, enabled: !n.disabled,
				noise: re.test(String(n.className||'')),
			});
		});
		return out;
	}`
	raw, err := d.page.Evaluate(js)
	if err != nil {
		return nil, err
	}
	nodes := []*Node{}
	if arr, ok := raw.([]interface{}); ok {
		for _, item := range arr {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			nodes = append(nodes, &Node{
				ID:          fmt.Sprintf("n%d", len(nodes)),
				Tag:         str(m, "tag"),
				Role:        str(m, "role"),
				Name:        str(m, "name"),
				Text:        str(m, "text"),
				Placeholder: str(m, "placeholder"),
				Type:        str(m, "type"),
				Href:        str(m, "href"),
				Visible:     boolean(m, "visible"),
				Enabled:     boolean(m, "enabled"),
				Noise:       boolean(m, "noise"),
			})
		}
	}
	return &Page{URL: url, Title: title, Nodes: nodes}, nil
}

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

// Find 语义定位：placeholder → name → 文本 → 模糊，与内置模型共享 same 逻辑。
func (d *PwGoDriver) Find(page *Page, target, selector string, smart bool) (*Node, *LocateInfo, error) {
	return (&MockDriver{}).Find(page, target, selector, smart)
}

func (d *PwGoDriver) Input(page *Page, node *Node, value string) error {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	if node.Placeholder == "" && node.Name == "" {
		return fmt.Errorf("无法定位输入框 %q", node.Name)
	}
	loc, err := d.locateWithHeal(d.page, node)
	if err != nil {
		return err
	}
	if err := loc.Fill(value); err != nil {
		return err
	}
	node.Text = value
	return nil
}

// locatorCandidates 返回某节点按优先级排列的多种定位策略：
// 原语义定位 → role+name → textbox → placeholder → 文本 → href，供自愈重试使用。
func (d *PwGoDriver) locatorCandidates(p playwright.Page, node *Node) []func() (playwright.Locator, error) {
	var cands []func() (playwright.Locator, error)
	name := node.Name
	if node.Placeholder != "" {
		cands = append(cands, func() (playwright.Locator, error) {
			return uniqueLocator(p.GetByPlaceholder(node.Placeholder), "placeholder "+node.Placeholder)
		})
	}
	// 首选策略与原实现保持一致。
	cands = append(cands, func() (playwright.Locator, error) { return d.locatorFor(p, node) })
	if name != "" {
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

func roleString(role string) string {
	if role == "" {
		return "textbox"
	}
	return role
}

func (d *PwGoDriver) Click(page *Page, node *Node, inputs map[string]string) (*Page, error) {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	loc, err := d.locateWithHeal(d.page, node)
	if err != nil {
		return nil, err
	}
	if err := loc.Click(); err != nil {
		return nil, err
	}
	d.page.WaitForTimeout(150)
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

func (d *PwGoDriver) Snapshot(page *Page, compact bool) PageSnapshot {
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
