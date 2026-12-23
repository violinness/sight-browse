package main

// 目标→步骤编译器（L3 核心）。
//
// 第一性原理：把 AI 与浏览器的接口从"动作级(steps)"抬升到"目标级(goal)"。
// AI 只说一句自然语言目标，引擎负责翻译成可执行 steps。翻译成本有两个来源：
//   1. rule    —— 内置意图模板，零 token、确定性、毫秒级（覆盖常见模式）
//   2. playbook—— 成功编译过的"目标→steps"记忆，二次命中零 token（长期收益最大）
//
// 完全本地运行，不依赖任何外部 API 或密钥。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// GoalRequest 是 agent/用户提交的"一句话目标"。
type GoalRequest struct {
	Goal        string            `json:"goal"`                  // 自然语言目标
	URL         string            `json:"url,omitempty"`         // 起始 URL，默认演示站
	SessionID   string            `json:"session_id,omitempty"`  // 会话ID
	Credentials map[string]string `json:"credentials,omitempty"` // 可选登录凭据
}

// CompiledGoal 是编译结果，透明展示"引擎如何拆解目标"。
type CompiledGoal struct {
	Goal          string `json:"goal"`
	StartURL      string `json:"start_url,omitempty"` // 编译时使用的起始URL（参与记忆键）
	Intent        string `json:"intent"`              // 识别出的意图
	Source        string `json:"source"`              // rule | playbook
	CompileTokens int    `json:"compile_tokens"`      // 编译消耗的 token（rule/playbook=0）
	Explanation   string `json:"explanation"`         // 人类可读拆解说明
	Task          Task   `json:"task"`                // 编译出的可执行任务
	UsedAt        string `json:"used_at,omitempty"`   // 最近命中时间，仅用于记忆淘汰
}

// Compiler 持有 playbook（操作记忆）。
type Compiler struct {
	mu       sync.Mutex
	book     map[string]CompiledGoal
	bookPath string
}

// maxPlaybookEntries 限制操作记忆的条目数，避免长期运行后 playbooks.json 无限增长。
const maxPlaybookEntries = 500

func NewCompiler() *Compiler {
	c := &Compiler{book: map[string]CompiledGoal{}}
	c.bookPath = filepath.Join(configDir(), "playbooks.json")
	c.load()
	return c
}

// globalCompiler 供 MCP / CLI / REST 共用（持有 playbook）。
var globalCompiler = NewCompiler()

// runGoal 编译目标并执行，返回给 agent 的可读结果。
func runGoal(req GoalRequest, eng *Engine) (string, bool) {
	out, _, _, isErr := runGoalFull(req, eng)
	return out, isErr
}

// runGoalFull 与 runGoal 相同，另外返回编译结果与任务结果，供 MCP structuredContent 复用，
// 避免为构造结构化数据重复编译/执行。
func runGoalFull(req GoalRequest, eng *Engine) (string, CompiledGoal, TaskResult, bool) {
	cg := globalCompiler.Compile(req)
	if cg.Intent == "unknown" {
		return "无法理解目标：" + redact(cg.Explanation, collectSecrets(req)), cg, TaskResult{}, true
	}
	res := eng.Execute(cg.Task)
	secrets := append(collectSecrets(req), collectTaskSecrets(cg.Task)...)
	var out strings.Builder
	fmt.Fprintf(&out, "目标: %s\n意图: %s | 编译来源: %s | 编译token: %d\n",
		cg.Goal, cg.Intent, cg.Source, cg.CompileTokens)
	fmt.Fprintf(&out, "引擎拆解: %s\n", cg.Explanation)
	fmt.Fprintf(&out, "步骤: %d 步 | 成功: %v | 最终页面: %s\n",
		len(cg.Task.Steps), res.Success, res.Final.URL)
	fmt.Fprintf(&out, "token: %d → %d (省 %.0f%%)\n精简结果:\n%s",
		res.Metrics.TraditionalTokens, res.Metrics.EngineTokens,
		res.Metrics.SavedPct, res.Final.CompactJSON)
	if res.Trust != nil && res.Trust.Status != "ok" {
		fmt.Fprintf(&out, "\n合规状态: %s (%s) - %s", res.Trust.Status, res.Trust.Domain, res.Trust.Message)
	}
	if !res.Success {
		for _, s := range res.Trace {
			if !s.OK {
				fmt.Fprintf(&out, "\n失败步骤: %s %s - %s", s.Action, s.Target, s.Error)
			}
		}
	}
	return redact(out.String(), secrets), cg, res, !res.Success
}

