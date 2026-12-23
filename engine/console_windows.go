//go:build windows

package main

import (
	"log"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	procGetConsoleWindow      = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleWindow")
	procGetConsoleProcessList = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")
	procFreeConsole           = syscall.NewLazyDLL("kernel32.dll").NewProc("FreeConsole")
)

// detachOwnConsole 彻底脱离系统自动分配的黑色终端窗口：
// 先隐藏窗口，再把输出重定向到日志（可选），最后 FreeConsole。
//
// 只隐藏窗口（ShowWindow）是不够的：进程仍然挂在那个控制台上，
// 用户关闭终端时 Windows 会向进程发送 CTRL_CLOSE_EVENT，软件会跟着退出。
// FreeConsole 之后进程不再属于该控制台，关掉终端也不影响软件。
//
// 如果进程是挂在用户自己的 cmd/PowerShell 下（控制台里有多个进程），保持不动，
// 避免隐藏或脱离用户正在使用的终端。
func detachOwnConsole(redirectToLog bool) {
	h, _, _ := procGetConsoleWindow.Call()
	if h == 0 {
		// 没有控制台（GUI 子系统构建，或已经脱离过）：仍然把日志写入文件，
		// 否则所有输出都会丢失，出问题时无从排查。
		if redirectToLog {
			redirectStdioToLog()
		}
		return
	}
	var pids [4]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n > 1 {
		return
	}
	procShowWindow.Call(h, 0) // SW_HIDE
	if redirectToLog {
		redirectStdioToLog()
	}
	procFreeConsole.Call()
}

// redirectStdioToLog 把标准输出/错误与 log 包指向 ~/.sight-browse/logs/engine.log。
// 脱离控制台后没有终端可看，日志是唯一的排查线索。
func redirectStdioToLog() {
	dir := filepath.Join(configDir(), "logs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "engine.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	os.Stdout = f
	os.Stderr = f
	log.SetOutput(f)
}
