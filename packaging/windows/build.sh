#!/usr/bin/env bash
# 交叉编译 Windows 原生安装器（内嵌主程序单文件 exe）。
# 用法: bash packaging/windows/build.sh [主程序 exe 路径]
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
ASSETS="$HERE/assets"
# 版本号单一来源：engine/runtime.go 的 appVersion。
VERSION="$(sed -n 's/.*appVersion[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "$ROOT/engine/runtime.go")"
if [ -z "$VERSION" ]; then
  echo "无法从 engine/runtime.go 读取 appVersion" >&2
  exit 1
fi
WINEXE="${1:-$ROOT/dist/sight-browse-$VERSION-windows.exe}"
if [ ! -f "$WINEXE" ]; then
  echo "未找到 Windows 主程序: $WINEXE" >&2
  exit 1
fi
mkdir -p "$ASSETS"
cp "$WINEXE" "$ASSETS/sight-browse.exe"
# 桌面快捷方式指向的无控制台版本（GUI 子系统 + gui 构建标签）：
# 双击时不会有任何终端窗口，和普通桌面软件一致。
(cd "$ROOT/engine" && GOOS=windows GOARCH=amd64 go build -tags gui -ldflags="-H windowsgui -s -w" -o "$ASSETS/SightBrowse.exe" .)
(cd "$HERE" && GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui -s -w -X main.version=$VERSION" -o "$ROOT/dist/sight-browse-$VERSION-setup.exe" .)
rm -rf "$ASSETS"
echo "✓ Windows 安装器: $ROOT/dist/sight-browse-$VERSION-setup.exe"
