package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/mxschmitt/playwright-go"
)

// cmdLogin 有头打开一个站点让用户手动登录，导出 storage state 保存到 profile 文件。
// agent 任务用同一 profile 时会自动加载这些登录态。
func cmdLogin() {
	if len(os.Args) < 3 {
		fmt.Println("用法: sight-browse login <url> [profile]")
		fmt.Println("示例: sight-browse login https://example.com work")
		fmt.Println("      sight-browse login https://example.com   (使用 default profile)")
		os.Exit(1)
	}
	url := os.Args[2]
	profile := "default"
	if len(os.Args) >= 4 {
		profile = os.Args[3]
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		url = "https://" + url
	}

	stateFile, err := profileStateFile(profile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "profile 路径错误:", err)
		os.Exit(1)
	}

	fmt.Println("sight-browse 登录助手")
	fmt.Printf("  Profile: %s\n", profile)
	fmt.Printf("  登录态将保存到: %s\n", stateFile)
	fmt.Printf("  正在打开: %s\n\n", url)
	fmt.Println("请在弹出的浏览器窗口中完成登录。")

	pw, err := playwright.Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动失败（先运行 sight-browse init）:", err)
		os.Exit(1)
	}
	defer pw.Stop()

	launchOpts := playwright.BrowserTypeLaunchOptions{
		Headless: playwright.Bool(false), // 登录必须显示窗口
	}
	if activeBrowserEngine() == "msedge" {
		launchOpts.Channel = playwright.String("msedge")
	} else if exe := ensureBrandedBrowser(); exe != "" {
		launchOpts.ExecutablePath = playwright.String(exe)
	}
	browser, err := pw.Chromium.Launch(launchOpts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "打开浏览器失败:", err)
		os.Exit(1)
	}
	defer browser.Close()

	ctxOpts := playwright.BrowserNewContextOptions{}
	if probe, e := browser.NewContext(); e == nil {
		if p, e := probe.NewPage(); e == nil {
			if raw, e := p.Evaluate("() => navigator.userAgent"); e == nil {
				if realUA, ok := raw.(string); ok {
					ctxOpts.UserAgent = playwright.String(globalTrust.UserAgent(realUA))
				}
			}
		}
		probe.Close()
	}
	ctx, err := browser.NewContext(ctxOpts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "创建上下文失败:", err)
		os.Exit(1)
	}
	page, err := ctx.NewPage()
	if err != nil {
		fmt.Fprintln(os.Stderr, "创建页面失败:", err)
		os.Exit(1)
	}
	if _, err := page.Goto(url); err != nil {
		fmt.Fprintln(os.Stderr, "打开页面失败:", err)
		os.Exit(1)
	}

	fmt.Println("\n登录完成后，回到这里按回车保存登录态并关闭浏览器...")
	reader := bufio.NewReader(os.Stdin)
	_, _ = reader.ReadString('\n')

	// 导出 cookies + localStorage 到文件（权限 0600，仅本人可读）
	if _, err := ctx.StorageState(playwright.BrowserContextStorageStateOptions{Path: playwright.String(stateFile)}); err != nil {
		fmt.Fprintln(os.Stderr, "保存登录态失败:", err)
		os.Exit(1)
	}
	_ = os.Chmod(stateFile, 0600)

	fmt.Printf("✓ 登录态已保存到 profile「%s」\n", profile)
	fmt.Println("  之后让 agent 用同一 profile 即可自动带上登录态：")
	fmt.Printf("  启动 MCP/serve 时设置 BF_PROFILE=%s\n", profile)
}
