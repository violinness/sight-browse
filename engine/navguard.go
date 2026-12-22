package main

import (
	"github.com/mxschmitt/playwright-go"
)

// installNavigationGuard 在浏览器上下文的请求层前置拦截导航，
// 覆盖链接点击、表单提交、JS 跳转、跨域重定向和新窗口——这些是 Navigate() 前置检查覆盖不到的路径。
// 只拦截文档类导航请求（document / 主框架），不碰页面内子资源，避免误伤。
func installNavigationGuard(ctx playwright.BrowserContext) {
	_ = ctx.Route("**/*", func(route playwright.Route) {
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
