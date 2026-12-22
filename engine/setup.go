package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type mcpConfig struct {
	MCPServers map[string]map[string]interface{} `json:"mcpServers"`
}

// cmdSetup 自动把 sight-browse 写入本机 MCP 客户端配置。
func cmdSetup() {
	exe, _ := os.Executable()
	exeAbs, _ := filepath.Abs(exe)

	fmt.Println("sight-browse 配置向导")
	fmt.Println("将把 sight-browse 注册为 MCP server")
	fmt.Println()

	targets := detectMCPConfigs()
	if len(targets) == 0 {
		fmt.Println("未检测到 Claude Desktop / Cursor 配置文件。")
		fmt.Println("请手动在 MCP 客户端添加：")
		fmt.Printf("  command: %s\n  args: [\"mcp\"]\n", exeAbs)
		return
	}

	for _, t := range targets {
		if err := installMCPConfig(t.path, exeAbs); err != nil {
			fmt.Printf("  ✗ %s: %v\n", t.name, err)
			continue
		}
		fmt.Printf("  ✓ %s: %s\n", t.name, t.path)
	}
	fmt.Println("\n完成。请重启相应的 MCP 客户端使配置生效。")
}

type configTarget struct {
	name string
	path string
}

func detectMCPConfigs() []configTarget {
	home, _ := os.UserHomeDir()
	var out []configTarget

	switch runtime.GOOS {
	case "darwin":
		out = append(out,
			configTarget{"Claude Desktop", filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")},
			configTarget{"Cursor", filepath.Join(home, ".cursor", "mcp.json")},
			configTarget{"Windsurf", filepath.Join(home, ".codeium", "mcp_config.json")},
		)
	case "windows":
		appdata := os.Getenv("APPDATA")
		if appdata == "" {
			appdata = filepath.Join(home, "AppData", "Roaming")
		}
		out = append(out,
			configTarget{"Claude Desktop", filepath.Join(appdata, "Claude", "claude_desktop_config.json")},
			configTarget{"Cursor", filepath.Join(home, ".cursor", "mcp.json")},
			configTarget{"Windsurf", filepath.Join(home, ".codeium", "mcp_config.json")},
		)
	default: // linux
		out = append(out,
			configTarget{"Claude Desktop", filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")},
			configTarget{"Cursor", filepath.Join(home, ".cursor", "mcp.json")},
		)
	}
	return out
}

// installMCPConfig 合并写入，保留已有 server 配置。
func installMCPConfig(path, exeAbs string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	cfg := mcpConfig{MCPServers: map[string]map[string]interface{}{}}
	if data, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(data, &cfg); err != nil {
			// 配置损坏，备份后重建
			_ = os.Rename(path, path+".bak")
			cfg = mcpConfig{MCPServers: map[string]map[string]interface{}{}}
		}
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = map[string]map[string]interface{}{}
	}
	cfg.MCPServers["sight-browse"] = map[string]interface{}{
		"command": exeAbs,
		"args":    []string{"mcp"},
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}
