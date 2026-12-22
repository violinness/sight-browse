package main

import (
	"path/filepath"
	"testing"
)

func TestSensitiveKeyword(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"提交订单", "提交订单"},
		{"Pay now", "pay now"},
		{"删除账号", "删除"},
		{"搜索按钮", ""},
		{"下一页", ""},
		{"加入购物车", ""},
	}
	for _, c := range cases {
		if got := SensitiveKeyword(c.text); got != c.want {
			t.Errorf("SensitiveKeyword(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}

func TestApprovalResolveAndTrustGrant(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BF_APPROVAL_FILE", filepath.Join(dir, "approval.json"))
	t.Setenv("BF_TRUST_FILE", filepath.Join(dir, "trust.json"))

	trust, err := LoadTrust()
	if err != nil {
		t.Fatal(err)
	}
	old := globalTrust
	globalTrust = trust
	defer func() { globalTrust = old }()

	req := ApprovalRequest{ID: "r1", Status: approvalPending, Domain: "shop.internal", Keyword: "提交订单", Detail: "点击 [提交订单]"}
	if err := WriteApproval(req); err != nil {
		t.Fatal(err)
	}
	if got, _ := ReadApproval(); got.Status != approvalPending {
		t.Fatalf("expected pending, got %s", got.Status)
	}
	if _, err := ResolveApproval("always"); err != nil {
		t.Fatal(err)
	}
	if trust.ApprovalAllows("shop.internal", "提交订单") {
		t.Fatal("尚未写入长期批准前不应放行")
	}
	// 模拟引擎记录长期批准
	if err := trust.AddApprovedAction("shop.internal", "提交订单"); err != nil {
		t.Fatal(err)
	}
	if !trust.ApprovalAllows("shop.internal", "提交订单") {
		t.Fatal("长期批准应生效")
	}
	if trust.ApprovalAllows("shop.internal", "付款") {
		t.Fatal("长期批准不应扩大到其它敏感词")
	}
	if _, err := ResolveApproval("once"); err == nil {
		t.Fatal("已决策的请求不应再次批准")
	}
}