func (c *Compiler) load() {
	if c.bookPath == "" {
		return
	}
	b, err := os.ReadFile(c.bookPath)
	if err != nil {
		return
	}
	var entries []CompiledGoal
	if json.Unmarshal(b, &entries) == nil {
		for _, e := range entries {
			// 用目标+站点的归一化 key 存，和 Compile 查找时保持一致
			c.book[playbookKey(e.Goal, e.StartURL)] = e
		}
	}
}

func (c *Compiler) save() {
	if c.bookPath == "" {
		return
	}
	os.MkdirAll(filepath.Dir(c.bookPath), 0700)
	entries := make([]CompiledGoal, 0, len(c.book))
	for _, e := range c.book {
		entries = append(entries, e)
	}
	// 超出上限时按最近使用时间淘汰最旧的条目，防止长期运行后无限增长。
	if len(entries) > maxPlaybookEntries {
		sort.Slice(entries, func(i, j int) bool { return entries[i].UsedAt > entries[j].UsedAt })
		for _, drop := range entries[maxPlaybookEntries:] {
			delete(c.book, playbookKey(drop.Goal, drop.StartURL))
		}
		entries = entries[:maxPlaybookEntries]
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Goal < entries[j].Goal })
	b, _ := json.MarshalIndent(entries, "", "  ")
	os.WriteFile(c.bookPath, b, 0600)
}

// normalizeGoal 归一化目标，用于 playbook key（同义表述尽量命中同一条记忆）。
func normalizeGoal(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	// 去标点与符号
	var b strings.Builder
	for _, r := range s {
		if unicodeIsLetterOrDigit(r) {
			b.WriteRune(r)
		}
	}
	s = b.String()
	for _, w := range []string{"帮我", "请", "麻烦", "一下", "我要", "我想", "请帮我", "麻烦帮我", "那个", "呢", "吧", "啊"} {
		s = strings.ReplaceAll(s, w, "")
	}
	return s
}

func unicodeIsLetterOrDigit(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 0x4e00 && r <= 0x9fff
}

// 意图触发词（长的排前面，优先匹配）。
var (
	loginTriggers   = []string{"登录", "登陆", "login", "sign in", "signin", "登入"}
	searchTriggers  = []string{"搜索一下", "搜一下", "搜索", "搜搜", "查找", "查一下", "查查", "搜", "查", "search for", "search", "find", "look up"}
	detailTriggers  = []string{"详情", "打开", "进入", "点开", "detail", "open", "查看商品"}
	extractTriggers = []string{"价格", "多少钱", "列出", "报告", "提取", "有哪些", "读取", "总结", "摘要", "price", "list", "what are", "read", "summarize"}
)

// 预编译正则：编译一个 goal 会多次用到它们，每次 MustCompile 是纯浪费。
var (
	goalURLRe   = regexp.MustCompile(`https?://[^\s，,。]+`)
	loginUserRe = regexp.MustCompile(`(?i)(?:用户名|账号|user|username)[^\pL\pN]*([^\s，,。]+)`)
	loginPassRe = regexp.MustCompile(`(?i)(?:密码|password|pwd)[^\pL\pN]*([^\s，,。]+)`)
	clickGoalRe = regexp.MustCompile(`(?i)(?:点击|点一下|点开|单击|click(?:\s+on)?|press)\s*[「"'《]?([^，,。；;！!？?\n]+)`)

	inputGoalPatterns = []struct {
		re       *regexp.Regexp
		swapPair bool // 第一个捕获组是值、第二个是目标
	}{
		{regexp.MustCompile(`(?i)(?:在|向)\s*[「"'《]?([^，,。；;\n]{1,40}?)[」"'》]?\s*(?:中|里|内)?\s*(?:输入|填写|填入|键入)\s*[「"'《]?([^，,。；;\n]+)`), false},
		{regexp.MustCompile(`(?i)(?:输入|填写|填入|键入)\s*[「"'《]?([^，,。；;\n]+?)[」"'》]?\s*(?:到|进|至|into)\s*[「"'《]?([^，,。；;\n]+)`), true},
		{regexp.MustCompile(`(?i)(?:input|type|enter)\s+["']?([^"'\n]+?)["']?\s+(?:into|in|to)\s+["']?([^"'\n]+)`), true},
	}

	// foldReCache 缓存大小写不敏感查找使用的正则（按子串复用）。
	foldReCache sync.Map // string -> *regexp.Regexp
)

