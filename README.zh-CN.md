<p align="center">
  <a href="./logo.png"><img src="./logo.png" width="140" alt="Sight Browse" /></a>
</p>

<p align="center">
  <a href="./README.md">English</a> · <strong>简体中文</strong>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-Source--Available-orange.svg" alt="License" /></a>
  <a href="https://github.com/violinness/sight-browse/actions/workflows/ci.yml"><img src="https://github.com/violinness/sight-browse/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="https://github.com/violinness/sight-browse/releases/latest"><img src="https://img.shields.io/github/v/release/violinness/sight-browse?label=release" alt="Release" /></a>
  <img src="https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-blue.svg" alt="Platforms" />
</p>

<p align="center">
  <strong><a href="https://github.com/violinness/sight-browse/releases/latest">Download sight-browse</a></strong> &nbsp;·&nbsp; <a href="./DISTRIBUTION.md">使用文档</a> &nbsp;·&nbsp; <a href="./CONTRIBUTING.md">许可与规则</a> &nbsp;·&nbsp; <a href="./SUPPORT.zh-CN.md">获取帮助</a>
</p>

<p align="center">
  <a href="https://github.com/violinness/sight-browse/releases/tag/v1.4.8">★ 公开版本 v1.4.8 · 2026.12.23 · macOS / Windows / Linux 免登录下载</a>
</p>

# sight-browse · 给 AI Agent 用的浏览器执行引擎

一个**单文件**浏览器执行引擎：AI 只需用一句话描述目标，引擎自动翻译成步骤、用真实浏览器（macOS 默认品牌化 Chromium，Windows 默认系统 Edge）批量执行，只回传精简结果。完全本地运行，**不依赖任何 API key 或外部服务**。

> ## 使用前请阅读：[LICENSE](./LICENSE) · [CONTRIBUTING](./CONTRIBUTING.md)
>
> 本项目为 **公开源码（Source-Available）**，**非开源**，仓库**只读、不接受 PR 或代码提交**。
>
> | 允许 | 禁止（未经书面许可） |
> |---|---|
> | 阅读、下载、学习与研究 | 对未授权第三方站点规模化采集 |
> | 自有系统、内部后台自动化 | 绕过验证码 / 风控 / 反爬 / 访问控制，或改造本软件添加此类能力 |
> | 已获授权站点的测试与自动化 | 商用、转售、SaaS 化、去除署名再分发 |
>
> 本软件**不提供任何反检测或绕过风控能力**，按「现状」提供，使用者自行承担合规责任。

---

## 一、快速开始：一个安装包 + 一份 Skill

> **直接下载（公开、免登录）**：https://github.com/violinness/sight-browse/releases/tag/v1.4.8
> 安装包、Skill 包与裸二进制都在 GitHub Releases 里，附 `SHA256SUMS.txt` 可校验。

给用户的交付物只有两份，安装后即可无痛使用：

| 交付物 | 文件 | 用途 |
|---|---|---|
| **安装包**（选一个） | `dist/sight-browse-1.4.8-mac.pkg`（macOS，自动装到 `/Applications` 并写 `/usr/local/bin`）或 `dist/sight-browse-1.4.8-setup.exe`（Windows） | 双击安装软件本体，自动完成 CLI、MCP 注册；全平台默认使用品牌化 Chromium（项目图标 + Bing 启动页） |
| **一份 Skill** | `dist/sight-browse-1.4.8-skill.zip` | 解压后交给你的 Agent，Agent 即可调用本机浏览器 |

**使用流程：**

1. 双击安装包安装（macOS 运行 `.pkg` 自动装到「应用程序」并写 `/usr/local/bin`；Windows 运行 `.exe`）。全平台默认使用品牌化 Chromium（窗口/Dock/任务栏显示 Sight Browse 项目图标，启动页为 Bing，国内外均可访问）。缺少浏览器运行时会在首次启动自动下载（官方源失败自动切镜像），也可用 `BF_BROWSER=edge` / `BF_BROWSER=chromium` 强制指定。
2. 把 `sight-browse-1.4.8-skill.zip` 交给 Agent（放到它的 skills 目录或直接导入）。软件安装时已自动注册 MCP（WorkBuddy / Claude / Cursor / Windsurf），重启 Agent 即可调用。
3. 双击桌面「**Sight Browse**」图标，会像普通浏览器一样打开完整浏览器窗口（带项目图标的 Sight Browse 窗口，启动页 Bing）：可自己输入网址、开标签页、手动浏览；Agent 执行任务时也在**同一个可见窗口**里操作，全程看得见。

