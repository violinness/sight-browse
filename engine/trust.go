package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// 与 GPT 浏览器 Agent 对齐的信任与合规层。
// 核心原则：身份透明、逐站授权、尊重 robots.txt、节奏克制、遇风控即停。
// 不提供任何反检测、指纹伪造或验证码绕过能力。

const (
	trustProduct = "SightBrowse/1.2 (+authorized-agent)"
	trustUAFlag  = "SightBrowse"
	defaultPace  = 600 // 动作最小间隔（毫秒）
	minPace      = 200 // 不允许设置为更低，避免机器式高频操作
)

// DomainGrant 记录用户对某个域名的授权。
type DomainGrant struct {
	Scope     string `json:"scope"`      // always
	GrantedAt string `json:"granted_at"` // RFC3339
}

// ApprovedAction 记录用户对某域名某类敏感操作的长期批准。
type ApprovedAction struct {
	Domain  string `json:"domain"`
	Keyword string `json:"keyword"`
}

// TrustConfig 持久化在 ~/.sight-browse/trust.json。
type TrustConfig struct {
	Version            int                    `json:"version"`
	UserAgent          string                 `json:"user_agent,omitempty"` // 留空 = 真实 Chromium UA + 诚实产品标识
	MinStepIntervalMS  int                    `json:"min_step_interval_ms"`
	MaxStepsPerTask    int                    `json:"max_steps_per_task"`
	Allow              map[string]DomainGrant `json:"allow"`
	Deny               []string               `json:"deny,omitempty"`
	SkipRobots         map[string]bool        `json:"skip_robots,omitempty"` // 仅限自有系统显式开启
	ApprovalDisabled   bool                   `json:"approval_disabled,omitempty"`
	ApprovalTimeoutSec int                    `json:"approval_timeout_sec,omitempty"`
	ApprovedActions    []ApprovedAction       `json:"approved_actions,omitempty"`
}

// TrustStore 是运行时的信任策略实例。
type TrustStore struct {
	mu        sync.Mutex
	config    TrustConfig
	lastPace  time.Time
	client    *http.Client
	fileMod   time.Time       // trust.json 最近一次加载时的修改时间（用于热加载）
	onceAllow map[string]bool // 本次运行内「仅本次允许」的域名（不持久化，重启后失效）

	robotsMu sync.Mutex
	robots   map[string]robotsCacheEntry // origin -> 已解析的 robots 规则
}

// robotsCacheEntry 缓存一个站点的 robots 规则，避免每次导航都重新抓取。
type robotsCacheEntry struct {
	groups    map[string][]robotsRule
	fetchedAt time.Time
}

const robotsCacheTTL = 5 * time.Minute

var globalTrust = func() *TrustStore {
	t, _ := LoadTrust()
	return t
}()

func trustFile() (string, error) {
	if p := os.Getenv("BF_TRUST_FILE"); p != "" {
		return p, nil
	}
	// 与其它配置一致使用 configDir()，这样 BF_CONFIG_DIR / 测试隔离（configDirOverride）对 trust.json 同样生效。
	dir := configDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "trust.json"), nil
}

func defaultTrustConfig() TrustConfig {
	return TrustConfig{
		Version:            1,
		MinStepIntervalMS:  defaultPace,
		MaxStepsPerTask:    60,
		Allow:              map[string]DomainGrant{},
		SkipRobots:         map[string]bool{},
		ApprovalTimeoutSec: 120,
	}
}

// LoadTrust 读取用户授权配置；不存在时返回默认（逐站授权开启）。
func LoadTrust() (*TrustStore, error) {
	cfg := defaultTrustConfig()
	fileMod := time.Time{}
	if p, err := trustFile(); err == nil {
		if b, readErr := os.ReadFile(p); readErr == nil {
			_ = json.Unmarshal(b, &cfg)
			if st, statErr := os.Stat(p); statErr == nil {
				fileMod = st.ModTime()
			}
		}
	}
	if cfg.Allow == nil {
		cfg.Allow = map[string]DomainGrant{}
	}
	if cfg.SkipRobots == nil {
		cfg.SkipRobots = map[string]bool{}
	}
	if cfg.MinStepIntervalMS < minPace {
		cfg.MinStepIntervalMS = defaultPace
	}
	if cfg.MaxStepsPerTask <= 0 {
		cfg.MaxStepsPerTask = 60
	}
	if cfg.ApprovalTimeoutSec <= 0 {
		cfg.ApprovalTimeoutSec = 120
	}
	return &TrustStore{
		config:    cfg,
		client:    &http.Client{Timeout: 3 * time.Second},
		fileMod:   fileMod,
		onceAllow: map[string]bool{},
	}, nil
}

