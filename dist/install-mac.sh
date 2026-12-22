#!/usr/bin/env bash
# macOS 轻量命令行安装（推荐直接用 sight-browse-1.2.2-mac.dmg / .pkg 安装包）
set -e
echo "== sight-browse 安装 (macOS) =="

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

# 幂等完成 CLI、MCP、首次浏览器运行时下载
"$DEST/sight-browse" install
