//go:build !windows

package main

// 非 Windows 平台的占位实现；Windows 的品牌化逻辑见 brand_windows.go。
func ensureBrandedBrowserWindows() string { return "" }

// windowsIconStatus 仅在 Windows 上有意义。
func windowsIconStatus() string { return "n/a" }
