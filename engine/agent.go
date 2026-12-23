package main

// 原生 Skill 桥接命令：sight-browse agent <cmd> ...
// 与 skill/scripts/sight.py 的命令与 JSON 输出保持兼容，但不需要 Python/Node：
// 所有能力都在单文件二进制内部完成，安装后任何机器可直接调用。

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func agentOut(v interface{}) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func agentFail(msg string) {
	agentOut(map[string]interface{}{"ok": false, "error": msg})
}

func agentBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("SIGHT_BROWSE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("BROWSEFORGE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	port, _ := resolvePort()
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func agentHTTP(method, path string, body []byte, timeout time.Duration) (map[string]interface{}, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, agentBaseURL()+path, rd)
	if err != nil {
		return nil, err
	}
	if tok := localToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("解析响应失败: %v (%s)", err, truncateString(string(raw), 200))
	}
	if resp.StatusCode >= 400 && out["error"] == nil {
		out["ok"] = false
		out["error"] = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return out, nil
}

func truncateString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func agentServeAlive() bool {
	req, err := http.NewRequest(http.MethodGet, agentBaseURL()+"/api/health", nil)
	if err != nil {
		return false
	}
	if tok := localToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == 200
}

// agentEnsureServe 若常驻 serve 未运行则后台拉起（单步交互需要它保持会话）。
func agentEnsureServe() bool {
	if agentServeAlive() {
		return true
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer devNull.Close()
	cmd := exec.Command(exe, "serve")
	cmd.Stdin = nil
	cmd.Stdout = devNull
	cmd.Stderr = devNull
	setDetachedProcess(cmd)
	if err := cmd.Start(); err != nil {
		return false
	}
	_ = cmd.Process.Release()
	for i := 0; i < 20; i++ {
		time.Sleep(500 * time.Millisecond)
		if agentServeAlive() {
			return true
		}
	}
	return false
}

func jMap(v interface{}) map[string]interface{} {
	m, _ := v.(map[string]interface{})
	return m
}

func jStr(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func jBool(m map[string]interface{}, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func agentTask(task map[string]interface{}) (map[string]interface{}, error) {
	raw, _ := json.Marshal(task)
	return agentHTTP(http.MethodPost, "/api/task", raw, 120*time.Second)
}

func agentSimpleTask(name, sid string, step map[string]interface{}) (map[string]interface{}, error) {
	return agentTask(map[string]interface{}{
		"task": name, "session_id": sid,
		"steps":   []interface{}{step},
		"options": InteractiveOptions(),
	})
}

// ---- 轻量 MCP stdio 客户端（批量任务与状态查询） ----

type agentMCP struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	id  int
}

func agentStartMCP() (*agentMCP, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "mcp")
	hideSubprocessWindow(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &agentMCP{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 1<<20)}, nil
}

func (c *agentMCP) close() {
	if c == nil || c.cmd == nil || c.cmd.Process == nil {
		return
	}
	_ = c.in.Close()
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = c.cmd.Process.Kill()
	}
}

func (c *agentMCP) call(method string, params interface{}) (map[string]interface{}, error) {
	c.id++
	req := map[string]interface{}{"jsonrpc": "2.0", "id": c.id, "method": method}
	if params != nil {
		req["params"] = params
	}
	line, _ := json.Marshal(req)
	if _, err := c.in.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	for {
		respLine, err := c.out.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("sight-browse 无响应（可能未运行 init）")
		}
		respLine = strings.TrimSpace(respLine)
		if respLine == "" {
			continue
		}
		var resp map[string]interface{}
		if json.Unmarshal([]byte(respLine), &resp) != nil {
			continue
		}
		if id, ok := resp["id"].(float64); ok && int(id) == c.id {
			return resp, nil
		}
	}
}

