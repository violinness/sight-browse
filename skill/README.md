# sight-browse Skill — 给 Agent 用的浏览器能力

## 一句话

**软件负责执行，skill 负责教 agent 怎么调用。** 使用者装好软件 + 装好这个 skill，agent 遇到浏览器任务就会自动用它替代普通浏览器。

## 组成（两个包，分开装）

| 包 | 文件 | 谁装 |
|---|---|---|
| 软件 | `../dist/sight-browse-*` + `install-*.sh/.ps1` | 使用者（一次） |
| Skill | `dist/sight-browse.zip` | 使用者（一次） |

## 使用者安装步骤

**1. 装软件**（见 `../DISTRIBUTION.md`）
```bash
# 下载对应平台二进制，放入 PATH，然后：
sight-browse init       # 下载浏览器（一次）
```

**2. 装 skill**
- WorkBuddy：把 `sight-browse/` 目录放到 `~/.workbuddy/skills/`
- Claude Code / 其他通用 Agent：解压 `sight-browse.zip` 到对应的 skills 目录
- 直接把 zip 发给 agent，让它自己安装也可以

**3. 完事** —— agent 遇到网页任务会自动加载这个 skill 并调用软件。

## 工作原理

```
用户说"帮我查某商品价格"
   ↓
Agent 识别到浏览器任务 → 加载 sight-browse skill
   ↓
Skill 执行 scripts/sight.py run '{任务JSON}'
   ↓
脚本找到本地 sight-browse 二进制 → 启动 MCP → 批量执行
   ↓
返回精简结果给 agent（低 token）
```

## 脚本命令

| 命令 | 用途 |
|---|---|
| `sight.py find` | 探测软件是否可用 |
| `sight.py run '<json>'` | 一次提交批量任务（推荐） |
| `sight.py run-file <file>` | 从文件读任务 |
| `sight.py navigate <url> [session]` | 打开页面 |
| `sight.py snapshot [session]` | 当前页面精简结构 |
| `sight.py click <目标> [session]` | 点击 |
| `sight.py input <目标> <值> [session]` | 输入 |
| `sight.py login-status` | 查询登录态 |
| `sight.py setup` | 配置 MCP 客户端 |

- `run` 走独立 MCP 进程（批量执行，不需要跨命令状态）
- 单步命令走常驻 serve 的 REST（脚本会自动拉起 serve，会话状态跨命令保持）

## 验证结果

- ✅ Skill 通过官方 `package_skill.py` 校验并打包
- ✅ 端到端：skill 脚本自动找到软件 → MCP 批量执行 → 返回精简结果
- ✅ 单步交互：navigate → snapshot → input → click，会话状态正确保持
- ✅ 跨平台：Python 脚本 + 二进制路径自动探测（环境变量/PATH/常见位置）
