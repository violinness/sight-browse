package main

import (
	"fmt"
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

// compactSnapshotJSON 用短 key 生成给 AI 消费的精简快照 JSON（与 MockDriver.Snapshot 口径一致）。
func compactSnapshotJSON(url string, el []Element) string {
	ces := make([]compactElement, 0, len(el))
	for _, e := range el {
		ces = append(ces, compactElement{I: e.ID, R: e.Role, N: e.Name, P: e.Placeholder, T: e.Text, V: e.Value, C: e.Checked})
	}
	return mustJSON(struct {
		U string           `json:"u"`
		E []compactElement `json:"e"`
	}{U: url, E: ces})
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
	return fmt.Sprintf("%s [%s] %s%s", prefix, kind, label, extra)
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
	fmt.Fprintf(&b, "\n变化: %s", d.Summary)
	if d.URLChanged && d.PreviousURL != "" {
		fmt.Fprintf(&b, "\n地址变化: %s -> %s", d.PreviousURL, snap.URL)
	}
	if len(d.Added)+len(d.Changed)+len(d.Removed) == 0 && !d.URLChanged {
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