func (c *agentMCP) tool(name string, args map[string]interface{}) (map[string]interface{}, error) {
	resp, err := c.call("tools/call", map[string]interface{}{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	if e, ok := resp["error"]; ok {
		return map[string]interface{}{"ok": false, "error": e}, nil
	}
	result := jMap(resp["result"])
	text := ""
	if content, ok := result["content"].([]interface{}); ok && len(content) > 0 {
		text = jStr(jMap(content[0]), "text")
	}
	isErr := jBool(result, "isError")
	return map[string]interface{}{"ok": !isErr, "text": text}, nil
}

// ---- 命令实现 ----

func cmdAgent() {
	args := os.Args[2:]
	if len(args) == 0 {
		agentFail("缺少命令。运行 sight-browse agent --help 查看用法。")
		return
	}
	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "help", "-h", "--help":
		fmt.Println(agentUsage)
		return
	case "find":
		exe, err := os.Executable()
		if err != nil {
			agentFail("无法定位 sight-browse 可执行文件: " + err.Error())
			return
		}
		abs, _ := filepath.Abs(exe)
		agentOut(map[string]interface{}{"ok": true, "binary": abs})
		return
	case "setup":
		exe, _ := os.Executable()
		setupCmd := exec.Command(exe, "setup")
		hideSubprocessWindow(setupCmd)
		out, err := setupCmd.CombinedOutput()
		agentOut(map[string]interface{}{"ok": err == nil, "output": string(out)})
		return
	}

	switch cmd {
	case "screenshot":
		agentCmdScreenshot(rest)
	case "navigate", "snapshot", "click", "input",
		"tabs", "tabs-read", "tab-open", "tab-select", "tab-close", "tab-group", "download", "upload":
		agentCmdInteractive(cmd, rest)
	case "goal", "run", "run-file", "login-status", "trust-status":
		agentCmdMCP(cmd, rest)
	default:
		agentFail("未知命令: " + cmd)
	}
}

const agentUsage = `sight-browse agent - 原生 Skill 桥接命令（不需要 Python/Node）

用法:
  sight-browse agent find                            探测二进制位置
  sight-browse agent goal '<目标>' [session]          一句话目标（最省 token，推荐）
  sight-browse agent run '<task-json>'               批量任务
  sight-browse agent run-file <json文件>              从文件读任务
  sight-browse agent navigate <url> [session]        打开页面并返回精简结构
  sight-browse agent snapshot [session] [--delta]    当前页精简/增量快照
  sight-browse agent screenshot [路径] [--full] [--mark] [--selector CSS] [--format png|jpeg]
  sight-browse agent click <语义目标> [session]       点击
  sight-browse agent input <目标> <值> [session]      输入
  sight-browse agent tabs | tabs-read                标签页列表（含稳定 id / active / bound）/ 一次读取全部标签
  sight-browse agent tab-open <url> | tab-select <n|id> | tab-close <n|id> | tab-group <名>
  sight-browse agent download <按钮名> [目录]
  sight-browse agent upload <输入框名> <本地文件> [selector]
  sight-browse agent login-status | trust-status     登录态 / 信任策略
  sight-browse agent setup                           配置 MCP 客户端

所有命令输出 JSON 到 stdout。`

func agentCmdScreenshot(args []string) {
	if !agentEnsureServe() {
		agentFail("无法启动 sight-browse serve")
		return
	}
	outPath := ""
	params := url.Values{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--full", "--full-page":
			params.Set("full_page", "1")
		case "--mark":
			params.Set("mark", "1")
		case "--selector", "--format", "--quality", "--session":
			if i+1 < len(args) {
				params.Set(strings.TrimLeft(a, "-"), args[i+1])
				i++
			}
		default:
			if !strings.HasPrefix(a, "-") && outPath == "" {
				outPath = a
			}
		}
	}
	res, err := agentHTTP(http.MethodGet, "/api/screenshot?"+params.Encode(), nil, 90*time.Second)
	if err != nil {
		agentFail(err.Error())
		return
	}
	if !jBool(res, "ok") {
		agentFail(firstNonEmpty(jStr(res, "error"), "截图失败"))
		return
	}
	mime := jStr(res, "mime")
	if outPath == "" {
		ext := ".png"
		if mime == "image/jpeg" {
			ext = ".jpg"
		}
		outPath = filepath.Join(os.TempDir(), "sight-browse-screenshot"+ext)
	}
	img, err := base64.StdEncoding.DecodeString(jStr(res, "image_base64"))
	if err != nil {
		agentFail("解码截图失败: " + err.Error())
		return
	}
	if err := os.WriteFile(outPath, img, 0o644); err != nil {
		agentFail("保存截图失败: " + err.Error())
		return
	}
	abs, _ := filepath.Abs(outPath)
	agentOut(map[string]interface{}{
		"ok": true, "path": abs,
		"url": jStr(res, "url"), "title": jStr(res, "title"),
		"width": res["width"], "height": res["height"], "mime": mime,
	})
}

