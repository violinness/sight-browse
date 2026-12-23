package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var engine *Engine

// activeServer 保存当前常驻 HTTP 服务，供 /api/close 等路径走统一完整退出。
var activeServer *http.Server

func usage() {
	fmt.Println(`sight-browse - AI 浏览器执行引擎（单文件二进制，无需安装 Go/Node/Python）

用法:
  sight-browse install           安装配置：CLI + MCP + 浏览器运行时（安装器自动执行）
  sight-browse desktop           手动打开浏览器窗口（与普通浏览器一样可自己浏览）
  sight-browse skill [目录]      导出对应版本的 Skill，交给 Agent 使用
  sight-browse init [--force]    首次安装：下载浏览器与驱动到本机缓存
  sight-browse update [--force]  更新/修复浏览器运行时到当前版本
  sight-browse status            查看浏览器运行时状态与缓存占用
  sight-browse doctor            一键自检：运行时/端口/令牌/信任配置/日志/MCP 集成
  sight-browse logs [行数]       查看统一日志（~/.sight-browse/logs/engine.log）
  sight-browse setup             自动配置 Claude/Cursor 等 MCP 客户端（一条命令搞定）
  sight-browse login <url> [p]   有头登录站点并保存登录态到 profile（p 默认为 default）
  sight-browse allow <域名>...    逐站授权（与 GPT 一致；未授权域名默认拒绝访问）
  sight-browse deny <域名>...     明确拒绝某域名
  sight-browse unallow <域名>...  撤销授权或拒绝
  sight-browse approve [once|always]  批准待确认的敏感操作
  sight-browse reject            拒绝待确认的敏感操作
  sight-browse approvals         查看已长期批准的敏感操作
  sight-browse unapprove <域名> [敏感类型]  撤销长期批准
  sight-browse trust             查看信任与合规策略、已授权域名
  sight-browse port [端口]        查看/设置常驻服务端口（默认 18764，避开 8080）
  sight-browse start [url]       查看/设置启动页（default 恢复默认）
  sight-browse instance          查看当前唯一的常驻实例与其控制地址
  sight-browse token             打印本地 REST 令牌（给受信任的本地脚本使用）
  sight-browse quit              关闭正在运行的常驻实例（浏览器窗口与服务）
  sight-browse goal "<目标>"      一句话目标，引擎自动翻译成步骤并执行（最省 token）
  sight-browse agent <命令> ...   原生 Skill 桥接命令（无需 Python/Node；见 agent --help）
  sight-browse screenshot [文件]  内置页面截图（不依赖桌面截屏，窗口最小化也能拍）
  sight-browse serve             启动可视化面板 + REST API
  sight-browse mcp               启动 MCP server（给 Claude/Cursor 等 Agent 调用）
  sight-browse version           显示版本

环境变量:
  BF_PORT           临时覆盖常驻端口（优先级高于配置文件）
  BF_BROWSER        chromium（默认，品牌化内核显示项目图标）/ edge（可选，系统 Edge）
  浏览器窗口         始终有头显示，任务完成后保持打开，不提供无头模式
  BF_PROFILE        使用哪个登录态 profile（与 login 时一致）
  BF_SESSION        默认会话ID

信任与合规（与 GPT 浏览器 Agent 对齐）：诚实 UA 标识、逐站授权、robots.txt 预检、
动作限速、风控挑战即停；不提供反检测或验证码绕过。配置见 ~/.sight-browse/trust.json

Agent 接入：在 MCP 客户端配置本可执行文件，command 指向 sight-browse，args 为 ["mcp"]`)
}

