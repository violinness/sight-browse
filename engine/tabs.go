package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/mxschmitt/playwright-go"
)

// 多标签页能力：对标 ChatGPT 的 @chrome 跨标签页读取与 Work 标签管理。
// 所有标签都在同一个可见 Chromium 窗口内，用户随时能看到。

func tabGroupsFile() (string, error) {
	dir := configDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "tab-groups.json"), nil
}

func loadTabGroups() map[string][]string {
	out := map[string][]string{}
	if p, err := tabGroupsFile(); err == nil {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &out)
		}
	}
	return out
}

func saveTabGroups(groups map[string][]string) error {
	p, err := tabGroupsFile()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(groups, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0600)
}

// urlHost 提取 URL 的小写主机名；解析失败时返回空串。
func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// groupForURL 按主机名精确匹配分组，避免 strings.Contains 把
// example.com.evil.net 误归到 example.com 组。
func groupForURL(groups map[string][]string, rawURL string) string {
	host := urlHost(rawURL)
	if host == "" {
		return ""
	}
	for name, urls := range groups {
		for _, u := range urls {
			if urlHost(u) == host {
				return name
			}
		}
	}
	return ""
}

func (d *PwGoDriver) Tabs() ([]TabInfo, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	pages := d.context.Pages()
	groups := loadTabGroups()
	out := make([]TabInfo, 0, len(pages))
	boundPage := d.page
	if d.activeSession != "" && d.sessionTabs != nil {
		if bp, ok := d.sessionTabs[d.activeSession]; ok && bp != nil && !bp.IsClosed() {
			boundPage = bp
		}
	}
	for i, p := range pages {
		if p == nil || p.IsClosed() {
			continue
		}
		title, _ := p.Title()
		u := p.URL()
		out = append(out, TabInfo{
			Index: i, ID: d.tabIDLocked(p), URL: u, Title: title,
			Active: d.page != nil && p == d.page,
			Bound:  boundPage != nil && p == boundPage,
			Group:  groupForURL(groups, u),
		})
	}
	return out, nil
}

// PromptTabDriver 为审批/授权提示页提供辅助标签页：打开/关闭不改变 Agent 的活动页、
// 不切换会话绑定、不改变导航守卫作用域（提示页只是给用户看的临时页）。
type PromptTabDriver interface {
	OpenPromptTab(url string) error
	ClosePromptTab(pageName string) error
}

// OpenPromptTab 在新标签打开本地提示页并切到前台供用户查看；不触碰 d.page / sessionTabs。
func (d *PwGoDriver) OpenPromptTab(url string) error {
	if err := d.EnsureStarted(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.context == nil {
		return fmt.Errorf("浏览器尚未启动")
	}
	p, err := d.context.NewPage()
	if err != nil {
		return err
	}
	if _, err := p.Goto(url, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(10000),
	}); err != nil {
		_ = p.Close()
		return err
	}
	_ = p.BringToFront()
	return nil
}

// ClosePromptTab 关闭提示页（按路径匹配）并把可见视图还给 Agent 当前页，不改变驱动状态。
func (d *PwGoDriver) ClosePromptTab(pageName string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.context == nil {
		return nil
	}
	pages := d.context.Pages()
	for _, p := range pages {
		if p == nil {
			continue
		}
		if strings.Contains(p.URL(), "/"+pageName) {
			if len(pages) <= 1 {
				continue // 至少保留一个标签页
			}
			_ = p.Close()
		}
	}
	if d.page != nil && !d.page.IsClosed() {
		_ = d.page.BringToFront()
	}
	return nil
}

func (d *PwGoDriver) NewTab(url string) (*Page, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	url = strings.TrimSpace(url)
	if url == "" {
		return nil, fmt.Errorf("tab_open 需要 url（不支持创建空白标签页）")
	}
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	p, err := d.context.NewPage()
	if err != nil {
		return nil, err
	}
	d.installDialogHandler(p)
	waitUntil := playwright.WaitUntilState("domcontentloaded")
	if _, err := p.Goto(url, playwright.PageGotoOptions{WaitUntil: &waitUntil}); err != nil {
		_ = p.Close()
		return nil, err
	}
	d.waitForDOMSettle(p, 100, 800)
	d.usePage(p)
	d.bindActivePageLocked(p)
	return d.buildPageFrom(p)
}

func (d *PwGoDriver) SelectTab(index int) (*Page, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	pages := d.context.Pages()
	if index < 0 || index >= len(pages) {
		return nil, fmt.Errorf("标签索引越界: %d（共 %d 个标签）", index, len(pages))
	}
	p := pages[index]
	_ = p.BringToFront()
	d.usePage(p)
	d.bindActivePageLocked(p)
	return d.buildPageFrom(p)
}

