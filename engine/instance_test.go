package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestResolvePortPriority(t *testing.T) {
	dir := t.TempDir()
	old := os.Getenv("BF_PORT")
	defer os.Setenv("BF_PORT", old)

	// 配置文件端口
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port":23456}`), 0600); err != nil {
		t.Fatal(err)
	}
	// 注入配置目录（macOS 的 os.UserHomeDir 不读 HOME，需用覆盖变量）
	oldDir := configDirOverride
	configDirOverride = dir
	defer func() { configDirOverride = oldDir }()
	os.Unsetenv("BF_PORT")
	p, src := resolvePort()
	if p != 23456 || src != "config" {
		t.Fatalf("config port: got %d/%s", p, src)
	}
	// 环境变量优先
	os.Setenv("BF_PORT", "24567")
	p, src = resolvePort()
	if p != 24567 || src != "BF_PORT" {
		t.Fatalf("env port: got %d/%s", p, src)
	}
	// 非法值回退
	os.Setenv("BF_PORT", "80")
	p, _ = resolvePort()
	if p != 23456 {
		t.Fatalf("invalid env should fall back, got %d", p)
	}
}

func TestDefaultPortAvoidsCommonPorts(t *testing.T) {
	for _, common := range []int{80, 443, 3000, 5000, 8080, 8888} {
		if defaultPort == common {
			t.Fatalf("default port must avoid common port %d", common)
		}
	}
	if !validPort(defaultPort) {
		t.Fatal("default port not valid")
	}
}

func TestInstanceRoundTrip(t *testing.T) {
	oldDir := configDirOverride
	configDirOverride = t.TempDir()
	defer func() { configDirOverride = oldDir }()
	if readInstance() != nil {
		t.Fatal("no instance expected")
	}
	info := instanceInfo{PID: 123, Port: defaultPort, Version: "test"}
	if err := writeInstance(info); err != nil {
		t.Fatal(err)
	}
	got := readInstance()
	if got == nil || got.PID != 123 || got.Port != defaultPort {
		t.Fatalf("instance round trip failed: %+v", got)
	}
	removeInstance()
	if readInstance() != nil {
		t.Fatal("instance not removed")
	}
}

func TestPortInUse(t *testing.T) {
	// 占用一个高位端口再探测
	ln, err := netListen("127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if !portInUse(port) {
		t.Fatal("occupied port should be detected")
	}
	_ = ln.Close()
}

// netListen 包装以便测试文件只依赖标准库 net。
func netListen(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }
