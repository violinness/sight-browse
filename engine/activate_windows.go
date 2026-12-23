//go:build windows

package main

import (
	"strings"
	"syscall"
	"unsafe"
)

var (
	procEnumWindows              = syscall.NewLazyDLL("user32.dll").NewProc("EnumWindows")
	procIsWindowVisible          = syscall.NewLazyDLL("user32.dll").NewProc("IsWindowVisible")
	procGetWindowThreadProcessId = syscall.NewLazyDLL("user32.dll").NewProc("GetWindowThreadProcessId")
	procGetWindowTextLengthW     = syscall.NewLazyDLL("user32.dll").NewProc("GetWindowTextLengthW")
	procShowWindow               = syscall.NewLazyDLL("user32.dll").NewProc("ShowWindow")
	procSetForegroundWindow      = syscall.NewLazyDLL("user32.dll").NewProc("SetForegroundWindow")
	procBringWindowToTop         = syscall.NewLazyDLL("user32.dll").NewProc("BringWindowToTop")
)

// activateExistingBrowserWindow 枚举顶层可见窗口，把属于 Sight Browse 品牌内核
// （或显式 Edge 内核）的已有浏览器窗口恢复并置于前台。
func activateExistingBrowserWindow() {
	found := uintptr(0)
	cb := syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
		if found != 0 {
			return 0
		}
		if r, _, _ := procIsWindowVisible.Call(hwnd); r == 0 {
			return 1
		}
		if n, _, _ := procGetWindowTextLengthW.Call(hwnd); n == 0 {
			return 1
		}
		var pid uint32
		procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == 0 {
			return 1
		}
		if isSightBrowseWindowProcess(uint32(pid)) {
			found = hwnd
			return 0
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	if found == 0 {
		return
	}
	procShowWindow.Call(found, 9) // SW_RESTORE
	procBringWindowToTop.Call(found)
	procSetForegroundWindow.Call(found)
}

// isSightBrowseWindowProcess 判断 PID 是否为 Sight Browse 启动的浏览器进程。
func isSightBrowseWindowProcess(pid uint32) bool {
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
	path := strings.ToLower(syscall.UTF16ToString(buf[:size]))
	// 品牌目录带指纹：...\browser\SightBrowse-<tag>\chrome.exe，因此只匹配前缀。
	if strings.Contains(path, `\browser\sightbrowse`) || strings.Contains(path, `\ms-playwright\`) {
		return true
	}
	if activeBrowserEngine() == "msedge" && strings.Contains(path, `\microsoft\edge\application\msedge.exe`) {
		return true
	}
	return false
}
