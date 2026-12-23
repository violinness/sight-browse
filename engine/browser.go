package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ---------- 页面模型 ----------

// Node 是一个完整的 DOM 节点。Noise=true 的节点是广告/推荐/埋点等噪音，
// 在 DOM 精简阶段会被剔除——这正是降低 Token 的关键之一。
type Node struct {
	ID          string
	Tag         string
	Role        string
	Name        string
	Text        string
	Placeholder string
	Type        string
	Href        string
	Value       string
	Checked     *bool
	Visible     bool
	Enabled     bool
	Noise       bool
	Children    []*Node
}

// Page 是一个虚拟页面。真实模式下由 Playwright/CDP 提供等价结构。
type Page struct {
	URL   string
	Title string
	Nodes []*Node
}

// PageDriver 是浏览器执行层抽象。核心引擎只依赖这个接口，
// 因此可以把内置页面模型替换成真实 Playwright 驱动而不改动引擎逻辑。
type PageDriver interface {
	Navigate(url string) (*Page, error)
	Find(page *Page, target, selector string, smart bool) (*Node, *LocateInfo, error)
	Input(page *Page, node *Node, value string) error
	Click(page *Page, node *Node, inputs map[string]string) (next *Page, err error)
	Wait(page *Page, target string) error
	Scroll(page *Page, target string) error
	Select(page *Page, node *Node, value string) error
	Press(page *Page, node *Node, key string) error
	Hover(page *Page, node *Node) error
	Snapshot(page *Page, compact bool) PageSnapshot
	Screenshot(page *Page, opts ScreenshotOptions) (*ScreenshotResult, error)
	Download(page *Page, node *Node, dir string) (string, error)
	Upload(page *Page, node *Node, selector, filePath string) error
}

// TabInfo 描述一个已打开的浏览器标签页。
type TabInfo struct {
	Index  int    `json:"index"`
	ID     string `json:"id,omitempty"` // 稳定标识（t1/t2…），关闭其它标签后不变，可用于 tab-close/tab-select
	URL    string `json:"url"`
	Title  string `json:"title"`
	Active bool   `json:"active"` // 是否为可见窗口当前活动标签
	Bound  bool   `json:"bound"`  // 是否为当前会话绑定的标签（snapshot / screenshot 的目标）
	Group  string `json:"group,omitempty"`
}

// TabElement 是跨页读取中的极简元素（只保留语义名，最省 token）。
type TabElement struct {
	Role string `json:"role,omitempty"`
	Name string `json:"name"`
}

// TabSnapshot 是一次跨标签页读取中的单个标签精简内容。
type TabSnapshot struct {
	Index    int          `json:"index"`
	URL      string       `json:"url"`
	Title    string       `json:"title"`
	Elements []TabElement `json:"elements,omitempty"`
	Text     string       `json:"text,omitempty"`
}

// TabDriver 是可选的多标签页能力（真实浏览器实现，模拟驱动不实现）。
type TabDriver interface {
	Tabs() ([]TabInfo, error)
	NewTab(url string) (*Page, error)
	SelectTab(index int) (*Page, error)
	CloseTab(index int) (*Page, error)
	ReadAllTabs() ([]TabSnapshot, error)
	GroupTabs(group string) error
}

// SessionTabDriver 是可选能力：为每个会话绑定独立标签页。
// 这样多个会话（多个 Agent/任务）在同一个可见窗口里各用各的标签，互不打断，
// 切换会话也无需重新导航。
type SessionTabDriver interface {
	ActivateSessionTab(key string) (*Page, error)
}

// ExistingSessionTabDriver 是可选能力：只切换到该会话已存在且未关闭的标签，
// 不存在时返回 false（截图/观察不得为了读取而凭空新建 about:blank）。
type ExistingSessionTabDriver interface {
	ActivateExistingSessionTab(key string) (*Page, bool)
}

// ---------- 内置模拟电商站 ----------

type MockDriver struct {
	// network 供测试注入网络捕获记录。
	network []NetworkEntry
}

