package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPasswordCasePreserved(t *testing.T) {
	_, params := detectIntent("登录，用户名 Alice 密码 AbC123XyZ")
	if params["user"] != "Alice" {
		t.Fatalf("用户名大小写被改写: %q", params["user"])
	}
	if params["pass"] != "AbC123XyZ" {
		t.Fatalf("密码大小写被改写: %q", params["pass"])
	}
}

func TestLoginWithoutCredentialsDoesNotUseDefaults(t *testing.T) {
	c := &Compiler{book: map[string]CompiledGoal{}}
	cg := c.Compile(GoalRequest{Goal: "登录", URL: "https://example.com/"})
	if cg.Intent != "login" {
		t.Fatalf("want login, got %s", cg.Intent)
	}
	if len(cg.Task.Steps) != 1 || cg.Task.Steps[0].Action != "navigate" {
		t.Fatalf("缺凭据时应只打开登录页，got %+v", cg.Task.Steps)
	}
	blob := mustJSON(cg)
	if strings.Contains(blob, "\"demo\"") || strings.Contains(blob, "\"secret\"") {
		t.Fatalf("默认凭据仍出现在编译结果: %s", blob)
	}
}

func TestGoalResponseRedactsCredentials(t *testing.T) {
	req := GoalRequest{Goal: "登录 用户名 alice 密码 SuperSecret999", URL: "https://example.com/"}
	cg := globalCompiler.Compile(req)
	secrets := append(collectSecrets(req), collectTaskSecrets(cg.Task)...)
	safe := sanitizeCompiled(cg, secrets)
	if strings.Contains(mustJSON(safe), "SuperSecret999") {
		t.Fatalf("脱敏后的 compiled 仍含明文密码: %s", mustJSON(safe))
	}
}

func TestWithAuthRequiresToken(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	h := withAuth(next, "secret-token-123")

	// 无令牌 → 401
	r := httptest.NewRequest(http.MethodGet, "/api/task", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("无令牌应 401, got %d", w.Code)
	}

	// 正确令牌 → 通过
	r = httptest.NewRequest(http.MethodGet, "/api/task", nil)
	r.Header.Set("Authorization", "Bearer secret-token-123")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("正确令牌应通过, got %d", w.Code)
	}

	// 静态授权页不需要令牌
	r = httptest.NewRequest(http.MethodGet, "/consent.html", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("静态页不应要求令牌, got %d", w.Code)
	}
}

func TestQuickCheckBlocksUnauthorizedNavigation(t *testing.T) {
	tr := &TrustStore{config: defaultTrustConfig()}
	if tr.QuickCheck("https://not-allowed.example.com/x").Allowed {
		t.Fatal("未授权域名应被导航守卫拦截")
	}
	if !tr.QuickCheck("http://localhost:18764/consent.html").Allowed {
		t.Fatal("本地授权页应放行")
	}
	if !tr.QuickCheck("about:blank").Allowed {
		t.Fatal("内部导航应放行")
	}
}
