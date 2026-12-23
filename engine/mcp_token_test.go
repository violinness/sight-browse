package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func mcpResultText(res map[string]interface{}) string {
	content, _ := res["content"].([]map[string]interface{})
	return contentText(content)
}

// 新协议：content 只应是一行摘要，完整快照只出现在 structuredContent 中一次。
func TestMCPNewProtocolSinglePayload(t *testing.T) {
	oldEngine, oldVersion := engine, mcpNegotiatedVersion
	engine = NewEngine(&MockDriver{})
	t.Setenv("BF_MCP_DUAL", "")
	defer func() {
		engine = oldEngine
		mcpNegotiatedVersion = oldVersion
	}()

	mcpInitialize(t, "2025-06-18")
	res := mcpToolCall("browse_run_task", map[string]interface{}{
		"task": "single payload", "session_id": "mcp-single-payload",
		"steps": []interface{}{
			map[string]interface{}{"action": "navigate", "url": "http://localhost/"},
			map[string]interface{}{"action": "wait"},
		},
	})
	text := mcpResultText(res)
	if !strings.Contains(text, "详情见 structuredContent") {
		t.Fatalf("新协议 content 应为简短摘要: %q", text)
	}
	if strings.Contains(text, "精简结果") || strings.Contains(text, `"e":[`) {
		t.Fatalf("新协议 content 不应再重复快照数据: %q", text)
	}
	sc, ok := res["structuredContent"].(map[string]interface{})
	if !ok {
		t.Fatalf("新协议应返回 structuredContent: %+v", res)
	}
	data, _ := sc["data"].(map[string]interface{})
	if data == nil || data["final"] == nil {
		t.Fatalf("structuredContent.data.final 应保留完整快照: %+v", sc)
	}
	if okVal, _ := data["success"].(bool); !okVal {
		t.Fatalf("任务应成功: %+v", data)
	}
	// content 块里不能再出现快照元素（完整数据只在 structuredContent 里出现一次）。
	contentOnly, _ := json.Marshal(res["content"])
	if strings.Contains(string(contentOnly), `\"e\":[[`) || strings.Contains(string(contentOnly), `\"f\":\"i,r`) || strings.Contains(string(contentOnly), "精简结果") {
		t.Fatalf("content 中不应出现快照元素: %s", string(contentOnly))
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// 旧协议：仍只返回完整纯文本，不带 structuredContent。
func TestMCPLegacyProtocolKeepsFullText(t *testing.T) {
	oldEngine, oldVersion := engine, mcpNegotiatedVersion
	engine = NewEngine(&MockDriver{})
	defer func() {
		engine = oldEngine
		mcpNegotiatedVersion = oldVersion
	}()

	mcpInitialize(t, "2024-11-05")
	res := mcpToolCall("browse_run_task", map[string]interface{}{
		"task": "legacy text", "session_id": "mcp-legacy-text",
		"steps": []interface{}{map[string]interface{}{"action": "navigate", "url": "http://localhost/"}},
	})
	if _, has := res["structuredContent"]; has {
		t.Fatal("旧协议不应返回 structuredContent")
	}
	text := mcpResultText(res)
	if !strings.Contains(text, "精简结果") || !strings.Contains(text, `"f":"i,r,n,p,t,v,c"`) {
		t.Fatalf("旧协议应保持完整文本结果: %q", text)
	}
}

// BF_MCP_DUAL=1 时恢复旧的双份输出（完整 content + structuredContent）。
func TestMCPDualPayloadOptIn(t *testing.T) {
	oldEngine, oldVersion := engine, mcpNegotiatedVersion
	engine = NewEngine(&MockDriver{})
	t.Setenv("BF_MCP_DUAL", "1")
	defer func() {
		engine = oldEngine
		mcpNegotiatedVersion = oldVersion
	}()

	mcpInitialize(t, "2025-06-18")
	res := mcpToolCall("browse_run_task", map[string]interface{}{
		"task": "dual payload", "session_id": "mcp-dual-payload",
		"steps": []interface{}{map[string]interface{}{"action": "navigate", "url": "http://localhost/"}},
	})
	if _, ok := res["structuredContent"].(map[string]interface{}); !ok {
		t.Fatalf("应返回 structuredContent: %+v", res)
	}
	text := mcpResultText(res)
	if !strings.Contains(text, "精简结果") {
		t.Fatalf("BF_MCP_DUAL=1 应保留完整文本 content: %q", text)
	}
}

func TestTaskStructuredSlimVsVerbose(t *testing.T) {
	res := TaskResult{
		Success: true,
		Final: PageSnapshot{URL: "http://localhost/", Title: "Home",
			CompactJSON: `{"u":"http://localhost/","e":[{"i":"e1","r":"link","n":"Go"}]}`},
		Metrics: Metrics{TraditionalRounds: 2, TraditionalTokens: 100, EngineTokens: 40, SavedPct: 60},
		Trace: []StepResult{
			{Index: 0, Action: "navigate", Target: "", OK: true, Detail: "已打开 http://localhost/", Retries: 1, Elapsed: 25},
			{Index: 1, Action: "click", Target: "Go", OK: false, Detail: "已尝试点击", Error: "无法定位元素", Elapsed: 9,
				Locate: &LocateInfo{Target: "Go", Strategy: "text", Attempts: 3}},
		},
		Trust: &TrustReport{Status: "ok"},
	}
	slim := taskStructuredDetail(res, false)
	if _, has := slim["trust"]; has {
		t.Fatalf("status=ok 的 trust 应省略以省 token: %+v", slim)
	}
	steps, _ := slim["steps"].([]map[string]interface{})
	if len(steps) != 2 {
		t.Fatalf("steps 数量错误: %+v", steps)
	}
	if _, has := steps[0]["detail"]; has {
		t.Fatalf("成功步骤默认不应带 detail: %+v", steps[0])
	}
	if _, has := steps[0]["elapsed_ms"]; has {
		t.Fatalf("默认不应带 elapsed_ms: %+v", steps[0])
	}
	if _, has := steps[0]["retries"]; has {
		t.Fatalf("默认不应带 retries: %+v", steps[0])
	}
	if steps[1]["detail"] != "已尝试点击" || steps[1]["error"] != "无法定位元素" {
		t.Fatalf("失败步骤应保留 detail/error: %+v", steps[1])
	}
	if _, has := steps[1]["locate"]; has {
		t.Fatalf("默认不应带 locate: %+v", steps[1])
	}

	verb := taskStructuredDetail(res, true)
	vsteps, _ := verb["steps"].([]map[string]interface{})
	if vsteps[0]["detail"] != "已打开 http://localhost/" || vsteps[0]["elapsed_ms"] != int64(25) || vsteps[0]["retries"] != 1 {
		t.Fatalf("verbose 应保留完整轨迹: %+v", vsteps[0])
	}
	if _, has := vsteps[1]["locate"]; !has {
		t.Fatalf("verbose 应保留 locate: %+v", vsteps[1])
	}
}

func TestMCPGoalStructuredResult(t *testing.T) {
	oldEngine, oldVersion := engine, mcpNegotiatedVersion
	engine = NewEngine(&MockDriver{})
	t.Setenv("BF_MCP_DUAL", "")
	defer func() {
		engine = oldEngine
		mcpNegotiatedVersion = oldVersion
	}()

	mcpInitialize(t, "2025-06-18")
	res := mcpToolCall("browse_goal", map[string]interface{}{
		"goal": "打开 http://localhost/", "session_id": "mcp-goal-structured",
	})
	text := mcpResultText(res)
	if strings.Contains(text, "精简结果") || strings.Contains(text, `"e":[`) {
		t.Fatalf("新协议 goal 的 content 不应重复快照: %q", text)
	}
	sc, ok := res["structuredContent"].(map[string]interface{})
	if !ok {
		t.Fatalf("应返回 structuredContent: %+v", res)
	}
	data, ok := sc["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("structuredContent.data 缺失: %+v", sc)
	}
	if _, hasSummary := data["summary"]; hasSummary {
		t.Fatalf("不应再用 summary 包裹整段文本造成重复: %+v", data)
	}
	if data["intent"] == nil || data["source"] == nil || data["final"] == nil {
		t.Fatalf("goal structuredContent 应包含 intent/source/final: %+v", data)
	}
	if data["goal"] != "打开 http://localhost/" {
		t.Fatalf("goal 字段错误: %+v", data["goal"])
	}
}

func TestMCPTaskStatusStructuredSlim(t *testing.T) {
	oldEngine, oldVersion := engine, mcpNegotiatedVersion
	engine = NewEngine(&MockDriver{})
	t.Setenv("BF_MCP_DUAL", "")
	defer func() {
		engine = oldEngine
		mcpNegotiatedVersion = oldVersion
	}()

	id := engine.Submit(Task{Name: "status slim", SessionID: "mcp-status-slim",
		Steps: []Step{{Action: "navigate", URL: "http://localhost/"}}, Options: DefaultOptions()})
	waitTaskStatus(t, engine, id, "done")

	mcpInitialize(t, "2025-06-18")
	res := mcpToolCall("browse_task_status", map[string]interface{}{"task_id": id})
	sc, _ := res["structuredContent"].(map[string]interface{})
	data, _ := sc["data"].(map[string]interface{})
	if data["status"] != "done" {
		t.Fatalf("状态应为 done: %+v", data)
	}
	result, _ := data["result"].(map[string]interface{})
	if result == nil || result["final"] == nil {
		t.Fatalf("应包含精简结果 final: %+v", data)
	}
	blob, _ := json.Marshal(data)
	if strings.Contains(string(blob), "compact_json") || strings.Contains(string(blob), `"elements"`) {
		t.Fatalf("异步状态不应输出 Elements 与 compact_json 重复快照: %s", blob)
	}
	if strings.Contains(mcpResultText(res), "compact_json") {
		t.Fatalf("content 应只有摘要: %q", mcpResultText(res))
	}
}
