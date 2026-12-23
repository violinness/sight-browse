package main

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// 增量快照（元素级 diff）：agent 连续观察同一页面时只回传新增/变化/移除的元素，
// 未变化的部分不重复消耗 token。

// SnapshotDelta 描述两次快照之间元素级的变化。
type SnapshotDelta struct {
	First       bool      `json:"first,omitempty"`       // 首次观察，没有可比较的上一次
	URLChanged  bool      `json:"url_changed,omitempty"` // 页面地址发生变化
	PreviousURL string    `json:"previous_url,omitempty"`
	Added       []Element `json:"added,omitempty"`
	Changed     []Element `json:"changed,omitempty"`
	Removed     []Element `json:"removed,omitempty"`
	Unchanged   int       `json:"unchanged"`
	Total       int       `json:"total"`
	Summary     string    `json:"summary"`
}

func elementKey(e Element) string {
	return e.Role + "|" + e.Tag + "|" + e.Name + "|" + e.Placeholder
}

// elementKeyMap 把元素列表按键索引：同页重复元素（如两个同名"删除"按钮）
// 用出现序号区分，避免 map 键碰撞导致增量统计漏元素。
func elementKeyMap(elements []Element) map[string]Element {
	out := make(map[string]Element, len(elements))
	seen := map[string]int{}
	for _, el := range elements {
		k := elementKey(el)
		seen[k]++
		if n := seen[k]; n > 1 {
			k = fmt.Sprintf("%s#%d", k, n)
		}
		out[k] = el
	}
	return out
}

func elementSig(e Element) string {
	ck := ""
	if e.Checked != nil {
		if *e.Checked {
			ck = "1"
		} else {
			ck = "0"
		}
	}
	return e.Text + "|" + e.Href + "|" + e.Value + "|" + ck
}

// computeDelta 对比上次元素集合与本次快照，产出增量。
// prev 为 nil 表示首次观察，返回 First=true。
func computeDelta(prev map[string]Element, prevURL string, snap PageSnapshot) *SnapshotDelta {
	cur := elementKeyMap(snap.Elements)
	d := &SnapshotDelta{Total: len(snap.Elements), PreviousURL: prevURL}
	if prev == nil {
		d.First = true
		d.Summary = fmt.Sprintf("首次快照，共 %d 个元素", len(snap.Elements))
		return d
	}
	if prevURL != snap.URL {
		d.URLChanged = true
	}
	for k, el := range cur {
		old, ok := prev[k]
		if !ok {
			d.Added = append(d.Added, el)
			continue
		}
		if elementSig(old) != elementSig(el) {
			d.Changed = append(d.Changed, el)
			continue
		}
		d.Unchanged++
	}
	for k, el := range prev {
		if _, ok := cur[k]; !ok {
			d.Removed = append(d.Removed, el)
		}
	}
	sortDeltaElements(d.Added)
	sortDeltaElements(d.Changed)
	sortDeltaElements(d.Removed)
	d.Summary = fmt.Sprintf("元素 %d 个：新增 %d / 变化 %d / 移除 %d / 未变 %d",
		d.Total, len(d.Added), len(d.Changed), len(d.Removed), d.Unchanged)
	return d
}

func sortDeltaElements(es []Element) {
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].Role != es[j].Role {
			return es[i].Role < es[j].Role
		}
		return es[i].Name < es[j].Name
	})
}

// compactLegend 是无键数组快照的字段顺序说明，只在快照顶层出现一次。
const compactLegend = "i,r,n,p,t,v,c"

// snapshotUseTuple 默认使用无键数组编码；BF_SNAPSHOT_FORMAT=object 可回退旧的对象数组格式。
func snapshotUseTuple() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("BF_SNAPSHOT_FORMAT")), "object")
}

