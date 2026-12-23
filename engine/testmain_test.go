package main

import (
	"os"
	"testing"
)

// TestMain 把配置目录重定向到临时目录：测试不得读写用户真实的 ~/.sight-browse。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "sight-browse-test")
	if err == nil {
		configDirOverride = dir
	}
	code := m.Run()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}
