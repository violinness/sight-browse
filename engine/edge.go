package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Microsoft Edge 内核支持：
// 优先使用本机已安装的 Edge（Chromium 内核，默认新标签页为国内可用的 Bing/MSN），
// macOS 默认使用品牌化 Chromium（项目图标 + Bing 启动页），其他平台优先系统 Edge；
// 可用 BF_BROWSER=edge / chromium 强制指定。

// edgeAppPath 返回本机 Microsoft Edge 的应用路径（macOS 为 .app，其他平台为可执行文件）。
func edgeAppPath() string {
	switch runtime.GOOS {
	case "darwin":
		home, _ := os.UserHomeDir()
		for _, p := range []string{
			"/Applications/Microsoft Edge.app",
			filepath.Join(home, "Applications", "Microsoft Edge.app"),
		} {
			if pathExists(p) {
				return p
			}
		}
	case "windows":
		for _, base := range []string{
			os.Getenv("ProgramFiles(x86)"),
			os.Getenv("ProgramFiles"),
			os.Getenv("LocalAppData"),
		} {
			if base == "" {
				continue
			}
			p := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
			if pathExists(p) {
				return p
			}
		}
	default:
		for _, name := range []string{"microsoft-edge", "microsoft-edge-stable", "msedge"} {
			if p, err := exec.LookPath(name); err == nil {
				return p
			}
		}
	}
	return ""
}

// edgeExecutable 返回 Edge 主可执行文件路径。
func edgeExecutable() string {
	p := edgeAppPath()
	if p == "" {
		return ""
	}
	if runtime.GOOS == "darwin" {
		exe := filepath.Join(p, "Contents", "MacOS", "Microsoft Edge")
		if pathExists(exe) {
			return exe
		}
		return ""
	}
	return p
}

func edgeAvailable() bool { return edgeExecutable() != "" }

// activeBrowserEngine 返回实际使用的内核："msedge" 或 "chromium"。
// 默认：所有平台使用品牌化 Chromium（窗口/任务栏显示 Sight Browse 项目图标，
// 启动页为 Bing，国内外均可访问）；可用 BF_BROWSER=edge 显式切到系统 Edge。
func activeBrowserEngine() string {
	want := strings.ToLower(strings.TrimSpace(os.Getenv("BF_BROWSER")))
	if want == "edge" || want == "msedge" {
		if edgeAvailable() {
			return "msedge"
		}
		return "chromium"
	}
	return "chromium"
}

// browserForcedChromium 表示用户通过环境变量显式强制使用 Chromium（失败时不自动回退 Edge）。
func browserForcedChromium() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("BF_BROWSER")), "chromium")
}

// edgeMajorVersion 读取本机 Edge 的主版本号（用于拼真实 UA）。
func edgeMajorVersion() string {
	exe := edgeExecutable()
	if exe == "" {
		return ""
	}
	out, err := exec.Command(exe, "--version").Output()
	if err != nil {
		return ""
	}
	for _, f := range strings.Fields(string(out)) {
		if i := strings.IndexByte(f, '.'); i > 0 {
			if _, err := strconv.Atoi(f[:i]); err == nil {
				return f[:i]
			}
		}
	}
	return ""
}

// edgeReducedUA 按 Edge 的真实有头 UA 规则拼出 UA（Chrome/<major> + Edg/<major>）。
func edgeReducedUA() string {
	major := edgeMajorVersion()
	if major == "" {
		return ""
	}
	var platform string
	switch runtime.GOOS {
	case "darwin":
		platform = "Macintosh; Intel Mac OS X 10_15_7"
	case "windows":
		platform = "Windows NT 10.0; Win64; x64"
	default:
		platform = "X11; Linux x86_64"
	}
	return fmt.Sprintf("Mozilla/5.0 (%s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%s.0.0.0 Safari/537.36 Edg/%s.0.0.0",
		platform, major, major)
}
