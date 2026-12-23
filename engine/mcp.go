package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// cmdMCP 启动 stdio MCP server。Claude/Cursor 等 Agent 通过它调用浏览器。
func cmdMCP() {
	// MCP 走 stdio 管道，不需要终端窗口；若系统给它分配了独占控制台则脱离。
	detachOwnConsole(false)
	// 有常驻实例就复用（工具调用会被转发过去），没有就先拉起 serve：
	// 多个 MCP 进程各自启动浏览器会抢占同一个 profile 目录而失败。
	if os.Getenv("BF_MODE") != "model" && !agentEnsureServe() {
		engine = newEngine()
	}
	printUsageNotice()
	fmt.Fprintln(os.Stderr, "sight-browse MCP server 已启动（stdio）")

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1024*1024), 8*1024*1024)
	writer := bufio.NewWriter(os.Stdout)
	defer writer.Flush()

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req mcpRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			mcpWrite(writer, mcpResponse{JSONRPC: "2.0", ID: req.ID,
				Error: &mcpError{Code: -32700, Message: "parse error"}})
			continue
		}
		resp := handleMCP(req)
		if req.ID == nil {
			continue // 通知（notification）按 JSON-RPC 规范不应有响应
		}
		mcpWrite(writer, resp)
	}
}

func mcpWrite(w *bufio.Writer, resp mcpResponse) {
	b, _ := json.Marshal(resp)
	w.Write(b)
	w.WriteByte('\n')
	w.Flush()
}

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type mcpResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      interface{} `json:"id"`
	Result  interface{} `json:"result,omitempty"`
	Error   *mcpError   `json:"error,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ---- MCP 工具定义 ----

type mcpTool struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	InputSchema interface{} `json:"inputSchema"`
}

var mcpTools = []mcpTool{
	{
		Name:        "browse_goal",
		Description: "【最省token，推荐】用一句自然语言描述目标，引擎自动翻译成步骤并批量执行。支持搜索、登录、打开详情、提取信息等。例：'搜索 MacBook 并列出价格'、'登录，用户名 demo 密码 secret'。相同目标第二次会命中操作记忆，零编译token。只需传 goal，不用写 steps。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"goal":       map[string]interface{}{"type": "string", "description": "自然语言目标，如 搜索 MacBook 并列出价格"},
				"url":        map[string]interface{}{"type": "string", "description": "可选：起始URL，默认内置演示站"},
				"session_id": map[string]interface{}{"type": "string", "description": "会话ID"},
			},
			"required": []string{"goal"},
		},
	},
	{
		Name:        "browse_run_task",
		Description: "一次提交多步骤浏览器任务，引擎批量执行后返回精简结果。支持 navigate/input/click/wait/scroll/extract。AI 一次调用完成整套操作，显著降低 token 消耗。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"task": map[string]interface{}{"type": "string", "description": "任务名称"},
				"steps": map[string]interface{}{
					"type": "array", "description": "操作步骤",
					"items": map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"action":        map[string]interface{}{"type": "string", "enum": []string{"navigate", "input", "click", "wait", "scroll", "extract", "tabs", "tab_open", "tab_select", "tab_close", "tabs_read", "tab_group", "download", "upload", "select", "press", "hover"}},
							"url":           map[string]interface{}{"type": "string", "description": "navigate / tab_open 的目标 URL"},
							"target":        map[string]interface{}{"type": "string", "description": "语义目标（如 搜索框 / 登录按钮），或上一次快照里的元素引用（如 e12）"},
							"value":         map[string]interface{}{"type": "string", "description": "input / select 的值；press 时为按键（如 Enter）；download 时为保存目录"},
							"file":          map[string]interface{}{"type": "string", "description": "upload 时的本地文件路径"},
							"index":         map[string]interface{}{"type": "integer", "description": "tab_select / tab_close 的标签索引"},
							"accept_dialog": map[string]interface{}{"type": "boolean", "description": "click 时遇到 confirm/alert 是否接受（默认取消，避免误删/误付款）"},
						},
						"required": []string{"action"},
					},
				},
				"session_id": map[string]interface{}{"type": "string", "description": "会话ID，跨调用保持页面与登录态"},
				"async":      map[string]interface{}{"type": "boolean", "description": "true 时立即返回 task_id，任务在后台排队执行，用 browse_task_status 查询结果"},
			},
			"required": []string{"task", "steps"},
		},
	},
	{
		Name:        "browse_navigate",
		Description: "打开一个 URL 并返回精简页面结构。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"url":        map[string]interface{}{"type": "string"},
				"session_id": map[string]interface{}{"type": "string"},
			},
			"required": []string{"url"},
		},
	},
	{
		Name:        "browse_snapshot",
		Description: "返回当前页面的精简语义结构（只含交互元素与地标，低 token）。每个元素带稳定引用 i（如 e12），后续 click/input 可直接把 target 传成该引用。传 delta=true 时只返回相对上次快照的元素级变化（新增/变化/移除），进一步省 token。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"session_id": map[string]interface{}{"type": "string"},
				"delta":      map[string]interface{}{"type": "boolean", "description": "只返回相对上次快照的变化（增量快照）"},
			},
		},
	},
	{
		Name:        "browse_screenshot",
		Description: "对当前浏览器页面截图并直接返回图片（软件内置截图，不依赖桌面截屏；窗口被遮挡/最小化也能拍，浏览器没打开时会自动拉起窗口）。当需要看页面实际长相、布局、弹窗、图表、验证码，或 DOM 定位失败需要视觉确认时调用。返回内容包含图片（PNG/JPEG）与尺寸信息；可选 path 同时保存本地文件。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"full_page":  map[string]interface{}{"type": "boolean", "description": "截整页（含滚动区域）；默认只截当前视口"},
				"selector":   map[string]interface{}{"type": "string", "description": "可选：只截某个 CSS 选择器对应的元素"},
				"format":     map[string]interface{}{"type": "string", "enum": []string{"png", "jpeg"}, "description": "图片格式，默认 png"},
				"quality":    map[string]interface{}{"type": "integer", "description": "jpeg 质量 1-100，默认 80"},
				"path":       map[string]interface{}{"type": "string", "description": "可选：同时保存到本地的文件路径（如 /tmp/page.png）"},
				"mark":       map[string]interface{}{"type": "boolean", "description": "在截图上叠加元素编号（与快照里的 ref 一致），方便多模态模型把图上的编号对应到可点击元素"},
				"session_id": map[string]interface{}{"type": "string"},
			},
		},
	},
	{
		Name:        "browse_click",
		Description: "按语义名称或快照引用点击按钮/链接。target 可以是元素名称（如 登录），也可以是快照里的引用（如 e12）。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"target":     map[string]interface{}{"type": "string", "description": "元素名称（如 登录）或快照引用（如 e12）"},
				"session_id": map[string]interface{}{"type": "string"},
			},
			"required": []string{"target"},
		},
	},
	{
		Name:        "browse_input",
		Description: "按语义名称或 placeholder 向输入框填值。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"target":     map[string]interface{}{"type": "string", "description": "输入框名称或 placeholder"},
				"value":      map[string]interface{}{"type": "string"},
				"session_id": map[string]interface{}{"type": "string"},
			},
			"required": []string{"target", "value"},
		},
	},
	{
		Name:        "browse_login_status",
		Description: "查询当前使用的登录态 profile 及其是否已保存登录态。操作需要登录的站点前可先调用。",
		InputSchema: map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		},
	},
	{
		Name:        "browse_trust_status",
		Description: "只读查询信任与合规策略（逐站授权列表、限速、robots 规则说明）。遇到未授权域名时请把提示转达给用户，由用户本人运行 sight-browse allow <域名>，Agent 不可自行授权。",
		InputSchema: map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		},
	},
	{
		Name:        "browse_tabs",
		Description: "管理可见浏览器窗口中的标签页：list 列出、open 新开、select 切换、close 关闭、group 逻辑分组。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op":    map[string]interface{}{"type": "string", "enum": []string{"list", "open", "select", "close", "group"}},
				"url":   map[string]interface{}{"type": "string", "description": "open 时的目标 URL"},
				"index": map[string]interface{}{"type": "integer", "description": "select / close 时的标签索引"},
				"group": map[string]interface{}{"type": "string", "description": "group 时的分组名称"},
			},
			"required": []string{"op"},
		},
	},
	{
		Name:        "browse_tabs_read",
		Description: "一次读取所有已打开标签页的精简内容并汇总（对标 ChatGPT 的 @chrome 跨页读取），只需一次调用、低 token。",
		InputSchema: map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		},
	},
	{
		Name:        "browse_file",
		Description: "下载当前页面文件到本机（默认 ~/Downloads）或把本地文件上传到页面文件输入框。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op":       map[string]interface{}{"type": "string", "enum": []string{"download", "upload"}},
				"target":   map[string]interface{}{"type": "string", "description": "触发下载或上传输入框的语义名称"},
				"dir":      map[string]interface{}{"type": "string", "description": "download 的保存目录"},
				"file":     map[string]interface{}{"type": "string", "description": "upload 的本地文件路径"},
				"selector": map[string]interface{}{"type": "string", "description": "upload 的可选 CSS selector（页面有多个上传框时用于精确定位，如 input#releases-upload）"},
			},
			"required": []string{"op", "target"},
		},
	},
	{
		Name:        "browse_network",
		Description: "读取浏览器捕获的网络响应（XHR/fetch/document 的 URL、状态码和 JSON/文本正文），直接拿到页面背后的 API 数据，比从 DOM 抓取更准更省 token；op=clear 清空缓冲。结果按最新在前返回。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"op":     map[string]interface{}{"type": "string", "enum": []string{"list", "clear"}, "description": "默认 list"},
				"filter": map[string]interface{}{"type": "string", "description": "可选：URL 子串过滤，如 /api/orders"},
				"limit":  map[string]interface{}{"type": "integer", "description": "最多返回条数，默认 50，上限 100"},
			},
		},
	},
	{
		Name:        "browse_task_status",
		Description: "查询后台任务（browse_run_task 传 async=true 时的返回）的状态与结果：queued / running / cancelling / done / failed / cancelled。不传 task_id 时列出最近 50 个任务。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"task_id": map[string]interface{}{"type": "string", "description": "可选：只看某个任务"},
			},
		},
	},
	{
		Name:        "browse_task_cancel",
		Description: "取消一个后台任务（browse_run_task 传 async=true 提交的任务）。排队中的任务会立即取消，执行中的任务在当前步骤结束后停止；用 browse_task_status 确认最终状态。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"task_id": map[string]interface{}{"type": "string", "description": "要取消的任务 ID"},
			},
			"required": []string{"task_id"},
		},
	},
}

// MCP 协议版本协商：只有客户端与服务器都支持 2025-06-18+ 时才返回 structuredContent，
// 老客户端（2024-11-05）继续只拿 content，避免严格校验的客户端报错。
const (
	mcpVersionLegacy     = "2024-11-05"
	mcpVersionStructured = "2025-06-18"

	codeInvalidArgument  = "INVALID_ARGUMENT"
	codeUnknownTool      = "UNKNOWN_TOOL"
	codeTaskNotFound     = "TASK_NOT_FOUND"
	codeNoPage           = "NO_PAGE"
	codeBrowserUnavail   = "BROWSER_UNAVAILABLE"
	codeDomainNotAllowed = "DOMAIN_NOT_ALLOWED"
	codeRobotsDisallowed = "ROBOTS_DISALLOWED"
	codeElementNotFound  = "ELEMENT_NOT_FOUND"
	codeTimeout          = "TIMEOUT"
	codeSessionIsolation = "SESSION_ISOLATION"
	codeTaskCancelled    = "TASK_CANCELLED"
	codeStateError       = "STATE_ERROR"
	codeToolError        = "TOOL_ERROR"
)

var mcpSupportedVersions = []string{mcpVersionStructured, "2025-03-26", mcpVersionLegacy}

// mcpNegotiatedVersion 是本次连接的协议版本（stdio 服务一个进程对应一个客户端）。
var mcpNegotiatedVersion = mcpVersionLegacy

func negotiateMCPVersion(requested string) string {
	requested = strings.TrimSpace(requested)
	for _, v := range mcpSupportedVersions {
		if v == requested {
			return v
		}
	}
	// 客户端版本未知（过旧或过新）：回退最保守版本。
	return mcpVersionLegacy
}

func mcpStructuredEnabled() bool {
	return mcpNegotiatedVersion >= mcpVersionStructured
}

func mcpSuccess(tool string, data interface{}) map[string]interface{} {
	if data == nil {
		data = map[string]interface{}{}
	}
	return map[string]interface{}{"ok": true, "tool": tool, "data": data}
}

func mcpFailure(tool, code, message string) map[string]interface{} {
	if code == "" {
		code = codeToolError
	}
	return map[string]interface{}{
		"ok": false, "tool": tool,
		"error": map[string]interface{}{"code": code, "message": message},
	}
}

// mcpOutcome 是工具本地执行结果：text 给传统文本 content，data/code 给 structuredContent。
type mcpOutcome struct {
	text  string
	isErr bool
	code  string
	data  interface{}
}

func outcomeOK(text string, data interface{}) mcpOutcome { return mcpOutcome{text: text, data: data} }

func outcomeErr(code, text string) mcpOutcome {
	if code == "" {
		code = codeToolError
	}
	return mcpOutcome{text: text, isErr: true, code: code}
}

func contentText(content []map[string]interface{}) string {
	for _, c := range content {
		if t, ok := c["text"].(string); ok && t != "" {
			return t
		}
	}
	return "工具执行失败"
}

func handleMCP(req mcpRequest) mcpResponse {
	base := mcpResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		mcpNegotiatedVersion = negotiateMCPVersion(p.ProtocolVersion)
		base.Result = map[string]interface{}{
			"protocolVersion": mcpNegotiatedVersion,
			"capabilities":    map[string]interface{}{"tools": map[string]interface{}{}},
			"serverInfo":      map[string]interface{}{"name": "sight-browse", "version": appVersion},
		}
	case "notifications/initialized":
		// 无 id 通知，不返回响应（调用方会忽略）
		base.Result = map[string]interface{}{}
	case "tools/list":
		base.Result = map[string]interface{}{"tools": mcpTools}
	case "tools/call":
		var p struct {
			Name      string                 `json:"name"`
			Arguments map[string]interface{} `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		// 若本机已有常驻桌面实例，把工具调用转发过去，复用用户眼前的同一个窗口与会话，
		// 避免 MCP 进程再启动第二个浏览器实例（同一个持久化 profile 会被锁住而失败）。
		content, structured, isErr, ok := proxyToolCallToServe(p.Name, p.Arguments)
		if !ok {
			if engine == nil {
				msg := "常驻服务不可用，请重新启动 sight-browse（desktop 或 serve）后重试"
				content = []map[string]interface{}{{"type": "text", "text": msg}}
				structured = mcpFailure(p.Name, "SERVICE_UNAVAILABLE", msg)
				isErr = true
			} else {
				content, structured, isErr = handleMCPToolCall(p.Name, p.Arguments)
			}
		}
		result := map[string]interface{}{
			"content": content,
			"isError": isErr,
		}
		if mcpStructuredEnabled() {
			if structured == nil {
				msg := contentText(content)
				if isErr {
					structured = mcpFailure(p.Name, codeToolError, msg)
				} else {
					structured = mcpSuccess(p.Name, map[string]interface{}{"text": msg})
				}
			}
			result["structuredContent"] = structured
		}
		base.Result = result
	default:
		base.Error = &mcpError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return base
}

