//go:build !windows

package main

// activateExistingBrowserWindow 在非 Windows 平台由 activateExistingWindow 自行处理。
func activateExistingBrowserWindow() {}
