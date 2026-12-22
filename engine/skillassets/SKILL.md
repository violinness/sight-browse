---
name: sight-browse
description: 使用本地 sight-browse 浏览器执行引擎完成网页自动化任务。当需要在浏览器中打开网页、搜索、填写表单、点击按钮、抓取页面信息、登录站点、或执行任何多步骤网页操作时使用本技能。只需用一句自然语言描述目标，引擎会自动翻译成步骤并批量执行、只回传精简结果，显著降低 token 消耗。也支持手动提交 steps 处理复杂任务。需要本机已安装 sight-browse 软件。
agent_created: true
---

# sight-browse 浏览器执行引擎

## 概述

sight-browse 是一个本地浏览器执行引擎。AI 一次提交多步骤任务（JSON），引擎用真实 Chromium 批量执行，只回传精简结果。用于替代"AI 一步步点击浏览器 + 每步读完整 DOM"的低效方式。

**前提**：本机已安装 sight-browse 软件（安装包会自动完成初始化并下载浏览器运行时）。**所有命令都是 `sight-browse` 原生二进制子命令，不需要本机有 Python / Node 等代码环境**；若未安装，引导用户先安装（见 `references/setup.md`）。桌面双击「Sight Browse」即可像普通浏览器一样手动打开可见窗口；Agent 调用时会使用同一个窗口，用户全程可见。

## 何时使用

- 打开网页、搜索、浏览结果
- 填写并提交表单、点击按钮/链接
- 抓取页面上的文字、价格、列表等信息
- 需要登录的站点操作（配合登录态 profile）
- 任何需要 2 步以上浏览器操作的任务

## 快速开始

### 第一步：确认软件可用

```bash
sight-browse agent find
```

返回 `{"ok": true, "binary": "..."}` 即可用。若提示找不到命令或 `ok: false`，说明未安装软件，参考 `references/setup.md`（Windows 可运行 `%LOCALAPPDATA%\Programs\sight-browse\sight-browse.exe agent find`）。

### 第二步：执行任务

**优先用 `goal`——只说一句目标，引擎自动翻译成步骤（最省 token）**：

```bash
sight-browse agent goal '搜索 MacBook 并列出价格' [session]
```

引擎会识别意图、自动拆解成 navigate/input/click 等步骤、执行并返回精简结果。返回的 `text` 里 `引擎拆解` 字段说明了它把目标翻译成了什么。支持的意图：搜索（含"列出价格/提取"）、打开详情、登录（"用户名 X 密码 Y"）、提取信息、打开 URL。相同目标第二次会命中操作记忆（编译 token 为 0）。

**复杂/特殊任务用 `run` 手写 steps**（goal 无法覆盖时）：

```bash
sight-browse agent run '{"task":"搜索商品","steps":[...]}'
```

两者输出都是 JSON：`{"ok": true/false, "text": "..."}`，`text` 含执行结果和精简页面结构。

**选择原则**：能用一句话说清的目标就用 `goal`；需要精确控制每个动作、或 goal 拆解不符合预期时，用 `run` 或下面的单步命令。

## 任务 JSON 格式

```json
{
  "task": "任务名称",
  "session_id": "可选，跨调用保持页面与登录态",
  "steps": [
    {"action": "navigate", "url": "https://example.com"},
    {"action": "input", "target": "搜索框", "value": "关键词"},
    {"action": "click", "target": "搜索按钮"},
    {"action": "wait", "target": "搜索结果"}
  ]
}
```

**action 取值**：
- `navigate`：打开 URL（用 `url`）
- `input`：向输入框填值（用 `target` + `value`）
- `click`：点击按钮/链接（用 `target`）
- `wait`：等待某元素出现（用 `target`）
- `scroll`：滚动页面
- `extract`：提取当前页面结构

**target 用语义名称**，不要用 CSS 选择器或 XPath。优先用元素可见文字、placeholder、aria-label。例如 `"搜索框"`、`"登录"`、`"加入购物车"`。语义定位失败时引擎会自动换策略（精确名称→placeholder→名称→文本→模糊）。

## 单步操作（交互式场景）

当任务需要依据页面内容逐步决策时，用这些命令（配合 `session_id` 保持状态）：

```bash
sight-browse agent navigate <url> [session]      # 打开页面，返回精简结构
sight-browse agent snapshot [session]            # 当前页面精简结构
sight-browse agent snapshot [session] --delta    # 增量快照：只返回相对上次的新增/变化/移除（最省 token）
sight-browse agent screenshot [输出路径] [--full] [--selector CSS]  # 内置页面截图（不依赖桌面截屏/窗口是否在前台）
sight-browse agent click <语义目标> [session]     # 点击
sight-browse agent input <目标> <值> [session]    # 输入
sight-browse agent login-status                  # 查询登录态
sight-browse agent trust-status                  # 查询信任与合规策略（只读）
```

