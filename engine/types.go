package main

// Step 是批量任务中的一个原子操作。
// Target 使用"语义"描述（如"搜索框"、"登录按钮"）或稳定的元素引用（如 e12），
// 而不是 CSS 选择器，这样 AI 不需要阅读原始 HTML 也能指定操作对象。
type Step struct {
	Action       string `json:"action"`                  // navigate | input | click | wait | scroll | extract | tabs | tab_open | tab_select | tab_close | tabs_read | tab_group | upload | download | select | press | hover
	URL          string `json:"url,omitempty"`           // navigate / tab_open 使用
	Target       string `json:"target,omitempty"`        // 语义目标，如 "搜索框"；或快照引用，如 e12
	Value        string `json:"value,omitempty"`         // input / select 的值；press 的按键；tab_group 时为组名
	Selector     string `json:"selector,omitempty"`      // 可选：精确选择器（语义定位失败时的兜底）
	Timeout      int    `json:"timeout,omitempty"`       // 毫秒，wait 使用
	Index        int    `json:"index,omitempty"`         // tab_select / tab_close 使用（易随关闭重排）
	TabID        string `json:"tab_id,omitempty"`        // tab_select / tab_close 的稳定标签 ID（t1/t2…），优先于 Index
	File         string `json:"file,omitempty"`          // upload 使用的本地文件路径
	AcceptDialog bool   `json:"accept_dialog,omitempty"` // click 时遇到 confirm/alert 是否接受（默认取消）
}

// Task 是 AI 一次性提交的完整任务。
type Task struct {
	ID        string      `json:"id,omitempty"`
	Name      string      `json:"task"`
	SessionID string      `json:"session_id,omitempty"` // 会话ID，用于跨请求保持页面状态
	Steps     []Step      `json:"steps"`
	Options   TaskOptions `json:"options,omitempty"`
}

// TaskOptions 控制引擎的智能能力开关。
type TaskOptions struct {
	SmartLocate bool `json:"smart_locate"`    // 语义定位（多策略回退）
	CompactDOM  bool `json:"compact_dom"`     // DOM 精简
	Incremental bool `json:"incremental"`     // 增量更新
	AutoRetry   bool `json:"auto_retry"`      // 失败恢复/重试
	Delta       bool `json:"delta,omitempty"` // 交互单步默认只回相对上次观察的元素级增量
}

// DefaultOptions 给出一套适合演示的默认值。
func DefaultOptions() TaskOptions {
	return TaskOptions{SmartLocate: true, CompactDOM: true, Incremental: true, AutoRetry: true}
}

// InteractiveOptions 用于 click / input / navigate 等交互单步：在默认能力上启用增量返回。
func InteractiveOptions() TaskOptions {
	o := DefaultOptions()
	o.Delta = true
	return o
}

// IsZero 判断开关是否都未设置：REST 客户端省略 options 时据此套用默认值，
// 避免默认全关导致行为与 MCP 调用不一致。
func (o TaskOptions) IsZero() bool {
	return !o.SmartLocate && !o.CompactDOM && !o.Incremental && !o.AutoRetry && !o.Delta
}

