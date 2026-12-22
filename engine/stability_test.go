package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestCredentialsNeverPersistOrLeak(t *testing.T) {
	dir := t.TempDir()
	c := &Compiler{book: map[string]CompiledGoal{}, bookPath: filepath.Join(dir, "playbooks.json")}
	goal := "登录 用户名 alice 密码 SuperSecret123!"
	cg := c.Compile(GoalRequest{Goal: goal, URL: "https://shop.example.com/",
		Credentials: map[string]string{"user": "alice", "pass": "SuperSecret123!"}})
	if cg.Intent != "login" {
		t.Fatalf("want login, got %s", cg.Intent)
	}
	if len(c.book) != 0 {
		t.Fatal("含凭据的编译结果不应进入 playbook 内存缓存")
	}
	if b, err := os.ReadFile(c.bookPath); err == nil {
		if strings.Contains(string(b), "SuperSecret123") || strings.Contains(string(b), "alice") {
			t.Fatalf("playbooks.json 泄露凭据: %s", b)
		}
	}

	// 执行轨迹同样不得泄露密码
	eng := NewEngine(&MockDriver{})
	res := eng.Execute(cg.Task)
	blob := mustJSON(res) + res.Final.CompactJSON
	if strings.Contains(blob, "SuperSecret123") {
		t.Fatalf("任务结果泄露凭据: %s", blob)
	}

	// 非登录目标也做脱敏清洗
	cg2 := c.Compile(GoalRequest{Goal: "搜索 MacBook 并列出价格", URL: "https://shop.example.com/"})
	if len(c.book) != 1 {
		t.Fatalf("普通目标应缓存，got %d", len(c.book))
	}
	if s := mustJSON(cg2); strings.Contains(s, "SuperSecret123") {
		t.Fatal("普通目标缓存异常")
	}
}

func TestPlaybookKeyUsesResolvedStartURL(t *testing.T) {
	if playbookKey("搜索 iPhone", "https://a.com/?x=1") == playbookKey("搜索 iPhone", "https://b.com/") {
		t.Fatal("不同站点不应命中同一 playbook key")
	}
	if playbookKey("搜索 iPhone", "https://a.com/?x=1") != playbookKey("搜索 iPhone", "https://a.com/?x=2#top") {
		t.Fatal("同站点不同查询/锚点应归一化到同一 key")
	}
	c := &Compiler{book: map[string]CompiledGoal{}, bookPath: filepath.Join(t.TempDir(), "playbooks.json")}
	a := c.Compile(GoalRequest{Goal: "搜索 iPhone", URL: "https://a.com/"})
	b := c.Compile(GoalRequest{Goal: "搜索 iPhone", URL: "https://b.com/"})
	if a.StartURL != "https://a.com/" || b.StartURL != "https://b.com/" {
		t.Fatalf("start url 记录不正确: %q / %q", a.StartURL, b.StartURL)
	}
	if a.Task.Steps[0].URL == b.Task.Steps[0].URL {
		t.Fatal("不同起始 URL 命中了相同缓存")
	}
}

func TestSessionConcurrencyAndIsolation(t *testing.T) {
	e := NewEngine(&MockDriver{})
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = e.session(fmt.Sprintf("s%d", i%8))
		}(i)
	}
	wg.Wait()

	r1 := e.Execute(Task{SessionID: "A", Options: DefaultOptions(),
		Steps: []Step{{Action: "navigate", URL: "https://shop.example.com/"}}})
	if !r1.Success {
		t.Fatalf("会话 A 导航失败: %s", r1.Error)
	}
	r2 := e.Execute(Task{SessionID: "B", Options: DefaultOptions(),
		Steps: []Step{{Action: "click", Target: "搜索"}}})
	if r2.Success || r2.Trust == nil || r2.Trust.Status != "session_isolation" {
		t.Fatalf("空会话 B 不应操作 A 的页面: success=%v trust=%+v", r2.Success, r2.Trust)
	}
	r3 := e.Execute(Task{SessionID: "B", Options: DefaultOptions(),
		Steps: []Step{{Action: "navigate", URL: "https://shop.example.com/"}}})
	if !r3.Success {
		t.Fatalf("会话 B 导航失败: %s", r3.Error)
	}
	r4 := e.Execute(Task{SessionID: "A", Options: DefaultOptions(),
		Steps: []Step{{Action: "extract"}}})
	if !r4.Success {
		t.Fatalf("切回会话 A 失败: %s", r4.Error)
	}
}

func TestRedactHelpers(t *testing.T) {
	s := redact("登录 密码=abc123 以及 abc123", []string{"abc123"})
	if strings.Contains(s, "abc123") {
		t.Fatalf("脱敏失败: %s", s)
	}
	if !isSensitiveTarget("密码输入框") || !isSensitiveTarget("Password") {
		t.Fatal("敏感目标识别失败")
	}
}
