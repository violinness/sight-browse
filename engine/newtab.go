package main

import (
	_ "embed"
	"encoding/base64"
	"strings"
)

//go:embed assets/logo.png
var logoPNG []byte

// initialPageHTML 返回浏览器启动时显示的极简新标签页。
// Playwright 新建页面默认停在 about:blank，在自动化上下文里就是纯白屏；
// 这里内嵌一张自包含的起始页，告诉用户如何开始（不导航、不联网、不读本地文件）。
func initialPageHTML() string {
	logo := "data:image/png;base64," + base64.StdEncoding.EncodeToString(logoPNG)
	return strings.ReplaceAll(newTabTemplate, "__LOGO__", logo)
}

const newTabTemplate = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="color-scheme" content="light dark">
<title>Sight Browse</title>
<style>
:root {
  color-scheme: light dark;
  --bg: #faf9f7;
  --fg: #1f1d1a;
  --muted: #7a756d;
  --card: #ffffff;
  --line: rgba(0, 0, 0, .09);
  --accent: #d96a2b;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #181716;
    --fg: #f2efea;
    --muted: #9a948b;
    --card: #201f1d;
    --line: rgba(255, 255, 255, .09);
    --accent: #f08a4b;
  }
}
* { box-sizing: border-box; }
html, body { height: 100%; margin: 0; }
body {
  display: flex;
  align-items: center;
  justify-content: center;
  background: var(--bg);
  color: var(--fg);
  font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Helvetica Neue", Arial, sans-serif;
  -webkit-font-smoothing: antialiased;
}
main { text-align: center; padding: 48px 24px; max-width: 640px; margin-top: -6vh; }
.logo {
  width: 88px;
  height: 88px;
  border-radius: 22px;
  background: var(--card);
  border: 1px solid var(--line);
  box-shadow: 0 12px 32px rgba(0, 0, 0, .08);
  padding: 14px;
  margin-bottom: 22px;
}
h1 { font-size: 30px; letter-spacing: -.02em; font-weight: 650; margin: 0 0 10px; }
p.lead { font-size: 15px; line-height: 1.7; color: var(--muted); margin: 0 auto 26px; max-width: 440px; }
.hints { display: inline-flex; gap: 10px; flex-wrap: wrap; justify-content: center; }
.hint {
  font-size: 12px;
  color: var(--muted);
  border: 1px solid var(--line);
  background: var(--card);
  border-radius: 999px;
  padding: 6px 12px;
}
kbd {
  font-family: inherit;
  font-size: 11px;
  border: 1px solid var(--line);
  border-bottom-width: 2px;
  border-radius: 5px;
  padding: 1px 5px;
  background: var(--card);
  color: var(--fg);
}
.note { margin-top: 34px; font-size: 12px; color: var(--muted); opacity: .85; }
</style>
</head>
<body>
<main>
  <img class="logo" src="__LOGO__" alt="Sight Browse">
  <h1>Sight Browse</h1>
  <p class="lead">在地址栏输入网址开始浏览，或让 Agent 通过 Skill 直接驱动这个窗口。</p>
  <div class="hints">
    <span class="hint">按 <kbd>⌘ L</kbd> 聚焦地址栏</span>
    <span class="hint">可见 · 常驻 · 本地可控</span>
    <span class="hint">逐站授权 · 遵守 robots</span>
  </div>
  <p class="note">关闭窗口即退出。页面数据只保存在本机。</p>
</main>
</body>
</html>`
