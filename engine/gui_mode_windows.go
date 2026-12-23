//go:build windows && gui

package main

// guiMode 为 true：用 -H windowsgui 构建的桌面启动器（无控制台）。
// main 直接进入 desktop 模式，用户双击快捷方式时不会出现任何终端窗口。
const guiMode = true
