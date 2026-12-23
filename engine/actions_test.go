package main

import (
	"strings"
	"testing"
)

func TestLooksLikeRefAndNaturalSort(t *testing.T) {
	if !looksLikeRef("e12") {
		t.Fatal("e12 应是合法引用")
	}
	for _, bad := range []string{"", "e", "n12", "e1x", "12"} {
		if looksLikeRef(bad) {
			t.Fatalf("%q 不应被当作引用", bad)
		}
	}
	els := []Element{{ID: "e10"}, {ID: "e2"}, {ID: "e1"}}
	sortElements(els)
	if els[0].ID != "e1" || els[1].ID != "e2" || els[2].ID != "e10" {
		t.Fatalf("ref 应按数字自然排序, got %v", []string{els[0].ID, els[1].ID, els[2].ID})
	}
}

func TestSelectPressHoverSteps(t *testing.T) {
	e := NewEngine(&MockDriver{})
	res := e.Execute(Task{SessionID: "act", Options: DefaultOptions(), Steps: []Step{
		{Action: "navigate", URL: "http://localhost/"},
		{Action: "select", Target: "搜索框", Value: "b"},
		{Action: "press", Target: "搜索框", Value: "Enter"},
		{Action: "press", Value: "Escape"},
		{Action: "hover", Target: "搜索"},
	}})
	if !res.Success {
		t.Fatalf("动作任务应成功: success=%v err=%s trace=%+v", res.Success, res.Error, res.Trace)
	}
	if res.Trace[2].Detail == "" || !strings.Contains(res.Trace[3].Detail, "Escape") {
		t.Fatalf("动作详情缺失: %+v", res.Trace)
	}
}

func TestSelectWithoutPageFails(t *testing.T) {
	e := NewEngine(&MockDriver{})
	res := e.Execute(Task{SessionID: "none", Options: DefaultOptions(), Steps: []Step{
		{Action: "select", Target: "搜索框", Value: "b"},
	}})
	if res.Success {
		t.Fatal("没有页面时 select 不应成功")
	}
}

func TestDeltaIncludesValueAndChecked(t *testing.T) {
	ck := true
	snap := PageSnapshot{URL: "https://example.com/", Elements: []Element{
		{Role: "checkbox", Tag: "input", Name: "同意", Value: "on", Checked: &ck},
	}}
	d := computeDelta(map[string]Element{}, "", snap)
	if len(d.Added) != 1 || d.Added[0].Checked == nil || !*d.Added[0].Checked {
		t.Fatalf("增量应保留勾选状态: %+v", d.Added)
	}
	line := deltaElementLine("+", d.Added[0])
	if !strings.Contains(line, "勾选=true") || !strings.Contains(line, "值=on") {
		t.Fatalf("增量文本缺少状态: %s", line)
	}
}

func TestDeltaDetectsValueAndCheckedChange(t *testing.T) {
	ck0, ck1 := false, true
	prevEl := []Element{{ID: "e1", Role: "textbox", Tag: "input", Name: "搜索", Value: "a"}}
	prev := elementKeyMap(prevEl)
	if d := computeDelta(prev, "https://example.com/", PageSnapshot{URL: "https://example.com/", Elements: prevEl}); len(d.Changed) != 0 || len(d.Added) != 0 {
		t.Fatalf("相同元素不应有变化: %+v", d)
	}
	cur := []Element{
		{ID: "e1", Role: "textbox", Tag: "input", Name: "搜索", Value: "ab"},
		{ID: "e2", Role: "checkbox", Tag: "input", Name: "同意", Checked: &ck0},
	}
	d := computeDelta(prev, "https://example.com/", PageSnapshot{URL: "https://example.com/", Elements: cur})
	if len(d.Changed) != 1 || d.Changed[0].Value != "ab" {
		t.Fatalf("输入值变化应被识别为 changed: %+v", d.Changed)
	}
	prev2 := elementKeyMap(cur)
	cur2 := []Element{
		{ID: "e1", Role: "textbox", Tag: "input", Name: "搜索", Value: "ab"},
		{ID: "e2", Role: "checkbox", Tag: "input", Name: "同意", Checked: &ck1},
	}
	d2 := computeDelta(prev2, "https://example.com/", PageSnapshot{URL: "https://example.com/", Elements: cur2})
	if len(d2.Changed) != 1 || d2.Changed[0].Checked == nil || !*d2.Changed[0].Checked {
		t.Fatalf("勾选状态变化应被识别为 changed: %+v", d2.Changed)
	}
}
