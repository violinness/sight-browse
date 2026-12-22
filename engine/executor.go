package main

import (
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// SessionState 保存一个会话跨请求的状态：当前页面 + 上次 DOM hash。
// 这让 agent 的多轮交互能保持页面位置与登录态。
type SessionState struct {
	page     *Page
	lastHash string
	inputs   map[string]string
}

// Engine 是核心执行引擎。
type Engine struct {
	driver        PageDriver
	mu            sync.Mutex
	execMu        sync.Mutex               // 单可见窗口：同一时刻只允许一个任务驱动浏览器
	sessions      map[string]*SessionState // sessionID -> 状态
	activeSession string                   // 当前底层窗口绑定的会话
}

func NewEngine(d PageDriver) *Engine {
	return &Engine{driver: d, sessions: map[string]*SessionState{}}
}

func (e *Engine) session(id string) *SessionState {
	if id == "" {
		id = "default"
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.sessions[id]
	if !ok {
		s = &SessionState{inputs: map[string]string{}}
		e.sessions[id] = s
	}
	if s.inputs == nil {
		s.inputs = map[string]string{}
	}
	return s
}

// Execute 一次执行完整任务：AI 只提交一次，引擎跑完全部步骤。
func (e *Engine) Execute(task Task) TaskResult {
	start := time.Now()
	startEngine := func() time.Time { return start }

	// 单窗口串行：杜绝并发任务交错操作同一个 Page 与 Session 状态。
	e.execMu.Lock()
	defer e.execMu.Unlock()

	opts := task.Options
	driver := e.driver
	sid := task.SessionID
	if sid == "" {
		sid = "default"
	}
	sess := e.session(sid)
	inputs := sess.inputs
	page := sess.page

	// 会话隔离：切换会话时把可见窗口恢复到该会话自己的页面；
	// 新会话没有页面时，禁止直接在上一个会话的页面上点击/输入。
	if e.activeSession != sid {
		if page != nil && page.URL != "" {
			if dec := globalTrust.CheckAccess(page.URL); dec.Allowed {
				if restored, err := driver.Navigate(page.URL); err == nil {
					page = restored
				}
			} else {
				page = nil
			}
		} else if len(task.Steps) > 0 {
			first := task.Steps[0].Action
			switch first {
			case "navigate", "tab_open", "tabs", "tabs_read", "extract":
			default:
				return TaskResult{
					TaskID: task.ID, Name: task.Name, Success: false,
					Error: fmt.Sprintf("会话 %s 尚无自己的页面，请先执行 navigate 建立页面上下文（不会操作其他会话的页面）", sid),
					Trust: &TrustReport{Status: "session_isolation", Message: "拒绝跨会话操作共享窗口"},
				}
			}
		}
		e.activeSession = sid
	}
	trace := make([]StepResult, 0, len(task.Steps))
	skipped := 0
	succeeded := 0

	trust := globalTrust
	var trustReport *TrustReport
	checkedDomain := ""
	stopTrust := func(status, domain, msg string, sr *StepResult, elapsed int64) {
		trustReport = &TrustReport{Status: status, Domain: domain, Message: msg}
		sr.OK = false
		sr.Error = msg
		sr.Elapsed = elapsed
		trace = append(trace, *sr)
	}

	for i, step := range task.Steps {
		stepStart := time.Now()
		sr := StepResult{Index: i, Action: step.Action, Target: step.Target}
		if i >= trust.MaxSteps() {
			stopTrust("step_limit", "", fmt.Sprintf("单任务最多 %d 步，请拆分任务", trust.MaxSteps()), &sr, time.Since(stepStart).Milliseconds())
			break
		}
		if step.Action == "navigate" {
			dec := trust.CheckAccess(step.URL)
			if !dec.Allowed {
				status := "blocked_by_policy"
				if strings.Contains(dec.Reason, "robots.txt") {
					status = "robots_disallow"
				}
				stopTrust(status, dec.Domain, dec.Reason, &sr, time.Since(stepStart).Milliseconds())
				break
			}
			checkedDomain = dec.Domain
		}
		var err error
		maxAttempts := 1
		if opts.AutoRetry {
			maxAttempts = 2
		}

		for attempt := 1; attempt <= maxAttempts; attempt++ {
			err = e.runStep(driver, step, &page, inputs, &sr)
			if err == nil {
				break
			}
			if attempt < maxAttempts {
				sr.Retries++
				time.Sleep(15 * time.Millisecond) // 模拟重试退避
			}
		}

		sr.OK = err == nil
		if err != nil {
			sr.Error = err.Error()
		} else {
			succeeded++
		}
		sr.Elapsed = time.Since(stepStart).Milliseconds()
		trace = append(trace, sr)
		if err != nil {
			if strings.Contains(err.Error(), "审批") || strings.Contains(err.Error(), "敏感操作") {
				trustReport = &TrustReport{Status: "approval_denied", Message: err.Error()}
			}
			break // 失败即返回，让 AI 决定下一步（断点语义）
		}
		if page != nil {
			if u, parseErr := url.Parse(page.URL); parseErr == nil && u.Host != "" {
				domain := normalizeDomain(u.Host)
				if domain != checkedDomain {
					dec := trust.CheckAccess(page.URL)
					if !dec.Allowed {
						status := "blocked_by_policy"
						if strings.Contains(dec.Reason, "robots.txt") {
							status = "robots_disallow"
						}
						trustReport = &TrustReport{Status: status, Domain: dec.Domain, Message: dec.Reason}
						trace[len(trace)-1].OK = false
						trace[len(trace)-1].Error = dec.Reason
						succeeded--
						break
					}
					checkedDomain = dec.Domain
				}
				if reason := DetectChallenge(page.Title, pageText(page), 0); reason != "" {
					trustReport = &TrustReport{Status: "challenge_detected", Domain: domain,
						Message: reason + "，已暂停；请到可见浏览器窗口人工处理，引擎不自动绕过"}
					trace[len(trace)-1].OK = false
					trace[len(trace)-1].Error = trustReport.Message
					succeeded--
					break
				}
			}
		}
		time.Sleep(12 * time.Millisecond) // 模拟一次真实浏览器操作的耗时
	}

	// 最终快照 + 增量更新
	var snap PageSnapshot
	if page != nil {
		snap = driver.Snapshot(page, opts.CompactDOM)
		sortElements(snap.Elements)
		snap.CompactJSON = mustJSON(struct {
			U string    `json:"u"`
			E []Element `json:"e"`
		}{U: snap.URL, E: snap.Elements})

		h := hashString(snap.CompactJSON)
		e.mu.Lock()
		prev := sess.lastHash
		if opts.Incremental && prev == h && prev != "" {
			snap.Changed = false
			snap.CompactJSON = `{"changed":false,"hint":"页面无重要变化，复用上次结构，不重复返回"}`
			skipped++
		} else {
			snap.Changed = true
			sess.lastHash = h
		}
		e.mu.Unlock()
	}
	// 跨标签页结果不被增量折叠，确保 Agent 一次拿到完整汇总。
	if len(trace) > 0 {
		last := trace[len(trace)-1]
		if last.OK && (last.Action == "tabs" || last.Action == "tabs_read") {
			snap.CompactJSON = last.Detail
			snap.Changed = true
		}
	}

	// 保存页面状态回 session，供 agent 多轮交互复用（登录态、当前位置等）
	e.mu.Lock()
	sess.page = page
	sess.inputs = inputs
	e.mu.Unlock()

	elapsed := time.Since(startEngine()).Milliseconds()
	// 凭据脱敏：Trace、结果文本、最终快照三个出口统一清洗。
	secrets := collectTaskSecrets(task)
	sanitizeTrace(trace, secrets)
	snap.CompactJSON = redact(snap.CompactJSON, secrets)
	snap.URL = redact(snap.URL, secrets)
	snap.Title = redact(snap.Title, secrets)
	for i := range snap.Elements {
		snap.Elements[i].Name = redact(snap.Elements[i].Name, secrets)
		snap.Elements[i].Text = redact(snap.Elements[i].Text, secrets)
		snap.Elements[i].Placeholder = redact(snap.Elements[i].Placeholder, secrets)
		snap.Elements[i].Href = redact(snap.Elements[i].Href, secrets)
	}
	result := TaskResult{
		TaskID:  task.ID,
		Name:    redact(task.Name, secrets),
		Success: succeeded == len(task.Steps) && len(task.Steps) > 0,
		Final:   snap,
		Trace:   trace,
	}
	if trustReport != nil {
		trustReport.Message = redact(trustReport.Message, secrets)
		result.Trust = trustReport
		if !result.Success {
			result.Error = trustReport.Message
		}
	} else {
		result.Trust = &TrustReport{Status: "ok"}
	}
	if !result.Success && result.Error == "" {
		result.Error = "任务未全部完成，详见 trace"
	}

	// 指标统计
	engineTokens := estimateTokens(snap.CompactJSON) + estimateTokens(mustJSON(trace))
	traditionalTokens, traditionalRounds, transcript := simulateTraditional(driver, task)
	traditionalEstMs := int64(len(task.Steps)) * 900 // 每轮约 900ms 的 LLM 决策+往返

	m := Metrics{
		TotalSteps:         len(task.Steps),
		SuccessSteps:       succeeded,
		EngineRounds:       1,
		TraditionalRounds:  traditionalRounds,
		EngineTokens:       engineTokens,
		TraditionalTokens:  traditionalTokens,
		SavedTokens:        traditionalTokens - engineTokens,
		SavedPct:           pct(traditionalTokens-engineTokens, traditionalTokens),
		RoundReductionPct:  pct(traditionalRounds-1, traditionalRounds),
		ElapsedMs:          elapsed,
		TraditionalEstMs:   traditionalEstMs,
		IncrementalSkipped: skipped,
		RawNodes:           snap.RawNodes,
		CompactNodes:       countCompact(snap),
	}
	if m.SavedTokens < 0 {
		m.SavedTokens = 0
	}
	result.Metrics = m
	_ = transcript
	return result
}

// runStep 执行单个步骤。
func (e *Engine) runStep(driver PageDriver, s Step, page **Page, inputs map[string]string, sr *StepResult) error {
	switch s.Action {
	case "navigate":
		p, err := driver.Navigate(s.URL)
		if err != nil {
			return err
		}
		*page = p
		sr.Detail = fmt.Sprintf("已打开 %s", s.URL)

	case "input", "click":
		if *page == nil {
			return fmt.Errorf("%s 之前需要先 navigate", s.Action)
		}
		node, info, err := driver.Find(*page, s.Target, s.Selector, true)
		if info != nil {
			sr.Locate = info
		}
		if err != nil {
			return err
		}
		if s.Action == "input" {
			if err := driver.Input(*page, node, s.Value); err != nil {
				return err
			}
			inputs[normalize(s.Target)] = s.Value
			inputs[s.Target] = s.Value
			if isSensitiveTarget(s.Target) || isSensitiveTarget(s.Selector) {
				sr.Detail = fmt.Sprintf("已在 [%s] 输入 %s（凭据已脱敏）", info.Matched, redacted)
			} else {
				sr.Detail = fmt.Sprintf("已在 [%s] 输入 %q", info.Matched, s.Value)
			}
		} else {
			// 敏感操作人工审批闸门：提交/付款/发消息/删除前必须等人确认。
			domain := ""
			if u, parseErr := url.Parse((*page).URL); parseErr == nil {
				domain = normalizeDomain(u.Host)
			}
			label := s.Target
			if info != nil && info.Matched != "" {
				label = info.Matched
			}
			if kw := SensitiveKeyword(s.Target + " " + label); kw != "" {
				if err := waitForApproval(domain,
					fmt.Sprintf("点击 [%s]（%s）", label, (*page).URL), kw, sr.Index); err != nil {
					return err
				}
			}
			next, err := driver.Click(*page, node, inputs)
			if err != nil {
				return err
			}
			*page = next
			sr.Detail = fmt.Sprintf("已点击 [%s]", info.Matched)
		}

	case "wait":
		if *page == nil {
			return fmt.Errorf("wait 之前需要先 navigate")
		}
		if err := driver.Wait(*page, s.Target); err != nil {
			return err
		}
		sr.Detail = fmt.Sprintf("确认 [%s] 已出现", s.Target)

	case "scroll":
		sr.Detail = "已滚动页面（视口下移）"

	case "extract":
		sr.Detail = "已提取当前页面精简结构"

	case "tabs", "tab_open", "tab_select", "tab_close", "tabs_read", "tab_group":
		td, ok := driver.(TabDriver)
		if !ok {
			return fmt.Errorf("当前驱动不支持多标签页操作")
		}
		switch s.Action {
		case "tabs":
			list, err := td.Tabs()
			if err != nil {
				return err
			}
			sr.Detail = mustJSON(list)
		case "tabs_read":
			snaps, err := td.ReadAllTabs()
			if err != nil {
				return err
			}
			sr.Detail = mustJSON(snaps)
		case "tab_open":
			dec := globalTrust.CheckAccess(s.URL)
			if !dec.Allowed {
				return fmt.Errorf("%s", dec.Reason)
			}
			p, err := td.NewTab(s.URL)
			if err != nil {
				return err
			}
			*page = p
			sr.Detail = fmt.Sprintf("已打开新标签: %s", p.URL)
		case "tab_select":
			p, err := td.SelectTab(s.Index)
			if err != nil {
				return err
			}
			*page = p
			sr.Detail = fmt.Sprintf("已切换到标签 %d: %s", s.Index, p.URL)
		case "tab_close":
			p, err := td.CloseTab(s.Index)
			if err != nil {
				return err
			}
			*page = p
			sr.Detail = fmt.Sprintf("已关闭标签 %d", s.Index)
		case "tab_group":
			if err := td.GroupTabs(s.Value); err != nil {
				return err
			}
			sr.Detail = fmt.Sprintf("已保存标签分组: %s", s.Value)
		}

	case "download", "upload":
		if *page == nil {
			return fmt.Errorf("%s 之前需要先 navigate", s.Action)
		}
		node, info, err := driver.Find(*page, s.Target, s.Selector, true)
		if info != nil {
			sr.Locate = info
		}
		if err != nil {
			return err
		}
		if s.Action == "download" {
			dest, err := driver.Download(*page, node, s.Value)
			if err != nil {
				return err
			}
			sr.Detail = fmt.Sprintf("已下载到: %s", dest)
		} else {
			if err := driver.Upload(*page, node, s.File); err != nil {
				return err
			}
			sr.Detail = fmt.Sprintf("已上传: %s", s.File)
		}

	default:
		return fmt.Errorf("未知 action: %s", s.Action)
	}
	return nil
}

// simulateTraditional 模拟传统方式：AI 每一步都收到当前页面的完整 DOM。
func simulateTraditional(driver PageDriver, task Task) (int, int, []TranscriptEntry) {
	d := &MockDriver{}
	inputs := map[string]string{}
	var page *Page
	total := 0
	entries := make([]TranscriptEntry, 0, len(task.Steps))

	for i, step := range task.Steps {
		// 先让 AI 观察当前页面（navigate 则是打开后的页面）
		if step.Action == "navigate" {
			p, err := d.Navigate(step.URL)
			if err == nil {
				page = p
			}
		}
		if page != nil {
			full := d.Snapshot(page, false) // 完整 DOM，含噪音
			dt := estimateTokens(full.CompactJSON)
			total += dt + 40 // 40 = 每轮附带的 prompt/指令开销
			preview := full.CompactJSON
			if len(preview) > 180 {
				preview = preview[:180] + "…"
			}
			entries = append(entries, TranscriptEntry{
				Round: i + 1, Action: step.Action, DomTokens: dt,
				DomNodes: full.RawNodes, DomPreview: preview,
				FullDOM: full.CompactJSON,
			})
		}

		// 再执行这一步，更新页面状态
		sr := &StepResult{}
		_ = d.runStepForSim(step, &page, inputs, sr)
	}
	return total, len(entries), entries
}

// runStepForSim 是给传统方式模拟用的简化执行（不统计定位信息）。
func (d *MockDriver) runStepForSim(s Step, page **Page, inputs map[string]string, sr *StepResult) error {
	switch s.Action {
	case "navigate":
		p, err := d.Navigate(s.URL)
		if err != nil {
			return err
		}
		*page = p
	case "input", "click":
		if *page == nil {
			return fmt.Errorf("no page")
		}
		node, info, err := d.Find(*page, s.Target, s.Selector, true)
		if err != nil {
			return err
		}
		if s.Action == "input" {
			_ = d.Input(*page, node, s.Value)
			inputs[normalize(s.Target)] = s.Value
			inputs[s.Target] = s.Value
		} else {
			next, err := d.Click(*page, node, inputs)
			if err != nil {
				return err
			}
			*page = next
		}
		sr.Locate = info
	case "wait":
		return d.Wait(*page, s.Target)
	}
	return nil
}

// Compare 生成对比面板所需的完整数据。
func (e *Engine) Compare(task Task) CompareResult {
	res := e.Execute(task)
	var out CompareResult
	out.Task = task
	out.Traditional.Rounds = res.Metrics.TraditionalRounds
	out.Traditional.Tokens = res.Metrics.TraditionalTokens
	out.Traditional.EstMs = res.Metrics.TraditionalEstMs
	_, _, tr := simulateTraditional(&MockDriver{}, task)
	out.Traditional.Transcript = tr
	out.Engine.Rounds = 1
	out.Engine.Tokens = res.Metrics.EngineTokens
	out.Engine.Elapsed = res.Metrics.ElapsedMs
	out.Engine.Result = res

	out.Improvement.TokenSavingPct = res.Metrics.SavedPct
	out.Improvement.RoundReduction = res.Metrics.RoundReductionPct
	if res.Metrics.ElapsedMs > 0 {
		out.Improvement.SpeedupX = float64(res.Metrics.TraditionalEstMs) / float64(res.Metrics.ElapsedMs)
	}
	out.Improvement.Headline = fmt.Sprintf(
		"交互轮次 %d → 1，Token 节省 %.0f%%，页面节点 %d → %d",
		res.Metrics.TraditionalRounds, res.Metrics.SavedPct,
		res.Metrics.RawNodes, res.Metrics.CompactNodes)
	return out
}

// Preset 预设任务，供前端一键演示。
type Preset struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Task Task   `json:"task"`
}

func Presets() []Preset {
	return []Preset{
		{
			ID: "search", Name: "搜索商品",
			Task: Task{Name: "搜索商品", Options: DefaultOptions(), Steps: []Step{
				{Action: "navigate", URL: "https://shop.example.com/"},
				{Action: "input", Target: "搜索框", Value: "MacBook"},
				{Action: "click", Target: "搜索按钮"},
				{Action: "wait", Target: "搜索结果"},
			}},
		},
		{
			ID: "product", Name: "搜索并打开商品详情",
			Task: Task{Name: "打开商品详情", Options: DefaultOptions(), Steps: []Step{
				{Action: "navigate", URL: "https://shop.example.com/"},
				{Action: "input", Target: "搜索框", Value: "MacBook"},
				{Action: "click", Target: "搜索按钮"},
				{Action: "wait", Target: "搜索结果"},
				{Action: "click", Target: "MacBook Air 13寸"},
			}},
		},
		{
			ID: "login", Name: "登录（测试失败恢复）",
			Task: Task{Name: "登录", Options: DefaultOptions(), Steps: []Step{
				{Action: "navigate", URL: "https://shop.example.com/login"},
				{Action: "input", Target: "用户名", Value: "demo"},
				{Action: "input", Target: "密码", Value: "secret"},
				{Action: "click", Target: "登录按钮"},
				{Action: "wait", Target: "首页"},
			}},
		},
	}
}

// pageText 汇总页面上可见文字，用于风控挑战页识别。
func pageText(p *Page) string {
	if p == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(p.Title)
	for _, n := range p.Nodes {
		if n == nil {
			continue
		}
		b.WriteByte(' ')
		b.WriteString(n.Name)
		b.WriteString(n.Text)
		if b.Len() > 4096 {
			break
		}
	}
	return b.String()
}

// 供前端展示用的辅助函数
func joinTargets(steps []Step) string {
	parts := []string{}
	for _, s := range steps {
		if s.Target != "" {
			parts = append(parts, s.Target)
		} else if strings.HasPrefix(s.URL, "http") {
			parts = append(parts, "打开页面")
		} else {
			parts = append(parts, s.Action)
		}
	}
	return strings.Join(parts, " → ")
}
