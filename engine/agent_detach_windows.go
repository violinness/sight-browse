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
