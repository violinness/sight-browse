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
	engine = newEngine()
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
							"action": map[string]interface{}{"type": "string", "enum": []string{"navigate", "input", "click", "wait", "scroll", "extract", "tabs", "tab_open", "tab_select", "tab_close", "tabs_read", "tab_group", "download", "upload"}},
							"url":    map[string]interface{}{"type": "string", "description": "navigate / tab_open 的目标 URL"},
							"target": map[string]interface{}{"type": "string", "description": "语义目标，如 搜索框 / 登录按钮"},
							"value":  map[string]interface{}{"type": "string", "description": "input 的输入值；download 时为保存目录"},
							"file":   map[string]interface{}{"type": "string", "description": "upload 时的本地文件路径"},
							"index":  map[string]interface{}{"type": "integer", "description": "tab_select / tab_close 的标签索引"},
						},
						"required": []string{"action"},
					},
				},
				"session_id": map[string]interface{}{"type": "string", "description": "会话ID，跨调用保持页面与登录态"},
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
		Description: "返回当前页面的精简可访问性结构（只含交互元素，低 token）。传 delta=true 时只返回相对上次快照的元素级变化（新增/变化/移除），进一步省 token。",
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
				"session_id": map[string]interface{}{"type": "string"},
			},
		},
	},
	{
		Name:        "browse_click",
		Description: "按语义名称点击按钮或链接。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"target":     map[string]interface{}{"type": "string", "description": "元素名称，如 登录"},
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
}

