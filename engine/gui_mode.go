//go:build !(windows && gui)

package main

// guiMode 为 false：普通 console 构建，保留完整的 CLI / MCP 行为。
const guiMode = false
