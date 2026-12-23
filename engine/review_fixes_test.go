package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func serverPort(t *testing.T, raw string) int {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// 普通 HTTP 服务（对任意路径都返回 200）不得被误认成 sight-browse 实例。
func TestHealthCheckRejectsUnrelatedServer(t *testing.T) {
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>hello</html>"))
	}))
	defer impostor.Close()
	if healthCheck(serverPort(t, impostor.URL), impostor.Client()) {
		t.Fatal("普通 HTTP 服务不应被误认成 sight-browse 实例")
	}

	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "ok", "engine": "sight-browse"})
	}))
	defer real.Close()
	if !healthCheck(serverPort(t, real.URL), real.Client()) {
		t.Fatal("真正的 sight-browse health 应通过")
	}
}

func TestScanPortsSkipsImpostor(t *testing.T) {
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer impostor.Close()
	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"engine": "sight-browse"})
	}))
	defer real.Close()

	realPort := serverPort(t, real.URL)
	info := scanPortsForInstance([]int{serverPort(t, impostor.URL), realPort})
	if info == nil || info.Port != realPort {
		t.Fatalf("应跳过冒牌服务并命中真实实例，got %+v", info)
	}
}

func TestRobotsWildcardAndEndAnchor(t *testing.T) {
	robots := "User-agent: *\nDisallow: /*.pdf$\nDisallow: /private/\nAllow: /private/public\n"
	s := newTestTrust(robots, 200)
	cases := map[string]bool{
		"https://example.org/doc/report.pdf":   false,
		"https://example.org/doc/report.pdf?x": true, // $ 锚定：带查询串不再匹配
		"https://example.org/private/a":        false,
		"https://example.org/private/public/b": true, // 更长的 Allow 优先
	}
	for raw, want := range cases {
		u, _ := url.Parse(raw)
		ok, _, _ := s.robotsAllowed(u)
		if ok != want {
			t.Errorf("robotsAllowed(%s) = %v, want %v", raw, ok, want)
		}
	}
}

func TestParseRobotsGroupBoundaries(t *testing.T) {
	groups := parseRobots("User-agent: *\nDisallow: /a\n\nUser-agent: SightBrowse\nDisallow: /b\n")
	if len(groups["*"]) != 1 || groups["*"][0].path != "/a" {
		t.Fatalf("* 组被后面的组污染: %+v", groups["*"])
	}
	if len(groups["sightbrowse"]) != 1 || groups["sightbrowse"][0].path != "/b" {
		t.Fatalf("SightBrowse 组解析错误: %+v", groups["sightbrowse"])
	}
}

// 用户在另一个进程执行 allow 之后，常驻实例应无需重启即可放行。
func TestTrustReloadAfterExternalGrant(t *testing.T) {
	p := filepath.Join(t.TempDir(), "trust.json")
	if err := os.WriteFile(p, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BF_TRUST_FILE", p)
	s, err := LoadTrust()
	if err != nil {
		t.Fatal(err)
	}
	if d := s.CheckAccess("https://example.org/x"); d.Allowed {
		t.Fatal("未授权域名不应放行")
	}
	// 模拟另一个进程里的 sight-browse allow example.org（skip_robots 避免测试联网）
	if err := os.WriteFile(p, []byte(`{"allow":{"example.org":{"scope":"always"}},"skip_robots":{"example.org":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(p, future, future); err != nil {
		t.Fatal(err)
	}
	if d := s.CheckAccess("https://example.org/x"); !d.Allowed {
		t.Fatalf("热加载后应放行: %+v", d)
	}
}

func TestDeltaKeysDistinguishDuplicateElements(t *testing.T) {
	dup := []Element{
		{Role: "button", Tag: "button", Name: "删除"},
		{Role: "button", Tag: "button", Name: "删除"},
	}
	if n := len(elementKeyMap(dup)); n != 2 {
		t.Fatalf("重复元素应生成 2 个不同的 key, got %d", n)
	}
	d := computeDelta(map[string]Element{}, "", PageSnapshot{URL: "https://example.com/", Elements: dup})
	if len(d.Added) != 2 {
		t.Fatalf("两个同名按钮都应算新增, got %+v", d.Added)
	}
}

func TestIndexFoldKeepsOriginalIndexes(t *testing.T) {
	s := "İ 搜索 MacBook"
	start, end := indexFold(s, "搜索")
	if start < 0 || end > len(s) || s[start:end] != "搜索" {
		t.Fatalf("indexFold 返回的索引与原串不对齐: %d,%d", start, end)
	}
	if _, end := indexFold(s, "macbook"); end != len(s) {
		t.Fatalf("大小写不敏感查找应匹配到结尾, end=%d", end)
	}
}

func TestContainsAnyReturnsEarliest(t *testing.T) {
	word, ok := containsAny("xx find yy 搜索 zz", []string{"搜索", "find"})
	if !ok || word != "find" {
		t.Fatalf("应返回文本中最先出现的触发词, got %q", word)
	}
}

func TestScrollStepExecutes(t *testing.T) {
	e := NewEngine(&MockDriver{})
	res := e.Execute(Task{SessionID: "scroll", Options: DefaultOptions(), Steps: []Step{
		{Action: "navigate", URL: "http://localhost/"},
		{Action: "scroll", Target: "下一页"},
	}})
	if !res.Success {
		t.Fatalf("scroll 任务应成功: %s", res.Error)
	}
	if len(res.Trace) != 2 || res.Trace[1].Action != "scroll" || !res.Trace[1].OK {
		t.Fatalf("scroll 步骤未正确执行: %+v", res.Trace)
	}
}

func TestTaskOptionsIsZero(t *testing.T) {
	if !(TaskOptions{}).IsZero() {
		t.Fatal("零值选项应判定为未设置")
	}
	if DefaultOptions().IsZero() {
		t.Fatal("默认选项不应判定为未设置")
	}
}

func TestPlaybookCapEvictsOldest(t *testing.T) {
	c := &Compiler{book: map[string]CompiledGoal{}, bookPath: filepath.Join(t.TempDir(), "pb.json")}
	base := time.Now()
	for i := 0; i < maxPlaybookEntries+5; i++ {
		goal := fmt.Sprintf("目标%d", i)
		c.book[playbookKey(goal, "")] = CompiledGoal{
			Goal:   goal,
			UsedAt: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
		}
	}
	c.save()
	if len(c.book) != maxPlaybookEntries {
		t.Fatalf("内存 playbook 未裁剪: %d", len(c.book))
	}
	b, err := os.ReadFile(c.bookPath)
	if err != nil {
		t.Fatal(err)
	}
	var entries []CompiledGoal
	if err := json.Unmarshal(b, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != maxPlaybookEntries {
		t.Fatalf("落盘条目数 = %d, want %d", len(entries), maxPlaybookEntries)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Goal, "目标") && e.UsedAt == base.Format(time.RFC3339) {
			t.Fatalf("最旧的条目应被淘汰: %s", e.Goal)
		}
	}
}

func TestInstallMCPConfigPreservesModeAndServers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(p, []byte(`{"mcpServers":{"other":{"command":"x"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installMCPConfig(p, "/bin/sight-browse"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0600 {
			t.Fatalf("原文件权限 0600 应保留, got %o", st.Mode().Perm())
		}
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `"other"`) || !strings.Contains(string(b), `"sight-browse"`) {
		t.Fatalf("合并写入破坏了已有配置: %s", b)
	}
}