func main() {
	// GUI 构建（Windows 桌面快捷方式指向的无控制台版本）：直接进入 desktop 模式。
	if guiMode {
		cmdDesktop()
		return
	}
	if len(os.Args) < 2 {
		usage()
		return
	}
	switch os.Args[1] {
	case "install":
		cmdInstall()
	case "desktop":
		cmdDesktop()
	case "skill":
		cmdSkillExport()
	case "init":
		cmdInit()
	case "update":
		cmdUpdate()
	case "status":
		cmdStatus()
	case "doctor":
		cmdDoctor()
	case "logs":
		cmdLogs()
	case "setup":
		cmdSetup()
	case "login":
		cmdLogin()
	case "allow":
		cmdGrant("allow")
	case "deny":
		cmdGrant("deny")
	case "unallow":
		cmdGrant("remove")
	case "approve":
		cmdApprove()
	case "reject":
		cmdReject()
	case "approvals":
		cmdApprovals()
	case "unapprove":
		cmdUnapprove()
	case "trust":
		cmdTrust()
	case "port":
		cmdPort()
	case "start":
		cmdStartPage()
	case "instance":
		cmdInstance()
	case "token":
		cmdToken()
	case "quit":
		cmdQuit()
	case "goal":
		cmdGoal()
	case "agent":
		cmdAgent()
	case "screenshot":
		cmdScreenshot()
	case "serve":
		cmdServe()
	case "mcp":
		cmdMCP()
	case "version":
		fmt.Printf("sight-browse %s (single-binary, playwright-go %s)\n", appVersion, driverVersion)
	case "help", "-h", "--help":
		usage()
	default:
		// 兼容旧用法：无子命令时默认 serve
		if !strings.HasPrefix(os.Args[1], "-") {
			fmt.Fprintln(os.Stderr, "未知命令:", os.Args[1])
			usage()
			os.Exit(1)
		}
		cmdServe()
	}
}

func browserName() string {
	b := os.Getenv("BF_BROWSER")
	if b == "" {
		return "chromium"
	}
	return b
}

// newEngine 按当前模式构造引擎。默认真实浏览器（PwGoDriver）。
// 设置 BF_PROFILE 时启用持久化登录态。
func newEngine() *Engine {
	mode := os.Getenv("BF_MODE")
	if mode == "model" {
		return NewEngine(&MockDriver{})
	}
	profile := os.Getenv("BF_PROFILE")
	d := &PwGoDriver{}
	if profile != "" {
		d.profile = profile
		d.persist = true
	}
	return NewEngine(d)
}

func cmdServe() {
	startServe(false)
}

// cmdDesktop 供桌面应用双击启动：像普通浏览器一样打开可见窗口，同时常驻服务供 Agent 调用。
func cmdDesktop() {
	// 彻底脱离系统分配的终端窗口（不只是隐藏），并把输出转存到日志文件：
	// 这样用户关闭终端时不会连带关闭软件。
	detachOwnConsole(true)
	startServe(true)
}

