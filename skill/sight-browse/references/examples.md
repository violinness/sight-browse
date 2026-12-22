# sight-browse 任务示例

## 一句话目标（goal，推荐）

只需描述目标，引擎自动翻译成步骤。最省 token：

```bash
# 搜索并列出价格
sight-browse agent goal '搜索 MacBook 并列出价格'

# 打开商品详情
sight-browse agent goal '搜索 MacBook 并打开详情'

# 登录（带凭据）
sight-browse agent goal '登录，用户名 demo 密码 secret'

# 指定站点
sight-browse agent goal '搜索 iPhone 并列出价格' https://example.com/

# 带 session 保持状态
sight-browse agent goal '搜索 MacBook 并列出价格' mysession
```

支持的意图：搜索 / 搜索并提取价格 / 搜索并打开详情 / 登录 / 提取信息 / 打开 URL。
第二次提交相同目标会命中操作记忆，`编译token: 0`。

## 手写 steps（run，复杂任务）

## 搜索并提取信息

```bash
sight-browse agent run '{
  "task": "搜索商品并比价",
  "steps": [
    {"action": "navigate", "url": "https://example.com/"},
    {"action": "input", "target": "搜索框", "value": "MacBook"},
    {"action": "click", "target": "搜索按钮"},
    {"action": "wait", "target": "搜索结果"}
  ]
}'
```

从返回的精简结果中读取商品名和价格。

## 进入详情页

```bash
sight-browse agent run '{
  "task": "查看商品详情",
  "session_id": "shop",
  "steps": [
    {"action": "navigate", "url": "https://example.com/"},
    {"action": "input", "target": "搜索框", "value": "MacBook"},
    {"action": "click", "target": "搜索按钮"},
    {"action": "click", "target": "MacBook Air 13寸"}
  ]
}'
```

## 登录站点（需先手动登录一次）

```bash
# 用户手动登录一次（有头窗口）
sight-browse login https://internal.example.com work

# 之后 agent 带登录态操作
BF_PROFILE=work sight-browse agent run '{
  "task": "查看工作台",
  "steps": [
    {"action": "navigate", "url": "https://internal.example.com/dashboard"},
    {"action": "wait", "target": "工作台"}
  ]
}'
```

## 逐步交互（需根据页面决策）

```bash
# 1. 打开并观察
sight-browse agent navigate https://example.com s1
# 2. 根据返回的精简结构，决定输入什么
sight-browse agent input "搜索框" "关键词" s1
# 3. 点击
sight-browse agent click "搜索" s1
# 4. 确认结果
sight-browse agent snapshot s1
```

## 填表

```bash
sight-browse agent run '{
  "task": "填写注册表单",
  "steps": [
    {"action": "navigate", "url": "https://example.com/signup"},
    {"action": "input", "target": "用户名", "value": "demo"},
    {"action": "input", "target": "邮箱", "value": "demo@example.com"},
    {"action": "input", "target": "密码", "value": "xxx"},
    {"action": "click", "target": "注册"}
  ]
}'
```

## 提示

- 能用一句话说清的目标优先用 `goal`（引擎自动翻译，最省 token）。
- goal 拆解不符合预期或需精确控制时，用 `run` 手写 steps。
- 只有需要根据页面内容动态决策时，才用单步 `navigate`/`snapshot`/`click`/`input`。
- 同一 `session_id` 的多次调用共享页面状态和登录态。