// indexFold 在原始字符串中按大小写不敏感查找子串，返回原始串中的起止索引。
// 不能拿 strings.ToLower 结果的索引去切原串：个别 Unicode 字符（如土耳其语 İ）
// 转小写后字节长度会变化，索引错位会导致切错甚至越界 panic。
func indexFold(s, sub string) (int, int) {
	if sub == "" {
		return 0, 0
	}
	re, ok := foldReCache.Load(sub)
	if !ok {
		compiled := regexp.MustCompile("(?i)" + regexp.QuoteMeta(sub))
		foldReCache.Store(sub, compiled)
		re = compiled
	}
	if loc := re.(*regexp.Regexp).FindStringIndex(s); loc != nil {
		return loc[0], loc[1]
	}
	return -1, -1
}

// containsAny 返回在 s 中最先出现的触发词（而不是列表里排第一的词），
// 这样"登录"与"搜索"的先后判断才与文本实际顺序一致。
func containsAny(lower string, words []string) (string, bool) {
	best, bestIdx := "", -1
	for _, w := range words {
		if i := strings.Index(lower, w); i >= 0 && (bestIdx < 0 || i < bestIdx) {
			best, bestIdx = w, i
		}
	}
	return best, bestIdx >= 0
}

// detectIntent 识别意图并抽取参数。
func detectIntent(goal string) (intent string, params map[string]string) {
	lower := strings.ToLower(goal)
	params = map[string]string{}

	// URL
	if m := goalURLRe.FindString(goal); m != "" {
		params["url"] = m
	}

	// 登录与搜索触发词位置：用于判断泛化动作（点击/输入）与它们的优先级。
	// 例："点击登录按钮"动作词在最前 → 点击；"登录，用户名..."没有动作词 → 登录。
	loginIdx := -1
	if trig, ok := containsAny(lower, loginTriggers); ok {
		loginIdx, _ = indexFold(goal, trig)
	}
	searchIdx, searchEnd := -1, -1
	if trig, ok := containsAny(lower, searchTriggers); ok {
		searchIdx, searchEnd = indexFold(goal, trig)
	}
	actionFirst := func(pos int) bool {
		if loginIdx >= 0 && pos > loginIdx {
			return false
		}
		if searchIdx >= 0 && pos > searchIdx {
			return false
		}
		return true
	}

	// 通用动作意图（不依赖固定站点模板）：识别"点击 X / 在 Y 输入 X"。
	if tgt, val, pos, ok := parseInputGoal(goal); ok && actionFirst(pos) {
		params["inputTarget"], params["inputValue"] = tgt, val
		return "input", params
	}
	if tgt, pos, ok := parseClickGoal(goal); ok && actionFirst(pos) {
		params["clickTarget"] = tgt
		return "click", params
	}

	// 登录：触发词用小写判断，但凭据必须从原始 goal 提取，否则会把大小写改写导致登录失败。
	// 若搜索触发词出现在登录之前（如"搜索 MacBook 并点击登录"），仍按搜索处理。
	if loginIdx >= 0 && (searchIdx < 0 || loginIdx < searchIdx) {
		intent = "login"
		if m := loginUserRe.FindStringSubmatch(goal); len(m) > 1 {
			params["user"] = m[1]
		}
		if m := loginPassRe.FindStringSubmatch(goal); len(m) > 1 {
			params["pass"] = m[1]
		}
		return
	}

	// 搜索词：在搜索触发词之后，截到下一个意图词或标点前
	keyword := ""
	if searchIdx >= 0 && searchEnd >= 0 {
		rest := goal[searchEnd:]
		// 截到"并/然后/查看价格/的"等
		cut := len(rest)
		for _, stop := range []string{"并", "然后", "查看", "看看", "价格", "的", "，", ",", "。", "；", ";", " and ", " then "} {
			if p := strings.Index(rest, stop); p >= 0 && p < cut {
				cut = p
			}
		}
		keyword = strings.TrimSpace(rest[:cut])
	}
	params["keyword"] = keyword

	_, wantDetail := containsAny(lower, detailTriggers)
	_, wantExtract := containsAny(lower, extractTriggers)
	// 复合意图用 flag 传递，让 compileByRule 叠加步骤
	if wantExtract {
		params["extract"] = "1"
	}

	switch {
	case keyword != "" && wantDetail:
		intent = "search_detail"
	case keyword != "":
		intent = "search"
	case wantExtract:
		intent = "extract"
	case wantDetail && params["url"] != "":
		intent = "open"
	case params["url"] != "":
		// 只给了 URL（目标里带网址）→ 直接打开；省略固定站点模板也能泛化。
		intent = "open"
	default:
		intent = "unknown"
	}
	return
}