func handleMCPToolCall(name string, args map[string]interface{}) ([]map[string]interface{}, map[string]interface{}, bool) {
	if name == "browse_screenshot" {
		content, meta, isErr, code := executeMCPScreenshotMeta(args)
		if isErr {
			msg := contentText(content)
			return content, normalizeStructured(mcpFailure(name, code, msg)), true
		}
		return content, normalizeStructured(mcpSuccess(name, meta)), false
	}
	out := executeMCPTool(name, args)
	if out.isErr {
		if out.text == "" {
			out.text = "工具执行失败"
		}
		return []map[string]interface{}{{"type": "text", "text": out.text}}, normalizeStructured(mcpFailure(name, out.code, out.text)), true
	}
	return []map[string]interface{}{{"type": "text", "text": out.text}}, normalizeStructured(mcpSuccess(name, out.data)), false
}

// normalizeStructured 把结构化结果经 JSON 往返归一成纯 JSON 类型（map/[]interface{}/float64），
// 避免直接持有 Go 结构体（如 AsyncTask 或自定义类型）导致某些客户端/测试类型不一致。
func normalizeStructured(m map[string]interface{}) map[string]interface{} {
	b, err := json.Marshal(m)
	if err != nil {
		return map[string]interface{}{"ok": false, "error": map[string]interface{}{"code": codeToolError, "message": err.Error()}}
	}
	var out map[string]interface{}
	if json.Unmarshal(b, &out) != nil {
		return m
	}
	return out
}

