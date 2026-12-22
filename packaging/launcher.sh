#!/bin/bash
# Sight Browse 桌面应用入口：安装配置 + 打开有头浏览器窗口。
# 双击 .app 时由 LaunchServices 直接执行，不弹终端窗口。
set -e
DIR="$(cd "$(dirname "$0")" && pwd)"
LOG="$HOME/.sight-browse/desktop.log"
mkdir -p "$HOME/.sight-browse"

# 首次启动需下载浏览器运行时给用户一个系统通知
if ! "$DIR/sight-browse" status 2>/dev/null | grep -q "就绪"; then
  osascript -e 'display notification "首次启动正在准备浏览器运行时，请稍候…" with title "Sight Browse"' >/dev/null 2>&1 || true
fi

"$DIR/sight-browse" install >> "$LOG" 2>&1

# 常驻服务与 .app 入口进程分离：Dock 里只保留浏览器窗口自己的图标。
# 再次双击或打开 .app 时入口会重新执行，检测到已有实例后把现有窗口带到前台，不会出现第二个图标。
nohup "$DIR/sight-browse" desktop >> "$LOG" 2>&1 </dev/null &
disown 2>/dev/null || true
exit 0
