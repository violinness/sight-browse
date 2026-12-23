package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// 默认端口刻意避开 8080 / 3000 / 5000 等常用端口，减少与本机其他服务冲突。
const defaultPort = 18764

type appConfig struct {
	Port int `json:"port"`
	// 端口来源标记，便于诊断
	PortSource string `json:"port_source,omitempty"`
	// StartPage 是启动时打开的页面；留空使用浏览器默认新标签页/Bing。
	StartPage string `json:"start_page,omitempty"`
}

// configDirOverride 仅供测试注入，正常运行时为空。
var configDirOverride = ""

func configDir() string {
	if configDirOverride != "" {
		return configDirOverride
	}
	if v := strings.TrimSpace(os.Getenv("BF_CONFIG_DIR")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".sight-browse"
	}
	return filepath.Join(home, ".sight-browse")
}

func configFile() string { return filepath.Join(configDir(), "config.json") }

// loadConfig 读取配置；文件不存在或损坏时返回默认端口。
func loadConfig() appConfig {
	cfg := appConfig{Port: defaultPort}
	b, err := os.ReadFile(configFile())
	if err == nil {
		var got appConfig
		if json.Unmarshal(b, &got) == nil {
			if validPort(got.Port) {
				cfg.Port = got.Port
			}
			cfg.StartPage = strings.TrimSpace(got.StartPage)
		}
	}
	return cfg
}

func saveConfig(cfg appConfig) error {
	if err := os.MkdirAll(configDir(), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configFile(), b, 0600)
}

func validPort(p int) bool { return p >= 1024 && p <= 65535 }

// resolvePort 端口优先级：BF_PORT 环境变量 > 配置文件 > 默认端口。
func resolvePort() (int, string) {
	if v := os.Getenv("BF_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && validPort(p) {
			return p, "BF_PORT"
		}
	}
	cfg := loadConfig()
	return cfg.Port, "config"
}

// cmdPort 查看或设置常驻服务端口：sight-browse port [数字]。
func cmdPort() {
	if len(os.Args) < 3 {
		p, src := resolvePort()
		fmt.Printf("sight-browse 常驻端口: %d（来源: %s）\n", p, src)
		fmt.Printf("配置文件: %s\n", configFile())
		fmt.Println("设置: sight-browse port <端口>   例如: sight-browse port 18764")
		fmt.Println("临时覆盖: BF_PORT=20000 sight-browse desktop")
		return
	}
	p, err := strconv.Atoi(os.Args[2])
	if err != nil || !validPort(p) {
		fmt.Fprintln(os.Stderr, "端口必须是 1024-65535 之间的数字")
		os.Exit(1)
	}
	cfg := loadConfig()
	cfg.Port = p
	cfg.PortSource = "cli"
	if err := saveConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "保存端口配置失败:", err)
		os.Exit(1)
	}
	fmt.Printf("✓ 已设置常驻端口: %d（重启 desktop/serve 后生效）\n", p)
	fmt.Println("  提示：Skill 会自动读取同一端口，无需额外配置。")
}

// normalizeStartPage 校验并规范启动页地址：只接受 http/https，裸域名补 https://。
// 返回空串表示恢复默认页；非法输入返回错误（避免保存 file:// 或畸形 URL 导致每次启动停在空白页）。
func normalizeStartPage(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("启动页必须是 http/https 网址: %q", raw)
	}
	return v, nil
}

// resolveStartPage 起始页优先级：BF_START_PAGE 环境变量 > config.json 的 start_page > 浏览器默认页。
// 非法值会被忽略并回退下一优先级，避免启动页损坏后浏览器停在空白页。
func resolveStartPage(engineKind string) string {
	for _, raw := range []string{os.Getenv("BF_START_PAGE"), loadConfig().StartPage} {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if v, err := normalizeStartPage(raw); err == nil && v != "" {
			return v
		}
	}
	return initialPageURL(engineKind)
}

// cmdStartPage 查看或设置启动页：sight-browse start [url|default]。
func cmdStartPage() {
	cfg := loadConfig()
	if len(os.Args) < 3 {
		src := "默认"
		if os.Getenv("BF_START_PAGE") != "" {
			src = "BF_START_PAGE"
		} else if cfg.StartPage != "" {
			src = "config"
		}
		fmt.Printf("启动页: %s（来源: %s）\n", resolveStartPage(activeBrowserEngine()), src)
		fmt.Printf("配置文件: %s\n", configFile())
		fmt.Println("设置: sight-browse start https://example.com")
		fmt.Println("恢复默认: sight-browse start default")
		return
	}
	v := strings.TrimSpace(os.Args[2])
	if v == "default" || v == "--default" {
		cfg.StartPage = ""
	} else {
		norm, err := normalizeStartPage(v)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		cfg.StartPage = norm
	}
	if err := saveConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "保存启动页失败:", err)
		os.Exit(1)
	}
	if cfg.StartPage == "" {
		fmt.Println("✓ 已恢复默认启动页（重启浏览器后生效）")
	} else {
		fmt.Printf("✓ 启动页已设为: %s（重启浏览器后生效）\n", cfg.StartPage)
	}
}
