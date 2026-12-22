//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// processAlive 用 signal 0 探测进程是否存活（Unix 标准做法）。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

// processIsSightBrowse 校验该 PID 的可执行文件是否仍是 sight-browse，避免 PID 复用误杀。
func processIsSightBrowse(pid int) bool {
	if pid <= 0 {
		return false
	}
	if out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output(); err == nil {
		name := strings.ToLower(strings.TrimSpace(string(out)))
		if strings.Contains(name, "sight-browse") {
			return true
		}
	}
	// Linux 兜底（无 ps 时）
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)); err == nil {
		if strings.Contains(strings.ToLower(strings.TrimSpace(string(b))), "sight-browse") {
			return true
		}
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); err == nil {
		if strings.Contains(strings.ToLower(string(b)), "sight-browse") {
			return true
		}
	}
	return false
}
