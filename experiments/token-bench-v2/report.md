# sight-browse 当前版本 Token 消耗实验（使用本工具 vs 不使用）

采集时间：2026-12-23 14:55:16；实例：http://127.0.0.1:18780（隔离配置目录 `/tmp/sb-bench-v8`，真实有头 Chromium，页面为 JS 渲染后的 DOM）。

**口径**：只统计工具/页面返回给模型的可见负载，不含系统提示词、工具声明与历史消息。
文本 token 用 `tiktoken` 的 `o200k_base` / `cl100k_base` 实测；截图 token 用 OpenAI high-detail（85+170×tiles）与 Claude（ceil(w×h/750)）公式折算。
精简快照采用无键数组编码（`{"u":url,"f":"i,r,n,p,t,v,c","e":[[...],...]}`，信息与对象数组完全一致，单页约省 28% token；`BF_SNAPSHOT_FORMAT=object` 可回退旧对象格式）。
交互单步 `browse_navigate` / `browse_click` / `browse_input` 默认只回相对上次观察的元素级增量（带 ref；换页/首次/失败/增量更大或 `full:true` 时回完整快照），`browse_run_task` / `browse_goal` 仍只回一次完整最终快照。

## 1. 单页观察：不用本工具 vs 使用本工具

| 页面 | 整页 HTML（不用） | 可见文本（不用） | 截图 GPT 折算（不用） | 截图 Claude 折算（不用） | 精简快照（使用） | 快照 vs HTML | 快照 vs 截图GPT | 快照 vs 截图Claude |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| GitHub 首页 | 216481 | 935 | 765 | 2047 | 1752 | 省 99.2% | 多 129.0% | 省 14.4% |
| GitHub Features 功能页 | 129635 | 975 | 765 | 2047 | 1556 | 省 98.8% | 多 103.4% | 省 24.0% |
| GitHub Pricing 定价页 | 344390 | 2661 | 765 | 2047 | 2988 | 省 99.1% | 多 290.6% | 多 46.0% |
| Playwright 仓库页 | 179267 | 2675 | 765 | 2047 | 3730 | 省 97.9% | 多 387.6% | 多 82.2% |

## 2. 8 步四页面流程（navigate / wait 交替，每轮都需要观察）

| 轮次 | 动作 | 页面 | 整页 HTML（不用） | 截图 GPT | 截图 Claude | 完整快照（使用） | 增量结果（使用） |
|---:|---|---|---:|---:|---:|---:|---:|
| 0 | navigate | github.com/ | 216594 | 765 | 2047 | 1763 | 1755 |
| 1 | wait | github.com/ | 216818 | 765 | 2047 | 1827 | 114 |
| 2 | navigate | github.com/features | 128948 | 765 | 2047 | 1568 | 1559 |
| 3 | wait | github.com/features | 129556 | 765 | 2047 | 1568 | 56 |
| 4 | navigate | github.com/pricing | 344300 | 765 | 2047 | 3001 | 3001 |
| 5 | wait | github.com/pricing | 344369 | 765 | 2047 | 3001 | 59 |
| 6 | navigate | github.com/microsoft/playwright | 179245 | 765 | 2047 | 3745 | 3730 |
| 7 | wait | github.com/microsoft/playwright | 187886 | 765 | 2047 | 4467 | 870 |
| **合计** | | | **1747716** | **6120** | **16376** | **20940** | **11144** |

| 方案（整个 8 步流程的总 token） | o200k | 相对整页 HTML | 相对截图(GPT) | 相对截图(Claude) |
|---|---:|---:|---:|---:|
| 不使用：每轮整页 HTML | 1747716 | 持平 | 多 28457.5% | 多 10572.4% |
| 不使用：每轮可见文本 | 14360 | 省 99.2% | 多 134.6% | 省 12.3% |
| 不使用：每轮截图（GPT 公式） | 6120 | 省 99.6% | 持平 | 省 62.6% |
| 不使用：每轮截图（Claude 公式） | 16376 | 省 99.1% | 多 167.6% | 持平 |
| 使用：每轮完整精简快照 | 20940 | 省 98.8% | 多 242.2% | 多 27.9% |
| 使用：每轮默认增量结果 | 11144 | 省 99.4% | 多 82.1% | 省 31.9% |
| 使用：MCP browse_run_task 单次整任务（旧协议文本） | 3778 | 省 99.8% | 省 38.3% | 省 76.9% |
| 使用：MCP browse_goal 单次（旧协议文本） | 3834 | 省 99.8% | 省 37.4% | 省 76.6% |
| 使用：MCP browse_run_task 单次整任务（新协议单份结构化） | 3958 | 省 99.8% | 省 35.3% | 省 75.8% |
| 使用：MCP browse_goal 单次（新协议单份结构化） | 3947 | 省 99.8% | 省 35.5% | 省 75.9% |