// proxyToolCallToServe 把 MCP 工具调用转发给正在运行的常驻实例（serve/desktop）。
// 返回 ok=false 表示没有常驻实例或转发失败，调用方回退到进程内直接执行。
func proxyToolCallToServe(name string, args map[string]interface{}) ([]map[string]interface{}, map[string]interface{}, bool, bool) {
	if !agentServeAlive() {
		return nil, nil, false, false
	}
	body, _ := json.Marshal(map[string]interface{}{"name": name, "arguments": args})
	res, err := agentHTTP(http.MethodPost, "/api/tool", body, 30*time.Minute)
	if err != nil {
		return nil, nil, false, false
	}
	content, ok := res["content"].([]interface{})
	if !ok && res["content"] != nil {
		return nil, nil, false, false
	}
	out := make([]map[string]interface{}, 0, len(content))
	for _, item := range content {
		if m, ok := item.(map[string]interface{}); ok {
			out = append(out, m)
		}
	}
	isErr, _ := res["isError"].(bool)
	structured, _ := res["structuredContent"].(map[string]interface{})
	return out, structured, isErr, true
}

func executeMCPTool(name string, args map[string]interface{}) mcpOutcome {
	sid := strArg(args, "session_id")
	if sid == "" {
		sid = envOr("BF_SESSION", "default")
	}
	switch name {
	case "browse_goal":
		req := GoalRequest{
			Goal:      strArg(args, "goal"),
			URL:       strArg(args, "url"),
			SessionID: sid,
		}
		if req.Goal == "" {
			return outcomeErr(codeInvalidArgument, "缺少 goal 参数")
		}
		out, isErr := runGoal(req, engine)
		if isErr {
			return outcomeErr(classifyErrorCode(out), out)
		}
		return outcomeOK(out, map[string]interface{}{"summary": out})

	case "browse_run_task":
		stepsRaw, _ := json.Marshal(args["steps"])
		var steps []Step
		if err := json.Unmarshal(stepsRaw, &steps); err != nil {
			return outcomeErr(codeInvalidArgument, "参数 steps 格式错误: "+err.Error())
		}
		task := Task{
			Name: strArg(args, "task"), SessionID: sid, Steps: steps,
			Options: DefaultOptions(),
		}
		if boolArg(args, "async") {
			id := engine.Submit(task)
			return outcomeOK(
				fmt.Sprintf("已加入后台队列: task_id=%s\n用 browse_task_status 查询进度与结果，browse_task_cancel 取消。", id),
				map[string]interface{}{"task_id": id, "status": "queued"},
			)
		}
		res := engine.Execute(task)
		m := res.Metrics
		out := fmt.Sprintf("成功: %v\n交互轮次: %d → 1\nToken(估算): %d → %d (省 %.0f%%)\n最终页面: %s\n精简结果:\n%s",
			res.Success, m.TraditionalRounds, m.TraditionalTokens, m.EngineTokens, m.SavedPct,
			res.Final.URL, res.Final.CompactJSON)
		if !res.Success {
			for _, s := range res.Trace {
				if !s.OK {
					out += fmt.Sprintf("\n失败步骤: %s %s - %s", s.Action, s.Target, s.Error)
				}
			}
			return mcpOutcome{text: out, isErr: true, code: taskErrorCode(res), data: taskStructured(res)}
		}
		return outcomeOK(out, taskStructured(res))

	case "browse_navigate":
		url := strArg(args, "url")
		task := Task{Name: "navigate", SessionID: sid,
			Steps: []Step{{Action: "navigate", URL: url}}, Options: DefaultOptions()}
		res := engine.Execute(task)
		out := fmt.Sprintf("已打开: %s\n精简页面:\n%s", res.Final.URL, res.Final.CompactJSON)
		return taskOutcome(appendFailure(out, res), res)

	case "browse_snapshot":
		if boolArg(args, "delta") {
			snap, delta, ok := engine.ObserveSnapshotDelta(sid)
			if !ok {
				return outcomeErr(codeNoPage, "当前会话尚无页面，请先调用 browse_navigate")
			}
			data := map[string]interface{}{"url": snap.URL, "title": snap.Title, "delta": delta}
			return outcomeOK(formatSnapshotDelta(snap, delta), data)
		}
		snap, ok := engine.ObserveSnapshot(sid)
		if !ok {
			return outcomeErr(codeNoPage, "当前会话尚无页面，请先调用 browse_navigate")
		}
		data := map[string]interface{}{
			"url": snap.URL, "title": snap.Title, "count": len(snap.Elements),
			"compact": rawJSONOrString(snap.CompactJSON),
		}
		return outcomeOK(fmt.Sprintf("页面: %s\n精简结构:\n%s", snap.URL, snap.CompactJSON), data)

	case "browse_click":
		task := Task{Name: "click", SessionID: sid,
			Steps: []Step{{Action: "click", Target: strArg(args, "target")}}, Options: DefaultOptions()}
		res := engine.Execute(task)
		out := fmt.Sprintf("点击结果: %s\n%s", res.Final.URL, res.Final.CompactJSON)
		return taskOutcome(appendFailure(out, res), res)

	case "browse_input":
		task := Task{Name: "input", SessionID: sid,
			Steps:   []Step{{Action: "input", Target: strArg(args, "target"), Value: strArg(args, "value")}},
			Options: DefaultOptions()}
		res := engine.Execute(task)
		out := fmt.Sprintf("输入完成\n%s", res.Final.CompactJSON)
		return taskOutcome(appendFailure(out, res), res)

	case "browse_login_status":
		profile := os.Getenv("BF_PROFILE")
		if profile == "" {
			profile = "default"
		}
		stateFile, err := profileStateFile(profile)
		if err != nil {
			return outcomeErr(codeStateError, "查询登录态失败: "+err.Error())
		}
		if _, statErr := os.Stat(stateFile); statErr == nil {
			return outcomeOK(
				fmt.Sprintf("当前 profile: %s\n登录态: 已保存 (%s)\nagent 任务会自动加载该登录态。", profile, stateFile),
				map[string]interface{}{"profile": profile, "saved": true, "state_file": stateFile},
			)
		}
		return outcomeOK(
			fmt.Sprintf("当前 profile: %s\n登录态: 未保存。\n如需访问需登录的站点，请先运行: sight-browse login <url> %s", profile, profile),
			map[string]interface{}{"profile": profile, "saved": false},
		)

	case "browse_trust_status":
		summary := globalTrust.Summary()
		b, _ := json.MarshalIndent(summary, "", "  ")
		return outcomeOK(string(b), summary)

	case "browse_tabs":
		op := strArg(args, "op")
		if op == "" {
			op = "list"
		}
		var step Step
		switch op {
		case "list":
			step = Step{Action: "tabs"}
		case "open":
			step = Step{Action: "tab_open", URL: strArg(args, "url")}
			if step.URL == "" {
				return outcomeErr(codeInvalidArgument, "缺少 url 参数")
			}
		case "select":
			step = Step{Action: "tab_select", Index: intArg(args, "index")}
		case "close":
			step = Step{Action: "tab_close", Index: intArg(args, "index")}
		case "group":
			step = Step{Action: "tab_group", Value: strArg(args, "group")}
			if step.Value == "" {
				return outcomeErr(codeInvalidArgument, "缺少 group 参数")
			}
		default:
			return outcomeErr(codeInvalidArgument, "未知标签操作: "+op)
		}
		res := engine.Execute(Task{Name: "tabs:" + op, SessionID: sid, Steps: []Step{step}, Options: DefaultOptions()})
		out := res.Final.CompactJSON
		if !res.Success {
			for _, s := range res.Trace {
				if !s.OK {
					out += "\n失败: " + s.Error
				}
			}
		}
		return taskOutcome(out, res)

	case "browse_tabs_read":
		res := engine.Execute(Task{Name: "tabs_read", SessionID: sid,
			Steps: []Step{{Action: "tabs_read"}}, Options: DefaultOptions()})
		return taskOutcome(res.Final.CompactJSON, res)

	case "browse_file":
		op := strArg(args, "op")
		target := strArg(args, "target")
		if target == "" {
			return outcomeErr(codeInvalidArgument, "缺少 target 参数")
		}
		var step Step
		switch op {
		case "download":
			step = Step{Action: "download", Target: target, Value: strArg(args, "dir")}
		case "upload":
			step = Step{Action: "upload", Target: target, File: strArg(args, "file"), Selector: strArg(args, "selector")}
			if step.File == "" {
				return outcomeErr(codeInvalidArgument, "缺少 file 参数")
			}
		default:
			return outcomeErr(codeInvalidArgument, "未知文件操作: "+op)
		}
		res := engine.Execute(Task{Name: "file:" + op, SessionID: sid, Steps: []Step{step}, Options: DefaultOptions()})
		out := res.Final.CompactJSON
		if !res.Success {
			for _, s := range res.Trace {
				if !s.OK {
					out += "\n失败: " + s.Error
				}
			}
		}
		return taskOutcome(out, res)

	case "browse_network":
		op := strArg(args, "op")
		if op == "" {
			op = "list"
		}
		res, err := engine.Network(op, strArg(args, "filter"), intArg(args, "limit"))
		if err != nil {
			return outcomeErr(classifyErrorCode(err.Error()), err.Error())
		}
		return outcomeOK(mustJSON(res), res)

	case "browse_task_status":
		id := strings.TrimSpace(strArg(args, "task_id"))
		if id == "" {
			list := engine.AsyncTasks()
			return outcomeOK(mustJSON(list), map[string]interface{}{"tasks": list})
		}
		at, ok := engine.AsyncTaskStatus(id)
		if !ok {
			return outcomeErr(codeTaskNotFound, "未找到任务 "+id)
		}
		return outcomeOK(mustJSON(at), at)

	case "browse_task_cancel":
		id := strings.TrimSpace(strArg(args, "task_id"))
		if id == "" {
			return outcomeErr(codeInvalidArgument, "缺少 task_id 参数")
		}
		status, ok := engine.CancelTask(id)
		if !ok {
			return outcomeErr(codeTaskNotFound, "未找到任务 "+id)
		}
		if asyncTerminal(status) {
			return outcomeOK(
				fmt.Sprintf("任务 %s 已结束（状态: %s），无需取消。", id, status),
				map[string]interface{}{"task_id": id, "status": status, "cancelling": false},
			)
		}
		return outcomeOK(
			fmt.Sprintf("已请求取消任务 %s（当前状态: %s），用 browse_task_status 查看最终状态。", id, status),
			map[string]interface{}{"task_id": id, "status": status, "cancelling": true},
		)

	default:
		return outcomeErr(codeUnknownTool, "未知工具: "+name)
	}
}

