# sight-browse · 给 AI Agent 用的浏览器执行引擎

一个**单文件**浏览器执行引擎：AI 只需用一句话描述目标，引擎自动翻译成步骤、用真实 Chromium 批量执行，只回传精简结果。完全本地运行，**不依赖任何 API key 或外部服务**。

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

## 一、快速开始

1. 从 `dist/` 下载对应平台的单文件二进制：

   | 平台 | 文件 |
   |---|---|
   | macOS（Apple 芯片） | `dist/sight-browse-mac-arm64` |
   | macOS（Intel） | `dist/sight-browse-mac-intel` |
   | Windows | `dist/sight-browse-windows.exe` |
   | Linux | `dist/sight-browse-linux` |

2. 首次安装浏览器运行时（约 300MB，只需一次；已就绪会自动跳过）：

   ```bash
   ./sight-browse init
   ```

3. 直接用一句话目标试一下：

   ```bash
   ./sight-browse goal "搜索 MacBook 并列出价格"
   ```

之后即可通过 MCP 接入 Agent，或 `./sight-browse serve` 启动面板与 REST API（http://localhost:8080/）。

---

## 二、给 Agent 调用（推荐）

### 方式 A：Skill（最省事）

把 `skill/dist/sight-browse.zip` 装到 Agent 的 skills 目录。Agent 加载后只需：

```bash
python3 scripts/sight.py goal "搜索 MacBook 并列出价格"
```

脚本自动探测本机二进制，无需配置 MCP。支持 `goal` / `run` / `navigate` / `snapshot` / `click` / `input` / `login-status`。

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

Agent 会看到 7 个工具：

| 工具 | 用途 |
|---|---|
| **`browse_goal`** | **首选**：一句自然语言目标，引擎自动翻译并执行 |
| `browse_run_task` | 手写多步骤任务（goal 不适用时） |
| `browse_navigate` / `browse_snapshot` / `browse_click` / `browse_input` | 单步交互，配合 `session_id` 保持页面状态 |
| `browse_login_status` | 查询当前登录态 profile |

### 方式 C：REST API

```bash
curl -X POST http://localhost:8080/api/goal \
  -H 'Content-Type: application/json' \
  -d '{"goal":"搜索 MacBook 并列出价格"}'
```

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

`target` 用**语义名称**（元素文字、placeholder、aria-label），不用 CSS 选择器。`action` 支持 `navigate` / `input` / `click` / `wait` / `scroll` / `extract`。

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

---

## 五、命令一览

```
sight-browse init [--force]    首次下载浏览器与驱动
sight-browse update [--force]  更新/修复运行时到当前绑定版本
sight-browse status            查看版本、就绪状态与缓存占用
sight-browse setup             自动配置 MCP 客户端
sight-browse login <url> [p]   有头登录并保存登录态
sight-browse goal "<目标>"      一句话目标，自动翻译执行
sight-browse serve             面板 + REST API（默认 8080）
sight-browse mcp               MCP server（stdio）
sight-browse version           显示版本
```

**浏览器始终以有头模式运行** —— 你会看到真实窗口打开页面、点击、输入，任务完成后窗口保持打开，不会自动关闭。不提供无头模式。

常用环境变量：`BF_PORT`、`BF_PROFILE`、`BF_BROWSER`。

---

## 六、项目结构

```
sight-browse/
├── engine/                     Go 引擎（单文件二进制源码）
│   ├── compiler.go             目标→步骤编译器 + playbook 操作记忆
│   ├── executor.go             批量调度、语义定位、增量更新、失败恢复
│   ├── browser_pwgo.go         Playwright Go 浏览器驱动
│   ├── mcp.go / main.go        MCP server / CLI / REST
│   └── runtime.go              init / update / status 运行时管理
├── skill/sight-browse/         通用 Agent Skill（SKILL.md + 桥接脚本）
├── dist/                       四平台二进制 + 安装脚本
├── web/                        可视化面板（serve 模式）
├── testpages/                  本地演示站（供开箱试用）
├── LICENSE / CONTRIBUTING.md  许可与使用规则
└── DISTRIBUTION.md             面向使用者的完整文档
```

完整使用说明见 [DISTRIBUTION.md](./DISTRIBUTION.md)。
