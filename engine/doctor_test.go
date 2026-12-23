package main

import (
	"strings"
	"testing"
)

// TestCollectDoctorChecks 验证自检在隔离配置目录下能产出完整报告，且状态取值合法。
func TestCollectDoctorChecks(t *testing.T) {
	checks := collectDoctorChecks()
	if len(checks) == 0 {
		t.Fatal("自检没有输出任何检查项")
	}
	byName := map[string]doctorCheck{}
	for _, c := range checks {
		byName[c.Name] = c
		switch c.Status {
		case "ok", "warn", "fail":
		default:
			t.Fatalf("非法状态 %q（%s）", c.Status, c.Name)
		}
		if c.Status != "ok" && c.Fix == "" {
			t.Errorf("%s 状态为 %s 但没有给出修复建议", c.Name, c.Status)
		}
	}
	for _, want := range []string{"程序与平台", "配置目录", "浏览器驱动", "浏览器内核", "本地令牌", "信任配置", "日志", "MCP 集成"} {
		if _, ok := byName[want]; !ok {
			t.Errorf("缺少检查项: %s", want)
		}
	}
	if c := byName["程序与平台"]; c.Status != "ok" {
		t.Errorf("平台检查应为 ok: %+v", c)
	}
	if c := byName["配置目录"]; c.Status != "ok" {
		t.Errorf("隔离的配置目录应可写: %+v", c)
	}
}

// TestUnifiedLog：logf 写入统一日志文件，且能被 doctor 的读取接口取回。
func TestUnifiedLog(t *testing.T) {
	logInfo("doctor-test marker %d", 42)
	found := false
	for _, l := range recentLogLines(20) {
		if strings.Contains(l, "doctor-test marker 42") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("统一日志未包含写入内容（%s）", logFile())
	}
}