// parseClickGoal 解析"点击 X / 点开 X / click X"里的目标文本，并返回动作词位置。
func parseClickGoal(goal string) (string, int, bool) {
	loc := clickGoalRe.FindStringSubmatchIndex(goal)
	if len(loc) < 4 {
		return "", 0, false
	}
	t := strings.TrimSpace(strings.Trim(goal[loc[2]:loc[3]], "「」\"'《》”’ "))
	t = strings.TrimSpace(strings.TrimRight(t, "吧呢啊"))
	if t == "" {
		return "", loc[0], false
	}
	return t, loc[0], true
}

// parseInputGoal 解析"在 Y 输入 X / 输入 X 到 Y / type X into Y"，并返回匹配位置。
func parseInputGoal(goal string) (target, value string, pos int, ok bool) {
	for _, p := range inputGoalPatterns {
		loc := p.re.FindStringSubmatchIndex(goal)
		if len(loc) < 6 {
			continue
		}
		a := strings.TrimSpace(strings.Trim(strings.TrimRight(goal[loc[2]:loc[3]], "吧呢啊"), "「」\"'《》”’ "))
		b := strings.TrimSpace(strings.Trim(strings.TrimRight(goal[loc[4]:loc[5]], "吧呢啊"), "「」\"'《》”’ "))
		if a == "" || b == "" {
			continue
		}
		if p.swapPair {
			value, target = a, b
		} else {
			target, value = a, b
		}
		if target == "" || value == "" {
			continue
		}
		return target, value, loc[0], true
	}
	return "", "", 0, false
}

// playbookKey 把目标与「实际起始站点」一起作为记忆键，避免不同站点/URL 的同名目标互相污染。
func playbookKey(goal, url string) string {
	u := strings.TrimSpace(url)
	if i := strings.IndexAny(u, "#?"); i >= 0 {
		u = u[:i]
	}
	u = strings.TrimSuffix(strings.ToLower(u), "/")
	return normalizeGoal(goal) + "|" + u
}

// resolveStartURL 计算真正的起始 URL，供编译与记忆键共用。
func resolveStartURL(req GoalRequest, params map[string]string) string {
	if u := strings.TrimSpace(req.URL); u != "" {
		return u
	}
	if u := strings.TrimSpace(params["url"]); u != "" {
		return u
	}
	return "http://localhost/"
}

// Compile 把目标编译成 Task。规则模板 + playbook 记忆，全程本地零 API 依赖。
func (c *Compiler) Compile(req GoalRequest) CompiledGoal {
	secrets := collectSecrets(req)
	intent, params := detectIntent(req.Goal)
	startURL := resolveStartURL(req, params)
	key := playbookKey(req.Goal, startURL)

	c.mu.Lock()
	hit, hitOK := c.book[key]
	c.mu.Unlock()
	if hitOK {
		// 防御：任何带凭据占位符的记忆都不可用，直接回退规则编译
		hasPlaceholder := false
		for _, s := range hit.Task.Steps {
			if strings.Contains(s.Value, "${credential:") {
				hasPlaceholder = true
				break
			}
		}
		if !hasPlaceholder {
			hit.Source = "playbook"
			hit.CompileTokens = 0
			hit.Task.SessionID = req.SessionID
			hit.Explanation = "♻️ 命中操作记忆，直接复用已验证的步骤（零编译 token）"
			hit.UsedAt = time.Now().Format(time.RFC3339)
			c.mu.Lock()
			c.book[key] = hit // 记录最近使用时间，供上限淘汰；不立即落盘
			c.mu.Unlock()
			return hit
		}
	}

	cg := c.compileByRule(req, intent, params)
	if cg.Intent == "unknown" {
		cg = CompiledGoal{
			Goal: req.Goal, Intent: "unknown", Source: "rule", CompileTokens: 0,
			Explanation: "未能识别意图，可提供更明确的描述或直接用 browse_run_task 提交 steps",
		}
		cg.Task = Task{Name: req.Goal, SessionID: req.SessionID, Options: DefaultOptions()}
		return cg
	}

	// 记录实际起始 URL，保证跨进程加载后 key 一致
	cg.StartURL = startURL
	// 凭据安全：含登录/凭据素材的编译结果绝不写入 playbook；其余也先脱敏再落盘
	if !hasSensitiveMaterial(cg, secrets) {
		clean := sanitizeCompiled(cg, secrets)
		c.mu.Lock()
		c.book[key] = clean
		c.save()
		c.mu.Unlock()
	}
	return cg
}

// loginPageURL 若起始地址已是登录页（路径含 /login）则不再重复拼接。
func loginPageURL(start string) string {
	s := strings.TrimSuffix(strings.TrimSpace(start), "/")
	if strings.HasSuffix(strings.ToLower(s), "/login") || strings.HasSuffix(strings.ToLower(s), "/signin") {
		return s
	}
	return s + "/login"
}

