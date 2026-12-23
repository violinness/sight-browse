package main

import (
	"strings"
	"testing"
)

// 交互单步（navigate/input/click）默认走增量：
// - 首次/换页/失败/增量更大/传 full=true -> 完整快照；
// - 同页小变化 -> 只回带 ref 的增量，structuredContent 不再携带完整 final；
// - 同页无变化 -> changed:false 提示。
func TestInteractiveActionsReturnDeltaByDefault(t *testing.T) {
	oldEngine, oldVersion := engine, mcpNegotiatedVersion
	engine = NewEngine(&MockDriver{})
	t.Setenv("BF_MCP_DUAL", "")
	defer func() {
		engine = oldEngine
		mcpNegotiatedVersion = oldVersion
	}()

	mcpInitialize(t, "2025-06-18")

	// 1) 首次 navigate：没有上次观察，返回完整快照。
	n := mcpToolCall("browse_navigate", map[string]interface{}{
		"url": "http://localhost/", "session_id": "delta-s",
	})
	ntext := mcpResultText(n)
	if !strings.Contains(ntext, "完成:") {
		t.Fatalf("新协议 content 应为摘要: %q", ntext)
	}
	nsc, _ := n["structuredContent"].(map[string]interface{})
	ndata, _ := nsc["data"].(map[string]interface{})
	if ndata["final"] == nil {
		t.Fatalf("首次 navigate 应返回完整 final: %+v", ndata)
	}

	// 2) 同页输入（只改动 1 个元素）：返回增量，不重复整页快照。
	inp := mcpToolCall("browse_input", map[string]interface{}{
		"target": "搜索框", "value": "MacBook", "session_id": "delta-s",
	})
	isc, _ := inp["structuredContent"].(map[string]interface{})
	idata, _ := isc["data"].(map[string]interface{})
	if idata["final"] != nil {
		t.Fatalf("增量模式不应再携带完整 final: %+v", idata)
	}
	dm, ok := idata["delta"].(map[string]interface{})
	if !ok {
		t.Fatalf("增量模式缺少 delta: %+v", idata)
	}
	if dm["f"] != compactLegend {
		t.Fatalf("delta.f 应为字段图例 %q: %+v", compactLegend, dm)
	}
	changed, _ := dm["changed"].([]interface{})
	if len(changed) != 1 {
		t.Fatalf("应只有 1 个变化元素: %+v", dm)
	}
	row, _ := changed[0].([]interface{})
	if len(row) < 5 || row[0] != "h-search-input" || row[1] != "textbox" || row[4] != "MacBook" {
		t.Fatalf("变化元素元组应带 ref 与最新值: %+v", row)
	}
	if len(idata["steps"].([]interface{})) != 1 {
		t.Fatalf("steps 应保留: %+v", idata)
	}
	// content 摘要包含增量概要，避免只读 content 的客户端一无所知。
	if !strings.Contains(mcpResultText(inp), "变化 1") {
		t.Fatalf("content 摘要应包含增量概要: %q", mcpResultText(inp))
	}

	// 3) full=true 强制完整快照。
	full := mcpToolCall("browse_input", map[string]interface{}{
		"target": "搜索框", "value": "ThinkPad", "session_id": "delta-s", "full": true,
	})
	fsc, _ := full["structuredContent"].(map[string]interface{})
	fdata, _ := fsc["data"].(map[string]interface{})
	if fdata["final"] == nil || fdata["delta"] != nil {
		t.Fatalf("full=true 应返回完整 final 且不带 delta: %+v", fdata)
	}

	// 4) 点击后 URL 变化（进入搜索结果页）：旧 ref 失效，必须返回新页面完整快照。
	click := mcpToolCall("browse_click", map[string]interface{}{
		"target": "搜索", "session_id": "delta-s",
	})
	csc, _ := click["structuredContent"].(map[string]interface{})
	cdata, _ := csc["data"].(map[string]interface{})
	if cdata["final"] == nil || cdata["delta"] != nil {
		t.Fatalf("换页后应返回完整新页面快照: %+v", cdata)
	}
	cfin, _ := cdata["final"].(map[string]interface{})
	if cfin == nil || cfin["f"] != compactLegend {
		t.Fatalf("换页 final 应为精简快照: %+v", cdata["final"])
	}

	// 5) 同页无结构变化：changed:false 提示（且不携带整页元素）。
	hint := mcpToolCall("browse_click", map[string]interface{}{
		"target": "筛选", "session_id": "delta-s",
	})
	hsc, _ := hint["structuredContent"].(map[string]interface{})
	hdata, _ := hsc["data"].(map[string]interface{})
	hfin, _ := hdata["final"].(map[string]interface{})
	if hfin == nil || hfin["changed"] != false {
		t.Fatalf("无变化点击应返回 changed:false 提示: %+v", hdata)
	}
	if hdata["delta"] != nil {
		t.Fatalf("无变化时不应带 delta: %+v", hdata)
	}

	// 6) 旧协议下增量文本包含带 ref 的变化行（模型可据此直接定位新元素）。
	mcpInitialize(t, "2024-11-05")
	legacy := mcpToolCall("browse_input", map[string]interface{}{
		"target": "搜索框", "value": "iPad", "session_id": "delta-s",
	})
	ltext := mcpResultText(legacy)
	if !strings.Contains(ltext, "变化:") || !strings.Contains(ltext, "~ ") || !strings.Contains(ltext, "搜索框") {
		t.Fatalf("旧协议增量文本应包含变化行: %q", ltext)
	}
	if strings.Contains(ltext, "精简结构") || strings.Contains(ltext, `"e":[[`) {
		t.Fatalf("旧协议增量模式不应重复整页快照: %q", ltext)
	}
	if _, has := legacy["structuredContent"]; has {
		t.Fatal("旧协议不应返回 structuredContent")
	}

	// 7) browse_snapshot(delta=true) 的结构化 delta 也用紧凑元组（不带冗长 Element 字段）。
	mcpInitialize(t, "2025-06-18")
	snap := mcpToolCall("browse_snapshot", map[string]interface{}{
		"delta": true, "session_id": "delta-s",
	})
	ssc, _ := snap["structuredContent"].(map[string]interface{})
	sdata, _ := ssc["data"].(map[string]interface{})
	sd, _ := sdata["delta"].(map[string]interface{})
	if sd == nil || sd["f"] != compactLegend || sd["summary"] == nil {
		t.Fatalf("browse_snapshot(delta=true) 应返回紧凑结构化 delta: %+v", sdata)
	}
}