func (d *PwGoDriver) CloseTab(index int) (*Page, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	pages := d.context.Pages()
	if len(pages) <= 1 {
		return nil, fmt.Errorf("至少保留一个标签页")
	}
	if index < 0 || index >= len(pages) {
		return nil, fmt.Errorf("标签索引越界: %d（共 %d 个标签，关闭/切换后索引会重排，请先重新 tabs 或用稳定 id）", index, len(pages))
	}
	closing := pages[index]
	wasActive := d.page != nil && closing == d.page
	if err := closing.Close(); err != nil {
		return nil, err
	}
	// 清理指向已关闭页面的会话绑定，避免后续切换/截图回到死标签。
	for k, sp := range d.sessionTabs {
		if sp == nil || sp.IsClosed() {
			delete(d.sessionTabs, k)
		}
	}
	remaining := d.context.Pages()
	if wasActive || d.page == nil || d.page.IsClosed() {
		if len(remaining) > 0 {
			next := remaining[0]
			// 优先接管未被其它会话绑定的标签，避免两个会话共享同一页。
			for _, rp := range remaining {
				shared := false
				for k, sp := range d.sessionTabs {
					if k != d.activeSession && sp == rp {
						shared = true
						break
					}
				}
				if !shared {
					next = rp
					break
				}
			}
			_ = next.BringToFront()
			d.usePage(next)
		} else {
			d.page = nil
		}
	}
	if d.page == nil {
		if d.activeSession != "" && d.sessionTabs != nil {
			delete(d.sessionTabs, d.activeSession)
		}
		return &Page{}, nil
	}
	d.bindActivePageLocked(d.page)
	return d.buildPageFrom(d.page)
}

// GroupTabs 按名称把当前标签页做逻辑分组（持久化到 tab-groups.json），便于跨会话复用。
func (d *PwGoDriver) GroupTabs(group string) error {
	group = strings.TrimSpace(group)
	if group == "" {
		return fmt.Errorf("分组名称不能为空")
	}
	tabs, err := d.Tabs()
	if err != nil {
		return err
	}
	groups := loadTabGroups()
	urls := make([]string, 0, len(tabs))
	for _, t := range tabs {
		if t.URL != "" && t.URL != "about:blank" {
			urls = append(urls, t.URL)
		}
	}
	groups[group] = urls
	return saveTabGroups(groups)
}

const tabReadJS = `() => {
	const re = /noise|ad|advert|recommend|footer|推荐|广告/i;
	const sel = 'a,button,input,h1,h2,h3,[role],textarea,select';
	const els = [];
	document.querySelectorAll(sel).forEach((n) => {
		const cs = getComputedStyle(n);
		if (cs.display === 'none' || cs.visibility === 'hidden') return;
		if (els.length >= 25) return;
		const tag = n.tagName.toLowerCase();
		let role = n.getAttribute('role') || '';
		if (!role) {
			if (tag === 'a') role = 'link';
			else if (tag === 'button') role = 'button';
			else if (tag === 'input'||tag === 'textarea') role = 'textbox';
		}
		const name = n.getAttribute('aria-label') || (n.getAttribute('placeholder')||'') || (n.textContent||'').trim().slice(0,60);
		els.push({role, name});
	});
	const text = (document.body ? document.body.innerText : '').replace(/\s+/g,' ').trim().slice(0,800);
	return {elements: els, text};
}`

func (d *PwGoDriver) buildTabSnapshot(index int, p playwright.Page) TabSnapshot {
	snap := TabSnapshot{Index: index, URL: p.URL()}
	snap.Title, _ = p.Title()
	raw, err := p.Evaluate(tabReadJS)
	if err != nil {
		return snap
	}
	m, ok := raw.(map[string]interface{})
	if !ok {
		return snap
	}
	snap.Text = str(m, "text")
	if arr, ok := m["elements"].([]interface{}); ok {
		for _, item := range arr {
			em, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			name := strings.TrimSpace(str(em, "name"))
			if name == "" {
				continue
			}
			snap.Elements = append(snap.Elements, TabElement{
				Role: str(em, "role"), Name: name,
			})
		}
	}
	return snap
}

// ReadAllTabs 一次读取所有标签页的精简内容（对标 @chrome 跨页汇总，低 token）。
func (d *PwGoDriver) ReadAllTabs() ([]TabSnapshot, error) {
	if err := d.EnsureStarted(); err != nil {
		return nil, err
	}
	globalTrust.WaitPace()
	d.mu.Lock()
	defer d.mu.Unlock()
	pages := d.context.Pages()
	out := make([]TabSnapshot, 0, len(pages))
	for i, p := range pages {
		out = append(out, d.buildTabSnapshot(i, p))
	}
	return out, nil
}

// buildPageFrom 在已有 page 上构造统一 Page 模型（d.mu 已持有）。
func (d *PwGoDriver) buildPageFrom(p playwright.Page) (*Page, error) {
	prev := d.page
	d.page = p
	pg, err := d.buildPage()
	d.page = prev
	return pg, err
}