func agentCmdInteractive(cmd string, args []string) {
	if !agentEnsureServe() {
		agentFail("无法启动 sight-browse serve（单步交互需要它保持会话）")
		return
	}
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	switch cmd {
	case "navigate":
		sid := firstNonEmpty(arg(1), "default")
		res, err := agentSimpleTask("navigate", sid, map[string]interface{}{"action": "navigate", "url": arg(0)})
		if err != nil {
			agentFail(err.Error())
			return
		}
		final := jMap(res["final"])
		text := "已打开: " + jStr(final, "url") + "\n精简结构:\n" + jStr(final, "compact_json")
		if dt := jStr(res, "delta_text"); dt != "" {
			text = "已打开: " + jStr(final, "url") + "\n" + dt
		}
		agentOut(map[string]interface{}{
			"ok":   jBool(res, "success"),
			"text": text,
		})
	case "snapshot":
		delta := false
		var pos []string
		for _, a := range args {
			if a == "--delta" {
				delta = true
			} else if !strings.HasPrefix(a, "--") {
				pos = append(pos, a)
			}
		}
		sid := "default"
		if len(pos) > 0 {
			sid = pos[0]
		}
		qs := url.Values{}
		qs.Set("session_id", sid)
		if delta {
			qs.Set("delta", "1")
		} else {
			qs.Set("delta", "0")
		}
		res, err := agentHTTP(http.MethodGet, "/api/snapshot?"+qs.Encode(), nil, 30*time.Second)
		if err != nil {
			agentFail(err.Error())
			return
		}
		text := firstNonEmpty(jStr(res, "text"), jStr(res, "snapshot"), jStr(res, "error"))
		agentOut(map[string]interface{}{"ok": jBool(res, "ok"), "text": text})
	case "click":
		sid := firstNonEmpty(arg(1), "default")
		res, err := agentSimpleTask("click", sid, map[string]interface{}{"action": "click", "target": arg(0)})
		if err != nil {
			agentFail(err.Error())
			return
		}
		final := jMap(res["final"])
		text := "已点击: " + arg(0) + " -> " + jStr(final, "url")
		if dt := jStr(res, "delta_text"); dt != "" {
			text += "\n" + dt
		}
		agentOut(map[string]interface{}{
			"ok":   jBool(res, "success"),
			"text": text,
		})
	case "input":
		sid := firstNonEmpty(arg(2), "default")
		res, err := agentSimpleTask("input", sid, map[string]interface{}{"action": "input", "target": arg(0), "value": arg(1)})
		if err != nil {
			agentFail(err.Error())
			return
		}
		text := "已输入: " + arg(0)
		if dt := jStr(res, "delta_text"); dt != "" {
			text += "\n" + dt
		}
		agentOut(map[string]interface{}{"ok": jBool(res, "success"), "text": text})
	default:
		tabStep := func(action, raw string) map[string]interface{} {
			raw = strings.TrimSpace(raw)
			step := map[string]interface{}{"action": action}
			if n, err := strconv.Atoi(raw); err == nil {
				step["index"] = n
			} else if raw != "" {
				step["tab_id"] = raw // 稳定 ID（如 t3），关闭其它标签后不重排
			}
			return step
		}
		actions := map[string]map[string]interface{}{
			"tabs":       {"action": "tabs"},
			"tabs-read":  {"action": "tabs_read"},
			"tab-open":   {"action": "tab_open", "url": arg(0)},
			"tab-select": tabStep("tab_select", arg(0)),
			"tab-close":  tabStep("tab_close", arg(0)),
			"tab-group":  {"action": "tab_group", "value": arg(0)},
			"download":   {"action": "download", "target": arg(0), "value": arg(1)},
			"upload":     {"action": "upload", "target": arg(0), "file": arg(1), "selector": arg(2)},
		}
		res, err := agentSimpleTask(cmd, "default", actions[cmd])
		if err != nil {
			agentFail(err.Error())
			return
		}
		final := jMap(res["final"])
		text := jStr(final, "compact_json")
		ok := jBool(res, "success")
		if !ok {
			text += "\n" + firstNonEmpty(jStr(res, "error"))
		}
		agentOut(map[string]interface{}{"ok": ok, "text": text})
	}
}

func agentCmdMCP(cmd string, args []string) {
	client, err := agentStartMCP()
	if err != nil {
		agentFail(err.Error())
		return
	}
	defer client.close()

	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	var res map[string]interface{}
	switch cmd {
	case "goal":
		goal := arg(0)
		if goal == "" {
			agentFail("缺少目标描述。例: sight-browse agent goal '搜索 MacBook 并列出价格'")
			return
		}
		res, err = client.tool("browse_goal", map[string]interface{}{
			"goal": goal, "session_id": firstNonEmpty(arg(1), "default"),
		})
	case "run":
		task, e := agentParseTaskJSON(arg(0))
		if e != nil {
			agentFail("任务 JSON 解析失败: " + e.Error())
			return
		}
		res, err = client.tool("browse_run_task", task)
	case "run-file":
		b, e := os.ReadFile(arg(0))
		if e != nil {
			agentFail("读取任务文件失败: " + e.Error())
			return
		}
		task, e := agentParseTaskJSON(string(b))
		if e != nil {
			agentFail("任务 JSON 解析失败: " + e.Error())
			return
		}
		res, err = client.tool("browse_run_task", task)
	case "login-status":
		res, err = client.tool("browse_login_status", map[string]interface{}{})
	case "trust-status":
		res, err = client.tool("browse_trust_status", map[string]interface{}{})
	}
	if err != nil {
		agentFail(err.Error())
		return
	}
	agentOut(res)
}

func agentParseTaskJSON(s string) (map[string]interface{}, error) {
	var task map[string]interface{}
	if err := json.Unmarshal([]byte(s), &task); err != nil {
		return nil, err
	}
	if task == nil {
		return nil, fmt.Errorf("任务为空")
	}
	return task, nil
}
