#!/usr/bin/env bash
# macOS 轻量命令行安装（推荐直接用 sight-browse-1.2.2-mac.dmg / .pkg 安装包）
set -e
echo "== sight-browse 安装 (macOS) =="

DIR="$(cd "$(dirname "$0")" && pwd)"
ARCH=$(uname -m)
if [ "$ARCH" = "arm64" ]; then
  BIN=$(ls "$DIR"/sight-browse-*-mac-arm64 2>/dev/null | head -1 || true)
else
  BIN=$(ls "$DIR"/sight-browse-*-mac-intel 2>/dev/null | head -1 || true)
fi
if [ -z "$BIN" ] || [ ! -f "$BIN" ]; then
  echo "未找到同目录的版本化二进制（sight-browse-<版本>-mac-*），请从 Releases 完整下载。"
  exit 1
fi
echo "使用二进制: $(basename "$BIN")"

DEST="/usr/local/bin"
if [ ! -w "$DEST" ]; then
  DEST="$HOME/.local/bin"
  mkdir -p "$DEST"
fi

cp "$BIN" "$DEST/sight-browse"
chmod +x "$DEST/sight-browse"
echo "✓ 已安装到 $DEST/sight-browse"

# 幂等完成 CLI、MCP、首次浏览器运行时下载
"$DEST/sight-browse" install
