package main

import (
	"sync/atomic"

	"github.com/mxschmitt/playwright-go"
)

// agentNavigationActive 仅在 Agent 任务执行期间为 true：
// 期间 Agent 标签页上的文档导航都必须通过逐站授权校验（robots 由 CheckAccess 在 Navigate 前处理），
// 阻断 Agent 触发的链接点击、重定向与弹窗绕行。
// 守卫只作用于 Agent 的活动标签页：用户在任务执行期间手动打开或切换的其他标签页
// 不受拦截，任务结束后守卫自然失效，普通浏览体验不受影响。
var agentNavigationActive atomic.Bool

// navGuardHooks 把导航守卫与驱动状态解耦：
// IsGuardedPage 判断某页面是否受守卫约束（任务开始前已存在的用户标签页不拦）；
// OnBlocked 记录被中止的地址，供执行器在步骤结束后弹出窗口内授权页。
type navGuardHooks struct {
	IsGuardedPage func(playwright.Page) bool
	OnBlocked     func(string)
}

// installNavigationGuard 在浏览器上下文的请求层前置拦截导航，
// 覆盖链接点击、表单提交、JS 跳转、跨域重定向和新窗口——这些是 Navigate() 前置检查覆盖不到的路径。
// 只拦截文档类导航请求（document / 主框架），不碰页面内子资源，避免误伤。
func installNavigationGuard(ctx playwright.BrowserContext, hooks navGuardHooks) {
	_ = ctx.Route("**/*", func(route playwright.Route) {
		if !agentNavigationActive.Load() {
			_ = route.Continue()
			return
		}
		req := route.Request()
		if req == nil {
			_ = route.Continue()
			return
		}
		// 仅对导航类文档请求做逐站授权前置校验；子资源交由站点自行加载。
		if !req.IsNavigationRequest() || req.ResourceType() != "document" {
			_ = route.Continue()
			return
		}
		// 只约束主框架导航：iframe 等子框架文档（嵌入广告/视频/支付/地图）由页面自身加载，
		// 不拦截也不记录，避免误伤已授权页面并误弹域名授权。
		f := req.Frame()
		if f == nil {
			_ = route.Continue()
			return
		}
		if pg := f.Page(); pg == nil || f != pg.MainFrame() {
			_ = route.Continue()
			return
		}
		// 仅约束受控页面（Agent 打开的页面与 JSON 任务期间新出现的标签页）；
		// 任务开始前已存在的用户标签页不做拦截。
		if hooks.IsGuardedPage != nil && !hooks.IsGuardedPage(f.Page()) {
			_ = route.Continue()
			return
		}
		dec := globalTrust.QuickCheck(req.URL())
		if dec.Allowed {
			_ = route.Continue()
			return
		}
		// 未授权目标直接中止：重定向链在发出前就被掐断，不会真正加载。
		if hooks.OnBlocked != nil {
			hooks.OnBlocked(req.URL())
		}
		_ = route.Abort()
	})
}
