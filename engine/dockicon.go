package main

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

//go:embed assets/AppIcon.icns
var appIconICNS []byte

// 品牌化浏览器（macOS）
//
// Playwright 启动的是 Playwright 缓存里的 "Google Chrome for Testing.app"。
// 直接改它内部的 app.icns 会被 LaunchServices / Dock 的图标缓存忽略，而且
// bundle 名称仍是 "Google Chrome for Testing"，Dock 和菜单栏都显示谷歌的名字。
//
// 这里的做法：把原版 Chrome for Testing.app 克隆（APFS clone，几乎不占额外磁盘）
// 到 ~/.sight-browse/browser/Sight Browse.app，改写 Info.plist 的显示名称并
// 替换为项目图标，再启动这份副本。原版缓存保持不动，Playwright 仍按版本管理它。

const (
	brandedAppName  = "Sight Browse.app"
	brandedBundleID = "com.sight-browse.browser"
)

// brandedSourceApp 返回 Playwright 缓存里当前 Chromium 的 .app 路径。
func brandedSourceApp() string {
	uc, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	root := filepath.Join(uc, "ms-playwright")
	var patterns []string
	// 优先与当前 driver 的期望 revision 对齐。
	if rev := strings.TrimSpace(inspectRuntime().Revision); rev != "" {
		patterns = append(patterns, filepath.Join(root, "chromium-"+rev, "chrome-mac*", "*.app"))
	}
	patterns = append(patterns, filepath.Join(root, "chromium-*", "chrome-mac*", "*.app"))
	for _, p := range patterns {
		apps, _ := filepath.Glob(p)
		sort.Sort(sort.Reverse(sort.StringSlice(apps)))
		for _, app := range apps {
			if chromeExecutable(app) != "" && pathExists(filepath.Join(app, "Contents", "Info.plist")) {
				return app
			}
		}
	}
	return ""
}

// chromeExecutable 返回 .app 内 Contents/MacOS 下的主可执行文件。
func chromeExecutable(app string) string {
	entries, err := os.ReadDir(filepath.Join(app, "Contents", "MacOS"))
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			return filepath.Join(app, "Contents", "MacOS", e.Name())
		}
	}
	return ""
}

// ensureBrandedBrowser 准备并返回品牌化浏览器可执行文件路径；
// 非 macOS 或找不到 Chromium 时返回空字符串（调用方回退到默认 Playwright 启动）。
func ensureBrandedBrowser() string {
	if runtime.GOOS == "windows" {
		return ensureBrandedBrowserWindows()
	}
	if runtime.GOOS != "darwin" {
		return ""
	}
	src := brandedSourceApp()
	if src == "" {
		return ""
	}
	// 旧版本曾直接替换 Playwright 缓存里的图标；若发现备份则恢复原版，保持缓存干净。
	restoreOriginalPlaywrightIcon(src)

	root := filepath.Join(configDir(), "browser")
	dst := filepath.Join(root, brandedAppName)
	marker := filepath.Join(root, ".source")
	exe := filepath.Join(dst, "Contents", "MacOS", filepath.Base(chromeExecutable(src)))

	fp := brandFingerprint(src)
	if pathExists(exe) && fileHasContent(marker, fp) && brandedIconOK(dst) {
		return exe
	}

	if err := os.MkdirAll(root, 0700); err != nil {
		return ""
	}
	tmp := filepath.Join(root, ".building.app")
	_ = os.RemoveAll(tmp)
	if err := cloneAppBundle(src, tmp); err != nil {
		return ""
	}
	brandAppBundle(tmp)
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.RemoveAll(dst)
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.RemoveAll(tmp)
			return ""
		}
	}
	_ = os.WriteFile(marker, []byte(fp), 0600)
	registerBundle(dst)
	return exe
}

