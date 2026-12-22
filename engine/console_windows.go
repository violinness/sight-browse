//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	procGetConsoleWindow      = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleWindow")
	procGetConsoleProcessList = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")
)

// hideOwnConsoleIfExclusive 隐藏 desktop 模式独占的控制台窗口，避免通过快捷方式打开时留下黑框。
// 如果是从已有 cmd/PowerShell 启动（控制台挂着多个进程），保持不动，避免隐藏用户终端。
func hideOwnConsoleIfExclusive() {
	h, _, _ := procGetConsoleWindow.Call()
	if h == 0 {
		return
	}
	var pids [4]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n == 1 {
		procShowWindow.Call(h, 0) // SW_HIDE
	}
}
