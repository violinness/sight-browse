package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// SessionState 保存一个会话跨请求的状态：当前页面 + 上次 DOM hash。
// 这让 agent 的多轮交互能保持页面位置与登录态。
type SessionState struct {
	page       *Page
	lastHash   string
	deltaElems map[string]Element
	deltaURL   string
	inputs     map[string]string
}

// Engine 是核心执行引擎。
type Engine struct {
	driver        PageDriver
	mu            sync.Mutex
	execMu        sync.Mutex               // 单可见窗口：同一时刻只允许一个任务驱动浏览器
	sessions      map[string]*SessionState // sessionID -> 状态
	activeSession string                   // 当前底层窗口绑定的会话

	asyncMu    sync.Mutex
	async      map[string]*AsyncTask
	asyncOrder []string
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

// ObserveSnapshot 在 execMu 保护下读取会话快照。
// Execute 持 execMu 时会替换 sess.page 并驱动浏览器；快照读取必须与它互斥，
// 否则 REST / MCP 的观察请求会与执行中的步骤产生 sess.page 数据竞争。
func (e *Engine) ObserveSnapshot(id string) (PageSnapshot, bool) {
	e.execMu.Lock()
	defer e.execMu.Unlock()
	sess := e.session(id)
	if sess.page == nil {
		return PageSnapshot{}, false
	}
	snap := e.driver.Snapshot(sess.page, true)
	sortElements(snap.Elements)
	snap.CompactJSON = compactSnapshotJSON(snap.URL, snap.Elements)
	// 完整观察也是“模型已看到的结构”，后续交互增量以它为基准。
	e.mu.Lock()
	sess.deltaElems = elementKeyMap(snap.Elements)
	sess.deltaURL = snap.URL
	e.mu.Unlock()
	return snap, true
}

// Execute 一次执行完整任务：AI 只提交一次，引擎跑完全部步骤。
func (e *Engine) Execute(task Task) TaskResult {
	return e.ExecuteContext(context.Background(), task)
}

// ExecuteContext 与 Execute 相同，但支持通过 ctx 取消任务：
// 在排队前、拿到执行锁后、每个步骤开始前以及重试之间检查取消信号。
func (e *Engine) ExecuteContext(ctx context.Context, task Task) TaskResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return TaskResult{TaskID: task.ID, Name: task.Name, Success: false, Error: "任务已取消"}
	}
	start := time.Now()
	startEngine := func() time.Time { return start }

	// 单窗口串行：杜绝并发任务交错操作同一个 Page 与 Session 状态。
	e.execMu.Lock()
	defer e.execMu.Unlock()
	if ctx.Err() != nil {
		return TaskResult{TaskID: task.ID, Name: task.Name, Success: false, Error: "任务已取消"}
	}
	// 后台任务此时才真正开始执行，更新状态与开始时间（排队期间保持 queued）。
	e.markAsyncRunning(task.ID)

	// 任务执行期间开启文档导航守卫（覆盖链接点击/重定向/弹窗），执行结束后恢复。
	agentNavigationActive.Store(true)
	defer agentNavigationActive.Store(false)
	driver := e.driver
	// 导航守卫作用域：快照任务开始前已存在的用户标签页，任务期间新出现/被操作的页面均受控。
	if sc, ok := driver.(agentScopeDriver); ok {
		sc.BeginAgentScope()
		defer sc.EndAgentScope()
	}

	opts := task.Options
	sid := task.SessionID
	if sid == "" {
		sid = "default"
	}
	sess := e.session(sid)
	inputs := sess.inputs
	page := sess.page
	logInfo("任务开始 id=%s session=%s steps=%d", task.ID, sid, len(task.Steps))
	defer func() {
		logInfo("任务结束 id=%s 用时=%s", task.ID, time.Since(start).Round(time.Millisecond))
	}()

	// 支持独立标签页的驱动：每个会话绑定自己的标签页，切会话只切标签，
	// 不重新导航，也不会打断其它会话的页面。
	if taskWantsBinding(task.Steps) {
		if setter, ok := driver.(interface{ SetActiveSession(string) }); ok {
			setter.SetActiveSession(sid)
		}
	}
	tabBound := false
	if std, ok := driver.(SessionTabDriver); ok && len(task.Steps) > 0 && taskNeedsPageTab(task.Steps) {
		if p, err := std.ActivateSessionTab(sid); err == nil && p != nil {
			page = p
			sess.page = p
			tabBound = true
		}
	}

	// 会话隔离（无独立标签页能力时）：切换会话时把可见窗口恢复到该会话自己的页面；
	// 新会话没有页面时，禁止直接在上一个会话的页面上点击/输入。
	if !tabBound && e.activeSession != sid {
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
	}
	e.activeSession = sid
	trace := make([]StepResult, 0, len(task.Steps))
	skipped := 0
	succeeded := 0

	trust := globalTrust
	var trustReport *TrustReport
	checkedDomain := ""
	// 「仅本次允许」仅对当前任务有效：任务结束时撤销本任务内授权过的一次性域名。
	var onceDomains []string
	defer func() {
		for _, d := range onceDomains {
			trust.RemoveOnce(d)
		}
	}()
	askConsent := func(domain, reason string) bool {
		outcome := AskDomainConsent(ctx, domain, reason)
		if outcome == "" {
			return false
		}
		if outcome == consentApprovedOnce {
			onceDomains = append(onceDomains, domain)
		}
		return true
	}
	stopTrust := func(status, domain, msg string, sr *StepResult, elapsed int64) {
		trustReport = &TrustReport{Status: status, Domain: domain, Message: msg}
		sr.OK = false
		sr.Error = msg
		sr.Elapsed = elapsed
		trace = append(trace, *sr)
	}

	canceled := false
	for i, step := range task.Steps {
		if ctx.Err() != nil {
			canceled = true
			break
		}
		stepStart := time.Now()
		sr := StepResult{Index: i, Action: step.Action, Target: step.Target}
		if i >= trust.MaxSteps() {
			stopTrust("step_limit", "", fmt.Sprintf("单任务最多 %d 步，请拆分任务", trust.MaxSteps()), &sr, time.Since(stepStart).Milliseconds())
			break
		}
		if step.Action == "navigate" {
			dec := trust.CheckAccess(step.URL)
			// 未授权域名（非明确拒绝、非 robots 禁止）：在可见窗口内询问用户。
			if !dec.Allowed && dec.Kind == AccessUntrusted {
				if askConsent(dec.Domain, dec.Reason) {
					dec = trust.CheckAccess(step.URL)
				}
			}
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
		consentTries := 0

		for attempt := 1; attempt <= maxAttempts; attempt++ {
			if ctx.Err() != nil {
				err = context.Canceled
				break
			}
			// 每个动作开始前重置对话框策略为“默认取消”，只有 click 的 accept_dialog 会临时改为接受，
			// 避免上一次 click 的策略残留到后续步骤。
			if setter, ok := driver.(interface{ SetDialogPolicy(bool) }); ok {
				setter.SetDialogPolicy(false)
			}
			err = e.runStep(ctx, driver, step, &page, inputs, &sr, opts.SmartLocate, askConsent)
			// 导航守卫可能中止了本步骤触发的跳转（链接点击/重定向/弹窗）：询问用户后重试一次。
			blocked := takeBlockedNavigation(driver)
			if err == nil && blocked != "" {
				dec := trust.CheckAccess(blocked)
				if dec.Kind == AccessUntrusted && consentTries < 2 && askConsent(dec.Domain, dec.Reason) {
					consentTries++
					maxAttempts++
					sr.Retries++
					continue
				}
				err = fmt.Errorf("%s", dec.Reason)
			}
			if err == nil {
				break
			}
			if ctx.Err() != nil {
				err = context.Canceled
				break
			}
			if attempt < maxAttempts {
				sr.Retries++
				time.Sleep(15 * time.Millisecond) // 模拟重试退避
			}
		}
		if ctx.Err() != nil {
			canceled = true
		}

		sr.OK = err == nil
		if err != nil {
			sr.Error = err.Error()
		} else {
			succeeded++
		}
		// 把期间自动处理的 alert/confirm/prompt/beforeunload 告知 Agent，
		// 避免它以为动作真的生效了（例如 confirm 被取消）。
		if dg, ok := driver.(interface{ TakeDialogNote() string }); ok {
			if note := dg.TakeDialogNote(); note != "" {
				if sr.Detail == "" {
					sr.Detail = "对话框: " + note
				} else {
					sr.Detail += "；对话框: " + note
				}
			}
		}
		sr.Elapsed = time.Since(stepStart).Milliseconds()
		trace = append(trace, sr)
		if err != nil {
			if strings.Contains(err.Error(), "审批") || strings.Contains(err.Error(), "敏感操作") {
				trustReport = &TrustReport{Status: "approval_denied", Message: err.Error()}
			}
			break // 失败即返回，让 AI 决定下一步（断点语义）
		}
		if canceled || ctx.Err() != nil {
			canceled = true
			break
		}
		if page != nil {
			if u, parseErr := url.Parse(page.URL); parseErr == nil && u.Host != "" {
				domain := normalizeDomain(u.Host)
				if domain != checkedDomain {
					dec := trust.CheckAccess(page.URL)
					if !dec.Allowed && dec.Kind == AccessUntrusted {
						if askConsent(dec.Domain, dec.Reason) {
							dec = trust.CheckAccess(page.URL)
						}
					}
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
	var deltaOut *SnapshotDelta
	if page != nil {
		snap = driver.Snapshot(page, opts.CompactDOM)
		sortElements(snap.Elements)
		// 短 key 精简序列化（与 /api/snapshot 口径一致）：同一页面 token 约为完整字段名的一半。
		snap.CompactJSON = compactSnapshotJSON(snap.URL, snap.Elements)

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
			if opts.Delta && sess.deltaElems != nil && sess.deltaURL == snap.URL {
				deltaOut = computeDelta(sess.deltaElems, sess.deltaURL, snap)
			}
		}
		// 无论本次是否返回增量，都记录“模型已看到的结构”，供下一次交互比较。
		sess.deltaElems = elementKeyMap(snap.Elements)
		sess.deltaURL = snap.URL
		e.mu.Unlock()
	}
	// 跨标签页结果不被增量折叠，确保 Agent 一次拿到完整汇总。
	if len(trace) > 0 {
		last := trace[len(trace)-1]
		if last.OK && (last.Action == "tabs" || last.Action == "tabs_read") {
			snap.CompactJSON = last.Detail
			snap.Changed = true
			deltaOut = nil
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
	redactDelta(deltaOut, secrets)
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
	if canceled || ctx.Err() != nil {
		result.Success = false
		result.Error = "任务已取消"
	}
	// 只有成功、且紧凑增量确实比完整快照更小时才返回增量；否则保留完整快照。
	// （如换页后旧引用失效、或同页大面积变化时增量反而更贵。）
	if result.Success && deltaOut != nil {
		if dj := compactDeltaJSON(snap.URL, deltaOut); len(dj) < len(snap.CompactJSON) {
			result.Delta = deltaOut
			result.DeltaText = formatSnapshotDelta(snap, deltaOut)
		}
	}

	// 指标统计：传统方式为本地启发式估算（非真实 LLM 调用），仅用于说明相对差异。
	engineTokens := estimateTokens(snap.CompactJSON) + estimateTokens(mustJSON(trace))
	traditionalTokens, traditionalRounds := simulateTraditional(task)
	traditionalEstMs := int64(len(task.Steps)) * 900 // 每轮约 900ms 的 LLM 决策+往返（估算）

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
	return result
}

// agentScopeDriver 支持在任务开始/结束时划定导航守卫作用域（哪些标签页算用户页）。
type agentScopeDriver interface {
	BeginAgentScope()
	EndAgentScope()
}

// takeBlockedNavigation 取出并清除最近一次被导航守卫中止的地址；驱动不支持时返回空串。
func takeBlockedNavigation(driver PageDriver) string {
	if bd, ok := driver.(interface{ TakeBlockedNavigation() string }); ok {
		return bd.TakeBlockedNavigation()
	}
	return ""
}

// runStep 执行单个步骤。ctx 供审批/授权等待响应取消；askConsent 用于按需询问域名授权。
func (e *Engine) runStep(ctx context.Context, driver PageDriver, s Step, page **Page, inputs map[string]string, sr *StepResult, smart bool, askConsent func(domain, reason string) bool) error {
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
		node, info, err := driver.Find(*page, s.Target, s.Selector, smart)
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
				if err := waitForApproval(ctx, domain,
					fmt.Sprintf("点击 [%s]（%s）", label, (*page).URL), kw, sr.Index); err != nil {
					return err
				}
			}
			// 对话框策略：默认取消（最安全），步骤可显式要求接受。
			if setter, ok := driver.(interface{ SetDialogPolicy(bool) }); ok {
				setter.SetDialogPolicy(s.AcceptDialog)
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

	case "select":
		if *page == nil {
			return fmt.Errorf("select 之前需要先 navigate")
		}
		node, info, err := driver.Find(*page, s.Target, s.Selector, smart)
		if info != nil {
			sr.Locate = info
		}
		if err != nil {
			return err
		}
		if err := driver.Select(*page, node, s.Value); err != nil {
			return err
		}
		sr.Detail = fmt.Sprintf("已在 [%s] 选择 %q", info.Matched, s.Value)

	case "press":
		if *page == nil {
			return fmt.Errorf("press 之前需要先 navigate")
		}
		var node *Node
		if strings.TrimSpace(s.Target) != "" {
			n, info, err := driver.Find(*page, s.Target, s.Selector, smart)
			if info != nil {
				sr.Locate = info
			}
			if err != nil {
				return err
			}
			node = n
		}
		if err := driver.Press(*page, node, s.Value); err != nil {
			return err
		}
		sr.Detail = fmt.Sprintf("已按下按键 %s", s.Value)

	case "hover":
		if *page == nil {
			return fmt.Errorf("hover 之前需要先 navigate")
		}
		node, info, err := driver.Find(*page, s.Target, s.Selector, smart)
		if info != nil {
			sr.Locate = info
		}
		if err != nil {
			return err
		}
		if err := driver.Hover(*page, node); err != nil {
			return err
		}
		sr.Detail = fmt.Sprintf("已悬停 [%s]", info.Matched)

	case "scroll":
		if *page == nil {
			return fmt.Errorf("scroll 之前需要先 navigate")
		}
		if err := driver.Scroll(*page, s.Target); err != nil {
			return err
		}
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
			if strings.TrimSpace(s.URL) == "" {
				return fmt.Errorf("tab_open 需要 url（不支持创建空白标签页）")
			}
			dec := globalTrust.CheckAccess(s.URL)
			if !dec.Allowed && dec.Kind == AccessUntrusted {
				if askConsent != nil && askConsent(dec.Domain, dec.Reason) {
					dec = globalTrust.CheckAccess(s.URL)
				}
			}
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
			idx, err := resolveTabIndex(td, s)
			if err != nil {
				return err
			}
			p, err := td.SelectTab(idx)
			if err != nil {
				return err
			}
			*page = p
			sr.Detail = fmt.Sprintf("已切换到标签 %d: %s", idx, p.URL)
		case "tab_close":
			idx, err := resolveTabIndex(td, s)
			if err != nil {
				return err
			}
			var closed TabInfo
			if before, lerr := td.Tabs(); lerr == nil {
				for _, t := range before {
					if t.Index == idx {
						closed = t
						break
					}
				}
			}
			p, err := td.CloseTab(idx)
			if err != nil {
				return err
			}
			*page = p
			remaining := ""
			if after, lerr := td.Tabs(); lerr == nil {
				remaining = tabListLine(after)
			}
			sr.Detail = fmt.Sprintf("已关闭标签 #%d [%s] %s；剩余标签: %s（索引已重排，后续请先重新 tabs 或用稳定 id）",
				idx, closed.ID, firstNonEmpty(closed.URL, "about:blank"), remaining)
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
		node, info, err := driver.Find(*page, s.Target, s.Selector, smart)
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
			if err := driver.Upload(*page, node, s.Selector, s.File); err != nil {
				return err
			}
			sr.Detail = fmt.Sprintf("已上传: %s", s.File)
		}

	default:
		return fmt.Errorf("未知 action: %s", s.Action)
	}
	return nil
}

// simulateTraditional 估算传统方式下 AI 每步接收完整 DOM 的 token 开销。
// 注意：这是本地启发式估算（MockDriver 模拟 DOM + 字符口径 token 估算），
// 不是真实 LLM 调用，也不产生网络往返耗时；仅用于说明相对差异，不能当作基准测试。
func simulateTraditional(task Task) (totalTokens, rounds int) {
	d := &MockDriver{}
	inputs := map[string]string{}
	var page *Page

	for i, step := range task.Steps {
		// 先让 AI 观察当前页面（navigate 则是打开后的页面）
		if step.Action == "navigate" {
			p, err := d.Navigate(step.URL)
			if err == nil {
				page = p
			}
		}
		if page != nil {
			full := d.Snapshot(page, false)                      // 完整 DOM，含噪音
			totalTokens += estimateTokens(full.CompactJSON) + 40 // 40 = 每轮附带的 prompt/指令开销
			rounds = i + 1
		}

		// 再执行这一步，更新页面状态
		sr := &StepResult{}
		_ = d.runStepForSim(step, &page, inputs, sr)
	}
	return totalTokens, rounds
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
		if *page == nil {
			return fmt.Errorf("no page")
		}
		return d.Wait(*page, s.Target)
	}
	return nil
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