> 未签名的 ad-hoc 应用：macOS 若提示「无法验证开发者」，右键点击应用 → 打开即可。
> 从已安装的软件也可随时导出同源 Skill：`sight-browse skill [目标目录]`。

**裸二进制（Linux 或自定义部署）**：从 `dist/` 取 `sight-browse-{mac-arm64,mac-intel,windows.exe,linux}`，运行 `./sight-browse install`（等价于安装器初始化），再执行 `./sight-browse desktop` 打开浏览器窗口。

---

## 二、给 Agent 调用（推荐）

### 方式 A：Skill（最省事）

把 `skill/dist/sight-browse.zip` 装到 Agent 的 skills 目录。Agent 加载后只需：

```bash
python3 scripts/sight.py goal "搜索 MacBook 并列出价格"
```

脚本自动探测本机二进制，无需配置 MCP。支持 `goal` / `run` / `navigate` / `snapshot` / `click` / `input` / `login-status` / `trust-status`。

### 方式 B：MCP（工具发现最原生）

`./sight-browse setup` 一条命令把自身注册到 Claude Desktop / Cursor / Windsurf；或手动配置：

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

Agent 会看到 15 个工具（MCP 协议 2025-06-18+ 客户端还会收到 `structuredContent` 结构化结果与稳定错误码，此时 `content` 只给一行摘要，快照不会重复出现两次；`verbose:true` 可看完整步骤轨迹，`BF_MCP_DUAL=1` 可恢复双份输出；旧客户端保持纯文本兼容）：

| 工具 | 用途 |
|---|---|
| **`browse_goal`** | **首选**：一句自然语言目标，引擎自动翻译并执行 |
| `browse_run_task` | 手写多步骤任务（goal 不适用时） |
| `browse_navigate` / `browse_snapshot` / `browse_click` / `browse_input` | 单步交互，配合 `session_id` 保持页面状态 |
| `browse_login_status` | 查询当前登录态 profile |
| `browse_trust_status` | 只读查询逐站授权与合规策略 |
| `browse_tabs` / `browse_tabs_read` | 标签页管理与一次跨页读取汇总（对标 `@chrome`） |
| `browse_file` | 文件下载 / 上传 |
| `browse_network` | 读取捕获的 XHR/fetch/document 响应（URL、状态码、JSON/文本正文），直接拿到 API 数据 |
| `browse_task_status` | 查询 `browse_run_task` + `async: true` 提交的后台任务状态与结果（queued / running / cancelling / done / failed / cancelled） |
| `browse_task_cancel` | 取消后台任务：排队中的立即取消，执行中的在当前步骤结束后停止 |

### 方式 C：REST API

只监听回环地址，每次安装生成随机本地令牌（`~/.sight-browse/token`，权限 0600）。所有 `/api` 请求都需带令牌；已禁用跨源通配符 CORS。

```bash
TOKEN=$(cat ~/.sight-browse/token)
curl -X POST http://127.0.0.1:18764/api/goal \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"goal":"搜索 MacBook 并列出价格"}'
```

`/api/evaluate`（执行任意 JavaScript）默认关闭；仅在调试时显式设置 `BF_ALLOW_EVALUATE=1` 开启，且仍需令牌。

---

## 三、任务怎么描述

**首选 `goal`——一句话，引擎自动拆解：**

```json
{"goal": "搜索 MacBook 并列出价格", "session_id": "可选"}
```

支持意图：搜索 / 搜索并提取价格 / 搜索并打开详情 / 登录（"登录，用户名 X 密码 Y"）/ 提取信息 / 打开 URL。相同目标第二次命中操作记忆，编译 token 为 0。

**需要精确控制时用 `run` 手写 steps：**

