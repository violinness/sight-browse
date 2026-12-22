#!/usr/bin/env bash
# 交叉编译 Windows 原生安装器（内嵌主程序单文件 exe）。
# 用法: bash packaging/windows/build.sh [主程序 exe 路径]
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
ASSETS="$HERE/assets"
VERSION="1.3.1"
WINEXE="${1:-$ROOT/dist/sight-browse-$VERSION-windows.exe}"
if [ ! -f "$WINEXE" ]; then
  echo "未找到 Windows 主程序: $WINEXE" >&2
  exit 1
fi
mkdir -p "$ASSETS"
cp "$WINEXE" "$ASSETS/sight-browse.exe"
(cd "$HERE" && GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui -s -w" -o "$ROOT/dist/sight-browse-$VERSION-setup.exe" .)
rm -rf "$ASSETS"
echo "✓ Windows 安装器: $ROOT/dist/sight-browse-$VERSION-setup.exe"
