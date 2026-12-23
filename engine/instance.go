package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// 单实例锁：保证本机只有一个常驻 desktop/serve 进程与一个端口，
// 避免多开窗口、抢占端口，并让 Agent 明确知道要控制哪一个实例。
type instanceInfo struct {
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	StartedAt string `json:"started_at"`
	Version   string `json:"version"`
}

func instanceFile() string { return filepath.Join(configDir(), "instance.json") }

func writeInstance(info instanceInfo) error {
	if err := os.MkdirAll(configDir(), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(instanceFile(), b, 0600)
}

func readInstance() *instanceInfo {
	b, err := os.ReadFile(instanceFile())
	if err != nil {
		return nil
	}
	var info instanceInfo
	if json.Unmarshal(b, &info) != nil || info.PID <= 0 {
		return nil
	}
	return &info
}

func removeInstance() { _ = os.Remove(instanceFile()) }

// portInUse 判断端口是否已有服务监听。
func portInUse(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return true
	}
	_ = ln.Close()
	return false
}

// healthCheck 用本地令牌探测某端口上的 /api/health，并校验响应体确实是 sight-browse。
// 只看 HTTP 200 会把本机其它开发服务器（大多对任意路径返回 200）误认成本实例，
// 结果是双击桌面端却"什么都不发生"。
func healthCheck(port int, client *http.Client) bool {
	if port <= 0 {
		return false
	}
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/api/health", port), nil)
	if err != nil {
		return false
	}
	if tok := localToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var body struct {
		Engine string `json:"engine"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&body) != nil {
		return false
	}
	return body.Engine == "sight-browse"
}

// instanceHealthy 用本地令牌探测实例的 /api/health，确认端口确实由 sight-browse 提供服务。
func instanceHealthy(info *instanceInfo) bool {
	if info == nil || info.Port <= 0 {
		return false
	}
	return healthCheck(info.Port, &http.Client{Timeout: 1500 * time.Millisecond})
}

// scanPortsForInstance 依次探测候选端口，返回第一个真正的 sight-browse 实例。
func scanPortsForInstance(ports []int) *instanceInfo {
	for _, p := range ports {
		if !healthCheck(p, httpClient) {
			continue
		}
		info := readInstance()
		if info == nil || info.Port != p {
			info = &instanceInfo{Port: p, Version: "existing"}
		}
		return info
	}
	return nil
}

// findRunningInstance 探测本机是否已有 sight-browse 常驻服务。
// 除了锁文件，还扫描已知端口（兼容旧版本没有 instance.json 的情况），
// 避免升级后开出第二个窗口。
func findRunningInstance() *instanceInfo {
	// 最可靠的判据：锁文件里的 PID 仍是活进程 → 一定是已有实例，直接返回，
	// 不依赖 health 探测（health 受令牌保护，且旧版本行为不一致）。
	if info := readInstance(); info != nil && info.PID > 0 && processAlive(info.PID) {
		// PID 存活还不够：可能已崩溃后 PID 被其他程序复用。必须确认它仍是 sight-browse
		// 或能通过本地令牌健康检查，否则按陈旧锁处理。
		if processIsSightBrowse(info.PID) || instanceHealthy(info) {
			return info
		}
	}

	// 兜底：兼容没有实例锁的旧版本，扫描已知端口。
	// 注意：/api/health 受本地令牌保护，且必须校验响应体，不能只看状态码。
	port, _ := resolvePort()
	seen := map[int]bool{}
	var ports []int
	for _, p := range []int{port, defaultPort, 8080, 3000, 5000} {
		if !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	return scanPortsForInstance(ports)
}

// acquireInstance 尝试成为唯一常驻实例。
// 返回 (已有实例信息, 是否由本进程获得锁)。
func acquireInstance(port int) (*instanceInfo, bool) {
	if info := findRunningInstance(); info != nil {
		return info, false // 已有活的常驻实例：不新开窗口、不抢端口
	}
	if info := readInstance(); info != nil {
		removeInstance() // 陈旧锁，清理
	}
	// 端口被别的进程占用也不是我们的实例，礼貌退出，避免误抢。
	if portInUse(port) {
		return &instanceInfo{Port: port}, false
	}
	info := instanceInfo{
		PID:       os.Getpid(),
		Port:      port,
		StartedAt: time.Now().Format(time.RFC3339),
		Version:   appVersion,
	}
	// 原子占锁：同一时刻双击/安装器与 Agent 同时拉起时，只有一个进程能创建成功，
	// 避免两个实例都通过检查后各自启动一个浏览器内核。
	if err := createInstanceExclusive(info); err != nil {
		if cur := findRunningInstance(); cur != nil {
			return cur, false
		}
		return &instanceInfo{Port: port}, false
	}
	return nil, true
}

// createInstanceExclusive 用 O_CREATE|O_EXCL 原子创建实例锁并写入内容。
func createInstanceExclusive(info instanceInfo) error {
	if err := os.MkdirAll(configDir(), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(instanceFile(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, werr := f.Write(b); werr != nil {
		_ = f.Close()
		_ = os.Remove(instanceFile())
		return werr
	}
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(instanceFile())
		return cerr
	}
	return nil
}

// cmdInstance 查看当前常驻实例，供用户/Agent 确认"该控制哪一个"。
func cmdInstance() {
	info := readInstance()
	if info == nil {
		fmt.Println("当前没有常驻实例。运行 sight-browse desktop 启动。")
		return
	}
	alive := processAlive(info.PID) && (processIsSightBrowse(info.PID) || instanceHealthy(info))
	fmt.Printf("常驻实例: PID=%d 端口=%d 版本=%s 状态=%s\n",
		info.PID, info.Port, info.Version, map[bool]string{true: "运行中", false: "已停止"}[alive])
	fmt.Printf("控制地址: http://127.0.0.1:%d/\n", info.Port)
	fmt.Printf("锁文件: %s\n", instanceFile())
}

// httpClient 用于本机健康探测，短超时避免拖慢启动。
var httpClient = &http.Client{Timeout: 500 * time.Millisecond}

// instanceURLOf 返回已运行实例的可访问地址。
func instanceURLOf(info *instanceInfo) string {
	return "http://127.0.0.1:" + strconv.Itoa(info.Port)
}
