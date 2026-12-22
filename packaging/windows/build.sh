#!/usr/bin/env bash
# 交叉编译 Windows 原生安装器（内嵌主程序单文件 exe）。
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
ASSETS="$HERE/assets"
VERSION="1.2.2"
mkdir -p "$ASSETS"
cp "$ROOT/dist/sight-browse-$VERSION-windows.exe" "$ASSETS/sight-browse.exe"
(cd "$HERE" && GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui -s -w" -o "$ROOT/dist/sight-browse-$VERSION-setup.exe" .)
rm -rf "$ASSETS"
echo "✓ Windows 安装器: $ROOT/dist/sight-browse-$VERSION-setup.exe"
