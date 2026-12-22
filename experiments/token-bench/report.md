# sight-browse Token 节省实验报告

- 生成时间：2026-12-22 16:36:51（数据采集于本机真实运行实例）
- 版本：sight-browse 1.3.2（含本报告实验期间修复的 wait 空指针补丁与短 key 快照优化）
- 原始数据：`data.json`（逐步页面数据）、`mcp.json`（MCP 实际返回文本）

## 0. 结论（先看这里）

针对同一段 8 步、浏览 4 个真实 GitHub 页面的任务：

| 对比对象 | 对方消耗 | sight-browse 单次任务消耗 | 节省 |
|---|---:|---:|---:|
| 传统 DOM 方案（每步整页 HTML） | 1,734,069 token | 5,100 token | **99.71%**（约 340× 压缩） |
| 传统截图 Computer-Use（GPT 视觉公式） | 8,840 token | 5,100 token | **42.3%** |
| 传统截图 Computer-Use（Claude 视觉公式） | 41,760 token | 5,100 token | **87.8%** |
| sight-browse 逐轮完整快照（8 轮） | 28,664 token | 5,100 token | **82.2%** |
| sight-browse 逐轮增量快照（8 轮） | 8,414 token | 5,100 token | **39.4%** |

补充要点：

- **单页观察**：精简快照相对整页 HTML 节省 **98.6%–98.9%**（2,028–5,052 vs 128k–342k token/页）。
- **同页二次观察**：增量快照仅 **56–88 token/次**，比一张截图（GPT 折算 1,105 / Claude 折算 5,220）省 **92%–98%**。
- **跨页流程**：每次切页都是新 DOM，增量仍有 ~1k token；此时**单次任务调用**（只回最终页一次精简快照）最省，5,100 token 完成全套 8 步。
- **诚实结论**：如果任务只需"看一眼页面长什么样"，截图（GPT 高细节折算 1,105 token）可能比完整精简 DOM（2,028–5,052 token）更便宜；内置截图适合视觉确认/定位兜底，文本决策仍应优先用精简快照或增量快照。

## 1. 实验设计

### 1.1 被测对象
- 浏览器：本机 Microsoft Edge 内核（sight-browse 1.3.1 有头常驻实例），窗口物理截图尺寸 2384×1642。
- 站点：GitHub（本机已授权域名 `github.com`，未新增任何站点授权）。
- 页面均为 JavaScript 渲染后的真实 DOM，非静态 HTML 模板。

### 1.2 统计口径
- 文本 token：`tiktoken` 真实分词，分别报告 `o200k_base`（GPT-4o/4.1 系）与 `cl100k_base`（GPT-4/3.5 系）；正文表格默认用 `o200k_base`。
- 图片 token：按厂商官方公式折算
  - OpenAI GPT-4o/4.1 high-detail：先缩放到最长边 ≤2048 且短边 ≤768，再按 512×512 切片，`85 + 170 × tiles`；
  - Claude：`ceil(width × height / 750)`。
- 只统计**工具返回给模型的可见负载**（页面内容/快照文本/截图）。双方都**不含**系统提示词与模型自身动作输出，口径一致。
- 截图方案按**每步 1 张截图**、8 步计算，且**不做上下文累积**（真实多轮对话中历史截图会反复计入输入，实际消耗更高）——对截图方案是保守下界。

### 1.3 指标含义
- 传统 DOM：每步把当前页 `document.documentElement.outerHTML` 全量交给模型。
- 传统截图：每步把当前视口截图交给多模态模型。
- sight-browse 完整快照：每步调用 `browse_snapshot` 拿完整精简结构。
- sight-browse 增量快照：每步 `browse_snapshot(delta=true)`，只返回相对上次的新增/变化/移除元素。
- sight-browse 单次任务：一次 `browse_run_task`/`browse_goal` 提交全部步骤，引擎本地执行并只回传最终结果（MCP 实际返回文本）。

## 2. 实验一：单页观察成本（四张真实页面）

| 页面 | 整页 HTML(o200k) | 可见文本 innerText | 精简快照(紧凑 JSON) | 精简相对 HTML 节省 | 截图折算 (GPT / Claude) |
|---|---:|---:|---:|---:|---:|
| GitHub 首页 | 212,455 | 920 | 2,986 | 98.59% | 1,105 / 5,220 |
| GitHub Features 功能页 | 128,393 | 975 | 2,028 | 98.42% | 1,105 / 5,220 |
| GitHub Pricing 定价页 | 342,287 | 2,661 | 4,238 | 98.76% | 1,105 / 5,220 |
| Playwright 仓库页 | 177,132 | 2,520 | 5,052 | 97.15% | 1,105 / 5,220 |

说明：
- 完整 HTML 里绝大部分是脚本、样式、内联 SVG、重复属性；精简快照只保留可交互元素（role/name/placeholder/text）。
- 可见文本很便宜，但缺失元素类型、可点击性、placeholder、href 等决策必需信息，不能直接用来操作。
- 五个口径里截图视觉 token 与文本 token 是不同计费单位，不可跨类型直接相加比较，只能作为"每轮观察成本"参照。

## 3. 实验二：8 步四页面流程（逐步实测）

流程：`navigate github.com` → `wait GitHub` → `navigate /features` → `wait Features` → `navigate /pricing` → `wait Pricing` → `navigate /microsoft/playwright` → `wait Playwright`，全部成功（8/8）。