// AllowOnce 在本次运行内临时放行一个域名（用户点了「仅本次允许」）：
// 不写入 trust.json，重启引擎后失效。
func (t *TrustStore) AllowOnce(domain string) {
	domain = normalizeDomain(domain)
	if domain == "" {
		return
	}
	t.mu.Lock()
	if t.onceAllow == nil {
		t.onceAllow = map[string]bool{}
	}
	t.onceAllow[domain] = true
	t.mu.Unlock()
}

// RemoveOnce 撤销一次「仅本次允许」的临时放行（任务结束时由执行器清理，避免跨任务残留）。
func (t *TrustStore) RemoveOnce(domain string) {
	domain = normalizeDomain(domain)
	if domain == "" {
		return
	}
	t.mu.Lock()
	delete(t.onceAllow, domain)
	t.mu.Unlock()
}

// reloadConfigLocked 从磁盘重新读取 trust.json 并套用默认值。调用方必须持有 t.mu。
// 读取或解析失败时保留当前内存配置（不能因为外部写到一半就重置成默认拒绝所有站点）。
func (t *TrustStore) reloadConfigLocked() bool {
	p, err := trustFile()
	if err != nil {
		return false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	cfg := defaultTrustConfig()
	if err := json.Unmarshal(b, &cfg); err != nil {
		return false
	}
	if cfg.Allow == nil {
		cfg.Allow = map[string]DomainGrant{}
	}
	if cfg.SkipRobots == nil {
		cfg.SkipRobots = map[string]bool{}
	}
	if cfg.MinStepIntervalMS < minPace {
		cfg.MinStepIntervalMS = defaultPace
	}
	if cfg.MaxStepsPerTask <= 0 {
		cfg.MaxStepsPerTask = 60
	}
	if cfg.ApprovalTimeoutSec <= 0 {
		cfg.ApprovalTimeoutSec = 120
	}
	t.config = cfg
	if st, statErr := os.Stat(p); statErr == nil {
		t.fileMod = st.ModTime()
	}
	return true
}

// ReloadIfChanged 在 trust.json 被外部修改（用户在另一个进程里执行 allow/deny）后热加载，
// 让常驻实例无需重启即可生效。
func (t *TrustStore) ReloadIfChanged() bool {
	p, err := trustFile()
	if err != nil {
		return false
	}
	st, err := os.Stat(p)
	if err != nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !st.ModTime().After(t.fileMod) {
		return false
	}
	return t.reloadConfigLocked()
}

// Save 写回配置，权限 0600。
func (t *TrustStore) Save() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	p, err := trustFile()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(t.config, "", "  ")
	if err != nil {
		return err
	}
	// 原子写入：先写同目录临时文件再 rename，避免热加载读到半截 JSON。
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(p, 0600)
	if st, err := os.Stat(p); err == nil {
		t.fileMod = st.ModTime()
	}
	return nil
}

// normalizeDomain 统一域名大小写并去掉端口与首尾点。
func normalizeDomain(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if h, _, err := netSplitHostPort(host); err == nil && h != "" {
		host = h
	}
	return strings.Trim(host, ".")
}

// netSplitHostPort 兼容带端口的 host，不把 IPv6 括号当普通字符。
func netSplitHostPort(host string) (string, string, error) {
	if !strings.Contains(host, ":") {
		return host, "", nil
	}
	if strings.HasPrefix(host, "[") {
		if i := strings.LastIndex(host, "]:"); i > 0 {
			return host[1:i], host[i+2:], nil
		}
		return strings.Trim(host, "[]"), "", nil
	}
	parts := strings.Split(host, ":")
	if len(parts) == 2 {
		return parts[0], parts[1], nil
	}
	return "", "", fmt.Errorf("invalid host")
}

func isLocalDomain(domain string) bool {
	return domain == "localhost" || domain == "127.0.0.1" || domain == "::1" ||
		domain == "0.0.0.0" || strings.HasSuffix(domain, ".localhost")
}

