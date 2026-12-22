package main

import (
	"sync/atomic"

	"github.com/mxschmitt/playwright-go"
)

// agentNavigationActive 仅在 Agent 任务执行期间为 true：
// 期间所有文档导航都必须通过逐站授权/robots 校验，阻断 Agent 触发的链接点击、重定向与弹窗绕行；
// 用户手动浏览（含新标签页搜索、地址栏输入）不受此拦截，保持普通浏览器体验。
var agentNavigationActive atomic.Bool

// installNavigationGuard 在浏览器上下文的请求层前置拦截导航，
// 覆盖链接点击、表单提交、JS 跳转、跨域重定向和新窗口——这些是 Navigate() 前置检查覆盖不到的路径。
// 只拦截文档类导航请求（document / 主框架），不碰页面内子资源，避免误伤。
func installNavigationGuard(ctx playwright.BrowserContext) {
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
		dec := globalTrust.QuickCheck(req.URL())
		if dec.Allowed {
			_ = route.Continue()
			return
		}
		// 未授权目标直接中止：重定向链在发出前就被掐断，不会真正加载。
		_ = route.Abort()
	})
}
