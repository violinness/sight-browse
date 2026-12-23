//go:build windows

package main

import (
	"strings"
	"syscall"
	"unsafe"
)

var (
	procOpenProcess                = syscall.NewLazyDLL("kernel32.dll").NewProc("OpenProcess")
	procGetExitCodeProcess         = syscall.NewLazyDLL("kernel32.dll").NewProc("GetExitCodeProcess")
	procCloseHandle                = syscall.NewLazyDLL("kernel32.dll").NewProc("CloseHandle")
	procQueryFullProcessImageNameW = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")
)

const (
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
)

// processAlive 用 OpenProcess + GetExitCodeProcess 判断进程是否仍在运行。
// 不能用 os.FindProcess：Go 文档明确说明它在 Windows 上对任意 PID 都返回成功。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return false
	}
	defer procCloseHandle.Call(h)
	var code uint32
	r, _, _ := procGetExitCodeProcess.Call(h, uintptr(unsafe.Pointer(&code)))
	return r != 0 && code == stillActive
}

// processIsSightBrowse 校验该 PID 的可执行文件名仍是 sight-browse.exe，避免 PID 复用误判。
func processIsSightBrowse(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return false
	}
	defer procCloseHandle.Call(h)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		return false
	}
	name := strings.ToLower(syscall.UTF16ToString(buf[:size]))
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		name = name[i+1:]
	}
	// 常驻实例可能是 console 版 sight-browse.exe，也可能是桌面快捷方式启动的无控制台版
	// "Sight Browse.exe"（GUI 构建）。
	return name == "sight-browse.exe" || name == "sight browse.exe"
}