```json
{
  "task": "搜索商品",
  "session_id": "可选，跨调用保持页面与登录态",
  "steps": [
    { "action": "navigate", "url": "https://example.com" },
    { "action": "input",   "target": "搜索框",   "value": "MacBook" },
    { "action": "click",   "target": "搜索按钮" },
    { "action": "wait",    "target": "搜索结果" }
  ]
}
```

`target` 用**语义名称**（元素文字、placeholder、aria-label），也可以用上一次快照里的**稳定引用**（如 `e12`），不用 CSS 选择器。`action` 支持 `navigate` / `input` / `click` / `wait` / `scroll` / `extract` / `select` / `press` / `hover` / `tabs` / `tab_open` / `tab_select` / `tab_close` / `tabs_read` / `tab_group` / `download` / `upload`。`click` 步骤可加 `"accept_dialog": true` 以接受 `confirm`/`alert`（默认取消，并在步骤详情里说明）。

---

## 四、核心能力

| 能力 | 说明 |
|---|---|
| 目标级接口 | AI 只说目标，引擎翻译成步骤；操作记忆让重复目标零编译成本 |
| 批量执行 | 一次提交 N 步，引擎跑完，交互轮次 N→1 |
| DOM 精简 | 只回交互元素，过滤噪音节点，短字段序列化 |
| 语义定位 | placeholder → 精确名称 → 文本 → 模糊，多策略回退 |
| 增量更新 | 页面结构无变化时不重复返回整棵树 |
| 失败恢复 | 自动重试 + 换定位策略 + 断点式返回错误 |
| 登录态复用 | `sight-browse login <url> <profile>` 手动登录一次，之后 `BF_PROFILE=<profile>` 自动带登录态 |
| 信任与合规 | 诚实 UA、逐站授权、robots.txt 预检、动作限速、风控挑战即停、敏感操作人工审批 |
| 多标签页 | 列表/新建/切换/关闭/逻辑分组，一次跨页读取汇总（对标 `@chrome`） |
| 文件传输 | 点击触发下载到本地，或把本地文件上传到页面输入框 |

---

## 五、命令一览

```
sight-browse install           安装配置：CLI + MCP + 浏览器运行时
sight-browse desktop           手动打开可见浏览器窗口（同普通浏览器）
sight-browse skill [目录]      导出对应版本的 Skill，交给 Agent
sight-browse init [--force]    首次下载浏览器与驱动
sight-browse update [--force]  更新/修复运行时到当前绑定版本
sight-browse status            查看版本、就绪状态与缓存占用
sight-browse doctor            一键自检：运行时/端口/令牌/信任配置/日志/MCP 集成
sight-browse logs [行数]       查看统一日志（~/.sight-browse/logs/engine.log）
sight-browse setup             自动配置 MCP 客户端
sight-browse login <url> [p]   有头登录并保存登录态
sight-browse allow <域名>...    逐站授权（未授权域名默认拒绝）
sight-browse deny <域名>...     明确拒绝某域名
sight-browse unallow <域名>...  撤销授权/拒绝
sight-browse approve [once|always]  批准待确认的敏感操作
sight-browse reject            拒绝待确认的敏感操作
sight-browse approvals         查看已长期批准的敏感操作
sight-browse unapprove <域名> [敏感类型]  撤销长期批准
sight-browse trust             查看信任与合规策略
sight-browse goal "<目标>"      一句话目标，自动翻译执行
sight-browse serve             REST API（默认 18764）
sight-browse port [端口]        查看/设置常驻端口（默认 18764）
sight-browse start [url]       查看/设置启动页（default 恢复默认）
sight-browse token             打印本地 REST 令牌
sight-browse instance          查看当前唯一实例与控制地址
sight-browse quit              关闭正在运行的实例（浏览器窗口 + 服务）
sight-browse mcp               MCP server（stdio）
sight-browse version           显示版本
```

**不内置面板与演示站** —— 默认窗口启动页为 Bing（国内外均可访问，不是自写页面），可用 `sight-browse start <url>` 自定义。窗口内只保留敏感操作所需的审批页与未授权域名的授权页。

