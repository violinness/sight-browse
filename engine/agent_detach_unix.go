//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// setDetachedProcess 让后台 serve 脱离当前终端/会话，CLI 退出后继续常驻。
func setDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// hideSubprocessWindow 在非 Windows 平台无需处理子进程窗口。
func hideSubprocessWindow(cmd *exec.Cmd) {}