// NetworkEntries 返回注入的网络记录（支持 URL 子串过滤）。
func (d *MockDriver) NetworkEntries(filter string, limit int) []NetworkEntry {
	f := strings.ToLower(strings.TrimSpace(filter))
	out := []NetworkEntry{}
	for _, e := range d.network {
		if f != "" && !strings.Contains(strings.ToLower(e.URL), f) {
			continue
		}
		out = append(out, e)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// ClearNetworkEntries 清空注入的网络记录。
func (d *MockDriver) ClearNetworkEntries() { d.network = nil }

func (d *MockDriver) Navigate(url string) (*Page, error) {
	switch {
	case strings.Contains(url, "/search"):
		q := queryParam(url, "q")
		return searchPage(q), nil
	case strings.Contains(url, "/product"):
		return productPage(queryParam(url, "id")), nil
	case strings.Contains(url, "/login"):
		return loginPage(), nil
	default:
		return homePage(), nil
	}
}

func queryParam(url, key string) string {
	i := strings.Index(url, key+"=")
	if i < 0 {
		return ""
	}
	rest := url[i+len(key)+1:]
	if j := strings.IndexAny(rest, "&#"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

func noiseBlock(prefix string, n int) []*Node {
	out := make([]*Node, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, &Node{
			ID: fmt.Sprintf("%s-noise-%d", prefix, i), Tag: "div", Role: "",
			Text:    fmt.Sprintf("推荐内容 %d · 广告位 · 相关链接 · -footer-%d", i, i),
			Visible: true, Enabled: true, Noise: true,
		})
	}
	return out
}

func homePage() *Page {
	nodes := []*Node{
		{ID: "h-logo", Tag: "a", Role: "link", Name: "首页", Text: "ShopExample", Href: "/", Visible: true, Enabled: true},
		{ID: "h-notice", Tag: "div", Role: "", Text: "站内公告：本周全场包邮", Visible: true, Enabled: true, Noise: true},
		{ID: "h-search-input", Tag: "input", Role: "textbox", Name: "搜索框", Placeholder: "搜索商品", Type: "text", Visible: true, Enabled: true},
		{ID: "h-search-btn", Tag: "button", Role: "button", Name: "搜索", Text: "搜索", Visible: true, Enabled: true},
		{ID: "h-cart", Tag: "button", Role: "button", Name: "购物车", Text: "购物车 0", Visible: true, Enabled: true},
		{ID: "h-login-link", Tag: "a", Role: "link", Name: "登录", Text: "登录", Href: "/login", Visible: true, Enabled: true},
	}
	nodes = append(nodes, noiseBlock("home", 200)...)
	return &Page{URL: "http://localhost/", Title: "ShopExample 首页", Nodes: nodes}
}

func searchPage(q string) *Page {
	nodes := []*Node{
		{ID: "s-title", Tag: "h1", Role: "heading", Name: "搜索结果", Text: fmt.Sprintf("“%s” 的搜索结果", q), Visible: true, Enabled: true},
		{ID: "s-input", Tag: "input", Role: "textbox", Name: "搜索框", Placeholder: "搜索商品", Type: "text", Visible: true, Enabled: true},
		{ID: "s-filter", Tag: "button", Role: "button", Name: "筛选", Text: "筛选", Visible: true, Enabled: true},
	}
	products := []struct{ id, name, price string }{
		{"p1", q + " Pro 16寸", "¥12,999"},
		{"p2", q + " Air 13寸", "¥8,999"},
		{"p3", q + " 标准版", "¥6,499"},
		{"p4", q + " 配件套装", "¥599"},
	}
	for _, p := range products {
		nodes = append(nodes,
			&Node{ID: "s-" + p.id, Tag: "a", Role: "link", Name: p.name, Text: p.name + " · " + p.price, Href: "/product?id=" + p.id, Visible: true, Enabled: true},
			&Node{ID: "s-" + p.id + "-price", Tag: "span", Role: "", Text: p.price, Visible: true, Enabled: true, Noise: true},
		)
	}
	nodes = append(nodes, &Node{ID: "s-next", Tag: "button", Role: "button", Name: "下一页", Text: "下一页", Visible: true, Enabled: true})
	nodes = append(nodes, noiseBlock("search", 180)...)
	return &Page{URL: "http://localhost/search?q=" + q, Title: "搜索结果 - ShopExample", Nodes: nodes}
}

func productPage(id string) *Page {
	nodes := []*Node{
		{ID: "d-title", Tag: "h1", Role: "heading", Name: "商品标题", Text: "MacBook Pro 16寸 M4 · " + id, Visible: true, Enabled: true},
		{ID: "d-price", Tag: "span", Role: "", Name: "价格", Text: "¥12,999", Visible: true, Enabled: true},
		{ID: "d-qty", Tag: "input", Role: "spinbutton", Name: "数量", Placeholder: "数量", Type: "number", Visible: true, Enabled: true},
		{ID: "d-add", Tag: "button", Role: "button", Name: "加入购物车", Text: "加入购物车", Visible: true, Enabled: true},
		{ID: "d-buy", Tag: "button", Role: "button", Name: "立即购买", Text: "立即购买", Visible: true, Enabled: true},
	}
	nodes = append(nodes, noiseBlock("product", 160)...)
	return &Page{URL: "http://localhost/product?id=" + id, Title: "商品详情 - ShopExample", Nodes: nodes}
}

func loginPage() *Page {
	nodes := []*Node{
		{ID: "l-user", Tag: "input", Role: "textbox", Name: "用户名", Placeholder: "请输入用户名", Type: "text", Visible: true, Enabled: true},
		{ID: "l-pass", Tag: "input", Role: "textbox", Name: "密码", Placeholder: "请输入密码", Type: "password", Visible: true, Enabled: true},
		{ID: "l-submit", Tag: "button", Role: "button", Name: "登录按钮", Text: "登录", Visible: true, Enabled: true},
	}
	nodes = append(nodes, noiseBlock("login", 120)...)
	return &Page{URL: "http://localhost/login", Title: "登录 - ShopExample", Nodes: nodes}
}

// ---------- 语义定位 ----------

var suffixWords = []string{"按钮", "输入框", "文本框", "链接", "框", "控件", "元素"}

func normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, w := range suffixWords {
		s = strings.TrimSuffix(s, w)
	}
	return strings.TrimSpace(s)
}

// expectedRole 根据语义目标的后缀推断期望的控件类型，
// 避免"搜索按钮"误命中"搜索框"这类同词根元素。
func expectedRole(target string) string {
	switch {
	case strings.Contains(target, "按钮"):
		return "button"
	case strings.Contains(target, "框"), strings.Contains(target, "输入"):
		return "textbox"
	case strings.Contains(target, "链接"):
		return "link"
	case strings.Contains(target, "标题"):
		return "heading"
	}
	return ""
}

func roleMatches(n *Node, want string) bool {
	if want == "" {
		return true
	}
	if want == "textbox" {
		return n.Role == "textbox" || n.Role == "spinbutton"
	}
	return n.Role == want
}

// Find 用多策略定位元素，返回命中的策略与尝试次数。
// 这正是"找不到按钮时尝试其他定位方式"的恢复逻辑。
func (d *MockDriver) Find(page *Page, target, selector string, smart bool) (*Node, *LocateInfo, error) {
	all := flatten(page.Nodes)
	info := &LocateInfo{Target: target}

	if selector != "" {
		for _, n := range all {
			if n.ID == selector || n.Name == selector {
				info.Strategy, info.Matched, info.Attempts = "selector", describe(n), 1
				return n, info, nil
			}
		}
	}

	if !smart {
		return nil, info, fmt.Errorf("未开启语义定位且未提供选择器")
	}

	nt := normalize(target)
	er := expectedRole(target)

	// 精确 name 相等优先：target="搜索" 应命中 name 恰为"搜索"的按钮，
	// 而不是 placeholder 含"搜索"的输入框。这是语义定位最常见的歧义。
	for _, n := range all {
		if roleMatches(n, er) && (n.Name == target || n.Name == nt || n.Placeholder == target) {
			info.Strategy, info.Matched, info.Attempts = "exact-name", describe(n), 1
			return n, info, nil
		}
	}

	strategies := []struct {
		name  string
		match func(*Node) bool
	}{
		{"placeholder", func(n *Node) bool {
			return roleMatches(n, er) && n.Placeholder != "" && strings.Contains(n.Placeholder, nt)
		}},
		{"aria-label/name", func(n *Node) bool {
			return roleMatches(n, er) && n.Name != "" && strings.Contains(normalize(n.Name), nt)
		}},
		{"text", func(n *Node) bool { return roleMatches(n, er) && n.Text != "" && strings.Contains(n.Text, nt) }},
		{"fuzzy", func(n *Node) bool {
			// 字符级模糊：目标词的每个字符都能在元素属性里找到
			if !roleMatches(n, er) {
				return false
			}
			blob := n.Name + n.Placeholder + n.Text
			if len(nt) == 0 {
				return false
			}
			for _, r := range nt {
				if !strings.ContainsRune(blob, r) {
					return false
				}
			}
			return true
		}},
	}
	for i, s := range strategies {
		for _, n := range all {
			if s.match(n) {
				info.Strategy, info.Matched, info.Attempts = s.name, describe(n), i+1
				info.Recovered = i > 0
				return n, info, nil
			}
		}
	}
	return nil, info, fmt.Errorf("无法定位元素 %q（尝试了 %d 种策略）", target, len(strategies))
}

func flatten(nodes []*Node) []*Node {
	out := []*Node{}
	var walk func(*Node)
	walk = func(n *Node) {
		out = append(out, n)
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return out
}

func describe(n *Node) string {
	parts := []string{n.Tag}
	if n.Role != "" {
		parts = append(parts, "role="+n.Role)
	}
	if n.Name != "" {
		parts = append(parts, "name="+n.Name)
	}
	if n.Placeholder != "" {
		parts = append(parts, "placeholder="+n.Placeholder)
	}
	return strings.Join(parts, " ")
}

// ---------- 操作 ----------

func (d *MockDriver) Input(page *Page, node *Node, value string) error {
	node.Text = value
	node.Enabled = true
	return nil
}

func (d *MockDriver) Click(page *Page, node *Node, inputs map[string]string) (*Page, error) {
	name := normalize(node.Name)
	switch {
	case strings.Contains(name, "搜索"):
		q := inputs["搜索框"]
		if q == "" {
			q = "all"
		}
		return searchPage(q), nil
	case strings.Contains(name, "登录"):
		return homePage(), nil
	case strings.Contains(name, "下一页"):
		return searchPage("page2"), nil
	case node.Href != "" && strings.HasPrefix(node.Href, "/product"):
		return productPage(queryParam(node.Href, "id")), nil
	default:
		// 点击后页面结构不变
		return page, nil
	}
}

func (d *MockDriver) Wait(page *Page, target string) error {
	if page == nil {
		return fmt.Errorf("wait 之前需要先 navigate")
	}
	nt := normalize(target)
	for _, n := range flatten(page.Nodes) {
		blob := n.Name + n.Text + n.Placeholder
		if strings.Contains(blob, nt) {
			return nil
		}
	}
	return fmt.Errorf("等待超时：页面上未出现 %q", target)
}

// Scroll 在模拟模式下只更新状态占位；真实滚动由 PwGoDriver 提供。
func (d *MockDriver) Scroll(page *Page, target string) error { return nil }

// Select 在模拟模式下修改选中节点的文本，供后续步骤观察。
func (d *MockDriver) Select(page *Page, node *Node, value string) error {
	if node == nil {
		return fmt.Errorf("未定位到下拉框")
	}
	node.Text = value
	return nil
}

// Press 在模拟模式下无实际按键行为。
func (d *MockDriver) Press(page *Page, node *Node, key string) error { return nil }

// Hover 在模拟模式下无实际悬停行为。
func (d *MockDriver) Hover(page *Page, node *Node) error { return nil }

// ---------- DOM 精简与序列化 ----------

// compactField 用短 key 序列化，进一步压缩 token。
type compactElement struct {
	I string `json:"i"`
	R string `json:"r,omitempty"`
	N string `json:"n,omitempty"`
	P string `json:"p,omitempty"`
	T string `json:"t,omitempty"`
	V string `json:"v,omitempty"`
	C *bool  `json:"c,omitempty"`
}

// Download/Upload 在模拟模式下只返回占位，真实行为由 PwGoDriver 提供。
func (d *MockDriver) Download(page *Page, node *Node, dir string) (string, error) {
	return filepath.Join(dirOrDownloads(dir), "mock-download.txt"), nil
}

func (d *MockDriver) Upload(page *Page, node *Node, selector, filePath string) error {
	if filePath == "" {
		return fmt.Errorf("缺少本地文件路径")
	}
	return nil
}

func dirOrDownloads(dir string) string {
	if dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}

func (d *MockDriver) Snapshot(page *Page, compact bool) PageSnapshot {
	all := flatten(page.Nodes)
	snap := PageSnapshot{URL: page.URL, Title: page.Title, RawNodes: len(all)}

	var kept []Element
	for _, n := range all {
		if compact && (n.Noise || n.Role == "") {
			continue
		}
		if !n.Visible {
			continue
		}
		kept = append(kept, Element{
			ID: n.ID, Tag: n.Tag, Role: n.Role, Name: n.Name, Text: n.Text,
			Placeholder: n.Placeholder, Type: n.Type, Href: n.Href,
			Value: n.Value, Checked: n.Checked,
			Visible: n.Visible, Enabled: n.Enabled,
		})
	}
	snap.Elements = kept

	// 精简 JSON：只保留 AI 真正需要判断的字段
	if compact {
		snap.CompactJSON = compactSnapshotJSON(snap.URL, kept)
	} else {
		snap.CompactJSON = mustJSON(struct {
			U string    `json:"u"`
			E []Element `json:"e"`
		}{U: page.URL, E: kept})
	}
	return snap
}

// countCompact 返回精简后元素数量。
func countCompact(s PageSnapshot) int { return len(s.Elements) }

// sortElements 保证输出稳定（增量 hash 依赖稳定顺序），并按 ref 的 frame/数字部分排序，
// 避免 e10 排在 e2 前面。
func sortElements(es []Element) {
	sort.Slice(es, func(i, j int) bool {
		af, an, aok := refOrder(es[i].ID)
		bf, bn, bok := refOrder(es[j].ID)
		if aok && bok {
			if af != bf {
				return af < bf
			}
			return an < bn
		}
		return es[i].ID < es[j].ID
	})
}

// refOrder 解析稳定引用，返回 (frame 索引, 元素序号, 是否合法)。
// 主 frame 形如 e12；子 frame 形如 f2:e5（f2: 前缀由快照生成，可反解回 frame 索引）。
func refOrder(s string) (int, int, bool) {
	frame := 0
	rest := s
	if strings.HasPrefix(s, "f") {
		if i := strings.IndexByte(s, ':'); i > 1 {
			n, err := strconv.Atoi(s[1:i])
			if err != nil {
				return 0, 0, false
			}
			frame, rest = n, s[i+1:]
		}
	}
	if len(rest) < 2 || rest[0] != 'e' {
		return 0, 0, false
	}
	for _, r := range rest[1:] {
		if r < '0' || r > '9' {
			return 0, 0, false
		}
	}
	n, err := strconv.Atoi(rest[1:])
	if err != nil {
		return 0, 0, false
	}
	return frame, n, true
}

// looksLikeRef 判断字符串是否是快照分配的稳定引用（e12 / f2:e5）。
func looksLikeRef(s string) bool {
	_, _, ok := refOrder(s)
	return ok
}
