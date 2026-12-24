package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// 把 Skill 源文件嵌入二进制：安装包只需一个 exe，安装后即可释放给 Agent。
// 构建前由 packaging/build.sh 从 skill/sight-browse/ 同步到此目录。
//
//go:embed skillassets
var skillFS embed.FS

type installRecord struct {
	Version      string   `json:"version"`
	InstalledAt  string   `json:"installed_at"`
	Binary       string   `json:"binary"`
	CLI          string   `json:"cli"`
	RuntimeReady bool     `json:"runtime_ready"`
	MCP          []string `json:"mcp_registered"`
}

// installCLIPath 返回用户级 CLI 安装路径（无需管理员权限）。
func installCLIPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			base = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(base, "Programs", "sight-browse", "sight-browse.exe"), nil
	}
	return filepath.Join(home, ".local", "bin", "sight-browse"), nil
}

func sameFileContent(a, b string) bool {
	fa, err := os.Open(a)
	if err != nil {
		return false
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false
	}
	defer fb.Close()
	ia, err := fa.Stat()
	if err != nil {
		return false
	}
	ib, err := fb.Stat()
	if err != nil || ia.Size() != ib.Size() {
		return false
	}
	bufA := make([]byte, 32*1024)
	bufB := make([]byte, 32*1024)
	for {
		na, ea := io.ReadFull(fa, bufA)
		nb, eb := io.ReadFull(fb, bufB)
		if na != nb || !equalPrefix(bufA[:na], bufB[:nb]) {
			return false
		}
		if ea != nil || eb != nil {
			return ea == io.EOF && eb == io.EOF
		}
	}
}

func equalPrefix(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func installExecutable(src, dst string) error {
	if sameFileContent(src, dst) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0755); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// Windows 上正在运行的 exe 无法直接覆盖，但可以改名让位：
	// 先把旧文件改成 .old，再把新文件放到原位；旧文件在进程退出后可再清理。
	if err := os.Rename(tmp, dst); err != nil {
		if runtime.GOOS == "windows" {
			old := dst + ".old"
			_ = os.Remove(old)
			if rerr := os.Rename(dst, old); rerr == nil {
				if rerr2 := os.Rename(tmp, dst); rerr2 == nil {
					_ = os.Remove(old) // 正在运行的旧 exe 删不掉，留待下次
					return nil
				}
				_ = os.Rename(old, dst) // 新文件就位失败：回滚旧文件，避免安装目录缺 exe
			}
		}
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// installSkill 把内嵌 Skill 释放到 Agent 的 skills 目录。
func installSkill(target string) error {
	return fs.WalkDir(skillFS, "skillassets", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("skillassets", path)
		if err != nil || rel == "." {
			return err
		}
		dst := filepath.Join(target, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dst, 0755)
		}
		data, err := skillFS.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0644)
	})
}

// cmdInstall 幂等完成软件安装后的全部初始化：CLI、浏览器运行时、MCP、Skill。
// 安装器（.pkg / .exe）与用户首次打开应用时都会调用它。
func cmdInstall() {
	printUsageNotice()
	fmt.Println("== sight-browse 安装配置 ==")

	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "无法定位当前程序:", err)
		os.Exit(1)
	}
	selfAbs, _ := filepath.Abs(self)
	cliPath, err := installCLIPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "无法确定安装目录:", err)
		os.Exit(1)
	}
	if err := installExecutable(selfAbs, cliPath); err != nil {
		fmt.Fprintf(os.Stderr, "安装命令行失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("✓ 命令行: %s\n", cliPath)

	// 注册 MCP（以稳定的 CLI 路径为准，避免 .app 被移动后失效）
	var registered []string
	for _, t := range detectMCPConfigs() {
		if err := installMCPConfig(t.path, cliPath); err != nil {
			fmt.Printf("  ✗ MCP %s: %v\n", t.name, err)
			continue
		}
		registered = append(registered, t.name)
		fmt.Printf("✓ MCP: %s (%s)\n", t.name, t.path)
	}
	if len(registered) == 0 {
		fmt.Println("  未发现 MCP 客户端配置，运行时会在首次打开对应客户端时创建")
	}

	// Skill 不自动写入 Agent 目录：用户拿到独立的 sight-browse-1.4.14-skill.zip 后自行交给 Agent。
	// 如需从已安装软件取回对应版本的 Skill，运行 sight-browse skill <目录>。

	// 首次启动下载浏览器运行时；已就绪则秒过（Edge 内核无需下载 Chromium）
	st := inspectRuntime()
	if runtimeReadyForActiveEngine(st) {
		if activeBrowserEngine() == "msedge" {
			fmt.Printf("✓ 浏览器内核已就绪（Microsoft Edge / driver %s）\n", driverVersion)
		} else {
			fmt.Printf("✓ 浏览器运行时已就绪（driver %s / chromium-%s）\n", driverVersion, st.Revision)
		}
	} else {
		fmt.Println("首次运行：正在下载浏览器运行时（约 300MB，官方源失败自动切镜像）...")
		if err := installRuntime(false, "install"); err != nil {
			fmt.Fprintln(os.Stderr, "⚠ 浏览器运行时下载失败，可稍后运行 sight-browse init 重试:", err)
		} else {
			fmt.Println("✓ 浏览器运行时下载完成")
			st = inspectRuntime()
		}
	}

	rec := installRecord{
		Version:      appVersion,
		InstalledAt:  time.Now().Format(time.RFC3339),
		Binary:       selfAbs,
		CLI:          cliPath,
		RuntimeReady: runtimeReadyForActiveEngine(st),
		MCP:          registered,
	}
	if p, err := trustFile(); err == nil {
		if b, err := json.MarshalIndent(rec, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(strings.TrimSuffix(p, "trust.json"), "install.json"), b, 0644)
		}
	}

	fmt.Println("\n完成。接下来：")
	fmt.Printf("  1. 把 sight-browse-%s-skill.zip 交给你的 Agent（一份 Skill）\n", appVersion)
	fmt.Println("  2. 双击桌面「Sight Browse」打开浏览器窗口，可像普通浏览器一样手动使用")
	fmt.Println("  3. 重启 Agent / MCP 客户端，即可直接调用本浏览器")
	fmt.Println("  sight-browse skill   # 从软件导出对应版本的 Skill")
	fmt.Println("  sight-browse trust   # 查看域名黑名单与合规策略")
}

// cmdSkillExport 把内嵌 Skill 导出到目标目录，便于用户交给任意 Agent。
// 用法: sight-browse skill [目标目录]，默认导出到 ./sight-browse-skill
func cmdSkillExport() {
	target := "sight-browse-skill"
	if len(os.Args) >= 3 && !strings.HasPrefix(os.Args[2], "-") {
		target = os.Args[2]
	}
	abs, _ := filepath.Abs(target)
	if err := installSkill(abs); err != nil {
		fmt.Fprintln(os.Stderr, "导出 Skill 失败:", err)
		os.Exit(1)
	}
	fmt.Printf("✓ Skill 已导出到: %s\n  把该目录（或 sight-browse-%s-skill.zip）交给 Agent 即可。\n", abs, appVersion)
}
