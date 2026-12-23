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

// TestConsentScopedTokenIsolation 验证授权页的 scoped token 只能读写 /api/consent，
// 不能访问其它 API（token 泄露也不能扩大权限或接管浏览器）。
func TestConsentScopedTokenIsolation(t *testing.T) {
	const tok = "consent-scope-token"
	srv := newSecureTestServer(t, tok)
	defer srv.Close()
	scoped := consentScopeToken(tok)

	code, _ := doReq(t, http.MethodGet, srv.URL+"/api/consent", scoped, "")
	if code != http.StatusOK {
		t.Fatalf("授权页 scoped token 应能读 /api/consent, got %d", code)
	}
	for _, path := range []string{"/api/health", "/api/goal"} {
		code, _ = doReq(t, http.MethodGet, srv.URL+path, scoped, "")
		if code != http.StatusUnauthorized {
			t.Fatalf("授权页 scoped token 不应访问 %s, got %d", path, code)
		}
	}
	// scoped token 独立派生，且不能反推主令牌。
	if scoped == tok {
		t.Fatal("授权页 scoped token 必须独立派生")
	}
}
