//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// setDetachedProcess 让后台 serve 脱离当前控制台，CLI 退出后继续常驻。
func setDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x00000008, // DETACHED_PROCESS
	}
}

// hideSubprocessWindow 让子进程不弹出黑色控制台窗口（父进程已脱离控制台时尤其明显）。
func hideSubprocessWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}