// taskOutcome 把 TaskResult 转成文本 + 结构化数据。
func taskOutcome(text string, res TaskResult) mcpOutcome {
	if res.Success {
		return outcomeOK(text, taskStructured(res))
	}
	return mcpOutcome{text: text, isErr: true, code: taskErrorCode(res), data: taskStructured(res)}
}

// taskStructured 构造给 structuredContent 的任务结果（不含凭据，Trace 已脱敏）。
func taskStructured(res TaskResult) map[string]interface{} {
	steps := make([]map[string]interface{}, 0, len(res.Trace))
	for _, s := range res.Trace {
		steps = append(steps, map[string]interface{}{
			"action": s.Action, "ok": s.OK, "target": s.Target,
			"detail": s.Detail, "error": s.Error, "retries": s.Retries, "elapsed_ms": s.Elapsed,
		})
	}
	out := map[string]interface{}{
		"success": res.Success,
		"url":     res.Final.URL,
		"title":   res.Final.Title,
		"steps":   steps,
		"final":   rawJSONOrString(res.Final.CompactJSON),
		"metrics": map[string]interface{}{
			"rounds": res.Metrics.TraditionalRounds, "tokens_before": res.Metrics.TraditionalTokens,
			"tokens_engine": res.Metrics.EngineTokens, "saved_pct": res.Metrics.SavedPct,
		},
	}
	if res.Error != "" {
		out["error"] = res.Error
	}
	if res.Trust != nil {
		out["trust"] = res.Trust
	}
	return out
}

