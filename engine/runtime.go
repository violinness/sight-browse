package main

// 浏览器运行时管理：init / update / status。
// 版本固定由 playwright-go 绑定（driver + 对应 Chromium），保证各机器行为一致。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mxschmitt/playwright-go"
)

const (
	appVersion    = "1.4.12"
	driverVersion = "1.62.1" // 与 playwright-go v0.6201.1 内置 CLI 一致
)

// cacheRoots 返回 driver 与浏览器缓存根目录（跨平台，与 playwright-go 默认一致）。
func cacheRoots() (driverRoot, browserRoot string, err error) {
	uc, err := os.UserCacheDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(uc, "ms-playwright-go"), filepath.Join(uc, "ms-playwright"), nil
}

// expectedRevision 从已安装 driver 的 browsers.json 读出期望的 Chromium 修订号。
func expectedRevision(driverDir string) string {
	b, err := os.ReadFile(filepath.Join(driverDir, "package", "browsers.json"))
	if err != nil {
		return ""
	}
	var doc struct {
		Browsers []struct {
			Name     string `json:"name"`
			Revision string `json:"revision"`
		} `json:"browsers"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return ""
	}
	for _, br := range doc.Browsers {
		if br.Name == browserName() {
			return br.Revision
		}
	}
	return ""
}

// runtimeStatus 汇总当前运行时状态（供 status 命令与 update 前后展示）。
type runtimeStatus struct {
	DriverDir       string
	DriverReady     bool
	BrowserRoot     string
	BrowserDir      string
	Revision        string
	BrowserReady    bool
	DriverSize      int64
	BrowserSize     int64
	OldBrowsers     []string // 旧版本浏览器缓存（可手动清理释放空间）
	OldBrowserBytes int64
}

func inspectRuntime() runtimeStatus {
	var st runtimeStatus
	driverRoot, browserRoot, err := cacheRoots()
	if err != nil {
		return st
	}
	st.DriverDir = filepath.Join(driverRoot, driverVersion)
	st.BrowserRoot = browserRoot
	if fi, err := os.Stat(filepath.Join(st.DriverDir, "package", "cli.js")); err == nil && !fi.IsDir() {
		st.DriverReady = true
	}
	st.DriverSize = dirSize(st.DriverDir)

	st.Revision = expectedRevision(st.DriverDir)
	if st.Revision != "" {
		st.BrowserDir = filepath.Join(browserRoot, browserName()+"-"+st.Revision)
		st.BrowserReady = browserInstalled(st.BrowserDir)
		st.BrowserSize = dirSize(st.BrowserDir)
	}

	// 列出同前缀的旧版本缓存（只列不删）
	entries, _ := os.ReadDir(browserRoot)
	prefix := browserName() + "-"
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		full := filepath.Join(browserRoot, e.Name())
		if full == st.BrowserDir {
			continue
		}
		st.OldBrowsers = append(st.OldBrowsers, full)
		st.OldBrowserBytes += dirSize(full)
	}
	sort.Strings(st.OldBrowsers)
	return st
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// browserInstalled 跨平台判断浏览器缓存是否完整（Playwright 安装完成会写标记文件）。
func browserInstalled(dir string) bool {
	if !pathExists(filepath.Join(dir, "INSTALLATION_COMPLETE")) {
		return false
	}
	for _, rel := range []string{
		"chrome-linux/chrome", "chrome-linux64/chrome",
		"chrome-win/chrome.exe", "chrome-win64/chrome.exe",
	} {
		if pathExists(filepath.Join(dir, rel)) {
			return true
		}
	}
	// macOS: chrome-mac / chrome-mac-arm64 / chrome-mac-x64
	matches, _ := filepath.Glob(filepath.Join(dir, "chrome-mac*"))
	return len(matches) > 0
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func fmtSize(b int64) string {
	if b < 1024*1024 {
		return fmt.Sprintf("%d KB", b/1024)
	}
	return fmt.Sprintf("%.0f MB", float64(b)/(1024*1024))
}

func hasForceFlag() bool {
	for _, a := range os.Args[2:] {
		if a == "--force" || a == "-f" {
			return true
		}
	}
	return false
}

// installRuntime 调用 playwright.Install 下载 driver + 浏览器。
// 官方 CDN 失败时自动切国内镜像重试（国内网络常见 IPv6/连接重置问题）。
func installRuntime(force bool, action string) error {
	st := inspectRuntime()
	if force {
		// 只强清 driver 缓存，不预删浏览器：若下载失败，用户仍保有可用浏览器
		fmt.Println("强制重装：重新下载驱动...")
		if st.DriverDir != "" {
			_ = os.RemoveAll(st.DriverDir)
		}
	}
	if action == "init" {
		fmt.Printf("正在安装 Playwright 驱动 %s 与浏览器 %s（首次约需下载 300MB+）...\n",
			driverVersion, browserName())
	} else {
		fmt.Printf("正在校验并补齐 Playwright 驱动 %s 与浏览器 %s...\n",
			driverVersion, browserName())
	}
	newOpts := func() *playwright.RunOptions {
		return &playwright.RunOptions{Browsers: []string{browserName()}, Verbose: true}
	}
	if err := playwright.Install(newOpts()); err == nil {
		return nil
	} else if os.Getenv("PLAYWRIGHT_DOWNLOAD_HOST") != "" || os.Getenv("BF_NO_MIRROR_FALLBACK") == "1" {
		return err
	}
	fmt.Println("官方源下载失败，自动切换国内镜像重试（浏览器 + 驱动 npm/Node）...")
	os.Setenv("PLAYWRIGHT_DOWNLOAD_HOST", "https://cdn.npmmirror.com/binaries/playwright")
	os.Setenv("PLAYWRIGHT_GO_NPM_REGISTRY", "https://registry.npmmirror.com")
	os.Setenv("NODE_MIRROR", "https://npmmirror.com/mirrors/node")
	return playwright.Install(newOpts())
}

func cmdInit() {
	force := hasForceFlag()
	if !force {
		st := inspectRuntime()
		if st.DriverReady && st.BrowserReady {
			fmt.Printf("✓ 浏览器运行时已就绪（driver %s / chromium-%s），无需重复安装。\n",
				driverVersion, st.Revision)
			fmt.Println("  如需强制重装驱动，运行: sight-browse init --force")
			fmt.Println("  如需重下浏览器，先删除 status 中显示的浏览器目录再运行 init")
			return
		}
	}
	if err := installRuntime(force, "init"); err != nil {
		fmt.Fprintln(os.Stderr, "安装失败:", err)
		os.Exit(1)
	}
	fmt.Println("\n✓ 初始化完成。现在可以运行 sight-browse serve 或 sight-browse mcp")
}

func cmdUpdate() {
	force := hasForceFlag()
	before := inspectRuntime()
	fmt.Println("sight-browse 运行时更新")
	fmt.Printf("  目标版本: driver %s / chromium-%s\n", driverVersion, expectedFromBrowsersJSON())
	fmt.Printf("  当前状态: driver=%v  browser=%v\n", before.DriverReady, before.BrowserReady)
	if force {
		fmt.Println("  模式: 强制重装（--force）")
	} else {
		fmt.Println("  模式: 增量修复（补齐缺失或受损文件）")
	}
	if err := installRuntime(force, "update"); err != nil {
		fmt.Fprintln(os.Stderr, "更新失败:", err)
		os.Exit(1)
	}
	after := inspectRuntime()
	fmt.Printf("\n✓ 更新完成: driver=%v  chromium-%s\n", after.DriverReady, after.Revision)
	fmt.Println("  提示: Chromium 版本由本二进制绑定的 Playwright 决定；若需升级到更新版本，请同时更新 sight-browse 二进制。")
}

func expectedFromBrowsersJSON() string {
	st := inspectRuntime()
	if st.Revision == "" {
		return "(安装后确定)"
	}
	return st.Revision
}

func cmdStatus() {
	st := inspectRuntime()
	fmt.Println("sight-browse 运行时状态")
	fmt.Println("----------------------------------------------")
	fmt.Printf("  程序版本      : %s\n", appVersion)
	fmt.Printf("  当前内核      : %s\n", activeBrowserEngine())
	fmt.Printf("  期望驱动      : playwright %s\n", driverVersion)
	fmt.Printf("  驱动目录      : %s\n", st.DriverDir)
	fmt.Printf("  驱动已安装    : %v (%s)\n", yesNo(st.DriverReady), fmtSize(st.DriverSize))
	if st.Revision != "" {
		fmt.Printf("  期望浏览器    : %s-%s\n", browserName(), st.Revision)
		fmt.Printf("  浏览器目录    : %s\n", st.BrowserDir)
		fmt.Printf("  浏览器已安装  : %v (%s)\n", yesNo(st.BrowserReady), fmtSize(st.BrowserSize))
	}
	fmt.Printf("  浏览器图标    : %s\n", browserIconStatus())
	fmt.Println("----------------------------------------------")
	if runtimeReadyForActiveEngine(st) {
		if activeBrowserEngine() == "msedge" {
			fmt.Println("  ✓ 运行时就绪（Microsoft Edge 内核），可直接 serve / mcp")
		} else {
			fmt.Println("  ✓ 运行时就绪，可直接 serve / mcp")
		}
	} else {
		fmt.Println("  ✗ 运行时未就绪，请运行: sight-browse init")
	}
	if len(st.OldBrowsers) > 0 {
		fmt.Printf("\n  旧版本浏览器缓存 %d 项，占用 %s（可手动删除释放空间）：\n",
			len(st.OldBrowsers), fmtSize(st.OldBrowserBytes))
		for _, p := range st.OldBrowsers {
			fmt.Println("   -", p)
		}
	}
}

func yesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}

// printUsageNotice 在 stderr 输出一次简短用途告知，不干扰 MCP 的 stdout 协议。
func printUsageNotice() {
	if os.Getenv("BF_NO_NOTICE") == "1" {
		return
	}
	fmt.Fprintln(os.Stderr, "sight-browse | Source-Available（非开源）| 仅限自有系统与已授权站点；禁止未授权采集、绕过风控及未经许可的商用。详见 LICENSE")
}

// runtimeReadyForActiveEngine 判断当前内核所需的运行时是否就绪：
// Edge 内核只需 Playwright driver（系统已安装 Edge）；内置 Chromium 还需要 Chromium 本身。
func runtimeReadyForActiveEngine(st runtimeStatus) bool {
	if !st.DriverReady {
		return false
	}
	return activeBrowserEngine() == "msedge" || st.BrowserReady
}

// 供 health 接口展示运行时版本。
func runtimeHealth() map[string]interface{} {
	st := inspectRuntime()
	port, portSource := resolvePort()
	engine := activeBrowserEngine()
	browserReady := st.BrowserReady
	if engine == "msedge" {
		browserReady = edgeAvailable()
	}
	return map[string]interface{}{
		"status":        "ok",
		"engine":        "sight-browse",
		"version":       appVersion,
		"port":          port,
		"port_source":   portSource,
		"instance":      readInstance(),
		"browser":       engine,
		"driver":        driverVersion,
		"driver_ready":  st.DriverReady,
		"browser_ready": browserReady,
	}
}