## 3. MCP 协议差异：旧协议纯文本 vs 新协议单份 structuredContent

同一任务分别用 `protocolVersion=2024-11-05`（只返回 text content）、优化前双份输出（`BF_MCP_DUAL=1` + `verbose=true`，等价旧实现：完整文本 + 完整轨迹结构化）与 `2025-06-18` 默认输出（content 仅一行摘要 + structuredContent 完整数据）调用：

| 调用 | 旧协议 text (o200k) | 新协议 content 摘要 | 新协议 structuredContent | 优化后完整响应 | 优化前等价完整响应（双份+完整轨迹） |
|---|---:|---:|---:|---:|---:|
| browse_run_task（8 步） | 3778 | 24 | 3915 | 3958 | 8165 |
| browse_goal（一句话） | 3834 | 23 | 3905 | 3947 | 8120 |

> 说明：优化后新协议（2025-06-18+）不再把整段文本与结构化结果同时塞给模型——`content` 只保留一行摘要（约 20–30 tok，图片块除外），完整快照只在 `structuredContent` 中出现一次；步骤轨迹默认只留 action/ok/target（失败步骤额外保留 error/detail），传 `verbose:true` 可返回 detail/耗时/重试。旧协议（2024-11-05）客户端仍收到完整纯文本，行为不变；仅读 `content` 的新协议客户端可设 `BF_MCP_DUAL=1` 恢复双份输出。表中 token 均按 JSON-RPC 线上紧凑 JSON 统计。

## 4. REST 一次性任务（8 步）

- 成功：True；耗时：5580 ms；最终精简结构 3730 tok（12497 字符）；trace 376 tok。

## 5. 结论

1. **使用本工具明显更省**：8 步流程 `browse_run_task` 单次调用 3778 tok，相比每轮整页 HTML（1747716）省 99.8%，相比每轮 Claude 截图折算（16376）省 76.9%，相比每轮 GPT 截图折算（6120）省 38.3%。
2. **不使用本工具的最便宜文本基线是可见文本（14360 tok）**，但它没有元素角色/引用，无法据此点击或填写；使用本工具的默认增量结果 11144 tok（比可见文本省 22.4%、比整页 HTML 省 99.4%），完整快照 20940 tok（比可见文本多 45.8%，因为保留了可交互元素 id/角色/名称）；单次 `browse_run_task` 3778 tok 比可见文本也省 73.7%。
3. **纯视觉（截图）在 GPT 折算下确实很便宜**：单页 1200×1279 截图 ≈ 765 img-tok，8 轮累计 GPT 6120 / Claude 16376；GPT 口径下累计截图约为默认增量结果的 0.55 倍（更便宜），Claude 口径下则是默认增量结果的 1.47 倍（更贵）。但截图只有像素，不能给出元素引用/角色与可定位结构；适合视觉确认，不适合作为唯一观察手段。
4. **新协议优化后不再翻倍（双份负载消除）**：客户端协商 2025-06-18 时，`content` 只给约 20–30 tok 的摘要，完整数据仅在 `structuredContent` 中出现一次，步骤轨迹默认精简。`browse_run_task` 完整响应从优化前等价实现的 8165 tok 降至 3958 tok（省 51.5%，与旧协议纯文本 3778 tok 基本持平）；`browse_goal` 从 8120 降至 3947（省 51.4%）。如需完整轨迹可传 `verbose:true`；仅读 content 的客户端可设 `BF_MCP_DUAL=1` 回退旧双份行为。

## 复现

```bash
BF_ALLOW_EVALUATE=1 BF_CONFIG_DIR=/tmp/sb-bench-v8 BF_PORT=18780 /tmp/sb-v8 desktop &
BF_CONFIG_DIR=/tmp/sb-bench-v8 /tmp/sb-v8 allow github.com example.com
SB_CONFIG_DIR=/tmp/sb-bench-v8 SB_BIN=/tmp/sb-v8 python3 experiments/token-bench-v2/run.py data
SB_CONFIG_DIR=/tmp/sb-bench-v8 SB_BIN=/tmp/sb-v8 python3 experiments/token-bench-v2/run.py mcp
python3 experiments/token-bench-v2/run.py report
```
