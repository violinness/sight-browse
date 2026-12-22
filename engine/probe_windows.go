//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	versionDLL                  = syscall.NewLazyDLL("version.dll")
	procGetFileVersionInfoSizeW = versionDLL.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfoW     = versionDLL.NewProc("GetFileVersionInfoW")
	procVerQueryValueW          = versionDLL.NewProc("VerQueryValueW")
)

// probeBrowserMajor 从 exe 的 PE 版本资源读取主版本号。
//
// 不能在 Windows 上执行 `chrome.exe --version` / `msedge.exe --version`：
// 它们会忽略该参数并打开一个新的浏览器窗口和进程（且不会退出），
// 导致启动时多出额外的浏览器窗口/内核，并阻塞主窗口启动。
func probeBrowserMajor(exe string) string {
	if exe == "" {
		return ""
	}
	p, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return ""
	}
	size, _, _ := procGetFileVersionInfoSizeW.Call(uintptr(unsafe.Pointer(p)), 0)
	if size == 0 {
		return ""
	}
	buf := make([]byte, size)
	if r, _, _ := procGetFileVersionInfoW.Call(uintptr(unsafe.Pointer(p)), 0, size, uintptr(unsafe.Pointer(&buf[0]))); r == 0 {
		return ""
	}
	// 先取 StringFileInfo 的翻译表（语言 + 代码页），失败时退回 en-US / Unicode。
	lang, cp := uint16(0x0409), uint16(0x04b0)
	var ptr uintptr
	var n uint32
	if sub, err := syscall.UTF16PtrFromString(`\VarFileInfo\Translation`); err == nil {
		r, _, _ := procVerQueryValueW.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(sub)),
			uintptr(unsafe.Pointer(&ptr)),
			uintptr(unsafe.Pointer(&n)),
		)
		if r != 0 && ptr != 0 && n >= 4 {
			lang = *(*uint16)(unsafe.Pointer(ptr))
			cp = *(*uint16)(unsafe.Pointer(ptr + 2))
		}
	}
	for _, key := range []string{"ProductVersion", "FileVersion"} {
		sub, err := syscall.UTF16PtrFromString(fmt.Sprintf(`\StringFileInfo\%04x%04x\%s`, lang, cp, key))
		if err != nil {
			continue
		}
		var vptr uintptr
		var vn uint32
		r, _, _ := procVerQueryValueW.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(sub)),
			uintptr(unsafe.Pointer(&vptr)),
			uintptr(unsafe.Pointer(&vn)),
		)
		if r != 0 && vptr != 0 && vn > 0 {
			text := syscall.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(vptr)), int(vn)))
			if m := majorFromVersionText(text); m != "" {
				return m
			}
		}
	}
	return ""
}
