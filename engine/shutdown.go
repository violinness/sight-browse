package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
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
	if info == nil || info.PID <= 0 || !processAlive(info.PID) {
		fmt.Println("当前没有运行中的 sight-browse 实例。")
		// 清理陈旧锁
		removeInstance()
		return
	}
	if info.PID == os.Getpid() {
		fmt.Println("已在当前进程，无需退出。")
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