func startServe(openDesktop bool) {
	portNum, _ := resolvePort()
	// 单实例：已有常驻实例时不再新开窗口/抢占端口，直接复用。
	if info, acquired := acquireInstance(portNum); !acquired {
		url := instanceURLOf(info)
		if info.PID > 0 {
			fmt.Printf("sight-browse 已在运行（PID %d，端口 %d），本次不重复启动。\n", info.PID, info.Port)
		} else {
			fmt.Printf("端口 %d 已被其他程序占用，请用 sight-browse port <其他端口> 更换后重试。\n", portNum)
		}
		fmt.Printf("控制地址: %s/\n", url)
		fmt.Println("可用 sight-browse instance 查看当前实例。")
		if openDesktop && info.PID > 0 {
			activateExistingWindow("")
		}
		return
	}
	defer removeInstance()
	logInfo("常驻实例启动 pid=%d port=%d version=%s desktop=%v", os.Getpid(), portNum, appVersion, openDesktop)
	defer logInfo("常驻实例退出 pid=%d", os.Getpid())

	engine = newEngine()
	port := strconv.Itoa(portNum)
	// 安全加固：生成本地令牌；REST 只监听回环地址，且所有 /api 请求必须带令牌。
	token := localToken()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", handleHealth)
	mux.HandleFunc("/api/task", handleTask)
	mux.HandleFunc("/api/task/cancel", handleTaskCancel)
	mux.HandleFunc("/api/goal", handleGoal)
	mux.HandleFunc("/api/snapshot", handleSnapshot)
	mux.HandleFunc("/api/screenshot", handleScreenshot)
	mux.HandleFunc("/api/tool", handleTool)
	mux.HandleFunc("/api/close", handleClose)
	mux.HandleFunc("/api/trust", handleTrust)
	mux.HandleFunc("/api/approval", handleApproval)
	mux.HandleFunc("/api/consent", handleConsent)
	mux.HandleFunc("/api/evaluate", handleEvaluate)
	mux.HandleFunc("/", handleStatic)

	setupApprovalHooks(port, approvalScopeToken(token))
	setupConsentHooks(port, consentScopeToken(token))

	printUsageNotice()
	if openDesktop {
		st := inspectRuntime()
		if !runtimeReadyForActiveEngine(st) {
			fmt.Println("首次启动：正在下载浏览器运行时（约 300MB，官方源失败自动切镜像）...")
			if err := installRuntime(false, "install"); err != nil {
				fmt.Fprintln(os.Stderr, "浏览器运行时安装失败，请运行 sight-browse init 重试:", err)
			}
		}
		// 只拉起浏览器内核窗口，不导航任何本地页面；默认显示浏览器自己的新标签页。
		// 起始页 / 演示站 / 对比面板已移除。
		go func() {
			d, ok := engine.driver.(*PwGoDriver)
			if !ok {
				return
			}
			if err := d.EnsureStarted(); err != nil {
				fmt.Fprintln(os.Stderr, "打开浏览器窗口失败:", err)
			}
		}()
	}
	fmt.Printf("sight-browse 已启动  http://127.0.0.1:%s/  (浏览器内核: %s)\n", port, activeBrowserEngine())
	fmt.Println("本地令牌已就绪: ~/.sight-browse/token（REST /api 调用需带 Authorization: Bearer <token>）")
	fmt.Println("关闭方式: 关闭浏览器窗口，或运行 sight-browse quit，或在应用按 Cmd+Q")
	// 安全加固：只绑定回环地址，且所有 /api 请求强制校验令牌。
	// 不再使用 withCORS 的 Access-Control-Allow-Origin: *（同源本地调用无需 CORS）。
	// 超时只约束「读请求」，不约束 handler 执行时间：
	// 浏览器任务可能跑几十分钟，WriteTimeout 保持 0 以免长任务响应被掐断。
	srv := &http.Server{
		Addr:              "127.0.0.1:" + port,
		Handler:           withAuth(mux, token),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	activeServer = srv
	setupGracefulShutdown(srv)
	// 浏览器窗口被用户关闭后，让服务自动退出（否则进程会一直留后台，表现为"关不掉"）。
	if openDesktop {
		go watchBrowserClosed(srv)
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		removeInstance()
		logError("HTTP 服务异常退出: %v", err)
		log.Fatal(err)
	}
}

// watchBrowserClosed 检测用户手动关闭浏览器窗口后，自动关闭常驻服务。
// 仅在 desktop 模式启用；serve 模式是给 Agent 常驻调用的，不因窗口关闭而退出。
func watchBrowserClosed(srv *http.Server) {
	for {
		time.Sleep(2 * time.Second)
		d, ok := engine.driver.(*PwGoDriver)
		if !ok {
			continue
		}
		p, ok := d.activePage()
		if !ok {
			continue
		}
		if p.IsClosed() {
			fmt.Println("检测到浏览器窗口已关闭，正在退出…")
			shutdownAll(srv)
			return
		}
	}
}

// activateExistingWindow 在已有实例时激活它的窗口（不新开窗口、不抢端口）。
// url 为空时只激活，不导航任何页面。
func activateExistingWindow(url string) {
	if runtime.GOOS == "darwin" {
		// macOS：激活已运行的浏览器窗口即可。
		if activeBrowserEngine() == "msedge" {
			_ = exec.Command("open", "-b", "com.microsoft.edgemac").Run()
		} else if err := exec.Command("open", "-b", brandedBundleID).Run(); err != nil {
			_ = exec.Command("open", "-a", "Sight Browse").Run()
		}
		if url != "" {
			_ = exec.Command("open", url).Run()
		}
		return
	}
	// Windows 等平台：把已有浏览器窗口提到前台（不新开窗口/内核）。
	activateExistingBrowserWindow()
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, runtimeHealth())
}

func handleTask(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var task Task
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := json.Unmarshal(body, &task); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if task.ID == "" {
		task.ID = hashString(mustJSON(task) + fmt.Sprint(len(task.Steps)))
	}
	// 只有请求里没有 options（或空对象）时才套默认值；
	// 显式传四个 false 的客户端应保留其关闭行为。
	var probe map[string]json.RawMessage
	if json.Unmarshal(body, &probe) == nil {
		raw, has := probe["options"]
		trimmed := strings.TrimSpace(string(raw))
		if !has || trimmed == "" || trimmed == "null" || trimmed == "{}" {
			task.Options = DefaultOptions()
		}
	}
	writeJSON(w, engine.Execute(task))
}

