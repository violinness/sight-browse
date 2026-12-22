package main

import (
	"math"
	"testing"
)

// TestPctClamped 验证百分比落在 [0,100]，且除数为 0 时返回 0。
func TestPctClamped(t *testing.T) {
	cases := []struct {
		part, whole int
		want        float64
	}{
		{50, 100, 50},
		{-30, 100, 0}, // 负节省 → 0
		{150, 100, 100},
		{10, 0, 0},
		{-10, -5, 0}, // 负除数被防御性拒绝，返回 0
	}
	for _, c := range cases {
		got := pct(c.part, c.whole)
		if math.IsNaN(got) || got < 0 || got > 100 {
			t.Fatalf("pct(%d,%d)=%v 越界", c.part, c.whole, got)
		}
		if got != c.want {
			t.Fatalf("pct(%d,%d)=%v, want %v", c.part, c.whole, got, c.want)
		}
	}
}

// TestGroupForURLExactHost 验证分组按主机名精确匹配，杜绝子串误归类。
func TestGroupForURLExactHost(t *testing.T) {
	groups := map[string][]string{
		"工作": {"https://github.com/violinness/sight-browse", "http://shop.internal:8080/path"},
	}
	if got := groupForURL(groups, "https://github.com/other/repo"); got != "工作" {
		t.Fatalf("同主机应命中分组, got %q", got)
	}
	if got := groupForURL(groups, "https://github.com.evil.net/x"); got != "" {
		t.Fatalf("相似后缀域名不应误命中, got %q", got)
	}
	if got := groupForURL(groups, "https://notgithub.com/x"); got != "" {
		t.Fatalf("包含子串域名不应误命中, got %q", got)
	}
	if got := groupForURL(groups, "http://shop.internal:9999/"); got != "工作" {
		t.Fatalf("同主机不同端口应命中分组, got %q", got)
	}
}

// TestObserveSnapshotNoRace 并发读写会话页面时不应触发竞态（由 -race 检测）。
func TestObserveSnapshotNoRace(t *testing.T) {
	e := NewEngine(&MockDriver{})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 200; i++ {
			e.Execute(Task{SessionID: "race", Steps: []Step{
				{Action: "navigate", URL: "http://localhost/"},
			}, Options: DefaultOptions()})
		}
		close(done)
	}()
	for i := 0; i < 200; i++ {
		e.ObserveSnapshot("race")
	}
	<-done
}
