package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 端到端验证 REST 安全边界：用一个真实 HTTP server 挂上与生产相同的中间件和 handler。
func newSecureTestServer(t *testing.T, token string) *httptest.Server {
	t.Helper()
	engine = NewEngine(&MockDriver{})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", handleHealth)
	mux.HandleFunc("/api/goal", handleGoal)
	mux.HandleFunc("/api/evaluate", handleEvaluate)
	mux.HandleFunc("/api/approval", handleApproval)
	mux.HandleFunc("/api/consent", handleConsent)
	return httptest.NewServer(withAuth(mux, token))
}

func doReq(t *testing.T, method, url, token, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestE2ERestAuthAndRedaction(t *testing.T) {
	const tok = "e2e-local-token"
	srv := newSecureTestServer(t, tok)
	defer srv.Close()

	// 无令牌 → 401
	code, _ := doReq(t, http.MethodGet, srv.URL+"/api/health", "", "")
	if code != http.StatusUnauthorized {
		t.Fatalf("无令牌应 401, got %d", code)
	}
	// 正确令牌 → 200
	code, _ = doReq(t, http.MethodGet, srv.URL+"/api/health", tok, "")
	if code != http.StatusOK {
		t.Fatalf("正确令牌应 200, got %d", code)
	}

	// evaluate 默认关闭（未设 BF_ALLOW_EVALUATE）
	t.Setenv("BF_ALLOW_EVALUATE", "")
	code, _ = doReq(t, http.MethodPost, srv.URL+"/api/evaluate", tok, `{"js":"1+1"}`)
	if code != http.StatusForbidden {
		t.Fatalf("evaluate 默认应 403, got %d", code)
	}

	// /api/goal 不泄漏明文密码
	code, body := doReq(t, http.MethodPost, srv.URL+"/api/goal", tok,
		`{"goal":"登录 用户名 alice 密码 SuperSecret999","url":"http://localhost/"}`)
	if code != http.StatusOK {
		t.Fatalf("goal 应 200, got %d: %s", code, body)
	}
	if strings.Contains(body, "SuperSecret999") {
		t.Fatalf("goal 响应泄漏明文密码: %s", body)
	}
}

// TestApprovalScopedTokenCannotRunTasks 验证审批页拿到的 scoped token 只能读写审批，
// 不能执行 goal / health 等其它 API（防止审批页 token 泄露后接管浏览器）。
func TestApprovalScopedTokenCannotRunTasks(t *testing.T) {
	const tok = "full-local-token"
	srv := newSecureTestServer(t, tok)
	defer srv.Close()
	scoped := approvalScopeToken(tok)

	// scoped token 可访问审批端点
	code, _ := doReq(t, http.MethodGet, srv.URL+"/api/approval", scoped, "")
	if code != http.StatusOK {
		t.Fatalf("scoped token 应能读 /api/approval, got %d", code)
	}

	// scoped token 不能访问其它端点
	for _, path := range []string{"/api/health", "/api/goal"} {
		code, _ = doReq(t, http.MethodGet, srv.URL+path, scoped, "")
		if code != http.StatusUnauthorized {
			t.Fatalf("scoped token 不应访问 %s, got %d", path, code)
		}
	}

	// scoped token 不能反推出主令牌
	if scoped == tok {
		t.Fatal("scoped token 与主令牌相同")
	}
	// 主令牌仍可访问审批端点（CLI 决策路径）
	code, _ = doReq(t, http.MethodGet, srv.URL+"/api/approval", tok, "")
	if code != http.StatusOK {
		t.Fatalf("主令牌应能读 /api/approval, got %d", code)
	}
}

// TestConsentScopedTokenIsolation 验证授权页的 scoped token 只能读写 /api/consent，
// 且与审批页的作用域互相隔离（任一 token 泄露都不能扩大权限）。
func TestConsentScopedTokenIsolation(t *testing.T) {
	const tok = "consent-scope-token"
	srv := newSecureTestServer(t, tok)
	defer srv.Close()
	scoped := consentScopeToken(tok)

	code, _ := doReq(t, http.MethodGet, srv.URL+"/api/consent", scoped, "")
	if code != http.StatusOK {
		t.Fatalf("授权页 scoped token 应能读 /api/consent, got %d", code)
	}
	for _, path := range []string{"/api/health", "/api/approval", "/api/goal"} {
		code, _ = doReq(t, http.MethodGet, srv.URL+path, scoped, "")
		if code != http.StatusUnauthorized {
			t.Fatalf("授权页 scoped token 不应访问 %s, got %d", path, code)
		}
	}
	// 审批页 token 同样不能访问授权端点。
	code, _ = doReq(t, http.MethodGet, srv.URL+"/api/consent", approvalScopeToken(tok), "")
	if code != http.StatusUnauthorized {
		t.Fatalf("审批页 scoped token 不应访问 /api/consent, got %d", code)
	}
	// 两个 scoped token 互不相同，也不能反推主令牌。
	if scoped == tok || scoped == approvalScopeToken(tok) {
		t.Fatal("授权页 scoped token 必须独立派生")
	}
}