func handleMCP(req mcpRequest) mcpResponse {
	base := mcpResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		base.Result = map[string]interface{}{
			"protocolVersion": "2024-11-05",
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
		if content, isErr, ok := proxyToolCallToServe(p.Name, p.Arguments); ok {
			base.Result = map[string]interface{}{
				"content": content,
				"isError": isErr,
			}
			return base
		}
		content, isErr := handleMCPToolCall(p.Name, p.Arguments)
		base.Result = map[string]interface{}{
			"content": content,
			"isError": isErr,
		}
	default:
		base.Error = &mcpError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return base
}

func handleMCPToolCall(name string, args map[string]interface{}) ([]map[string]interface{}, bool) {
	if name == "browse_screenshot" {
		return executeMCPScreenshot(args)
	}
	text, isErr := executeMCPTool(name, args)
	return []map[string]interface{}{{"type": "text", "text": text}}, isErr
}

// proxyToolCallToServe 把 MCP 工具调用转发给正在运行的常驻实例（serve/desktop）。
// 返回 ok=false 表示没有常驻实例或转发失败，调用方回退到进程内直接执行。
func proxyToolCallToServe(name string, args map[string]interface{}) ([]map[string]interface{}, bool, bool) {
	if !agentServeAlive() {
		return nil, false, false
	}
	body, _ := json.Marshal(map[string]interface{}{"name": name, "arguments": args})
	res, err := agentHTTP(http.MethodPost, "/api/tool", body, 180*time.Second)
	if err != nil {
		return nil, false, false
	}
	content, ok := res["content"].([]interface{})
	if !ok && res["content"] != nil {
		return nil, false, false
	}
	out := make([]map[string]interface{}, 0, len(content))
	for _, item := range content {
		if m, ok := item.(map[string]interface{}); ok {
			out = append(out, m)
		}
	}
	isErr, _ := res["isError"].(bool)
	return out, isErr, true
}

func executeMCPTool(name string, args map[string]interface{}) (string, bool) {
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
			return "缺少 goal 参数", true
		}
		return runGoal(req, engine)

	case "browse_run_task":
		stepsRaw, _ := json.Marshal(args["steps"])
		var steps []Step
		if err := json.Unmarshal(stepsRaw, &steps); err != nil {
			return "参数 steps 格式错误: " + err.Error(), true
		}
		task := Task{
			Name: strArg(args, "task"), SessionID: sid, Steps: steps,
			Options: DefaultOptions(),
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
		}
		return out, !res.Success

	case "browse_navigate":
		url := strArg(args, "url")
		task := Task{Name: "navigate", SessionID: sid,
			Steps: []Step{{Action: "navigate", URL: url}}, Options: DefaultOptions()}
		res := engine.Execute(task)
		out := fmt.Sprintf("已打开: %s\n精简页面:\n%s", res.Final.URL, res.Final.CompactJSON)
		return appendFailure(out, res), !res.Success

	case "browse_snapshot":
		if boolArg(args, "delta") {
			snap, delta, ok := engine.ObserveSnapshotDelta(sid)
			if !ok {
				return "当前会话尚无页面，请先调用 browse_navigate", true
			}
			return formatSnapshotDelta(snap, delta), false
		}
		snap, ok := engine.ObserveSnapshot(sid)
		if !ok {
			return "当前会话尚无页面，请先调用 browse_navigate", true
		}
		return fmt.Sprintf("页面: %s\n精简结构:\n%s", snap.URL, snap.CompactJSON), false

	case "browse_click":
		task := Task{Name: "click", SessionID: sid,
			Steps: []Step{{Action: "click", Target: strArg(args, "target")}}, Options: DefaultOptions()}
		res := engine.Execute(task)
		out := fmt.Sprintf("点击结果: %s\n%s", res.Final.URL, res.Final.CompactJSON)
		return appendFailure(out, res), !res.Success

	case "browse_input":
		task := Task{Name: "input", SessionID: sid,
			Steps:   []Step{{Action: "input", Target: strArg(args, "target"), Value: strArg(args, "value")}},
			Options: DefaultOptions()}
		res := engine.Execute(task)
		out := fmt.Sprintf("输入完成\n%s", res.Final.CompactJSON)
		return appendFailure(out, res), !res.Success

	case "browse_login_status":
		profile := os.Getenv("BF_PROFILE")
		if profile == "" {
			profile = "default"
		}
		stateFile, err := profileStateFile(profile)
		if err != nil {
			return "查询登录态失败: " + err.Error(), true
		}
		if _, statErr := os.Stat(stateFile); statErr == nil {
			return fmt.Sprintf("当前 profile: %s\n登录态: 已保存 (%s)\nagent 任务会自动加载该登录态。", profile, stateFile), false
		}
		return fmt.Sprintf("当前 profile: %s\n登录态: 未保存。\n如需访问需登录的站点，请先运行: sight-browse login <url> %s", profile, profile), false

	case "browse_trust_status":
		b, _ := json.MarshalIndent(globalTrust.Summary(), "", "  ")
		return string(b), false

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
				return "缺少 url 参数", true
			}
		case "select":
			step = Step{Action: "tab_select", Index: intArg(args, "index")}
		case "close":
			step = Step{Action: "tab_close", Index: intArg(args, "index")}
		case "group":
			step = Step{Action: "tab_group", Value: strArg(args, "group")}
			if step.Value == "" {
				return "缺少 group 参数", true
			}
		default:
			return "未知标签操作: " + op, true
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
		return out, !res.Success

	case "browse_tabs_read":
		res := engine.Execute(Task{Name: "tabs_read", SessionID: sid,
			Steps: []Step{{Action: "tabs_read"}}, Options: DefaultOptions()})
		return res.Final.CompactJSON, !res.Success

	case "browse_file":
		op := strArg(args, "op")
		target := strArg(args, "target")
		if target == "" {
			return "缺少 target 参数", true
		}
		var step Step
		switch op {
		case "download":
			step = Step{Action: "download", Target: target, Value: strArg(args, "dir")}
		case "upload":
			step = Step{Action: "upload", Target: target, File: strArg(args, "file"), Selector: strArg(args, "selector")}
			if step.File == "" {
				return "缺少 file 参数", true
			}
		default:
			return "未知文件操作: " + op, true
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
		return out, !res.Success

	default:
		return "未知工具: " + name, true
	}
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
