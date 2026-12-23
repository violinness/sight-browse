package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 敏感操作人工审批闸门：对标 ChatGPT 的敏感操作二次确认，且粒度更细、完全本地。
// 任何 Agent 触发提交/付款/发消息/删除等动作时，引擎暂停并等待用户本人在
// 可见浏览器审批页或终端批准；超时自动拒绝，绝不静默执行。

const (
	approvalPending        = "pending"
	approvalApprovedOnce   = "approved_once"
	approvalApprovedAlways = "approved_always"
	approvalRejected       = "rejected"
)

var sensitiveKeywords = []string{
	"提交订单", "确认订单", "下单", "付款", "支付", "结账", "结算", "购买", "转账",
	"发消息", "发送邮件", "发送", "删除", "注销", "确认提交", "提交",
	"checkout", "place order", "confirm order", "pay now", "purchase",
	"submit", "send message", "delete",
}

type ApprovalRequest struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	Domain    string `json:"domain"`
	Keyword   string `json:"keyword"`
	Detail    string `json:"detail"`
	StepIndex int    `json:"step_index"`
	CreatedAt string `json:"created_at"`
}

// ApprovalHooks 由 serve/desktop 注入，用于在可见窗口中弹审批页并在结束后收起。
type ApprovalHooks struct {
	OnRequest func(ApprovalRequest)
	OnDone    func()
}

var approvalHooks ApprovalHooks

func SetApprovalHooks(onRequest func(ApprovalRequest), onDone func()) {
	approvalHooks = ApprovalHooks{OnRequest: onRequest, OnDone: onDone}
}

func approvalFile() (string, error) {
	if p := os.Getenv("BF_APPROVAL_FILE"); p != "" {
		return p, nil
	}
	// 与其它配置一致使用 configDir()：BF_CONFIG_DIR / 测试隔离对审批状态同样生效。
	dir := configDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "approval.json"), nil
}

func WriteApproval(req ApprovalRequest) error {
	p, err := approvalFile()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(req, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func ReadApproval() (ApprovalRequest, error) {
	var req ApprovalRequest
	p, err := approvalFile()
	if err != nil {
		return req, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return req, err
	}
	err = json.Unmarshal(b, &req)
	return req, err
}

// ResolveApproval 由用户本人调用（CLI 或可见审批页）做出决策。
func ResolveApproval(decision string) (ApprovalRequest, error) {
	req, err := ReadApproval()
	if err != nil {
		return req, err
	}
	if req.Status != approvalPending {
		return req, fmt.Errorf("当前没有待审批操作（状态: %s）", req.Status)
	}
	switch decision {
	case "approve", "once":
		req.Status = approvalApprovedOnce
	case "always":
		req.Status = approvalApprovedAlways
	case "reject":
		req.Status = approvalRejected
	default:
		return req, fmt.Errorf("未知决策: %s（可用 once / always / reject）", decision)
	}
	return req, WriteApproval(req)
}

// SensitiveKeyword 返回文本中命中的敏感词，未命中返回空串。
func SensitiveKeyword(text string) string {
	low := strings.ToLower(text)
	for _, k := range sensitiveKeywords {
		if strings.Contains(low, k) {
			return k
		}
	}
	return ""
}

// waitForApproval 阻塞等待人工决策；超时自动拒绝；任务取消时立即中止（并清理待审批状态）。
func waitForApproval(ctx context.Context, domain, detail, keyword string, stepIndex int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	// 用户可能在其它进程里刚刚修改了 trust.json（长期批准 / 关闭审批）。
	globalTrust.ReloadIfChanged()
	if globalTrust.ApprovalAllows(domain, keyword) {
		return nil
	}
	req := ApprovalRequest{
		ID:        hashString(fmt.Sprintf("%d:%s:%s:%d", stepIndex, domain, detail, time.Now().UnixNano())),
		Status:    approvalPending,
		Domain:    domain,
		Keyword:   keyword,
		Detail:    detail,
		StepIndex: stepIndex,
		CreatedAt: time.Now().Format(time.RFC3339),
	}
	if err := WriteApproval(req); err != nil {
		return fmt.Errorf("写入审批请求失败: %w", err)
	}
	if approvalHooks.OnRequest != nil {
		approvalHooks.OnRequest(req)
	}
	defer func() {
		if approvalHooks.OnDone != nil {
			approvalHooks.OnDone()
		}
	}()

	deadline := time.Now().Add(globalTrust.ApprovalTimeout())
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			if cur, err := ReadApproval(); err == nil && cur.ID == req.ID && cur.Status == approvalPending {
				cur.Status = approvalRejected
				_ = WriteApproval(cur)
			}
			return fmt.Errorf("任务已取消，敏感操作审批已中止")
		default:
		}
		cur, err := ReadApproval()
		if err == nil && cur.ID == req.ID && cur.Status != approvalPending {
			switch cur.Status {
			case approvalApprovedOnce:
				return nil
			case approvalApprovedAlways:
				_ = globalTrust.AddApprovedAction(domain, keyword)
				return nil
			case approvalRejected:
				return fmt.Errorf("用户拒绝了敏感操作: %s", detail)
			}
		}
		select {
		case <-ctx.Done():
			if c, e := ReadApproval(); e == nil && c.ID == req.ID && c.Status == approvalPending {
				c.Status = approvalRejected
				_ = WriteApproval(c)
			}
			return fmt.Errorf("任务已取消，敏感操作审批已中止")
		case <-time.After(250 * time.Millisecond):
		}
	}
	cur, err := ReadApproval()
	if err == nil && cur.ID == req.ID {
		cur.Status = approvalRejected
		_ = WriteApproval(cur)
	}
	return fmt.Errorf("敏感操作等待人工审批超时（%.0fs），已中断；请到可见窗口确认或运行 sight-browse approve",
		globalTrust.ApprovalTimeout().Seconds())
}

func cmdApprove() {
	action := "once"
	if len(os.Args) >= 3 {
		action = os.Args[2]
	}
	req, err := ResolveApproval(action)
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
	switch req.Status {
	case approvalApprovedOnce:
		fmt.Printf("✓ 已批准一次: %s (%s)\n", req.Detail, req.Domain)
	case approvalApprovedAlways:
		fmt.Printf("✓ 已长期批准: %s 的「%s」类操作\n", req.Domain, req.Keyword)
	}
}

func cmdReject() {
	_, err := ResolveApproval("reject")
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
	fmt.Println("✓ 已拒绝该敏感操作，任务已中断")
}