// handleTaskCancel 取消后台任务：POST {"task_id":"..."}。
func handleTaskCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		TaskID string `json:"task_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.TaskID) == "" {
		http.Error(w, "需要 task_id", http.StatusBadRequest)
		return
	}
	status, ok := engine.CancelTask(strings.TrimSpace(req.TaskID))
	if !ok {
		writeJSON(w, map[string]interface{}{"ok": false, "error": "未找到任务 " + req.TaskID, "code": "TASK_NOT_FOUND"})
		return
	}
	writeJSON(w, map[string]interface{}{"ok": true, "task_id": req.TaskID, "status": status})
}

// handleGoal 接收一句话目标，编译并执行。
func handleGoal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req GoalRequest
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cg := globalCompiler.Compile(req)
	// 安全加固：compiled 里 Task.Steps 可能含明文用户名/密码，返回前必须脱敏。
	secrets := append(collectSecrets(req), collectTaskSecrets(cg.Task)...)
	safeCompiled := sanitizeCompiled(cg, secrets)
	if cg.Intent == "unknown" {
		writeJSON(w, map[string]interface{}{"ok": false,
			"error": redact(cg.Explanation, secrets), "compiled": safeCompiled})
		return
	}
	res := engine.Execute(cg.Task)
	writeJSON(w, map[string]interface{}{
		"ok": res.Success, "compiled": safeCompiled, "result": res,
	})
}

// cmdGoal CLI：sight-browse goal "<目标>" [url] [session]
func cmdGoal() {
	if len(os.Args) < 3 {
		fmt.Println("用法: sight-browse goal \"<目标>\" [url] [session]")
		fmt.Println("例:   sight-browse goal \"搜索 MacBook 并列出价格\"")
		return
	}
	goal := os.Args[2]
	url, sid := "", "cli"
	if len(os.Args) > 3 && !strings.HasPrefix(os.Args[3], "-") {
		url = os.Args[3]
	}
	if len(os.Args) > 4 {
		sid = os.Args[4]
	}
	// 已有常驻实例时转发过去：复用同一个浏览器/登录态，
	// 避免第二个进程再启动一个 Chromium 抢占同一个 profile 目录而失败。
	if info := findRunningInstance(); info != nil {
		if info.Port > 0 {
			// 常驻实例可能通过 BF_PORT 启动在别的端口，转发时以实例实际端口为准。
			os.Setenv("SIGHT_BROWSE_URL", fmt.Sprintf("http://127.0.0.1:%d", info.Port))
		}
		body, _ := json.Marshal(GoalRequest{Goal: goal, URL: url, SessionID: sid})
		if res, err := agentHTTP(http.MethodPost, "/api/goal", body, 30*time.Minute); err == nil {
			fmt.Println(formatGoalProxyResult(res))
			if ok, _ := res["ok"].(bool); !ok {
				os.Exit(1)
			}
			return
		} else {
			fmt.Fprintln(os.Stderr, "转发到常驻实例失败，改为本进程执行:", err)
		}
	}
	eng := newEngine()
	out, isErr := runGoal(GoalRequest{Goal: goal, URL: url, SessionID: sid}, eng)
	fmt.Println(out)
	// 有头模式：任务完成后保持窗口打开，让用户能看到最终结果
	if d, ok := eng.driver.(*PwGoDriver); ok {
		d.KeepWindowOpen()
	}
	if isErr {
		os.Exit(1)
	}
}

// formatGoalProxyResult 把常驻实例 /api/goal 的 JSON 响应渲染成与本地 runGoal 相近的可读文本。
func formatGoalProxyResult(res map[string]interface{}) string {
	compiled := jMap(res["compiled"])
	result := jMap(res["result"])
	if result == nil {
		return "无法理解目标：" + jStr(res, "error")
	}
	final := jMap(result["final"])
	metrics := jMap(result["metrics"])
	var b strings.Builder
	fmt.Fprintf(&b, "目标: %s\n意图: %s | 编译来源: %s | 编译token: %v\n",
		jStr(compiled, "goal"), jStr(compiled, "intent"), jStr(compiled, "source"), compiled["compile_tokens"])
	fmt.Fprintf(&b, "成功: %v | 最终页面: %s\n", jBool(result, "success"), jStr(final, "url"))
	fmt.Fprintf(&b, "token: %v → %v (省 %.0f%%)\n精简结果:\n%s",
		metrics["traditional_tokens"], metrics["engine_tokens"], metrics["saved_pct"], jStr(final, "compact_json"))
	if msg := jStr(result, "error"); msg != "" {
		b.WriteString("\n错误: " + msg)
	}
	if trust := jMap(result["trust"]); trust != nil && jStr(trust, "status") != "ok" {
		b.WriteString("\n合规状态: " + jStr(trust, "status") + " - " + jStr(trust, "message"))
	}
	return b.String()
}

// handleSnapshot 返回当前会话的精简页面（agent 观察用）。
func handleSnapshot(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("session_id")
	if sid == "" {
		sid = envOr("BF_SESSION", "default")
	}
	if parseBoolValue(r.URL.Query().Get("delta")) {
		snap, delta, ok := engine.ObserveSnapshotDelta(sid)
		if !ok {
			writeJSON(w, map[string]interface{}{"ok": false, "error": "会话尚无页面，请先 navigate"})
			return
		}
		writeJSON(w, map[string]interface{}{"ok": true, "url": snap.URL, "delta": delta, "text": formatSnapshotDelta(snap, delta)})
		return
	}
	snap, ok := engine.ObserveSnapshot(sid)
	if !ok {
		writeJSON(w, map[string]interface{}{"ok": false, "error": "会话尚无页面，请先 navigate"})
		return
	}
	writeJSON(w, map[string]interface{}{"ok": true, "url": snap.URL, "snapshot": snap.CompactJSON})
}

// handleClose 走完整退出路径（关浏览器 + 关服务 + 清锁），不再只关浏览器留后台进程。
// 必须在响应写出后异步执行：同步 Shutdown 会中断当前请求导致客户端收不到回复。
// handleTool：常驻实例内部执行的 MCP 工具调用入口（供 MCP 进程转发，复用同一窗口/会话）。
func handleTool(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	content, structured, isErr := handleMCPToolCall(req.Name, req.Arguments)
	writeJSON(w, map[string]interface{}{"content": content, "isError": isErr, "structuredContent": structured})
}

func handleClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
	go func() {
		time.Sleep(100 * time.Millisecond)
		shutdownAll(activeServer)
	}()
}

func handleTrust(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, globalTrust.Summary())
}

func handleEvaluate(w http.ResponseWriter, r *http.Request) {
	// 安全加固：任意 JS 执行是高危能力，默认关闭。仅当有头登录态调试需要时，
	// 由用户显式设置 BF_ALLOW_EVALUATE=1 才启用（仍受本地令牌保护）。
	if os.Getenv("BF_ALLOW_EVALUATE") != "1" {
		http.Error(w, "evaluate 已禁用；如需调试请设置 BF_ALLOW_EVALUATE=1", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		JS string `json:"js"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ev, ok := engine.driver.(interface {
		Evaluate(string) (interface{}, error)
	})
	if !ok {
		writeJSON(w, map[string]interface{}{"ok": false, "error": "当前驱动不支持 evaluate"})
		return
	}
	val, err := ev.Evaluate(body.JS)
	if err != nil {
		writeJSON(w, map[string]interface{}{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]interface{}{"ok": true, "value": val})
}