// rawJSONOrString 在文本是合法 JSON 时返回原始 JSON（结构化输出中不被二次转义）。
func rawJSONOrString(s string) interface{} {
	s = strings.TrimSpace(s)
	if s != "" && json.Valid([]byte(s)) {
		return json.RawMessage(s)
	}
	return s
}

// classifyErrorCode 把引擎文本错误归类为稳定的结构化错误码。
func classifyErrorCode(msg string) string {
	switch {
	case msg == "":
		return codeToolError
	case strings.Contains(msg, "任务已取消") || strings.Contains(msg, "context canceled"):
		return codeTaskCancelled
	case strings.Contains(msg, "未授权") || strings.Contains(msg, "已被拒绝") || strings.Contains(msg, "逐站授权"):
		return codeDomainNotAllowed
	case strings.Contains(msg, "robots.txt"):
		return codeRobotsDisallowed
	case strings.Contains(msg, "无法定位") || strings.Contains(msg, "已失效") || strings.Contains(msg, "找不到") || strings.Contains(msg, "未找到元素"):
		return codeElementNotFound
	case strings.Contains(msg, "等待超时") || strings.Contains(msg, "超时"):
		return codeTimeout
	case strings.Contains(msg, "浏览器页面不可用") || strings.Contains(msg, "启动 Chromium") || strings.Contains(msg, "浏览器不可用") || strings.Contains(msg, "截图失败"):
		return codeBrowserUnavail
	case strings.Contains(msg, "需要先 navigate") || strings.Contains(msg, "尚无页面"):
		return codeNoPage
	case strings.Contains(msg, "缺少") || strings.Contains(msg, "参数") || strings.Contains(msg, "格式错误") || strings.Contains(msg, "未知"):
		return codeInvalidArgument
	default:
		return codeToolError
	}
}

