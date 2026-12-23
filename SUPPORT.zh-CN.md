# 获取帮助 / Get help

[English](./SUPPORT.md) · **简体中文**

`sight-browse` 以公开源码（Source-Available）形式发布。本仓库只读，不接受 PR 或 Issue 协作支持；遇到问题时请按下表自查。

## 常见问题

| 现象 | 处理方法 |
|---|---|
| macOS 提示「无法验证开发者」 | 右键点击应用 → **打开**，或在「系统设置 → 隐私与安全性」中允许。安装包为 ad-hoc 签名，未做 Apple 公证。 |
| 首次启动下载 Chromium（约 300MB） | 只需一次；官方源失败会自动切国内镜像。可用 `sight-browse status` 查看就绪状态，`sight-browse update` 修复运行时。 |
| Agent 找不到浏览器 | 安装后重启 Agent / MCP 客户端；可运行 `sight-browse setup`，或检查客户端配置里的 `mcpServers`。 |
| 站点被逐站授权拦截 | 确认自己有权操作后，**由你本人**运行 `sight-browse allow <域名>`；任务运行中也可在可见窗口的授权页点「仅本次允许 / 始终允许 / 拒绝」（仅本次允许只对当前任务有效）。用 `sight-browse trust` 查看当前策略。 |
| 购买 / 提交 / 发消息被暂停 | 这是敏感操作人工审批闸门。查看可见浏览器里的审批页，运行 `sight-browse approve [once\|always]` 或 `sight-browse reject`。 |
| 端口 / 多开冲突 | 运行 `sight-browse instance` 查看当前唯一实例；用 `sight-browse port <端口>` 改端口后重启。重复启动会自动复用已有窗口，不会多开。 |
| REST 调用返回 401 | 每个 `/api` 请求都需本地令牌：`curl -H "Authorization: Bearer $(cat ~/.sight-browse/token)" ...`。Skill 脚本会自动携带。 |
| 浏览器窗口关掉了 | 双击桌面「**Sight Browse**」或运行 `sight-browse desktop`。窗口始终有头、不会自动关闭。 |
| 软件关不掉 / 后台还在运行 | 直接**关闭浏览器窗口**即可自动退出；或运行 `sight-browse quit`；或在应用按 `Cmd+Q`。退出会同时关闭服务并释放端口。 |
| 需要给另一个 Agent 配 Skill | 运行 `sight-browse skill [目录]` 导出与当前安装包同版本的 Skill，或从 [Releases](https://github.com/violinness/sight-browse/releases/latest) 下载 `sight-browse-1.4.8-skill.zip`。 |

## 常用命令

```
sight-browse status              # 查看运行时就绪状态
sight-browse doctor              # 一键自检并给出修复建议
sight-browse logs [行数]         # 查看统一日志 ~/.sight-browse/logs/engine.log
sight-browse update              # 修复 / 更新浏览器运行时
sight-browse trust               # 查看逐站授权与合规策略
sight-browse desktop             # 打开可见浏览器窗口
sight-browse skill [dir]         # 导出内嵌 Skill
```

完整用法见 [DISTRIBUTION.md](./DISTRIBUTION.md)，英文概览见 [README.md](./README.md)，许可范围见 [LICENSE](./LICENSE)。
