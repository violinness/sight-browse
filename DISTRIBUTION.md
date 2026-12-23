<p align="center">
  <a href="./logo.png"><img src="./logo.png" width="120" alt="Sight Browse" /></a>
</p>

# sight-browse — 给 AI Agent 用的浏览器执行引擎

一个**单文件**浏览器执行引擎。让 AI 一次提交任务，引擎批量完成整套浏览器操作，只回传精简结果。

- **免装运行时**：单个可执行文件，对方无需安装 Go / Node / Python（首次 `init` 需下载 Chromium）
- **跨平台**：macOS（Apple 芯片 + Intel）、Windows、Linux 各一个文件
- **MCP 原生**：Claude / Cursor / 各类 Agent 配置即用
- **省 Token**：DOM 精简 + 语义定位 + 批量执行，实测净省 45%～69%

> **许可提示**：本项目为公开源码（Source-Available），非开源，仓库只读不收 PR。
> 仅限个人学习、自有系统与已授权站点使用；禁止未授权采集、绕过风控与未经许可的商用。
> 详情见 [LICENSE](./LICENSE)。本软件不提供反检测能力，使用者自负合规责任。

---

## 零、安装包 + 一份 Skill（推荐交付方式）

> **下载地址（公开、免登录）**：https://github.com/violinness/sight-browse/releases/tag/v1.4.8
> GitHub Release 附件可直接下载，无需 GitHub 账号；用 `SHA256SUMS.txt` 校验完整性。

面向最终用户只需交付两份文件：

| 文件 | 说明 |
|---|---|
| `dist/sight-browse-1.4.8-mac.pkg` / `-setup.exe` | 桌面安装包（macOS 通用版支持 Apple 芯片与 Intel；`.pkg` 自动装到 `/Applications` 并写 `/usr/local/bin`；Windows 原生向导） |
| `dist/sight-browse-1.4.8-skill.zip` | 独立 Skill 包，解压后交给你的 Agent |
| `dist/sight-browse-1.4.8-linux` | Linux 裸二进制（无 Linux 安装器，直接 `chmod +x` 后运行 `install`） |

1. **安装软件**：双击安装包。会自动把程序装到用户目录、加入 PATH、创建桌面快捷方式、注册 MCP（WorkBuddy / Claude / Cursor / Windsurf），并在首次启动时下载 Chromium 运行时（约 300MB，需联网）。
2. **把 Skill 给 Agent**：解压 `sight-browse-1.4.8-skill.zip` 导入 Agent。无需手工写 MCP JSON。
3. **手动打开**：双击桌面「Sight Browse」，出现完整 Chromium 浏览器窗口——可像普通浏览器一样自己输入网址、开标签页、浏览网页；Agent 调用时在同一个可见窗口里操作，全程可见。
4. **重启 Agent / MCP 客户端**，即可直接调用本机浏览器。

从已安装的软件可随时导出同版本 Skill：`sight-browse skill [目标目录]`。
重新打全部安装包：`bash packaging/build.sh`（需 macOS + Go；Windows 安装器为交叉编译）。

---

## 一、手动安装裸二进制（备选，适合 Linux / 自定义部署）

### 1. 下载对应平台的文件

| 平台 | 文件 |
|---|---|
| Mac（Apple 芯片 / Intel） | 用 `sight-browse-1.4.8-mac.pkg`（自动装到 `/Applications` 并写 `/usr/local/bin`） |
| Windows | 用 `sight-browse-1.4.8-setup.exe` 安装器 |
| Linux | `sight-browse-1.4.8-linux` |

Linux 把它放到一个目录，例如 `~/sight-browse/`，改名并加执行权限：
```bash
mv sight-browse-1.4.8-linux sight-browse && chmod +x sight-browse
```

### 2. 首次初始化（只需一次）

```bash
./sight-browse init
```

这会自动下载一个 Chromium 到本机缓存（约 150MB，仅一次）。**不需要装 Node/Go。**

### 3. 一键配置 Agent（推荐）

```bash
./sight-browse setup
```

自动探测并配置 Claude Desktop / Cursor / Windsurf，无需手动改 JSON。完成后重启 Agent 即可。

### 4. 需要登录的站点（可选）

```bash
./sight-browse login https://your-site.com work   # 有头弹窗，手动登录一次
```

登录态加密保存到本地 profile。之后让 Agent 用同一 profile，就自动带上登录态：
```bash
BF_PROFILE=work ./sight-browse mcp    # 或 serve
```

### 5. 选一种用法

**用法 A：给 Agent 用（MCP，推荐）** — 见第三节配置。

**用法 B：自己测试 / 调 REST API**
```bash
./sight-browse serve
# REST 地址: http://localhost:18764/api/health
# 注意：不再提供自定义面板/起始页，浏览器打开后是内核自己的空白页。
```

---

## 二、三种运行模式

