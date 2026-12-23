package main

import (
	"encoding/json"
	"strings"
	"testing"
)

type stubTabDriver struct{ tabs []TabInfo }

func (s *stubTabDriver) Tabs() ([]TabInfo, error)            { return s.tabs, nil }
func (s *stubTabDriver) NewTab(string) (*Page, error)        { return &Page{}, nil }
func (s *stubTabDriver) SelectTab(int) (*Page, error)        { return &Page{}, nil }
func (s *stubTabDriver) CloseTab(int) (*Page, error)         { return &Page{}, nil }
func (s *stubTabDriver) ReadAllTabs() ([]TabSnapshot, error) { return nil, nil }
func (s *stubTabDriver) GroupTabs(string) error              { return nil }

func TestTaskNeedsSessionTab(t *testing.T) {
	cases := []struct {
		name     string
		steps    []Step
		wantPage bool
		wantBind bool
	}{
		{"tabs-only", []Step{{Action: "tabs"}}, false, false},
		{"tabs-read", []Step{{Action: "tabs_read"}}, false, false},
		{"tab-group", []Step{{Action: "tab_group", Value: "g"}}, false, false},
		{"tab-open", []Step{{Action: "tab_open", URL: "https://example.com"}}, false, true},
		{"navigate", []Step{{Action: "navigate", URL: "https://example.com"}}, true, true},
		{"navigate+click", []Step{{Action: "navigate", URL: "https://example.com"}, {Action: "click", Target: "Go"}}, true, true},
		{"empty", nil, false, false},
	}
	for _, c := range cases {
		if got := taskNeedsPageTab(c.steps); got != c.wantPage {
			t.Fatalf("%s: taskNeedsPageTab=%v want %v", c.name, got, c.wantPage)
		}
		if got := taskWantsBinding(c.steps); got != c.wantBind {
			t.Fatalf("%s: taskWantsBinding=%v want %v", c.name, got, c.wantBind)
		}
	}
}

func TestResolveTabIndexByStableID(t *testing.T) {
	td := &stubTabDriver{tabs: []TabInfo{
		{Index: 0, ID: "t1", URL: "about:blank"},
		{Index: 1, ID: "t2", URL: "https://a.example/"},
		{Index: 2, ID: "t3", URL: "https://b.example/", Bound: true},
	}}
	idx, err := resolveTabIndex(td, Step{Action: "tab_close", TabID: "t3"})
	if err != nil || idx != 2 {
		t.Fatalf("按 id 解析结果 idx=%d err=%v", idx, err)
	}
	if idx, err := resolveTabIndex(td, Step{Action: "tab_select", TabID: "T2"}); err != nil || idx != 1 {
		t.Fatalf("id 应大小写不敏感: idx=%d err=%v", idx, err)
	}
	if idx, err := resolveTabIndex(td, Step{Action: "tab_close", Index: 1}); err != nil || idx != 1 {
		t.Fatalf("无 tab_id 时沿用 index: idx=%d err=%v", idx, err)
	}
	_, err = resolveTabIndex(td, Step{Action: "tab_close", TabID: "t9"})
	if err == nil || !strings.Contains(err.Error(), "未找到标签 id=t9") || !strings.Contains(err.Error(), "t3") {
		t.Fatalf("找不到 id 时应列出当前标签: %v", err)
	}
}

func TestTabListLineMarksBound(t *testing.T) {
	line := tabListLine([]TabInfo{
		{Index: 0, ID: "t1", URL: "https://a.example/", Bound: true},
		{Index: 1, ID: "t2", URL: ""},
	})
	if !strings.Contains(line, "0=[t1]*https://a.example/") || !strings.Contains(line, "1=[t2]about:blank") {
		t.Fatalf("标签概要不符: %s", line)
	}
}

func TestTabInfoJSONIncludesStableIDAndBound(t *testing.T) {
	raw, _ := json.Marshal(TabInfo{Index: 1, ID: "t3", URL: "https://a/", Active: true, Bound: false})
	s := string(raw)
	for _, want := range []string{`"id":"t3"`, `"active":true`, `"bound":false`} {
		if !strings.Contains(s, want) {
			t.Fatalf("TabInfo JSON 缺 %s: %s", want, s)
		}
	}
}

func TestCaptureScreenshotRejectsOtherSessionWithoutPage(t *testing.T) {
	eng := NewEngine(&MockDriver{})
	eng.activeSession = "alpha"
	if _, err := eng.CaptureScreenshot("beta", ScreenshotOptions{}); err == nil {
		t.Fatal("会话 beta 无页面且窗口属于 alpha，截图应报错而不是截别的会话")
	} else if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "尚无页面") {
		t.Fatalf("错误提示应说明原因: %v", err)
	}
}
