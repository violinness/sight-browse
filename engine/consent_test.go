package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// osStatTrustAllow 检查 trust.json 是否已持久化允许该域名（「仅本次允许」不应写入）。
func osStatTrustAllow(domain string) (bool, error) {
	p, err := trustFile()
	if err != nil {
		return false, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return strings.Contains(string(b), `"`+domain+`"`) && strings.Contains(string(b), `"allow"`), nil
}

// waitPendingConsent 等待 AskDomainConsent 注册授权请求。
func waitPendingConsent(t *testing.T) ConsentRequest {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if req, ok := PendingConsent(); ok {
			return req
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("授权请求没有出现")
	return ConsentRequest{}
}

func withFakeConsentHooks(t *testing.T) {
	t.Helper()
	prev := consentHooks
	t.Cleanup(func() { consentHooks = prev })
	SetConsentHooks(func(ConsentRequest) bool { return true }, func() {})
}

func waitConsentResult(t *testing.T, result <-chan string) string {
	t.Helper()
	select {
	case outcome := <-result:
		return outcome
	case <-time.After(3 * time.Second):
		t.Fatal("等待授权结果超时")
		return ""
	}
}

// TestAskDomainConsentAllowOnce：「仅本次允许」只在内存放行（不写 trust.json），任务结束可撤销。
func TestAskDomainConsentAllowOnce(t *testing.T) {
	const domain = "consent-once.example"
	globalTrust.SetGrant(domain, "remove")
	t.Cleanup(func() { globalTrust.RemoveOnce(domain) })
	withFakeConsentHooks(t)

	result := make(chan string, 1)
	go func() { result <- AskDomainConsent(context.Background(), domain, "测试授权") }()
	req := waitPendingConsent(t)
	if req.Domain != domain || req.Status != consentStatusPending {
		t.Fatalf("授权请求字段不对: %+v", req)
	}
	if _, err := ResolveConsent(req.ID, "once"); err != nil {
		t.Fatal(err)
	}
	if got := waitConsentResult(t, result); got != consentApprovedOnce {
		t.Fatalf("「仅本次允许」应返回 %q, got %q", consentApprovedOnce, got)
	}
	if dec := globalTrust.QuickCheck("https://" + domain + "/"); !dec.Allowed || dec.Kind != AccessOnce {
		t.Fatalf("仅本次允许后应放行, got %+v", dec)
	}
	if _, ok := PendingConsent(); ok {
		t.Fatal("决策后不应残留待授权请求")
	}
	if ok, err := osStatTrustAllow(domain); err != nil || ok {
		t.Fatalf("「仅本次允许」不应写入 trust.json (ok=%v err=%v)", ok, err)
	}
	// 任务结束清理后应立即恢复未授权
	globalTrust.RemoveOnce(domain)
	if dec := globalTrust.QuickCheck("https://" + domain + "/"); dec.Allowed || dec.Kind != AccessUntrusted {
		t.Fatalf("撤销一次性授权后应恢复未授权, got %+v", dec)
	}
}

// TestAskDomainConsentReject：用户拒绝时任务不应继续。
func TestAskDomainConsentReject(t *testing.T) {
	const domain = "consent-reject.example"
	globalTrust.SetGrant(domain, "remove")
	withFakeConsentHooks(t)

	result := make(chan string, 1)
	go func() { result <- AskDomainConsent(context.Background(), domain, "测试授权") }()
	req := waitPendingConsent(t)
	if _, err := ResolveConsent(req.ID, "reject"); err != nil {
		t.Fatal(err)
	}
	if got := waitConsentResult(t, result); got != "" {
		t.Fatalf("用户拒绝后不应继续, got %q", got)
	}
	if dec := globalTrust.QuickCheck("https://" + domain + "/"); dec.Allowed {
		t.Fatalf("拒绝后不应放行, got %+v", dec)
	}
}

// TestAskDomainConsentNoUI：没有可见窗口（无 hooks）时立即返回，不阻塞任务。
func TestAskDomainConsentNoUI(t *testing.T) {
	prev := consentHooks
	t.Cleanup(func() { consentHooks = prev })
	SetConsentHooks(nil, nil)
	start := time.Now()
	if AskDomainConsent(context.Background(), "consent-noui.example", "测试") != "" {
		t.Fatal("无界面时不应放行")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("无界面时应立即返回, 实际等待 %v", elapsed)
	}
}

// TestResolveConsentStaleID：过期的授权页提交不能影响新的请求。
func TestResolveConsentStaleID(t *testing.T) {
	const domain = "consent-stale.example"
	globalTrust.SetGrant(domain, "remove")
	withFakeConsentHooks(t)

	result := make(chan string, 1)
	go func() { result <- AskDomainConsent(context.Background(), domain, "测试授权") }()
	req := waitPendingConsent(t)
	if _, err := ResolveConsent("stale-id", "once"); err == nil {
		t.Fatal("过期 ID 应返回错误")
	}
	if _, err := ResolveConsent(req.ID, "reject"); err != nil {
		t.Fatal(err)
	}
	if got := waitConsentResult(t, result); got != "" {
		t.Fatalf("拒绝后不应继续, got %q", got)
	}
}

// TestAskDomainConsentContextCancel：任务取消时授权等待立即结束，不空等审批超时。
func TestAskDomainConsentContextCancel(t *testing.T) {
	const domain = "consent-cancel.example"
	globalTrust.SetGrant(domain, "remove")
	withFakeConsentHooks(t)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan string, 1)
	go func() { result <- AskDomainConsent(ctx, domain, "测试授权") }()
	_ = waitPendingConsent(t)
	cancel()
	if got := waitConsentResult(t, result); got != "" {
		t.Fatalf("取消后不应放行, got %q", got)
	}
	if _, ok := PendingConsent(); ok {
		t.Fatal("取消后不应残留待授权请求")
	}
}
