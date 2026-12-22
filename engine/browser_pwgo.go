package main

import (
	"fmt"
	"os"
	"path/filepath"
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
	// macOS：在启动前把 Chrome for Testing 的图标换成项目图标，Dock 才不会显示谷歌图标。
	applyDockIcon()
	// 始终以有头模式启动：浏览器窗口常驻可见，用户能随时看到自动化的全过程。
	browser, err := pw.Chromium.Launch(playwright.BrowserTypeLaunchOptions{
		Headless: playwright.Bool(false),
	})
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
	page, err := ctx.NewPage()
	if err != nil {
		ctx.Close()
		browser.Close()
		pw.Stop()
		return err
	}
	d.pw, d.browser, d.context, d.page, d.started = pw, browser, ctx, page, true
	return nil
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

// 把演示域名映射到本地测试站；其他 URL 原样访问。
func mapURLForPW(url string) string {
	if !strings.Contains(url, "shop.example.com") {
		return url
	}
	const base = "http://127.0.0.1:8080/testpages/shop.html"
	// 简化：演示站直接用本地页面，保留查询串
	if i := strings.Index(url, "?"); i >= 0 {
		return base + url[i:]
	}
	return base
}

func (d *PwGoDriver) Navigate(url string) (*Page, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	target := url
	// 演示域名映射仅用于本地 demo；生产直接用真实 URL
	if strings.Contains(target, "shop.example.com") {
		target = mapURLForPW(target)
	}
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
	var loc playwright.Locator
	if node.Placeholder != "" {
		loc = d.page.GetByPlaceholder(node.Placeholder)
	} else if node.Name != "" {
		role := playwright.AriaRole(roleString(node.Role))
		loc = d.page.GetByRole(role, playwright.PageGetByRoleOptions{Name: node.Name})
	} else {
		return fmt.Errorf("无法定位输入框 %q", node.Name)
	}
	loc, err := uniqueLocator(loc, fmt.Sprintf("输入框 %q", node.Name))
	if err != nil {
		return err
	}
	if err := loc.Fill(value); err != nil {
		return err
	}
	node.Text = value
	return nil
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
	loc, err := d.locatorFor(d.page, node)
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
	loc := d.page.GetByText(target, playwright.PageGetByTextOptions{Exact: playwright.Bool(false)}).First()
	// 真正等待目标变为可见，而不是只检查定位器数量（动态加载页面必须等到状态达成）。
	return loc.WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(5000),
	})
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
func (d *PwGoDriver) Upload(page *Page, node *Node, filePath string) error {
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	if filePath == "" {
		return fmt.Errorf("缺少本地文件路径")
	}
	// 多个文件用英文逗号分隔，一次设置（GitHub Release 支持多附件）。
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
	// GitHub Release 的资产上传框是 input#releases-upload，页面上还有评论附件框，必须精确选择。
	if release := d.page.Locator("input#releases-upload"); release != nil {
		if cnt, err := release.Count(); err == nil && cnt > 0 {
			return release.SetInputFiles(paths)
		}
	}
	// 其它现代网页把 file input 藏在上传按钮后面，退回第一个 file input。
	if inputs := d.page.Locator("input[type=file]"); inputs != nil {
		if cnt, err := inputs.Count(); err == nil && cnt > 0 {
			return inputs.First().SetInputFiles(paths)
		}
	}
	var loc playwright.Locator
	if node.Placeholder != "" {
		loc = d.page.GetByPlaceholder(node.Placeholder).First()
	} else if node.Name != "" {
		var err error
		loc, err = d.locatorFor(d.page, node)
		if err != nil {
			return err
		}
	} else {
		return fmt.Errorf("未找到文件输入框")
	}
	return loc.SetInputFiles(paths)
}
