package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

//go:embed assets/AppIcon.icns
var appIconICNS []byte

// applyDockIcon 把 Playwright 下载的 "Google Chrome for Testing.app" 图标替换为
// 项目自己的 AppIcon.icns，解决 macOS Dock / 侧边栏显示谷歌图标的问题。
//
// 设计原则：
//   - 幂等：已替换则跳过（比较 sha256）
//   - 可恢复：原图标备份为 app.icns.sight-browse-original
//   - 只改本机 Playwright 缓存，不改系统、不联网、不伪造浏览器身份
func applyDockIcon() {
	if runtime.GOOS != "darwin" {
		return
	}
	uc, err := os.UserCacheDir()
	if err != nil {
		return
	}
	root := filepath.Join(uc, "ms-playwright")
	apps, _ := filepath.Glob(filepath.Join(root, "chromium-*", "chrome-mac*", "*.app"))
	if len(apps) == 0 {
		return
	}
	sort.Strings(apps)
	wantSum := sha256.Sum256(appIconICNS)
	for _, app := range apps {
		res := filepath.Join(app, "Contents", "Resources")
		icon := filepath.Join(res, "app.icns")
		backup := icon + ".sight-browse-original"
		info, err := os.Stat(icon)
		if err != nil || info.IsDir() {
			continue
		}
		cur, err := os.ReadFile(icon)
		if err == nil {
			sum := sha256.Sum256(cur)
			if sum == wantSum {
				continue // 已经是项目图标
			}
			if _, err := os.Stat(backup); os.IsNotExist(err) {
				_ = os.WriteFile(backup, cur, 0644) // 仅备份一次，保留原版可恢复
			}
		}
		if err := os.WriteFile(icon, appIconICNS, 0644); err != nil {
			continue
		}
		// 通知 macOS 图标缓存刷新（失败不影响功能）
		_ = exec.Command("touch", app).Run()
	}
	refreshDock()
}

// refreshDock 让 Dock 重新读取图标；用 killall 而非重启浏览器。
func refreshDock() {
	if runtime.GOOS != "darwin" {
		return
	}
	_ = exec.Command("killall", "Dock").Run()
}

// restoreDockIcon 恢复 Playwright 原始图标（供维护/排障使用）。
func restoreDockIcon() string {
	if runtime.GOOS != "darwin" {
		return "仅 macOS 支持"
	}
	uc, err := os.UserCacheDir()
	if err != nil {
		return err.Error()
	}
	apps, _ := filepath.Glob(filepath.Join(uc, "ms-playwright", "chromium-*", "chrome-mac*", "*.app"))
	restored := 0
	for _, app := range apps {
		icon := filepath.Join(app, "Contents", "Resources", "app.icns")
		backup := icon + ".sight-browse-original"
		if b, err := os.ReadFile(backup); err == nil {
			if err := os.WriteFile(icon, b, 0644); err == nil {
				restored++
			}
		}
	}
	refreshDock()
	return fmt.Sprintf("已恢复 %d 个浏览器图标", restored)
}

// browserIconStatus 返回当前图标状态，供 status 展示。
func browserIconStatus() string {
	if runtime.GOOS != "darwin" {
		return "n/a"
	}
	uc, err := os.UserCacheDir()
	if err != nil {
		return "unknown"
	}
	apps, _ := filepath.Glob(filepath.Join(uc, "ms-playwright", "chromium-*", "chrome-mac*", "*.app"))
	wantSum := sha256.Sum256(appIconICNS)
	for _, app := range apps {
		b, err := os.ReadFile(filepath.Join(app, "Contents", "Resources", "app.icns"))
		if err != nil {
			continue
		}
		if sha256.Sum256(b) == wantSum {
			return "custom"
		}
		return strings.TrimSpace(filepath.Base(filepath.Dir(filepath.Dir(app))))
	}
	return "unknown"
}

// bytesEqual 供内部小工具使用，避免显式引入额外依赖。
var _ = bytes.Equal