**默认安全**。REST 只监听 `127.0.0.1`，每个 `/api` 请求都需随机本地令牌，禁用跨源通配符 CORS；任意 JS 执行默认关闭，需显式开启。导航在请求层前置校验（覆盖重定向、链接点击、新标签），而非只查起始 URL。所有响应都会脱敏凭据且绝不落盘。

**浏览器始终以有头模式运行** —— 你会看到真实窗口打开页面、点击、输入，任务完成后窗口保持打开，不会自动关闭。不提供无头模式。

常驻实例只允许一个：重复执行 `desktop`/`serve` 会复用已有窗口，不会多开、不会抢端口。页面视口跟随窗口实际尺寸；全平台默认使用品牌化 Chromium，Dock/任务栏显示项目图标（`BF_BROWSER=edge` 时使用系统 Edge 图标）。端口可用 `sight-browse port <端口>` 或 `~/.sight-browse/config.json` 配置（默认 18764，刻意避开 8080），`BF_PORT` 可临时覆盖。Skill 会自动读取同一端口。常用环境变量：`BF_PORT`、`BF_START_PAGE`、`BF_PROFILE`、`BF_BROWSER`（默认 `chromium`；设为 `edge` 可切换到系统 Edge）。诊断信息统一写入 `~/.sight-browse/logs/engine.log`，`sight-browse doctor` 汇总所有常见问题并给出修复建议。

---

## 六、项目结构

```
sight-browse/
├── engine/                     Go 引擎（单文件二进制源码）
│   ├── compiler.go             目标→步骤编译器 + playbook 操作记忆
│   ├── executor.go             批量调度、语义定位、增量更新、失败恢复
│   ├── browser_pwgo.go         Playwright Go 浏览器驱动
│   ├── trust.go                逐站授权 / robots / 限速 / 风控即停
│   ├── install.go              安装配置 + 内嵌 Skill 导出
│   ├── mcp.go / main.go        MCP server / CLI / REST
│   └── runtime.go              init / update / status 运行时管理
├── packaging/                  三端原生安装包打包脚本与图标
├── skill/sight-browse/         通用 Agent Skill（SKILL.md + 桥接脚本）
├── dist/                       安装包 + 独立 Skill 包 + 四平台二进制
├── web/                        审批页 / 域名授权页资源（serve 模式）
├── LICENSE / CONTRIBUTING.md  许可与使用规则
└── DISTRIBUTION.md             面向使用者的完整文档
```

## 七、信任与合规（与 GPT 浏览器 Agent 对齐）

GPT 的浏览器 Agent 并不是「让反爬检测不到」，而是**身份可识别 + 用户逐站授权 + 守规矩**，让站点愿意放行授权 Agent。sight-browse 采用同一条合规路径：

| GPT 的做法 | sight-browse 对应实现 |
|---|---|
| `ChatGPT-User` / 逐站授权弹窗 | 真实 Chromium UA + `SightBrowse/1.2 (+authorized-agent)` 标识；`sight-browse allow <域名>` 由用户本人逐站授权 |
| 遵守 `robots.txt`、限速 | 访问前预检 `robots.txt`（专属组优先于 `*`），默认动作最小间隔 600ms、单任务步数上限、单站串行 |
| 人在环路、不硬闯 | 命中验证码 / 403 / 429 / 挑战页立即暂停，保持可见窗口交还用户人工处理 |

**默认拒绝未授权第三方域名**，授权记录保存在 `~/.sight-browse/trust.json`（权限 0600）。`localhost` / `127.0.0.1` 与本地演示域名默认允许，自有系统可直接用；对公开站点需你确认有权操作后授权。Agent 需要新域名时，窗口内会弹出授权页（仅本次允许 / 始终允许 / 拒绝），也可以在终端执行 `sight-browse allow <域名>`。Agent 侧只提供只读的 `browse_trust_status`，不能自行授权。

边界说明：Web Bot Auth 的加密验签依赖 OpenAI 与 CDN 的合作与公钥体系，个人开源项目不具备该条件；因此部分严格封禁第三方 Agent 的站点仍会拦截，这与 GPT 遇到的是同一类限制。项目**不提供反检测、指纹伪造、代理轮换或验证码绕过**，详见 [LICENSE](./LICENSE)。

完整使用说明见 [DISTRIBUTION.md](./DISTRIBUTION.md)。
