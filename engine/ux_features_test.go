package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestResolveStartPage：起始页优先级 BF_START_PAGE > config.json > 浏览器默认页。
func TestResolveStartPage(t *testing.T) {
	p := configFile()
	old, oldErr := os.ReadFile(p)
	t.Cleanup(func() {
		if oldErr == nil {
			_ = os.WriteFile(p, old, 0600)
		} else {
			_ = os.Remove(p)
		}
	})
	t.Setenv("BF_START_PAGE", "")
	_ = os.Remove(p)
	if got := resolveStartPage("chromium"); got != initialPageURL("chromium") {
		t.Fatalf("无配置时应为默认页 %q, got %q", initialPageURL("chromium"), got)
	}
	if err := saveConfig(appConfig{Port: defaultPort, StartPage: "https://start.example"}); err != nil {
		t.Fatal(err)
	}
	if got := resolveStartPage("chromium"); got != "https://start.example" {
		t.Fatalf("应从 config.json 读取起始页, got %q", got)
	}
	t.Setenv("BF_START_PAGE", "https://env.example")
	if got := resolveStartPage("chromium"); got != "https://env.example" {
		t.Fatalf("BF_START_PAGE 应优先, got %q", got)
	}
}

// TestApprovedActionRevoke：长期批准可以列出，并按域名/敏感类型撤销。
func TestApprovedActionRevoke(t *testing.T) {
	t.Setenv("BF_TRUST_FILE", filepath.Join(t.TempDir(), "trust.json"))
	store, err := LoadTrust()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range [][2]string{{"a.example", "submit"}, {"a.example", "delete"}, {"b.example", "submit"}} {
		if err := store.AddApprovedAction(a[0], a[1]); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(store.ApprovedActions()); got != 3 {
		t.Fatalf("应有 3 项长期批准, got %d", got)
	}
	if n, err := store.RevokeApprovedAction("a.example", "submit"); err != nil || n != 1 {
		t.Fatalf("撤销单项失败: n=%d err=%v", n, err)
	}
	if n, err := store.RevokeApprovedAction("a.example", ""); err != nil || n != 1 {
		t.Fatalf("撤销域名全部失败: n=%d err=%v", n, err)
	}
	if n, _ := store.RevokeApprovedAction("missing.example", ""); n != 0 {
		t.Fatalf("不存在的域名应撤销 0 项, got %d", n)
	}
	if got := len(store.ApprovedActions()); got != 1 {
		t.Fatalf("应剩余 1 项, got %d", got)
	}
	// 撤销结果必须持久化：重新加载后仍然只剩 1 项。
	reloaded, err := LoadTrust()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reloaded.ApprovedActions()); got != 1 {
		t.Fatalf("重新加载后应剩余 1 项, got %d", got)
	}
}

// TestMCPResourceExposesSkill：MCP resources 能读到内嵌 SKILL.md，且拒绝路径穿越。
func TestMCPResourceExposesSkill(t *testing.T) {
	resp := handleMCP(mcpRequest{JSONRPC: "2.0", Method: "resources/list"})
	res, ok := resp.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("resources/list 结果类型不对: %#v", resp.Result)
	}
	list, _ := res["resources"].([]map[string]interface{})
	if len(list) == 0 {
		t.Fatal("resources/list 为空")
	}
	uri, _ := list[0]["uri"].(string)
	if !strings.HasPrefix(uri, "sight-browse://skill/") {
		t.Fatalf("资源 URI 不符合约定: %q", uri)
	}

	params, _ := json.Marshal(map[string]string{"uri": uri})
	resp = handleMCP(mcpRequest{JSONRPC: "2.0", Method: "resources/read", Params: params})
	read, ok := resp.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("resources/read 失败: %#v", resp.Error)
	}
	contents, _ := read["contents"].([]map[string]interface{})
	if len(contents) == 0 {
		t.Fatal("resources/read 没有内容")
	}
	text, _ := contents[0]["text"].(string)
	if !strings.Contains(text, "sight-browse") {
		t.Fatalf("SKILL.md 内容异常: %.80s", text)
	}

	// 路径穿越必须被拒绝。
	resp = handleMCP(mcpRequest{JSONRPC: "2.0", Method: "resources/read",
		Params: json.RawMessage(`{"uri":"sight-browse://skill/../token"}`)})
	if resp.Error == nil {
		t.Fatal("路径穿越应被拒绝")
	}
}

// TestNormalizeStartPage：启动页只接受 http/https，裸域名补 https，非法值拒绝。
func TestNormalizeStartPage(t *testing.T) {
	ok := map[string]string{
		"example.com":             "https://example.com",
		"https://example.com":     "https://example.com",
		"http://intranet.local/x": "http://intranet.local/x",
		"":                        "",
	}
	for in, want := range ok {
		got, err := normalizeStartPage(in)
		if err != nil || got != want {
			t.Fatalf("normalizeStartPage(%q) = %q, %v；期望 %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "https://", "chrome://settings"} {
		if got, err := normalizeStartPage(bad); err == nil {
			t.Fatalf("非法启动页应被拒绝: %q -> %q", bad, got)
		}
	}
}

// TestResolveStartPageIgnoresInvalidEnv：环境变量/配置里的非法启动页被忽略，回退默认页。
func TestResolveStartPageIgnoresInvalidEnv(t *testing.T) {
	p := configFile()
	old, oldErr := os.ReadFile(p)
	t.Cleanup(func() {
		if oldErr == nil {
			_ = os.WriteFile(p, old, 0600)
		} else {
			_ = os.Remove(p)
		}
	})
	t.Setenv("BF_START_PAGE", "file:///etc/passwd")
	if got := resolveStartPage("chromium"); got != initialPageURL("chromium") {
		t.Fatalf("非法 BF_START_PAGE 应回退默认页, got %q", got)
	}
}

// TestApprovalFileUsesConfigDir：审批状态文件跟随 configDir()，不再固定写真实 home。
func TestApprovalFileUsesConfigDir(t *testing.T) {
	t.Setenv("BF_APPROVAL_FILE", "")
	p, err := approvalFile()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p, configDir()) {
		t.Fatalf("approvalFile 应位于 configDir() 下: %q vs %q", p, configDir())
	}
}

// TestWaitForApprovalContextCancel：任务取消时审批等待立即中止，不空等审批超时。
func TestWaitForApprovalContextCancel(t *testing.T) {
	t.Setenv("BF_APPROVAL_FILE", filepath.Join(t.TempDir(), "approval.json"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	err := waitForApproval(ctx, "approval-cancel.example", "提交", "submit", 0)
	if err == nil || !strings.Contains(err.Error(), "取消") {
		t.Fatalf("应返回取消错误, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("取消应立即返回, 实际等待 %v", elapsed)
	}
}