```
sight-browse init [--force]    首次下载浏览器与驱动；已就绪时自动跳过
sight-browse update [--force]  更新/修复运行时到当前二进制绑定的版本
sight-browse status            查看驱动/浏览器版本、就绪状态与缓存占用
sight-browse doctor            一键自检：运行时/端口/令牌/信任配置/日志/MCP 集成
sight-browse logs [行数]       查看统一日志（~/.sight-browse/logs/engine.log）
sight-browse setup             一键配置 Claude/Cursor/Windsurf 的 MCP（免改 JSON）
sight-browse login <url> [p]   有头登录站点并保存登录态到 profile p
sight-browse start [url]       查看/设置启动页（default 恢复默认）
sight-browse approvals         查看已长期批准的敏感操作
sight-browse unapprove <域名> [类型]  撤销长期批准
sight-browse goal "<目标>"      一句话目标，引擎自动翻译步骤并执行（最省 token）
sight-browse serve             启动 REST API（调试/集成用）
sight-browse mcp               启动 MCP server（给 Agent 调用）
sight-browse version           显示程序版本与驱动版本
```

**浏览器内核不是内置的**：12MB 二进制只含引擎与驱动，首次 `init` 会从 Playwright 下载 Chromium（约 300MB+）到系统缓存；下载后完全离线可用。`update` 补齐/修复到当前二进制绑定的版本；要升级到更新的 Chromium 版本，需同步升级 sight-browse 二进制（版本绑定保证各机器行为一致）。若官方 CDN 下载失败，会自动切换国内镜像重试；也可通过 `PLAYWRIGHT_DOWNLOAD_HOST` 手动指定源。

环境变量：
- `BF_PORT`：常驻服务端口，默认 18764（避开 8080）
- `BF_TOKEN`：临时覆盖本地 REST 令牌（默认从 `~/.sight-browse/token` 读取）
- `BF_CONFIG_DIR`：隔离的配置目录（含令牌、实例锁、端口设置；多环境部署用）
- `BF_ALLOW_EVALUATE=1`：显式开启 `/api/evaluate`（默认关闭，调试用）
- `BF_PROFILE`：使用哪个登录态 profile（与 login 时的名字一致，agent 自动带登录态）
- `BF_MODE=model`：用内置模拟页面（不启动真浏览器，仅供引擎自测）
- `BF_BROWSER`：chromium/firefox/webkit
- `PLAYWRIGHT_DOWNLOAD_HOST`：自定义浏览器下载镜像

---

## 三、接入 Agent（MCP 配置）

### Claude Desktop

配置文件位置：
- macOS: `~/Library/Application Support/Claude/claude_desktop_config.json`
- Windows: `%APPDATA%\Claude\claude_desktop_config.json`

```json
{
  "mcpServers": {
    "sight-browse": {
      "command": "/绝对路径/sight-browse",
      "args": ["mcp"]
    }
  }
}
```

Windows 示例：
```json
{
  "mcpServers": {
    "sight-browse": {
      "command": "C:\\sight-browse\\sight-browse.exe",
      "args": ["mcp"]
    }
  }
}
```

### Cursor

`Settings → MCP → Add new MCP server`，类型选 `command`，填入：
- Command: `/绝对路径/sight-browse`
- Args: `mcp`

### 其他支持 MCP 的 Agent

通用配置：command 指向二进制，args 为 `["mcp"]`，走 stdio 协议。

配置完成后重启 Agent，它会发现以下工具：

| 工具 | 用途 |
|---|---|
| `browse_goal` | **最省 token，首选**：一句自然语言目标，引擎自动翻译成步骤并执行。相同目标二次命中操作记忆，零编译 token |
| `browse_run_task` | 一次提交多步骤任务，批量执行（goal 不适用时手写 steps） |
| `browse_navigate` | 打开 URL 并返回精简页面 |
| `browse_snapshot` | 返回当前页面精简结构（低 token） |
| `browse_click` | 按语义名称点击 |
| `browse_input` | 按语义名称/placeholder 输入 |
| `browse_login_status` | 查询当前登录态 profile 是否已保存 |

---

## 四、给 Agent 的任务格式

### 首选：`browse_goal`（一句话目标，引擎自动翻译）

Agent 只需传一句自然语言，不用写步骤：

```json
{"goal": "搜索 MacBook 并列出价格", "session_id": "可选"}
```

支持的意图：搜索 / 搜索并提取价格 / 搜索并打开详情 / 登录（"登录，用户名 X 密码 Y"）/ 提取信息 / 打开 URL。
引擎会识别意图、自动拆解成步骤、执行并回传精简结果，返回里的 `引擎拆解` 字段说明翻译结果。**相同目标第二次会命中操作记忆（编译 token = 0）**。

### 进阶：`browse_run_task`（手写 steps，goal 不适用时）

