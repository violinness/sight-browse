package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// 本地 REST API 认证：默认只监听回环地址，并要求随机本地令牌。
// 这是防止「同网段网页 / 本机其他进程」通过 REST 接管用户浏览器的第一道防线。
// 令牌文件权限 0600，只有当前用户可读；MCP / CLI 走 stdio 或本地进程，不经过 REST。

func tokenFile() string { return filepath.Join(configDir(), "token") }

// localToken 读取或创建本地访问令牌。
// 优先级：BF_TOKEN 环境变量 > token 文件（首次自动生成）。
func localToken() string {
	if v := strings.TrimSpace(os.Getenv("BF_TOKEN")); v != "" {
		return v
	}
	p := tokenFile()
	if b, err := os.ReadFile(p); err == nil {
		if v := strings.TrimSpace(string(b)); v != "" {
			return v
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		// 极端情况下退回时间无关的常量也不安全；直接报错让调用方拒绝启动。
		return ""
	}
	tok := hex.EncodeToString(buf)
	_ = os.MkdirAll(configDir(), 0700)
	_ = os.WriteFile(p, []byte(tok+"\n"), 0600)
	return tok
}

// withAuth 对 /api/* 强制校验令牌；静态审批页本身不校验（但页内请求需带令牌）。
// 使用常量时间比较，避免时序侧信道。
func withAuth(next http.Handler, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		supplied := ""
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			supplied = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		}
		if supplied == "" {
			supplied = strings.TrimSpace(r.Header.Get("X-Sight-Browse-Token"))
		}
		if token == "" || subtle.ConstantTimeCompare([]byte(supplied), []byte(token)) != 1 {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"error":"未授权：缺少或错误的本地令牌。请从 ~/.sight-browse/token 读取并设置 Authorization: Bearer <token>"}`)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// cmdToken 打印本地令牌，便于 agent / 脚本从受信任的本地环境读取。
func cmdToken() {
	tok := localToken()
	if tok == "" {
		fmt.Fprintln(os.Stderr, "生成令牌失败")
		os.Exit(1)
	}
	fmt.Println(tok)
}