// brandFingerprint 标识源 bundle 的版本，源更换或更新后自动重建副本。
func brandFingerprint(src string) string {
	st, err := os.Stat(src)
	mod := int64(0)
	if err == nil {
		mod = st.ModTime().UnixNano()
	}
	sum := sha256.Sum256(appIconICNS)
	return fmt.Sprintf("v3|%s|%d|%x", src, mod, sum[:8])
}

func fileHasContent(path, want string) bool {
	b, err := os.ReadFile(path)
	return err == nil && strings.TrimSpace(string(b)) == want
}

// cloneAppBundle 用 APFS clonefile 克隆 .app（写时复制，几乎不占额外空间），失败时退回 ditto。
func cloneAppBundle(src, dst string) error {
	_ = os.RemoveAll(dst)
	if err := exec.Command("cp", "-cR", src, dst).Run(); err == nil {
		return nil
	}
	if err := exec.Command("ditto", src, dst).Run(); err == nil {
		return nil
	}
	_ = os.RemoveAll(dst)
	return fmt.Errorf("克隆浏览器失败: %s", src)
}

// brandAppBundle 修改副本的显示名称与图标（不改可执行名，Playwright 仍可启动）。
func brandAppBundle(app string) {
	plist := filepath.Join(app, "Contents", "Info.plist")
	// 独立 Bundle ID：避免 IconServices 用原版 Chrome 的 Bundle ID 命中旧图标缓存。
	// 删除 CFBundleIconName：原版用它指向 Assets.car 里的谷歌图标，会盖过 app.icns；
	// 删掉后系统改用 CFBundleIconFile=app.icns，即项目图标。
	_ = exec.Command("/usr/libexec/PlistBuddy",
		"-c", "Set :CFBundleName Sight Browse",
		"-c", "Set :CFBundleDisplayName Sight Browse",
		"-c", "Set :CFBundleIdentifier "+brandedBundleID,
		plist).Run()
	_ = exec.Command("/usr/libexec/PlistBuddy", "-c", "Delete :CFBundleIconName", plist).Run()
	_ = exec.Command("/usr/libexec/PlistBuddy", "-c", "Delete :CFBundleIconName",
		filepath.Join(app, "Contents", "Frameworks", "Google Chrome for Testing Framework.framework",
			"Versions", "Current", "Helpers", "Google Chrome for Testing Helper (Alerts).app", "Contents", "Info.plist")).Run()

	icon := filepath.Join(app, "Contents", "Resources", "app.icns")
	if info, err := os.Stat(icon); err == nil && !info.IsDir() {
		_ = os.WriteFile(icon, appIconICNS, 0644)
	}
	_ = os.Chtimes(app, time.Now(), time.Now())
}

// registerBundle 通知 LaunchServices 重新登记副本，确保 Dock / 菜单栏立即使用新名称与图标。
func registerBundle(app string) {
	lsregister := "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	if pathExists(lsregister) {
		_ = exec.Command(lsregister, "-f", app).Run()
	}
}

func brandedIconOK(app string) bool {
	b, err := os.ReadFile(filepath.Join(app, "Contents", "Resources", "app.icns"))
	if err != nil {
		return false
	}
	return sha256.Sum256(b) == sha256.Sum256(appIconICNS)
}

// restoreOriginalPlaywrightIcon 把旧版本对 Playwright 缓存图标做的就地替换还原。
func restoreOriginalPlaywrightIcon(app string) {
	icon := filepath.Join(app, "Contents", "Resources", "app.icns")
	backup := icon + ".sight-browse-original"
	if b, err := os.ReadFile(backup); err == nil {
		_ = os.WriteFile(icon, b, 0644)
		_ = os.Remove(backup)
	}
}

// browserIconStatus 返回当前图标状态，供 status 展示。
func browserIconStatus() string {
	if runtime.GOOS == "windows" {
		return windowsIconStatus()
	}
	if runtime.GOOS != "darwin" {
		return "n/a"
	}
	dst := filepath.Join(configDir(), "browser", brandedAppName)
	if pathExists(dst) && brandedIconOK(dst) {
		return "custom (Sight Browse)"
	}
	return "default"
}