func (c *Compiler) compileByRule(req GoalRequest, intent string, params map[string]string) CompiledGoal {
	startURL := req.URL
	if startURL == "" {
		startURL = params["url"]
	}
	if startURL == "" {
		startURL = "http://localhost/"
	}

	kw := params["keyword"]
	if kw == "" {
		kw = "MacBook"
	}

	var steps []Step
	var expl string
	switch intent {
	case "search":
		steps = []Step{
			{Action: "navigate", URL: startURL},
			{Action: "input", Target: "搜索框", Value: kw},
			{Action: "click", Target: "搜索"},
			{Action: "wait", Target: "搜索结果"},
		}
		expl = fmt.Sprintf("识别为搜索意图 → 拆解为 4 步：打开首页、在搜索框输入「%s」、点击搜索、确认结果出现", kw)
		if params["extract"] == "1" {
			steps = append(steps, Step{Action: "extract"})
			expl += "，并提取价格结果（复合意图）"
		}
	case "search_detail":
		steps = []Step{
			{Action: "navigate", URL: startURL},
			{Action: "input", Target: "搜索框", Value: kw},
			{Action: "click", Target: "搜索"},
			{Action: "wait", Target: "搜索结果"},
			{Action: "click", Target: kw},
		}
		expl = fmt.Sprintf("识别为搜索+打开详情 → 5 步：搜索「%s」后点击结果进入详情", kw)
	case "login":
		user := params["user"]
		pass := params["pass"]
		if v := req.Credentials["user"]; v != "" {
			user = v
		}
		if v := req.Credentials["pass"]; v != "" {
			pass = v
		}
		missing := user == "" || pass == ""
		// 安全：正式产品不再默认填 demo/secret。缺少凭据时生成占位符步骤并明确提示，
		// 由用户本人通过 login 命令保存登录态，或在 goal 里显式提供凭据。
		loginURL := loginPageURL(startURL)
		if missing {
			// 不猜凭据：只打开登录页，把控制权交还给用户本人（手动输入或 login 保存登录态）。
			steps = []Step{{Action: "navigate", URL: loginURL}}
			expl = fmt.Sprintf("识别为登录意图，但未提供凭据 → 仅打开登录页 %s。"+
				"请在本窗口手动登录，或先运行 sight-browse login，或在目标里写明用户名/密码", loginURL)
		} else {
			steps = []Step{
				{Action: "navigate", URL: loginURL},
				{Action: "input", Target: "用户名", Value: user},
				{Action: "input", Target: "密码", Value: pass},
				{Action: "click", Target: "登录按钮"},
				{Action: "wait", Target: "首页"},
			}
			expl = "识别为登录意图 → 5 步：打开登录页、填用户名/密码、提交、确认登录成功"
		}
	case "extract":
		steps = []Step{
			{Action: "navigate", URL: startURL},
			{Action: "extract"},
		}
		expl = "识别为提取意图 → 打开页面并提取精简结构"
	case "open":
		steps = []Step{{Action: "navigate", URL: startURL}}
		expl = "识别为打开意图 → 导航到目标 URL"
	case "click":
		target := params["clickTarget"]
		withURL := strings.TrimSpace(req.URL) != "" || strings.TrimSpace(params["url"]) != ""
		if withURL {
			steps = append(steps, Step{Action: "navigate", URL: startURL})
		}
		steps = append(steps, Step{Action: "click", Target: target})
		expl = fmt.Sprintf("识别为点击意图 → 点击 [%s]", target)
		if withURL {
			expl += "（先打开 " + startURL + "）"
		}
	case "input":
		target, value := params["inputTarget"], params["inputValue"]
		withURL := strings.TrimSpace(req.URL) != "" || strings.TrimSpace(params["url"]) != ""
		if withURL {
			steps = append(steps, Step{Action: "navigate", URL: startURL})
		}
		steps = append(steps, Step{Action: "input", Target: target, Value: value})
		expl = fmt.Sprintf("识别为输入意图 → 在 [%s] 输入内容", target)
		if withURL {
			expl += "（先打开 " + startURL + "）"
		}
	default:
		return CompiledGoal{Goal: req.Goal, Intent: intent, Source: "rule"}
	}

	return CompiledGoal{
		Goal: req.Goal, Intent: intent, Source: "rule", CompileTokens: 0,
		Explanation: expl,
		Task:        Task{Name: req.Goal, SessionID: req.SessionID, Options: DefaultOptions(), Steps: steps},
	}
}