// SetGrant 授权或拒绝或撤销一个域名。
func (t *TrustStore) SetGrant(domain, action string) (string, error) {
	domain = normalizeDomain(domain)
	if domain == "" || strings.ContainsAny(domain, "/ \t\r\n") {
		return "", fmt.Errorf("无效域名: %q", domain)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	switch action {
	case "allow":
		t.config.Allow[domain] = DomainGrant{Scope: "always", GrantedAt: time.Now().Format(time.RFC3339)}
		filtered := t.config.Deny[:0]
		for _, d := range t.config.Deny {
			if normalizeDomain(d) != domain {
				filtered = append(filtered, d)
			}
		}
		t.config.Deny = filtered
	case "deny":
		found := false
		for _, d := range t.config.Deny {
			if normalizeDomain(d) == domain {
				found = true
				break
			}
		}
		if !found {
			t.config.Deny = append(t.config.Deny, domain)
		}
		delete(t.config.Allow, domain)
	case "remove":
		delete(t.config.Allow, domain)
		filtered := t.config.Deny[:0]
		for _, d := range t.config.Deny {
			if normalizeDomain(d) != domain {
				filtered = append(filtered, d)
			}
		}
		t.config.Deny = filtered
	default:
		return "", fmt.Errorf("未知操作: %s", action)
	}
	return domain, nil
}

// AccessDecision 是一次访问决策的结果。
type AccessDecision struct {
	Allowed bool   `json:"allowed"`
	Domain  string `json:"domain"`
	Via     string `json:"via,omitempty"` // local / user_allow / user_once / robots
	Kind    string `json:"kind,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// 访问决策类型：执行器据此决定是否值得向用户弹出窗口内授权页。
const (
	AccessInternal  = "internal"  // about:/data:/chrome 等浏览器内部地址
	AccessNonHTTP   = "non-http"  // 非 http(s) 协议
	AccessLocal     = "local"     // 本机地址，默认允许
	AccessGranted   = "granted"   // 用户已长期授权
	AccessOnce      = "once"      // 本次运行内「仅本次允许」
	AccessUntrusted = "untrusted" // 未授权：可询问用户
	AccessDenied    = "denied"    // 用户明确拒绝：不再询问
	AccessRobots    = "robots"    // robots.txt 不允许：不再询问
)

// QuickCheck 只做「协议 + 逐站授权」的纯内存检查，不发任何网络请求。
// 供 Playwright 导航请求层前置拦截使用（回调里不能做阻塞 IO）。robots.txt 仍由 CheckAccess 在 Navigate 前置处理。
func (t *TrustStore) QuickCheck(rawURL string) AccessDecision {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		// 无 host 的内部导航（about:blank / data: / chrome-extension 等）放通给浏览器自身。
		if strings.HasPrefix(rawURL, "about:") || strings.HasPrefix(rawURL, "data:") || strings.HasPrefix(rawURL, "chrome") {
			return AccessDecision{Allowed: true, Via: "internal", Kind: AccessInternal}
		}
		return AccessDecision{Allowed: false, Kind: AccessUntrusted, Reason: "无效的导航地址: " + rawURL}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return AccessDecision{Allowed: true, Via: "non-http", Kind: AccessNonHTTP}
	}
	domain := normalizeDomain(u.Host)
	if isLocalDomain(domain) {
		return AccessDecision{Allowed: true, Domain: domain, Via: "local", Kind: AccessLocal}
	}
	t.mu.Lock()
	denied := false
	for _, d := range t.config.Deny {
		if normalizeDomain(d) == domain {
			denied = true
			break
		}
	}
	_, granted := t.config.Allow[domain]
	once := t.onceAllow[domain]
	t.mu.Unlock()
	if denied {
		return AccessDecision{Allowed: false, Domain: domain, Kind: AccessDenied,
			Reason: fmt.Sprintf("域名 %s 已被拒绝，导航已拦截", domain)}
	}
	if once {
		return AccessDecision{Allowed: true, Domain: domain, Via: "user_once", Kind: AccessOnce}
	}
	if !granted {
		return AccessDecision{Allowed: false, Domain: domain, Kind: AccessUntrusted,
			Reason: fmt.Sprintf("未授权访问 %s（逐站授权）。确认有权操作后运行: sight-browse allow %s", domain, domain)}
	}
	return AccessDecision{Allowed: true, Domain: domain, Via: "user_allow", Kind: AccessGranted}
}

// CheckAccess 按「逐站授权 → robots.txt」顺序决策是否允许访问该 URL。
func (t *TrustStore) CheckAccess(rawURL string) AccessDecision {
	// 用户可能在另一个进程里刚执行过 allow/deny：先热加载，避免常驻实例一直用旧配置。
	t.ReloadIfChanged()
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return AccessDecision{Allowed: false, Kind: AccessUntrusted, Reason: "无效的 URL: " + rawURL}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return AccessDecision{Allowed: false, Kind: AccessNonHTTP, Reason: "仅支持 http/https 协议"}
	}
	domain := normalizeDomain(u.Host)
	if isLocalDomain(domain) {
		return AccessDecision{Allowed: true, Domain: domain, Via: "local", Kind: AccessLocal}
	}

	t.mu.Lock()
	denied := false
	for _, d := range t.config.Deny {
		if normalizeDomain(d) == domain {
			denied = true
			break
		}
	}
	_, granted := t.config.Allow[domain]
	once := t.onceAllow[domain]
	skipRobots := t.config.SkipRobots[domain]
	t.mu.Unlock()

	if denied {
		return AccessDecision{Allowed: false, Domain: domain, Kind: AccessDenied,
			Reason: fmt.Sprintf("域名 %s 已被拒绝。如需授权请运行: sight-browse allow %s", domain, domain)}
	}
	if !granted && !once {
		return AccessDecision{Allowed: false, Domain: domain, Kind: AccessUntrusted,
			Reason: fmt.Sprintf("未授权访问 %s（逐站授权，与 GPT 浏览器一致）。确认你有权操作后运行: sight-browse allow %s", domain, domain)}
	}
	// 「仅本次允许」同样必须通过 robots.txt 预检（永久授权与一次性授权只区别于是否需要逐任务确认）。
	onceOnly := once && !granted
	allowDecision := func(via string) AccessDecision {
		if onceOnly {
			return AccessDecision{Allowed: true, Domain: domain, Via: "user_once", Kind: AccessOnce}
		}
		return AccessDecision{Allowed: true, Domain: domain, Via: via, Kind: AccessGranted}
	}
	if skipRobots {
		return allowDecision("user_allow")
	}
	ok, detail, err := t.robotsAllowed(u)
	if err != nil {
		// robots.txt 不可达不视为禁止
		return allowDecision("user_allow")
	}
	if !ok {
		return AccessDecision{Allowed: false, Domain: domain, Kind: AccessRobots,
			Reason: fmt.Sprintf("robots.txt 不允许访问 %s (%s)。请遵守站点规则。", u.Path, detail)}
	}
	if onceOnly {
		return allowDecision("")
	}
	return allowDecision("robots")
}

type robotsRule struct {
	allow bool
	path  string
	re    *regexp.Regexp // 由 path 编译而来，支持 robots.txt 的 * 与结尾 $ 通配
}

// compileRobotsPattern 把 robots.txt 的路径模式编译成锚定正则：
// `*` 匹配任意字符序列，结尾 `$` 表示必须匹配到路径末尾（RFC 9309）。
func compileRobotsPattern(path string) *regexp.Regexp {
	anchored := strings.HasSuffix(path, "$")
	if anchored {
		path = strings.TrimSuffix(path, "$")
	}
	parts := strings.Split(path, "*")
	var b strings.Builder
	b.WriteString("^")
	for i, part := range parts {
		if i > 0 {
			b.WriteString(".*")
		}
		b.WriteString(regexp.QuoteMeta(part))
	}
	if anchored {
		b.WriteString("$")
	}
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil
	}
	return re
}

// robotsAllowed 解析并应用 Robots Exclusion Protocol；SightBrowse 专属组优先于 * 组。
func (t *TrustStore) robotsAllowed(u *url.URL) (bool, string, error) {
	groups, err := t.robotsGroups(u)
	if err != nil {
		return true, "", err
	}
	path := u.RequestURI()
	if path == "" {
		path = "/"
	}
	rules, found := groups[strings.ToLower(trustUAFlag)]
	if !found {
		rules = groups["*"]
	}
	bestLen := -1
	allow := true
	matched := ""
	for _, r := range rules {
		if r.re == nil || !r.re.MatchString(path) {
			continue
		}
		// 最长匹配优先；等长时 Allow 优先。
		if len(r.path) > bestLen || (len(r.path) == bestLen && r.allow) {
			bestLen = len(r.path)
			allow = r.allow
			matched = r.path
		}
	}
	return allow, matched, nil
}

// robotsGroups 返回某站点的 robots 规则，按 origin 缓存 robotsCacheTTL 时间。
func (t *TrustStore) robotsGroups(u *url.URL) (map[string][]robotsRule, error) {
	origin := u.Scheme + "://" + u.Host
	t.robotsMu.Lock()
	if e, ok := t.robots[origin]; ok && time.Since(e.fetchedAt) < robotsCacheTTL {
		t.robotsMu.Unlock()
		return e.groups, nil
	}
	t.robotsMu.Unlock()

	groups, err := t.fetchRobots(u)
	if err != nil {
		return nil, err
	}
	t.robotsMu.Lock()
	if t.robots == nil {
		t.robots = map[string]robotsCacheEntry{}
	}
	t.robots[origin] = robotsCacheEntry{groups: groups, fetchedAt: time.Now()}
	t.robotsMu.Unlock()
	return groups, nil
}

// fetchRobots 从网络抓取并解析 robots.txt。
func (t *TrustStore) fetchRobots(u *url.URL) (map[string][]robotsRule, error) {
	robotsURL := fmt.Sprintf("%s://%s/robots.txt", u.Scheme, u.Host)
	req, err := http.NewRequest(http.MethodGet, robotsURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", trustUAFlag)
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return map[string][]robotsRule{}, nil
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("robots status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, err
	}
	return parseRobots(string(body)), nil
}

func parseRobots(text string) map[string][]robotsRule {
	groups := map[string][]robotsRule{}
	current := []string{"*"}
	started := false
	seenRules := false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if i := strings.Index(line, "#"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])
		switch key {
		case "user-agent":
			// 规则之后出现的 User-agent 行开启新的一组，不能把上一组的 agent 继续累积进来。
			if !started || seenRules {
				current = []string{}
				seenRules = false
				started = true
			}
			current = append(current, strings.ToLower(val))
		case "disallow":
			if val == "" {
				continue
			}
			seenRules = true
			for _, agent := range current {
				groups[agent] = append(groups[agent], robotsRule{allow: false, path: val, re: compileRobotsPattern(val)})
			}
		case "allow":
			if val == "" {
				continue
			}
			seenRules = true
			for _, agent := range current {
				groups[agent] = append(groups[agent], robotsRule{allow: true, path: val, re: compileRobotsPattern(val)})
			}
		default:
			// sitemap / crawl-delay 等忽略
		}
	}
	return groups
}

// UserAgent 返回诚实标识后的 UA；不伪造平台或浏览器版本。
func (t *TrustStore) UserAgent(realUA string) string {
	t.mu.Lock()
	custom := t.config.UserAgent
	t.mu.Unlock()
	if custom != "" {
		return custom
	}
	if realUA == "" {
		return trustProduct
	}
	if strings.Contains(realUA, trustUAFlag) {
		return realUA
	}
	return strings.TrimSpace(realUA) + " " + trustProduct
}

// WaitPace 对真实浏览器动作做节奏闸门；单站严格串行，避免机器式高频点击。
func (t *TrustStore) WaitPace() {
	t.mu.Lock()
	interval := time.Duration(t.config.MinStepIntervalMS) * time.Millisecond
	wait := interval - time.Since(t.lastPace)
	if wait > 0 {
		t.lastPace = t.lastPace.Add(interval)
	} else {
		t.lastPace = time.Now()
	}
	t.mu.Unlock()
	if wait > 0 {
		time.Sleep(wait)
	}
}

// MaxSteps 返回单任务步数上限。
func (t *TrustStore) MaxSteps() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.config.MaxStepsPerTask
}

// DetectChallenge 识别验证码 / 风控挑战页；命中即停，绝不尝试绕过。
// 判定刻意保守：只有明确的挑战页信号才命中。
// 单独的「请输入验证码」等表单必填校验文案不算挑战页（否则普通登录表单的错误提示
// 会让引擎误暂停），需同时出现验证挑战的上下文词。
func DetectChallenge(title, body string, status int) string {
	if status == http.StatusForbidden || status == http.StatusTooManyRequests {
		return fmt.Sprintf("站点返回 HTTP %d（风控拦截）", status)
	}
	hay := strings.ToLower(title + " " + body)
	strong := []string{
		"just a moment",
		"attention required",
		"verify you are human",
		"checking your browser",
		"access denied",
		"robot check",
		"i'm not a robot",
		"hcaptcha",
		"人机验证",
		"安全验证",
		"滑动验证",
		"拖动滑块",
	}
	for _, s := range strong {
		if strings.Contains(hay, s) {
			return "检测到人机验证/风控挑战页: " + s
		}
	}
	// 弱信号：「验证码 / captcha / turnstile / recaptcha」字样本身不够
	// （登录页必填校验、页脚 reCAPTCHA 徽标都会出现），必须伴随挑战上下文词。
	if strings.Contains(hay, "验证码") || strings.Contains(hay, "captcha") || strings.Contains(hay, "turnstile") {
		for _, s := range []string{"请完成", "请拖动", "请点击", "滑块", "验证失败", "挑战", "challenge", "verify you are human", "checking your browser"} {
			if strings.Contains(hay, s) {
				return "检测到人机验证/风控挑战页: 验证码"
			}
		}
	}
	return ""
}

// TrustSummary 供 trust 命令与 MCP 只读工具输出。
type TrustSummary struct {
	Policy            string   `json:"policy"`
	UserAgent         string   `json:"user_agent"`
	MinStepIntervalMS int      `json:"min_step_interval_ms"`
	MaxStepsPerTask   int      `json:"max_steps_per_task"`
	AllowedDomains    []string `json:"allowed_domains"`
	DeniedDomains     []string `json:"denied_domains"`
	Note              string   `json:"note"`
}

func (t *TrustStore) Summary() TrustSummary {
	t.mu.Lock()
	defer t.mu.Unlock()
	allowed := make([]string, 0, len(t.config.Allow))
	for d := range t.config.Allow {
		allowed = append(allowed, d)
	}
	ua := t.config.UserAgent
	if ua == "" {
		ua = "(真实 Chromium UA + " + trustProduct + ")"
	}
	return TrustSummary{
		Policy:            "逐站授权 + robots.txt + 动作限速 + 风控即停",
		UserAgent:         ua,
		MinStepIntervalMS: t.config.MinStepIntervalMS,
		MaxStepsPerTask:   t.config.MaxStepsPerTask,
		AllowedDomains:    allowed,
		DeniedDomains:     t.config.Deny,
		Note:              "不提供反检测、指纹伪造或验证码绕过；本地与演示域名默认允许",
	}
}

// ApprovalAllows 检查该域名该敏感操作是否已获长期批准。
func (t *TrustStore) ApprovalAllows(domain, keyword string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.config.ApprovalDisabled {
		return true
	}
	for _, a := range t.config.ApprovedActions {
		if a.Domain == domain && a.Keyword == keyword {
			return true
		}
	}
	return false
}

// AddApprovedAction 记录「本站点始终允许」的决策。
func (t *TrustStore) AddApprovedAction(domain, keyword string) error {
	t.mu.Lock()
	for _, a := range t.config.ApprovedActions {
		if a.Domain == domain && a.Keyword == keyword {
			t.mu.Unlock()
			return nil
		}
	}
	t.config.ApprovedActions = append(t.config.ApprovedActions, ApprovedAction{Domain: domain, Keyword: keyword})
	t.mu.Unlock()
	return t.Save()
}

// ApprovedActions 返回已长期批准的「域名 + 敏感类型」列表（副本）。
func (t *TrustStore) ApprovedActions() []ApprovedAction {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]ApprovedAction, len(t.config.ApprovedActions))
	copy(out, t.config.ApprovedActions)
	return out
}

// RevokeApprovedAction 撤销长期批准：keyword 为空时撤销该域名的全部批准。返回撤销条数。
func (t *TrustStore) RevokeApprovedAction(domain, keyword string) (int, error) {
	domain = normalizeDomain(domain)
	if domain == "" || strings.ContainsAny(domain, "/ \t\r\n") {
		return 0, fmt.Errorf("无效域名: %q", domain)
	}
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	t.mu.Lock()
	kept := t.config.ApprovedActions[:0]
	removed := 0
	for _, a := range t.config.ApprovedActions {
		if normalizeDomain(a.Domain) == domain && (keyword == "" || strings.ToLower(a.Keyword) == keyword) {
			removed++
			continue
		}
		kept = append(kept, a)
	}
	t.config.ApprovedActions = kept
	t.mu.Unlock()
	if removed == 0 {
		return 0, nil
	}
	return removed, t.Save()
}

func (t *TrustStore) ApprovalTimeout() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	sec := t.config.ApprovalTimeoutSec
	if sec <= 0 {
		sec = 120
	}
	return time.Duration(sec) * time.Second
}
