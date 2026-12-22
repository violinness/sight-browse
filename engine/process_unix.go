//go:build !windows

package main

import "syscall"

// processAlive 用 signal 0 探测进程是否存活（Unix 标准做法）。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}