// 验证增量文本带 ref；且只有交互选项才返回 delta，run_task 默认不返回。
func TestInteractiveDeltaFallsBackWhenLarger(t *testing.T) {
	e := NewEngine(&MockDriver{})
	opts := InteractiveOptions()
	// 先建首页状态
	r1 := e.Execute(Task{SessionID: "fb", Options: opts, Steps: []Step{{Action: "navigate", URL: "http://localhost/"}}})
	if !r1.Success || r1.Delta != nil {
		t.Fatalf("首次 navigate 不应有 delta 且应成功: delta=%+v err=%s", r1.Delta, r1.Error)
	}
	// 点击后页面无变化 -> changed:false 提示，delta 为空
	r2 := e.Execute(Task{SessionID: "fb", Options: opts, Steps: []Step{{Action: "click", Target: "购物车"}}})
	if !r2.Success || r2.Delta != nil || !strings.Contains(r2.Final.CompactJSON, `"changed":false`) {
		t.Fatalf("同页无变化应走 changed:false 提示: delta=%+v compact=%s", r2.Delta, r2.Final.CompactJSON)
	}
	// 输入单个元素变化 -> delta 存在且文本含 ref
	r3 := e.Execute(Task{SessionID: "fb", Options: opts, Steps: []Step{{Action: "input", Target: "搜索框", Value: "X"}}})
	if !r3.Success || r3.Delta == nil {
		t.Fatalf("同页小变化应返回 delta: %+v", r3)
	}
	if !strings.Contains(r3.DeltaText, "h-search-input") {
		t.Fatalf("DeltaText 应包含元素 ref: %q", r3.DeltaText)
	}
	// 显式 Delta=false（run_task 等）时不应产生 delta
	r4 := e.Execute(Task{SessionID: "fb", Options: DefaultOptions(), Steps: []Step{{Action: "input", Target: "搜索框", Value: "Y"}}})
	if !r4.Success || r4.Delta != nil {
		t.Fatalf("DefaultOptions 不应返回 delta: %+v", r4.Delta)
	}
}
