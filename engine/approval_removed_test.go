package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 敏感操作审批已整体移除：点击「立即购买」这类按钮不再阻塞等待人工审批，
// 也不会打开 approval.html 页面，直接按普通点击执行。
func TestSensitiveClickNoLongerBlocked(t *testing.T) {
	eng := NewEngine(&MockDriver{})
	done := make(chan TaskResult, 1)
	go func() {
		done <- eng.Execute(Task{
			Name: "buy", SessionID: "no-approval",
			Steps: []Step{
				{Action: "navigate", URL: "http://localhost/product?id=1"},
				{Action: "click", Target: "立即购买"},
			},
			Options: DefaultOptions(),
		})
	}()
	select {
	case res := <-done:
		if !res.Success {
			t.Fatalf("敏感点击不应再被拦截: %s", res.Error)
		}
		if strings.Contains(res.Error, "审批") || strings.Contains(res.Error, "敏感") {
			t.Fatalf("不应出现审批相关错误: %s", res.Error)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("点击「立即购买」仍在阻塞（审批逻辑可能未移除）")
	}
}

// 授权/审批页已整体删除：不再服务 approval.html 与 consent.html。
func TestPromptPagesNoLongerServed(t *testing.T) {
	mux := http.NewServeMux()
	h := withAuth(mux, "secret-token")
	for _, page := range []string{"/approval.html", "/consent.html"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, page, nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s 应返回 404, got %d", page, rec.Code)
		}
	}
}
