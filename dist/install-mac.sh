#!/usr/bin/env bash
# macOS 一键安装 sight-browse
set -e
echo "== sight-browse 安装 (macOS) =="

# 自动选择芯片
ARCH=$(uname -m)
if [ "$ARCH" = "arm64" ]; then
  BIN="sight-browse-mac-arm64"
else
  BIN="sight-browse-mac-intel"
fi

DEST="/usr/local/bin"
if [ ! -w "$DEST" ]; then
  DEST="$HOME/.local/bin"
  mkdir -p "$DEST"
fi

cp "$(dirname "$0")/$BIN" "$DEST/sight-browse"
chmod +x "$DEST/sight-browse"
echo "✓ 已安装到 $DEST/sight-browse"

echo "正在下载浏览器运行时（首次，约 150MB）..."
"$DEST/sight-browse" init

echo ""
echo "完成。接下来："
echo "  sight-browse serve   # 打开 http://localhost:8080/ 看面板"
echo "  sight-browse mcp     # 供 Agent 调用（在 MCP 客户端配置 command=sight-browse, args=[mcp]）"
