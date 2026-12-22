//go:build !windows

package main

import (
	"context"
	"os/exec"
	"time"
)

// probeBrowserMajor 读取浏览器主版本号（macOS/Linux 上 chrome/msedge 支持 --version）。
// 加超时避免异常二进制卡住启动流程。
func probeBrowserMajor(exe string) string {
	if exe == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "--version").Output()
	if err != nil {
		return ""
	}
	return majorFromVersionText(string(out))
}
