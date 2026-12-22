//go:build !windows

package main

// hideOwnConsoleIfExclusive 在非 Windows 平台无需处理控制台窗口。
func hideOwnConsoleIfExclusive() {}