```json
{
  "task": "搜索商品",
  "session_id": "可选，跨调用保持登录态",
  "steps": [
    {"action": "navigate", "url": "https://example.com"},
    {"action": "input", "target": "搜索框", "value": "MacBook"},
    {"action": "click", "target": "搜索按钮"},
    {"action": "wait", "target": "搜索结果"}
  ]
}
```

`target` 用**语义名称**（元素文字、placeholder、aria-label），不用 CSS 选择器。`action` 支持：`navigate` / `input` / `click` / `wait` / `scroll` / `extract`，以及 `tabs` / `tab_open` / `tab_select` / `tab_close` / `tabs_read` / `tab_group`（多标签页）和 `download` / `upload`（文件传输）。

点击「提交订单 / 付款 / 立即购买 / 发送消息 / 删除」等敏感按钮时会自动暂停，在可见浏览器窗口弹出审批页；用户可用 `sight-browse approve [once|always]` / `reject` 或页面按钮决策，超时自动拒绝。

访问未授权域名时，会在可见窗口新开授权页由用户选择「仅本次允许 / 始终允许 / 拒绝」；「仅本次允许」只在当前任务内有效，任务结束自动回收，且同样遵守 robots.txt 预检。

**session_id 的作用**：同一个 id 的多轮调用共享页面状态和登录态，适合需要登录、多步填表的场景。

---

## 五、REST API（给开发者/其他语言）

REST 只监听 `127.0.0.1`，每个 `/api` 请求都必须携带本地令牌（安装后自动生成于 `~/.sight-browse/token`，权限 0600）；跨源通配符 CORS 已禁用。`/api/evaluate` 默认关闭，仅调试时显式设置 `BF_ALLOW_EVALUATE=1` 才可用（仍需令牌）。

```bash
TOKEN=$(cat ~/.sight-browse/token)
AUTH="Authorization: Bearer $TOKEN"

# 一句话目标（推荐，引擎自动翻译）
curl -X POST http://127.0.0.1:18764/api/goal \
  -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"goal":"搜索 MacBook 并列出价格"}'

# 手写 steps 执行任务
curl -X POST http://127.0.0.1:18764/api/task \
  -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"task":"搜索","steps":[{"action":"navigate","url":"https://example.com"}]}'

# 当前会话页面快照
curl -H "$AUTH" 'http://127.0.0.1:18764/api/snapshot?session_id=xxx'
```

---

## 六、它解决了什么

传统方式：AI 每步都收到完整页面，逐步点击，轮次多、Token 高。

这个引擎：
- **目标级接口（L3）**：AI 只说一句"搜索 MacBook 并列出价格"，引擎自动翻译成步骤；相同目标二次命中操作记忆，编译 token 归零
- **批量执行**：一次提交 N 步，引擎跑完，交互轮次 N→1
- **DOM 精简**：只回交互元素，节点数 192→8
- **语义定位**：用"搜索框"而非 HTML 路径找元素，失败自动换策略
- **增量更新**：页面没变化就不重复返回整棵树
- **失败恢复**：超时重试、多策略定位、返回明确错误

同类任务的实测：净省 **45%～69%**，步骤越多收益越大。

---

## 七、常见问题

**Q: 必须联网吗？**
首次 `init` 需要联网下载浏览器。之后完全离线可用。

**Q: 浏览器窗口会一直开着吗？**
会。浏览器始终以有头模式运行，窗口全程可见，任务完成后保持打开（CLI 命令需关闭窗口或按 Ctrl+C 才退出）。不提供无头模式。

**Q: 支持哪些网站？**
所有网站。真正用真实 Chromium 渲染任意 URL，不内置任何本地演示页。

**Q: 和 Playwright MCP 有什么区别？**
Playwright MCP 每步交互；本引擎一次提交批量执行 + DOM 精简，Token 更低。底层同样是真 Chromium。

**Q: 需要登录的网站怎么办？**
先用 `sight-browse login <url> [profile]` 有头登录一次，登录态存到本地。之后启动 Agent 时设 `BF_PROFILE=<profile>`，任务自动带上登录态。Agent 也可调用 `browse_login_status` 确认。

**Q: 登录态安全吗？**
登录态（cookies/localStorage）存在 `~/.sight-browse/profiles/`，文件权限 0600（仅本人可读），不上传、不联网。

**Q: 数据会上传吗？**
不会。所有操作在本机浏览器完成，无外部服务。

---

## 八、开发者：从源码构建

```bash
cd engine
go build -o sight-browse .

# 交叉编译（发布产物）
GOOS=linux GOARCH=amd64 go build -o ../dist/sight-browse-1.4.8-linux .
# macOS 用 packaging/build.sh 构建通用 .app/.pkg；Windows 用 packaging/windows/build.sh 构建 setup.exe
```

技术栈：Go + playwright-go（Playwright 官方 Go 绑定），无 Node 运行时依赖。
