package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// 窗口内域名授权：Agent 需要访问未授权域名时，不再只返回一条「去终端执行 allow」的错误，
// 而是在可见窗口中弹出授权页，用户点「仅本次允许 / 始终允许 / 拒绝」即可继续或中断任务。
// 使用本地 HTTP + 作用域令牌机制（见 auth.go / main.go）。

const (
	consentStatusPending  = "pending"
	consentApprovedOnce   = "approved_once"
	consentApprovedAlways = "approved_always"
	consentRejected       = "rejected"
	consentTimeout        = 120 * time.Second
)

// ConsentRequest 是一次域名授权请求，同时通过 /api/consent 暴露给授权页。
type ConsentRequest struct {
	ID        string `json:"id"`
	Domain    string `json:"domain"`
	Reason    string `json:"reason"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

var (
	consentMu      sync.Mutex
	consentPending *ConsentRequest
	consentDecide  chan string
	consentHooks   ConsentHooks
)

// ConsentHooks 由 serve/desktop 注入：OnRequest 在可见窗口打开授权页并报告是否成功，
// OnDone 在决策后收起页面并回到原标签。
type ConsentHooks struct {
	OnRequest func(ConsentRequest) bool
	OnDone    func()
}

func SetConsentHooks(onRequest func(ConsentRequest) bool, onDone func()) {
	consentHooks = ConsentHooks{OnRequest: onRequest, OnDone: onDone}
}

// PendingConsent 返回当前待处理的授权请求。
func PendingConsent() (ConsentRequest, bool) {
	consentMu.Lock()
	defer consentMu.Unlock()
	if consentPending == nil {
		return ConsentRequest{}, false
	}
	return *consentPending, true
}

// ResolveConsent 由用户本人（授权页或测试）做出决策：once / always / reject。
func ResolveConsent(id, decision string) (ConsentRequest, error) {
	consentMu.Lock()
	defer consentMu.Unlock()
	if consentPending == nil {
		return ConsentRequest{}, fmt.Errorf("当前没有待授权的域名")
	}
	req := *consentPending
	if id != "" && id != req.ID {
		return req, fmt.Errorf("该授权请求已过期，请等待新的授权页")
	}
	switch decision {
	case "once", "approve":
		req.Status = consentApprovedOnce
	case "always":
		req.Status = consentApprovedAlways
	case "reject", "deny":
		req.Status = consentRejected
	default:
		return req, fmt.Errorf("未知决策: %s（可用 once / always / reject）", decision)
	}
	if consentDecide != nil {
		select {
		case consentDecide <- decision:
		default:
		}
	}
	consentPending = nil
	return req, nil
}

// AskDomainConsent 在 Agent 访问未授权域名时弹出窗口内授权页并等待用户决定。
// 返回用户选择的授权结果（consentApprovedOnce / consentApprovedAlways），
// 拒绝、超时、任务取消或没有可用界面时返回空串（不可继续访问）。
// ctx 取消时立即返回（不再空等授权超时）。
// 「仅本次允许」只记录在内存，由执行器在当前任务结束时清理（见 RemoveOnce）。
func AskDomainConsent(ctx context.Context, domain, reason string) string {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ""
	}
	if domain == "" || consentHooks.OnRequest == nil {
		return ""
	}
	// 用户可能已经在终端授权过：先热加载确认，避免多弹一个页面。
	globalTrust.ReloadIfChanged()
	if dec := globalTrust.QuickCheck("https://" + domain + "/"); dec.Allowed {
		return consentApprovedAlways
	}
	req := ConsentRequest{
		ID:        hashString(fmt.Sprintf("%s:%d", domain, time.Now().UnixNano())),
		Domain:    domain,
		Reason:    reason,
		Status:    consentStatusPending,
		CreatedAt: time.Now().Format(time.RFC3339),
	}
	decide := make(chan string, 1)
	consentMu.Lock()
	consentPending = &req
	consentDecide = decide
	consentMu.Unlock()
	if !consentHooks.OnRequest(req) {
		consentMu.Lock()
		if consentPending != nil && consentPending.ID == req.ID {
			consentPending = nil
		}
		consentMu.Unlock()
		return ""
	}
	defer func() {
		consentMu.Lock()
		if consentPending != nil && consentPending.ID == req.ID {
			consentPending = nil
		}
		consentMu.Unlock()
		if consentHooks.OnDone != nil {
			consentHooks.OnDone()
		}
	}()

	deadline := time.Now().Add(consentTimeout)
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case decision := <-decide:
			switch decision {
			case "once", "approve":
				globalTrust.AllowOnce(domain)
				logInfo("域名授权 %s: 仅本次任务允许", domain)
				return consentApprovedOnce
			case "always":
				if _, err := globalTrust.SetGrant(domain, "allow"); err == nil {
					_ = globalTrust.Save()
				}
				logInfo("域名授权 %s: 始终允许", domain)
				return consentApprovedAlways
			default:
				logWarn("域名授权 %s: 用户拒绝", domain)
				return ""
			}
		case <-ctx.Done():
			logWarn("域名授权 %s: 任务已取消", domain)
			return ""
		case <-ticker.C:
			// 用户在终端里 allow/deny 时立即生效，不必等到授权页超时。
			globalTrust.ReloadIfChanged()
			dec := globalTrust.QuickCheck("https://" + domain + "/")
			if dec.Allowed {
				logInfo("域名授权 %s: 已在终端授权", domain)
				return consentApprovedAlways
			}
			if dec.Kind == AccessDenied {
				logWarn("域名授权 %s: 用户已拒绝", domain)
				return ""
			}
			if time.Now().After(deadline) {
				logWarn("域名授权 %s: 等待超时", domain)
				return ""
			}
		}
	}
}