## 多标签页与跨页汇总（对标 ChatGPT @chrome）

```bash
sight-browse agent tabs                          # 列出当前所有标签页
sight-browse agent tabs-read                     # 一次读取所有标签页的精简内容与文本，直接汇总对比
sight-browse agent tab-open <url>                # 新开标签页（同样受逐站授权与 robots 保护）
sight-browse agent tab-select <index>            # 切换标签页
sight-browse agent tab-close <index>             # 关闭标签页
sight-browse agent tab-group <组名>              # 按名称给当前标签做逻辑分组
sight-browse agent download <按钮名> [目录]       # 触发下载并保存到本机（默认 ~/Downloads）
sight-browse agent upload <输入框名> <本地文件> [selector]  # 上传；多个上传框时用 CSS selector 精确定位
```

跨多个标签页比价、对比资料时，优先一次 `tabs-read`，不要逐页 `navigate` + `snapshot`。

## 敏感操作人工审批

点击「提交订单 / 付款 / 立即购买 / 发送消息 / 删除 / submit / checkout」等敏感按钮时，引擎会**自动暂停**并在可见浏览器窗口弹出审批页，同时可通过 `sight-browse approve [once|always]` / `sight-browse reject` 在终端决策。

- Agent 调用会阻塞直到用户决策或超时（默认 120 秒），超时自动拒绝。
- 把审批状态转达给用户，请他本人在可见窗口或终端确认；**不要自行绕过或代用户批准**。
- 用户选择「始终允许」后，仅对该域名的同一敏感词长期生效，可在 `~/.sight-browse/trust.json` 撤销。

## 信任与合规（与 GPT 浏览器 Agent 对齐）

软件默认启用**逐站授权 + robots.txt 预检 + 动作限速 + 风控即停**，与 GPT 的授权 Agent 走同一条合规路径：

- 访问未授权的第三方域名会被拒绝，返回提示 `sight-browse allow <域名>`。**请把该提示转达给用户，由用户本人执行授权；Agent 不得自行给自己放权。**
- UA 使用真实 Chromium 标识并附加 `SightBrowse/1.1 (+authorized-agent)`，不伪装、不反检测。
- 遇到验证码 / 403 / 429 / 人机验证挑战页时立即停止，把可见浏览器窗口交还用户人工处理。**绝不尝试绕过或自动过验证码。**
- 可用 `sight-browse agent trust-status` 查看当前已授权域名与策略。

流程：先 `navigate` 看精简结构 → 据此决定下一步 → `input`/`click` → 再 `snapshot` 确认。

## 看到页面真实长相（内置截图）

需要确认布局、弹窗、图表、验证码或 DOM 定位失败时，用软件内置截图，**不要调用桌面截屏**（浏览器窗口被最小化/遮挡/在后台时桌面截屏拿不到，而内置截图直接由浏览器内核渲染，不受影响；浏览器没打开时也会自动拉起窗口）：

- MCP 工具：`browse_screenshot`（返回图片内容块，可直接由多模态模型查看）；可选参数 `full_page`、`selector`、`format`（png/jpeg）、`quality`、`path`（同时保存到本地）。
- 命令：`sight-browse agent screenshot [输出路径] [--full] [--selector CSS]`，会保存图片并返回文件路径与尺寸。
- 连续观察页面时优先 `snapshot --delta`，只拿变化部分，进一步省 token。

## 需要登录的站点

1. 让用户手动登录一次：`sight-browse login <url> <profile名>`（弹出有头浏览器）
2. 之后所有调用设置环境变量 `BF_PROFILE=<profile名>`，自动带登录态
3. 调用 `sight-browse agent login-status` 确认登录态已加载

## 返回结果解读

`run` / `navigate` 等返回的 `text` 中：
- `成功: true/false` — 任务是否全部完成
- `交互轮次: N → 1` — 批量执行节省的交互次数
- `Token: A → B (省 X%)` — token 节省
- `最终页面: <url>` — 当前页面地址
- `精简结果: {...}` — 只含交互元素的页面结构（JSON），据此提取信息或决定下一步

若失败，`text` 会含 `失败步骤: <action> <target> - <原因>`，据此调整任务或告知用户。

## 定位失败的处理

1. 检查 `target` 是否用了语义名称（而非选择器）
2. 用 `sight-browse agent snapshot` 看当前页面实际有哪些元素，改用真实存在的名称
3. 确认页面是否已加载完成（必要时加 `wait` 步骤）
4. 页面结构可能变化，重新观察后再操作

## 资源

- `sight-browse agent <命令>` — 原生桥接命令（推荐，零代码环境依赖）；`scripts/sight.py` 仅为旧版兼容保留，已不再需要。
- `references/setup.md` — 软件安装与环境配置说明（未检测到软件时读取）。
- `references/examples.md` — 更多任务示例（登录、表单、抓取）。