// taskErrorCode 根据 TaskResult 的合规状态或失败步骤推导错误码。
func taskErrorCode(res TaskResult) string {
	if res.Success {
		return ""
	}
	if res.Trust != nil && res.Trust.Status != "" && res.Trust.Status != "ok" {
		switch res.Trust.Status {
		case "blocked_by_policy":
			if strings.Contains(res.Trust.Message, "robots.txt") {
				return codeRobotsDisallowed
			}
			return codeDomainNotAllowed
		case "robots_disallow":
			return codeRobotsDisallowed
		case "session_isolation":
			return codeSessionIsolation
		case "approval_denied":
			return "APPROVAL_DENIED"
		case "step_limit":
			return "STEP_LIMIT"
		case "challenge_detected":
			return "CHALLENGE_DETECTED"
		}
	}
	for _, s := range res.Trace {
		if !s.OK && s.Error != "" {
			return classifyErrorCode(s.Error)
		}
	}
	if res.Error != "" {
		return classifyErrorCode(res.Error)
	}
	return codeToolError
}

// appendFailure 把失败原因（含逐站授权 / 风控提示）附在工具输出末尾。
func appendFailure(out string, res TaskResult) string {
	if res.Success {
		return out
	}
	if res.Trust != nil && res.Trust.Status != "ok" {
		return out + fmt.Sprintf("\n合规状态: %s - %s", res.Trust.Status, res.Trust.Message)
	}
	for _, s := range res.Trace {
		if !s.OK {
			return out + fmt.Sprintf("\n失败步骤: %s %s - %s", s.Action, s.Target, s.Error)
		}
	}
	return out + "\n" + res.Error
}

func intArg(args map[string]interface{}, key string) int {
	if args == nil {
		return 0
	}
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		var n int
		_, _ = fmt.Sscanf(v, "%d", &n)
		return n
	}
	return 0
}

func strArg(args map[string]interface{}, key string) string {
	if args == nil {
		return ""
	}
	if v, ok := args[key].(string); ok {
		return v
	}
	return ""
}

func boolArg(args map[string]interface{}, key string) bool {
	if args == nil {
		return false
	}
	switch v := args[key].(type) {
	case bool:
		return v
	case string:
		return parseBoolValue(v)
	case float64:
		return v != 0
	}
	return false
}
