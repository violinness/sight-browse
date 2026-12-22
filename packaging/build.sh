#!/usr/bin/env bash
# 一键构建 sight-browse 三端原生安装包 + 独立 Skill 包。
# 用法: bash packaging/build.sh
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ENGINE="$ROOT/engine"
DIST="$ROOT/dist"
PKG="$ROOT/packaging"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
VERSION="1.2.2"

echo "== 1/5 同步 Skill 资源、运行测试、编译四平台二进制 =="
cp "$ROOT/skill/sight-browse/SKILL.md" "$ENGINE/skillassets/"
cp "$ROOT/skill/sight-browse/scripts/sight.py" "$ENGINE/skillassets/scripts/"
cp "$ROOT/skill/sight-browse/references/"*.md "$ENGINE/skillassets/references/"
cd "$ENGINE"
go test ./...
go build -o sight-browse .
GOOS=darwin  GOARCH=arm64 go build -o "$DIST/sight-browse-$VERSION-mac-arm64" .
GOOS=darwin  GOARCH=amd64 go build -o "$DIST/sight-browse-$VERSION-mac-intel" .
GOOS=windows GOARCH=amd64 go build -o "$DIST/sight-browse-$VERSION-windows.exe" .
GOOS=linux   GOARCH=amd64 go build -o "$DIST/sight-browse-$VERSION-linux" .

echo "== 2/5 打包独立 Skill（交给 Agent 的那一份） =="
(cd "$ROOT/skill" && rm -f dist/sight-browse.zip && zip -qr dist/sight-browse.zip sight-browse -x "*/__pycache__/*")
cp "$ROOT/skill/dist/sight-browse.zip" "$DIST/sight-browse-$VERSION-skill.zip"

if [[ "$(uname)" == "Darwin" ]]; then
  echo "== 3/5 构建 macOS 通用二进制、.app、.dmg、.pkg =="
  lipo -create -output "$TMP/sight-browse-universal" "$DIST/sight-browse-$VERSION-mac-arm64" "$DIST/sight-browse-$VERSION-mac-intel"
  APP="$TMP/Sight Browse.app"
  mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources/web"
  cp "$PKG/Info.plist" "$APP/Contents/"
  cp "$TMP/sight-browse-universal" "$APP/Contents/MacOS/sight-browse"
  cp "$PKG/launcher.sh" "$APP/Contents/MacOS/launcher"
  chmod 755 "$APP/Contents/MacOS/launcher" "$APP/Contents/MacOS/sight-browse"
  cp "$PKG/AppIcon.icns" "$APP/Contents/Resources/"
  cp "$ROOT/web/"* "$APP/Contents/Resources/web/"
  codesign --force --deep --sign - "$APP" >/dev/null 2>&1 || true

  STAGE="$TMP/dmgstage"
  mkdir -p "$STAGE"
  cp -R "$APP" "$STAGE/"
  ln -s /Applications "$STAGE/Applications"
  cat > "$STAGE/安装说明.txt" <<EOF
Sight Browse $VERSION · 安装说明

1. 把「Sight Browse.app」拖到「应用程序」（Applications）。
2. 双击打开，即出现完整 Chromium 浏览器窗口，可像普通浏览器一样手动使用。
   首次启动会自动下载浏览器运行时（约 300MB，需联网）。
3. 把同目录的 sight-browse-$VERSION-skill.zip 解压后交给你的 Agent；
   软件已自动注册 MCP，重启 Agent 后即可直接调用同一个可见窗口。

未签名的 ad-hoc 应用：若 macOS 提示「无法验证开发者」，
请右键点击应用 → 打开，或在「系统设置 → 隐私与安全性」中允许。

信任与合规：诚实 UA、逐站授权、robots.txt、动作限速、风控即停。
访问新站点前请确认有权操作，然后运行: sight-browse allow <域名>
EOF
  hdiutil create -volname "Sight Browse" -srcfolder "$STAGE" -ov -format UDZO \
    "$DIST/sight-browse-$VERSION-mac.dmg"

  PAYLOAD="$TMP/pkgroot"
  mkdir -p "$PAYLOAD/Applications"
  cp -R "$APP" "$PAYLOAD/Applications/"
  SCRIPTS="$TMP/scripts"
  mkdir -p "$SCRIPTS"
  cat > "$SCRIPTS/postinstall" <<EOF
#!/bin/bash
cp "/Applications/Sight Browse.app/Contents/MacOS/sight-browse" /usr/local/bin/sight-browse
chmod 755 /usr/local/bin/sight-browse
exit 0
EOF
  chmod 755 "$SCRIPTS/postinstall"
  pkgbuild --root "$PAYLOAD" --identifier com.sight-browse.pkg --version "$VERSION" \
    --scripts "$SCRIPTS" "$DIST/sight-browse-$VERSION-mac.pkg"
else
  echo "== 3/5 非 macOS，跳过 .app / .dmg / .pkg =="
fi

echo "== 4/5 构建 Windows 原生安装器 =="
if [[ -f "$PKG/windows/build.sh" ]]; then
  bash "$PKG/windows/build.sh"
else
  echo "  跳过：未找到 $PKG/windows/build.sh"
fi

echo "== 5/5 生成校验清单并列出产物 =="
(cd "$DIST" && shasum -a 256 \
  "sight-browse-$VERSION-mac.dmg" "sight-browse-$VERSION-mac.pkg" \
  "sight-browse-$VERSION-setup.exe" "sight-browse-$VERSION-skill.zip" \
  "sight-browse-$VERSION-linux" "sight-browse-$VERSION-mac-arm64" "sight-browse-$VERSION-mac-intel" \
  "sight-browse-$VERSION-windows.exe" install-mac.sh install-windows.ps1 > SHA256SUMS.txt)
ls -lh "$DIST"
