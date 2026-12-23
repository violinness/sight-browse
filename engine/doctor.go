package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// sight-browse doctor：一条命令自检「能不能用、哪里坏了、怎么修」。
// 所有检查都是只读探测（除配置目录可写性外不修改任何东西），输出可执行的修复建议。

// doctorCheck 是自检中的一项。
type doctorCheck struct {
	Name   string
	Status string // ok / warn / fail
	Detail string
	Fix    string
}

// dirWritable 通过创建并删除临时文件验证目录可写（不存在时尝试创建）。
func dirWritable(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".doctor-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

// oneLine 把长文本压成一行并截断，便于在自检报告里展示日志错误。
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return s
}

func collectDoctorChecks() []doctorCheck {
	var checks []doctorCheck
	add := func(name, status, detail, fix string) {
		checks = append(checks, doctorCheck{Name: name, Status: status, Detail: detail, Fix: fix})
	}

	// 程序与平台
	build := "控制台构建"
	if guiMode {
		build = "GUI 构建（无终端窗口）"
	}
	add("程序与平台", "ok", fmt.Sprintf("%s %s/%s · %s", appVersion, runtime.GOOS, runtime.GOARCH, build), "")

	// 配置目录
	if err := dirWritable(configDir()); err != nil {
		add("配置目录", "fail", fmt.Sprintf("%s 不可写: %v", configDir(), err), "检查 ~/.sight-browse 的权限，或设置 BF_CONFIG_DIR")
	} else {
		add("配置目录", "ok", configDir(), "")
	}

	// 运行时驱动与浏览器内核
	st := inspectRuntime()
	if st.DriverReady {
		add("浏览器驱动", "ok", "playwright "+driverVersion, "")
	} else {
		add("浏览器驱动", "fail", "未安装（"+st.DriverDir+"）", "运行: sight-browse init")
	}
	if activeBrowserEngine() == "msedge" {
		if edgeAvailable() {
			add("浏览器内核", "ok", "Microsoft Edge（系统已安装）", "")
		} else {
			add("浏览器内核", "fail", "BF_BROWSER=edge 但未找到 Microsoft Edge", "安装 Edge，或取消 BF_BROWSER 使用内置内核")
		}
	} else if st.BrowserReady {
		add("浏览器内核", "ok", fmt.Sprintf("内置 Chromium %s (%s)", st.Revision, fmtSize(st.BrowserSize)), "")
	} else {
		add("浏览器内核", "fail", "内置 Chromium 未安装或损坏", "运行: sight-browse init")
	}

	// 常驻实例与端口
	if info := readInstance(); info != nil {
		if processAlive(info.PID) && (processIsSightBrowse(info.PID) || instanceHealthy(info)) {
			add("常驻实例", "ok", fmt.Sprintf("运行中 PID=%d 端口=%d", info.PID, info.Port), "")
		} else {
			add("常驻实例", "warn", fmt.Sprintf("实例锁残留（PID=%d 已不在运行）", info.PID), "下次启动会自动清理；也可删除 "+instanceFile())
		}
	} else {
		port, _ := resolvePort()
		if portInUse(port) {
			add("常驻实例", "warn", fmt.Sprintf("未运行，但端口 %d 被其他程序占用", port),
				fmt.Sprintf("运行: sight-browse port %d 换端口，或关闭占用程序", port+1))
		} else {
			add("常驻实例", "ok", fmt.Sprintf("未运行（端口 %d 可用）", port), "")
		}
	}

	// 本地令牌（不打印内容，只检查存在性与权限）
	if fi, err := os.Stat(tokenFile()); err != nil {
		add("本地令牌", "warn", "尚未生成（首次启动会自动创建）", "运行 sight-browse token 可立即生成")
	} else if perm := fi.Mode().Perm(); perm&0077 != 0 {
		add("本地令牌", "warn", fmt.Sprintf("文件权限过宽: %04o", perm), "chmod 600 "+tokenFile())
	} else {
		add("本地令牌", "ok", "已就绪（0600）", "")
	}

	// 信任配置
	if p, err := trustFile(); err == nil {
		if b, rerr := os.ReadFile(p); rerr == nil {
			var cfg TrustConfig
			if json.Unmarshal(b, &cfg) != nil {
				add("信任配置", "fail", "trust.json 无法解析", "修复或删除 "+p)
			} else {
				add("信任配置", "ok", fmt.Sprintf("已授权 %d 个域名，拒绝 %d 个", len(cfg.Allow), len(cfg.Deny)), "")
				if cfg.ApprovalDisabled {
					add("敏感操作审批", "warn", "已被关闭（approval_disabled）", "删除 trust.json 中的 approval_disabled 以恢复人工确认")
				}
			}
		} else {
			add("信任配置", "ok", "尚未创建（首次授权时生成）", "")
		}
	}

	// 浏览器 profile（登录态 / Cookie 持久化目录）
	profileDir := filepath.Join(configDir(), "chromium-profile")
	if activeBrowserEngine() == "msedge" {
		profileDir = filepath.Join(configDir(), "msedge-profile")
	}
	if pathExists(profileDir) {
		if err := dirWritable(profileDir); err != nil {
			add("浏览器配置", "warn", fmt.Sprintf("%s 不可写: %v", profileDir, err), "检查目录权限（登录态保存在这里）")
		} else {
			add("浏览器配置", "ok", profileDir, "")
		}
	} else {
		add("浏览器配置", "ok", "首次启动时创建", "")
	}

	// 统一日志
	if err := dirWritable(logDir()); err != nil {
		add("日志", "warn", "日志目录不可写: "+err.Error(), "")
	} else if last := lastLogError(); last != "" {
		add("日志", "warn", "最近错误: "+oneLine(last), "查看完整日志: "+logFile())
	} else {
		add("日志", "ok", logFile(), "")
	}

	// MCP 集成
	targets := detectMCPConfigs()
	var configured []string
	for _, t := range targets {
		b, err := os.ReadFile(t.path)
		if err != nil {
			continue
		}
		var cfg map[string]interface{}
		if json.Unmarshal(b, &cfg) != nil {
			continue
		}
		if servers, ok := cfg["mcpServers"].(map[string]interface{}); ok {
			if _, ok := servers["sight-browse"]; ok {
				configured = append(configured, t.name)
			}
		}
	}
	switch {
	case len(configured) > 0:
		add("MCP 集成", "ok", "已注册: "+strings.Join(configured, ", "), "")
	case len(targets) > 0:
		add("MCP 集成", "warn", "检测到 MCP 客户端但未注册 sight-browse", "运行: sight-browse setup")
	default:
		add("MCP 集成", "warn", "未检测到 MCP 客户端配置", "安装 Claude Desktop / Cursor 后运行 sight-browse setup")
	}
	return checks
}