// compactSnapshotJSON 生成给 AI 消费的精简快照 JSON（与 MockDriver.Snapshot 口径一致）。
// 默认用无键数组编码：{"u":url,"f":"i,r,n,p,t,v,c","e":[["e1","link","name"],...]}，
// 与对象数组 {"e":[{"i":"e1","r":"link","n":"name"}]} 信息完全一致，但少了重复键名与引号，
// 实测 token 约省 28%。字段顺序见 compactLegend；尾部空字段省略，中间空字段用 "" 占位。
// compactElementRow 把一个元素编码成与 compactLegend 对齐的位置元组。
// 尾部空字段省略，中间空字段用 "" 占位；checked 非空时放在最后。
func compactElementRow(e Element) []interface{} {
	row := []interface{}{e.ID, e.Role}
	vals := []string{e.Name, e.Placeholder, e.Text, e.Value}
	lastStr := 0
	for i, v := range vals {
		if v != "" {
			lastStr = i + 1
		}
	}
	keep := lastStr
	if e.Checked != nil {
		keep = len(vals) // checked 在最后，前面的字符串字段需补齐占位
	}
	for i := 0; i < keep; i++ {
		row = append(row, vals[i])
	}
	if e.Checked != nil {
		row = append(row, *e.Checked)
	}
	return row
}

// compactElementRows 批量编码元素元组。
func compactElementRows(el []Element) [][]interface{} {
	rows := make([][]interface{}, 0, len(el))
	for _, e := range el {
		rows = append(rows, compactElementRow(e))
	}
	return rows
}

func compactSnapshotJSON(url string, el []Element) string {
	if !snapshotUseTuple() {
		ces := make([]compactElement, 0, len(el))
		for _, e := range el {
			ces = append(ces, compactElement{I: e.ID, R: e.Role, N: e.Name, P: e.Placeholder, T: e.Text, V: e.Value, C: e.Checked})
		}
		return mustJSON(struct {
			U string           `json:"u"`
			E []compactElement `json:"e"`
		}{U: url, E: ces})
	}
	return mustJSON(struct {
		U string          `json:"u"`
		F string          `json:"f"`
		E [][]interface{} `json:"e"`
	}{U: url, F: compactLegend, E: compactElementRows(el)})
}

// compactDeltaJSON 生成紧凑增量 JSON（用于与完整快照比大小，决定是否值得切增量）。
func compactDeltaJSON(url string, d *SnapshotDelta) string {
	if d == nil {
		return ""
	}
	if !snapshotUseTuple() {
		return mustJSON(struct {
			U string           `json:"u"`
			A []compactElement `json:"a,omitempty"`
			C []compactElement `json:"c,omitempty"`
			R []compactElement `json:"r,omitempty"`
			N int              `json:"n"`
			T int              `json:"t"`
		}{U: url, A: compactElements(d.Added), C: compactElements(d.Changed),
			R: compactElements(d.Removed), N: d.Unchanged, T: d.Total})
	}
	return mustJSON(struct {
		U string          `json:"u"`
		F string          `json:"f"`
		A [][]interface{} `json:"a,omitempty"`
		C [][]interface{} `json:"c,omitempty"`
		R [][]interface{} `json:"r,omitempty"`
		N int             `json:"n"`
		T int             `json:"t"`
	}{U: url, F: compactLegend, A: compactElementRows(d.Added), C: compactElementRows(d.Changed),
		R: compactElementRows(d.Removed), N: d.Unchanged, T: d.Total})
}

func compactElements(el []Element) []compactElement {
	out := make([]compactElement, 0, len(el))
	for _, e := range el {
		out = append(out, compactElement{I: e.ID, R: e.Role, N: e.Name, P: e.Placeholder, T: e.Text, V: e.Value, C: e.Checked})
	}
	return out
}

// ObserveSnapshotDelta 取当前会话页面快照并相对上一次观察给出元素级增量。
// 与 Execute 共用 execMu，避免与任务执行并发访问页面状态。
func (e *Engine) ObserveSnapshotDelta(id string) (PageSnapshot, *SnapshotDelta, bool) {
	e.execMu.Lock()
	defer e.execMu.Unlock()
	sess := e.session(id)
	if sess.page == nil {
		return PageSnapshot{}, nil, false
	}
	snap := e.driver.Snapshot(sess.page, true)
	sortElements(snap.Elements)
	snap.CompactJSON = compactSnapshotJSON(snap.URL, snap.Elements)

	e.mu.Lock()
	prev := sess.deltaElems
	prevURL := sess.deltaURL
	d := computeDelta(prev, prevURL, snap)
	next := elementKeyMap(snap.Elements)
	sess.deltaElems = next
	sess.deltaURL = snap.URL
	e.mu.Unlock()
	return snap, d, true
}