func handleApproval(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		req, err := ReadApproval()
		if err != nil {
			writeJSON(w, map[string]interface{}{"pending": false})
			return
		}
		writeJSON(w, map[string]interface{}{"pending": req.Status == approvalPending, "request": req})
	case http.MethodPost:
		var body struct {
			Decision string `json:"decision"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		req, err := ResolveApproval(body.Decision)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]interface{}{"ok": true, "request": req})
	default:
		http.Error(w, "GET/POST only", http.StatusMethodNotAllowed)
	}
}

func handleConsent(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		req, ok := PendingConsent()
		writeJSON(w, map[string]interface{}{"pending": ok, "request": req})
	case http.MethodPost:
		var body struct {
			ID       string `json:"id"`
			Decision string `json:"decision"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		req, err := ResolveConsent(body.ID, body.Decision)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]interface{}{"ok": true, "request": req})
	default:
		http.Error(w, "GET/POST only", http.StatusMethodNotAllowed)
	}
}

// setupPromptTab 为审批/授权页提供统一的提示标签管理：
// onRequest 在可见窗口中打开提示页并报告是否成功，onDone 在决策后关闭提示页并恢复视图。
// 提示页通过 PromptTabDriver 打开/关闭，不改变 Agent 活动页与会话标签绑定。
func setupPromptTab(pageName, port, token string) (onRequest func() bool, onDone func()) {
	var mu sync.Mutex
	open := false

	onRequest = func() bool {
		pd, ok := engine.driver.(PromptTabDriver)
		if !ok {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		// scoped token 作为 URL 片段（#）传入：不会发到服务端日志，仅本页 JS 可读。
		// 它是从主令牌派生的页面专用令牌，泄露也只能读写对应端点，不能执行任务。
		target := fmt.Sprintf("http://127.0.0.1:%s/%s#token=%s", port, pageName, token)
		if err := pd.OpenPromptTab(target); err != nil {
			open = false
			return false
		}
		open = true
		return true
	}
	onDone = func() {
		pd, ok := engine.driver.(PromptTabDriver)
		if !ok {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if !open {
			return
		}
		open = false
		_ = pd.ClosePromptTab(pageName)
	}
	return onRequest, onDone
}

// setupApprovalHooks 在可见窗口中弹出审批页，用户决策后自动收起并回到原标签。
func setupApprovalHooks(port, token string) {
	onRequest, onDone := setupPromptTab("approval.html", port, token)
	SetApprovalHooks(func(ApprovalRequest) { onRequest() }, onDone)
}

// setupConsentHooks 在可见窗口中弹出域名授权页，用户决策后自动收起并回到原标签。
func setupConsentHooks(port, token string) {
	onRequest, onDone := setupPromptTab("consent.html", port, token)
	SetConsentHooks(func(ConsentRequest) bool { return onRequest() }, onDone)
}

// cmdGrant 由用户本人执行逐站授权/拒绝，避免 Agent 自行给自己放权。
func cmdGrant(action string) {
	if len(os.Args) < 3 {
		fmt.Printf("用法: sight-browse %s <域名>...\n例:   sight-browse %s dev.example.com\n", os.Args[1], os.Args[1])
		return
	}
	for _, raw := range os.Args[2:] {
		if strings.HasPrefix(raw, "-") {
			continue
		}
		domain, err := globalTrust.SetGrant(raw, action)
		if err != nil {
			fmt.Fprintln(os.Stderr, "错误:", err)
			os.Exit(1)
		}
		switch action {
		case "allow":
			fmt.Printf("✓ 已授权域名: %s\n", domain)
		case "deny":
			fmt.Printf("✓ 已拒绝域名: %s\n", domain)
		default:
			fmt.Printf("✓ 已撤销: %s\n", domain)
		}
	}
	if err := globalTrust.Save(); err != nil {
		fmt.Fprintln(os.Stderr, "保存信任配置失败:", err)
		os.Exit(1)
	}
}

func cmdTrust() {
	b, _ := json.MarshalIndent(globalTrust.Summary(), "", "  ")
	fmt.Println(string(b))
}

// cmdApprovals 列出长期批准的敏感操作（审批页选择「始终允许」后记录）。
func cmdApprovals() {
	actions := globalTrust.ApprovedActions()
	if len(actions) == 0 {
		fmt.Println("当前没有长期批准的敏感操作。")
		fmt.Println("任务中在审批页选择「始终允许」后会记录在这里；可用 sight-browse unapprove 撤销。")
		return
	}
	fmt.Printf("已长期批准的敏感操作（%d 项）:\n", len(actions))
	for _, a := range actions {
		fmt.Printf("  %-30s %s\n", a.Domain, a.Keyword)
	}
	fmt.Println("\n撤销: sight-browse unapprove <域名> [敏感类型]（省略敏感类型则撤销该域名全部）")
}

// cmdUnapprove 撤销长期批准：sight-browse unapprove <域名> [敏感类型]。
func cmdUnapprove() {
	if len(os.Args) < 3 {
		fmt.Println("用法: sight-browse unapprove <域名> [敏感类型]")
		os.Exit(1)
	}
	domain := os.Args[2]
	keyword := ""
	if len(os.Args) >= 4 {
		keyword = os.Args[3]
	}
	n, err := globalTrust.RevokeApprovedAction(domain, keyword)
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
	if n == 0 {
		fmt.Printf("没有找到 %s 的长期批准（sight-browse approvals 查看全部）\n", domain)
		return
	}
	fmt.Printf("✓ 已撤销 %d 项长期批准: %s\n", n, domain)
}

// handleStatic 只服务内置审批页所需的白名单静态资源，
// 不再提供起始页/演示页/面板，也避免从当前目录向上读取任意文件。
func handleStatic(w http.ResponseWriter, r *http.Request) {
	clean := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if clean != "approval.html" && clean != "consent.html" && clean != "style.css" && clean != "logo.png" {
		http.NotFound(w, r)
		return
	}
	exeDir, _ := os.Executable()
	dir := filepath.Dir(exeDir)
	candidates := []string{
		filepath.Join(dir, "web", clean),
		filepath.Join(dir, "..", "Resources", "web", clean),
		filepath.Join(dir, "..", "web", clean),
		filepath.Join("web", clean),
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			http.ServeFile(w, r, p)
			return
		}
	}
	http.NotFound(w, r)
}