// Element 是页面中的一个可交互节点（精简后的表示）。
type Element struct {
	ID          string `json:"id"`
	Tag         string `json:"tag"`
	Role        string `json:"role,omitempty"`
	Name        string `json:"name,omitempty"`
	Text        string `json:"text,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Type        string `json:"type,omitempty"`
	Href        string `json:"href,omitempty"`
	Value       string `json:"value,omitempty"`   // 输入框/下拉框当前值
	Checked     *bool  `json:"checked,omitempty"` // checkbox / radio 状态
	Visible     bool   `json:"visible"`
	Enabled     bool   `json:"enabled"`
}

// PageSnapshot 是一次页面快照，compact 模式下只保留交互相关元素。
type PageSnapshot struct {
	URL         string    `json:"url"`
	Title       string    `json:"title"`
	Elements    []Element `json:"elements"`
	RawNodes    int       `json:"raw_nodes"`              // 原始 DOM 节点数（体现精简幅度）
	Changed     bool      `json:"changed"`                // 增量更新：相对上次是否有变化
	CompactJSON string    `json:"compact_json,omitempty"` // 供 AI 消费的精简序列化
}

// LocateInfo 记录语义定位过程，用于展示"用了哪种策略"。
type LocateInfo struct {
	Target    string `json:"target"`
	Strategy  string `json:"strategy"`  // placeholder / aria-label / text / role / fuzzy / selector
	Matched   string `json:"matched"`   // 匹配到的元素描述
	Attempts  int    `json:"attempts"`  // 尝试了几种策略
	Recovered bool   `json:"recovered"` // 是否通过回退恢复
}

// StepResult 是单步执行结果。
type StepResult struct {
	Index   int         `json:"index"`
	Action  string      `json:"action"`
	Target  string      `json:"target,omitempty"`
	OK      bool        `json:"ok"`
	Detail  string      `json:"detail"`
	Locate  *LocateInfo `json:"locate,omitempty"`
	Retries int         `json:"retries"`
	Elapsed int64       `json:"elapsed_ms"`
	Error   string      `json:"error,omitempty"`
}

// Metrics 是对比指标，量化"效果改善"。
type Metrics struct {
	TotalSteps         int     `json:"total_steps"`
	SuccessSteps       int     `json:"success_steps"`
	EngineRounds       int     `json:"engine_rounds"`      // 引擎方式：AI 交互轮次（恒为 1）
	TraditionalRounds  int     `json:"traditional_rounds"` // 传统方式：AI 交互轮次（每步一轮）
	EngineTokens       int     `json:"engine_tokens"`      // 引擎返回给 AI 的 token
	TraditionalTokens  int     `json:"traditional_tokens"` // 传统方式返回给 AI 的 token
	SavedTokens        int     `json:"saved_tokens"`
	SavedPct           float64 `json:"saved_pct"`
	RoundReductionPct  float64 `json:"round_reduction_pct"`
	ElapsedMs          int64   `json:"elapsed_ms"`
	TraditionalEstMs   int64   `json:"traditional_est_ms"`  // 传统方式估算耗时
	IncrementalSkipped int     `json:"incremental_skipped"` // 增量更新跳过的重复返回次数
	RawNodes           int     `json:"raw_nodes"`
	CompactNodes       int     `json:"compact_nodes"`
}

// TrustReport 记录本次执行的合规决策与风控状态。
type TrustReport struct {
	Status  string `json:"status"` // ok | blocked_by_policy | robots_disallow | challenge_detected | step_limit
	Domain  string `json:"domain,omitempty"`
	Message string `json:"message,omitempty"`
}

// TaskResult 是引擎一次执行的完整返回。
type TaskResult struct {
	TaskID  string       `json:"task_id"`
	Name    string       `json:"task"`
	Success bool         `json:"success"`
	Final   PageSnapshot `json:"final"`
	Trace   []StepResult `json:"trace"`
	// Delta 仅在 Options.Delta=true、存在上次观察、同页有变化且增量比完整快照更小时返回；
	// 此时 MCP/CLI 默认只回增量（Final.CompactJSON 仍保留完整快照供 API 消费者使用）。
	Delta     *SnapshotDelta `json:"delta,omitempty"`
	DeltaText string         `json:"delta_text,omitempty"`
	Metrics   Metrics        `json:"metrics"`
	Error     string         `json:"error,omitempty"`
	Trust     *TrustReport   `json:"trust,omitempty"`
}

// Metrics 中的 Traditional* 字段均为本地启发式估算（非真实 LLM 调用），
// 仅用于说明引擎精简 DOM 与一次提交带来的相对差异，不作为性能基准。