func deltaElementLine(prefix string, el Element) string {
	kind := el.Role
	if kind == "" {
		kind = el.Tag
	}
	label := el.Name
	if label == "" {
		label = el.Placeholder
	}
	if label == "" {
		label = el.Text
	}
	if len(label) > 60 {
		label = label[:60] + "…"
	}
	extra := ""
	if el.Text != "" && el.Text != label && len(el.Text) <= 80 {
		extra = "（" + el.Text + "）"
	}
	if el.Value != "" && el.Value != label && len(el.Value) <= 40 {
		extra += " 值=" + el.Value
	}
	if el.Checked != nil {
		extra += fmt.Sprintf(" 勾选=%v", *el.Checked)
	}
	ref := ""
	if el.ID != "" {
		ref = " " + el.ID
	}
	return fmt.Sprintf("%s%s [%s] %s%s", prefix, ref, kind, label, extra)
}

// deltaStructured 把元素级增量编码成与完整快照同口径的紧凑结构化数据：
// added/changed/removed 每项都是按 compactLegend 排列的位置元组（含新的 ref），
// 供新协议 structuredContent 直接消费；未变化元素不重复返回。
func deltaStructured(d *SnapshotDelta) map[string]interface{} {
	if d == nil {
		return nil
	}
	m := map[string]interface{}{
		"f": compactLegend, "summary": d.Summary,
		"unchanged": d.Unchanged, "total": d.Total,
	}
	if len(d.Added) > 0 {
		m["added"] = compactElementRows(d.Added)
	}
	if len(d.Changed) > 0 {
		m["changed"] = compactElementRows(d.Changed)
	}
	if len(d.Removed) > 0 {
		m["removed"] = compactElementRows(d.Removed)
	}
	if d.URLChanged {
		m["url_changed"] = true
		if d.PreviousURL != "" {
			m["previous_url"] = d.PreviousURL
		}
	}
	return m
}

// redactDelta 对增量元素里的凭据统一脱敏（与 Final.Elements 的脱敏口径一致）。
func redactDelta(d *SnapshotDelta, secrets []string) {
	if d == nil || len(secrets) == 0 {
		return
	}
	for _, list := range [][]Element{d.Added, d.Changed, d.Removed} {
		for i := range list {
			list[i].Name = redact(list[i].Name, secrets)
			list[i].Text = redact(list[i].Text, secrets)
			list[i].Placeholder = redact(list[i].Placeholder, secrets)
			list[i].Href = redact(list[i].Href, secrets)
			list[i].Value = redact(list[i].Value, secrets)
		}
	}
}

// formatSnapshotDelta 把增量渲染成给 agent 的紧凑文本（没有变化时只有一行）。
func formatSnapshotDelta(snap PageSnapshot, d *SnapshotDelta) string {
	var b strings.Builder
	fmt.Fprintf(&b, "页面: %s", snap.URL)
	if snap.Title != "" {
		fmt.Fprintf(&b, "（%s）", snap.Title)
	}
	if d.First {
		fmt.Fprintf(&b, "\n%s\n完整结构:\n%s", d.Summary, snap.CompactJSON)
		return b.String()
	}
	// 换页后旧引用全部失效，逐条 "+ 元素" 既不能给出新 ref、又比完整快照更贵，直接给新页面完整结构。
	if d.URLChanged {
		fmt.Fprintf(&b, "\n地址变化: %s -> %s\n变化: %s\n新页面完整结构:\n%s",
			d.PreviousURL, snap.URL, d.Summary, snap.CompactJSON)
		return b.String()
	}
	fmt.Fprintf(&b, "\n变化: %s", d.Summary)
	if len(d.Added)+len(d.Changed)+len(d.Removed) == 0 {
		b.WriteString("\n页面无重要变化，复用上次结构，不重复返回")
		return b.String()
	}
	for _, el := range d.Added {
		b.WriteString("\n" + deltaElementLine("+", el))
	}
	for _, el := range d.Changed {
		b.WriteString("\n" + deltaElementLine("~", el))
	}
	for _, el := range d.Removed {
		b.WriteString("\n" + deltaElementLine("-", el))
	}
	return b.String()
}
