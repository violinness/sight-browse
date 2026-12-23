package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// 脱敏不能吞掉 JSON 结构字符：含 "token" 字样的页面快照脱敏后仍必须是合法 JSON，
// 否则 structuredContent.data.final 会退化成字符串。
func TestRedactKeepsSnapshotJSONValid(t *testing.T) {
	s := `{"u":"https://x/","f":"i,r,n,p,t,v,c","e":[["e1","link","Personal access tokens"],["e2","button","Manage token"]]}`
	got := redact(s, nil)
	if !json.Valid([]byte(got)) {
		t.Fatalf("脱敏后快照 JSON 不合法: %s", got)
	}
	if !strings.Contains(got, `"link"`) || !strings.Contains(got, `"button"`) {
		t.Fatalf("脱敏不应破坏元素字段: %s", got)
	}
	if _, ok := rawJSONOrString(got).(json.RawMessage); !ok {
		t.Fatalf("合法 JSON 快照应保持对象形态: %T", rawJSONOrString(got))
	}
	if out := redact("登录 密码=abc123", []string{"abc123"}); strings.Contains(out, "abc123") {
		t.Fatalf("密码仍应被脱敏: %s", out)
	}
}

func TestCompactSnapshotTupleEncoding(t *testing.T) {
	t.Setenv("BF_SNAPSHOT_FORMAT", "")
	chk := true
	els := []Element{
		{ID: "e1", Role: "link", Name: "Home"},
		{ID: "e2", Role: "textbox", Name: "Search", Placeholder: "Search products", Value: "book"},
		{ID: "e3", Role: "checkbox", Name: "Agree", Checked: &chk},
		{ID: "e4", Role: "button"},
	}
	got := compactSnapshotJSON("http://x/", els)
	want := `{"u":"http://x/","f":"i,r,n,p,t,v,c","e":[["e1","link","Home"],["e2","textbox","Search","Search products","","book"],["e3","checkbox","Agree","","","",true],["e4","button"]]}`
	if got != want {
		t.Fatalf("无键数组快照编码不符:\n got=%s\nwant=%s", got, want)
	}

	// 回退旧对象格式，信息一致。
	t.Setenv("BF_SNAPSHOT_FORMAT", "object")
	gotObj := compactSnapshotJSON("http://x/", els)
	if !strings.Contains(gotObj, `"i":"e1"`) || !strings.Contains(gotObj, `"r":"link"`) {
		t.Fatalf("BF_SNAPSHOT_FORMAT=object 应输出旧对象数组格式: %s", gotObj)
	}
	if strings.Contains(gotObj, `"f":"i,r`) {
		t.Fatalf("对象格式不应带数组图例: %s", gotObj)
	}

	// MockDriver 的精简快照默认走无键数组编码。
	t.Setenv("BF_SNAPSHOT_FORMAT", "")
	snap := (&MockDriver{}).Snapshot(homePage(), true)
	if !strings.Contains(snap.CompactJSON, `"f":"i,r,n,p,t,v,c"`) {
		t.Fatalf("MockDriver 精简快照应使用无键数组编码: %s", snap.CompactJSON)
	}
	if len(snap.Elements) == 0 {
		t.Fatal("快照元素不应为空")
	}
}
