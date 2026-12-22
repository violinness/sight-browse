//go:build windows

package main

import "os"

// processAlive 在 Windows 上用 OpenProcess 语义（FindProcess 始终成功，
// 结合端口探测已足够可靠）。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p != nil
}