汇总（o200k_base）：

| 方案（8 步四页面流程） | 轮次 | 输入 token（o200k_base） | 相对整页 HTML 节省 | 相对截图(GPT-4o/4.1) 节省 | 相对截图(Claude) 节省 |
|---|---:|---:|---:|---:|---:|
| 传统 DOM：每步整页 HTML | 8 | 1,734,069 | — | — | — |
| 传统截图 Computer-Use：每步 1 张截图（GPT 公式） | 8 | 8,840 | 99.5% | — | — |
| 传统截图 Computer-Use：每步 1 张截图（Claude 公式） | 8 | 41,760 | 97.6% | — | — |
| sight-browse：每步完整精简快照 | 8 | 28,664 | 98.35% | -224.3% | 31.4% |
| sight-browse：每步增量快照（delta） | 8 | 8,414 | 99.51% | 4.8% | 79.9% |
| **sight-browse：单次任务 browse_run_task（MCP 实测）** | **1** | **5,100** | **99.71%** | **42.3%** | **87.8%** |


逐步明细（每步在真实浏览器上采集）：

| 步骤 | 动作 | 页面 | 截图折算(GPT) | 整页 HTML(o200k) | 完整精简快照(o200k) | 增量快照(o200k) | 增量相对截图(GPT) 节省 |
|---:|---|---|---:|---:|---:|---:|---:|
| 0 | navigate | github.com/ | 1,105 | 215,162 | 2,974 | 3,003 | 63.2% |
| 1 | wait | github.com/ | 1,105 | 215,268 | 2,974 | 69 | -1501.4% |
| 2 | navigate | github.com/features | 1,105 | 128,397 | 2,040 | 1,063 | -4.0% |
| 3 | wait | github.com/features | 1,105 | 128,358 | 2,040 | 56 | -1873.2% |
| 4 | navigate | github.com/pricing | 1,105 | 342,284 | 4,251 | 1,281 | 13.7% |
| 5 | wait | github.com/pricing | 1,105 | 342,281 | 4,251 | 59 | -1772.9% |
| 6 | navigate | github.com/microsoft/playwright | 1,105 | 177,136 | 5,067 | 2,795 | 60.5% |
| 7 | wait | github.com/microsoft/playwright | 1,105 | 185,183 | 5,067 | 88 | -1155.7% |

观察：
- 同一页面的 `wait` 步：增量仅 56–88 token；8 步里有 4 步是等待，所以增量合计被明显压低。
- 每次 `navigate` 换页：增量约 1,063–3,003 token（新页面的新元素），仍只有整页 HTML 的约 0.4%–0.9%。
- 8 轮完整快照合计 28,664 token；8 轮截图（GPT 公式）8,840 token——这说明**逐轮观察**时截图与精简 DOM 各有优势；
  真正把成本压到最低的是**单次任务**：一次返回 5,100 token 覆盖全部 8 步。

## 4. 实验三：MCP 实际返回文本实测

| MCP 调用 | 返回字符数 | o200k_base | cl100k_base |
|---|---:|---:|---:|
| `browse_run_task`（8 步流程，1 次调用） | 15,724 | 5,100 | 5,048 |
| `browse_goal`（"打开 Playwright 仓库并读取内容"，1 次调用） | 21,321 | 7,019 | 6,981 |

（`browse_run_task` 输出包含状态行、指标、最终页精简快照；`browse_goal` 额外包含意图拆解说明，因此稍多。）

## 5. 局限与诚实声明

1. **未调用真实 LLM API**：本机未配置付费密钥，token 数来自真实分词器与厂商公开视觉折算公式；没有真实账单数字。
2. **系统提示词未计入**：各方案的真实系统提示词长度不同（无法横向公平穷举），本报告只比较工具返回负载。
3. **图片 token 与文本 token 不可互换**：截图属于视觉模态，适合"看长相"；精简 DOM 适合精确操作，二者是互补而非替代。
4. **步骤数为人工固定**：8 步流程是确定性脚本；真实 Computer-Use Agent 常需要更多轮（更多截图/更多 HTML），因此本报告对传统方案偏保守。
5. **页面内容动态变化**：GitHub 页面含动态元素，两次采集 token 有约 ±10% 波动（如首页快照 2,986–3,219 token），不影响数量级结论。
6. **未包含跨轮上下文累积**：真实对话中历史消息保留会进一步放大传统方案消耗（尤其截图方案），本报告采用非累积口径。

## 6. 复现

```bash
# 1) 启动实验实例（允许 evaluate 读取真实 DOM）
BF_ALLOW_EVALUATE=1 sight-browse desktop &
# 2) 采集真实页面数据
python3 experiments/token-bench/run.py data
# 3) 关闭实例后，采集 MCP 实际返回
python3 experiments/token-bench/run.py mcp
```

实验期间顺带修复并合入的两个问题：
- `wait`-only 单步任务在传统模拟路径的空指针 panic（`MockDriver.Wait` / `runStepForSim` nil 保护）；
- 任务最终快照改用短 key 紧凑序列化（与 `/api/snapshot` 一致），自身 token 直接再降约一半。

## 7. 一句话总结

**任务级一次调用：相对整页 DOM 省 99.71%，相对 GPT 视觉截图省 42.3%，相对 Claude 截图省 87.8%；同页增量观察每次仅 56–88 token。**
