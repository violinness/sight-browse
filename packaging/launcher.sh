#!/bin/bash
# Sight Browse 桌面应用入口：安装配置 + 打开有头浏览器窗口。
# 双击 .app 时由 LaunchServices 直接执行，不弹终端窗口。
set -e
DIR="$(cd "$(dirname "$0")" && pwd)"
LOG="$HOME/.sight-browse/desktop.log"
mkdir -p "$HOME/.sight-browse"

# 首次启动需下载 Chromium 时给用户一个系统通知
if ! "$DIR/sight-browse" status 2>/dev/null | grep -q "就绪"; then
  osascript -e 'display notification "首次启动正在下载 Chromium（约 300MB），请稍候…" with title "Sight Browse"' >/dev/null 2>&1 || true
fi

"$DIR/sight-browse" install >> "$LOG" 2>&1
exec "$DIR/sight-browse" desktop >> "$LOG" 2>&1
