package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

// setupGracefulShutdown 让常驻服务能被正常关闭：
// - 收到 SIGTERM / SIGINT（含 launchctl、kill、Ctrl+C）时优雅退出；
// - 关闭 HTTP 服务、关闭浏览器、清理实例锁。
// shutdownAll 是唯一的完整退出路径：关浏览器 → 关 HTTP 服务 → 清实例锁。
// 供信号退出、/api/close、关窗检测共用，避免只关浏览器留后台进程。
// 可安全调用多次（sync.Once 保证只真正执行一次）。
var shutdownOnce sync.Once

func shutdownAll(srv *http.Server) {
	shutdownOnce.Do(func() {
		fmt.Println("\n正在关闭 sight-browse…")
		if engine != nil && engine.driver != nil {
			if d, ok := engine.driver.(*PwGoDriver); ok {
				d.Close()
			}
		}
		if srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
		}
		removeInstance()
		fmt.Println("已关闭。")
	})
}

func setupGracefulShutdown(srv *http.Server) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-ch
		shutdownAll(srv)
	}()
}

// cmdQuit 通过实例锁找到运行中的常驻进程并请求其优雅退出。
// 用户双击 .app 后想关闭时，可执行 `sight-browse quit`；
// 也支持从菜单栏/脚本调用。找不到实例时给出清晰提示。
func cmdQuit() {
	info := readInstance()
	if info == nil || info.PID <= 0 || !processAlive(info.PID) || (!processIsSightBrowse(info.PID) && !instanceHealthy(info)) {
		fmt.Println("当前没有运行中的 sight-browse 实例。")
		removeInstance() // 清理陈旧锁
		return
	}
	if info.PID == os.Getpid() {
		fmt.Println("已在当前进程，无需退出。")
		return
	}
	// 优先通过本地 API 优雅退出（同时关闭浏览器窗口）；失败再按已校验身份的 PID 发信号。
	if instanceHealthy(info) {
		req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/close", info.Port),
			strings.NewReader("{}"))
		if err == nil {
			if tok := localToken(); tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			req.Header.Set("Content-Type", "application/json")
			if resp, derr := (&http.Client{Timeout: 3 * time.Second}).Do(req); derr == nil {
				_ = resp.Body.Close()
			}
		}
		for i := 0; i < 40; i++ {
			if !processAlive(info.PID) {
				fmt.Println("已关闭。")
				removeInstance()
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	if !processIsSightBrowse(info.PID) {
		fmt.Fprintln(os.Stderr, "实例 PID 已不是 sight-browse（可能被系统复用），已清理陈旧锁。")
		removeInstance()
		return
	}
	proc, err := os.FindProcess(info.PID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "查找进程失败:", err)
		os.Exit(1)
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		fmt.Fprintln(os.Stderr, "发送退出信号失败:", err)
		os.Exit(1)
	}
	fmt.Printf("已向 sight-browse（PID %d）发送退出信号。\n", info.PID)
	// 等待退出，最多 5 秒
	for i := 0; i < 25; i++ {
		if !processAlive(info.PID) {
			fmt.Println("已关闭。")
			removeInstance()
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	fmt.Println("进程仍在退出中，若长时间未关闭可执行: kill", info.PID)
}