// padLabel 按显示宽度补齐（中文等全角字符占两列），让自检报告对齐。
func padLabel(s string, width int) string {
	w := 0
	for _, r := range s {
		if r < 0x80 {
			w++
		} else {
			w += 2
		}
	}
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

// cmdDoctor 输出自检报告；有致命项时返回非零退出码，便于脚本判断。
func cmdDoctor() {
	checks := collectDoctorChecks()
	fmt.Printf("sight-browse 自检  %s  (%s/%s)\n", appVersion, runtime.GOOS, runtime.GOARCH)
	fmt.Println(strings.Repeat("─", 56))
	fails, warns := 0, 0
	for _, c := range checks {
		icon := "✓"
		switch c.Status {
		case "warn":
			icon = "!"
			warns++
		case "fail":
			icon = "✗"
			fails++
		}
		fmt.Printf("  %s %s %s\n", icon, padLabel(c.Name, 16), c.Detail)
		if c.Status != "ok" && c.Fix != "" {
			fmt.Printf("      → %s\n", c.Fix)
		}
	}
	fmt.Println(strings.Repeat("─", 56))
	switch {
	case fails > 0:
		fmt.Printf("发现 %d 个问题、%d 个提醒。按上面的建议处理后重新运行: sight-browse doctor\n", fails, warns)
		os.Exit(1)
	case warns > 0:
		fmt.Printf("关键项全部正常，%d 个提醒可酌情处理。\n", warns)
	default:
		fmt.Println("一切正常。")
	}
}

// cmdLogs 打印统一日志的末尾内容（默认 50 行）。
func cmdLogs() {
	n := 50
	if len(os.Args) >= 3 {
		if v, err := strconv.Atoi(os.Args[2]); err == nil && v > 0 {
			n = v
		}
	}
	lines := recentLogLines(n)
	if len(lines) == 0 {
		fmt.Println("暂无日志。日志文件:", logFile())
		return
	}
	for _, l := range lines {
		fmt.Println(l)
	}
}
