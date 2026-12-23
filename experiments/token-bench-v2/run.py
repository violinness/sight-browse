#!/usr/bin/env python3
"""
sight-browse 当前版本 token 节省实验（使用本工具 vs 不使用本工具）。

严谨性说明：
- 文本 token 用 tiktoken 真实分词统计（o200k_base / cl100k_base）；
- 图片 token 按厂商公式折算：OpenAI high-detail（85 + 170*tiles，缩放到 <=2048 且短边 <=768），
  Claude（ceil(w*h/750)）；截图是引擎内置截图（真实浏览器渲染 JPEG）；
- 所有页面数据来自真实运行的当前工作区构建（隔离配置目录 + 独立端口），页面为 JS 渲染后的 DOM；
- 统计的是工具返回给模型的可见负载，不含各家系统提示词/工具声明（两侧一致）。
- “不使用本工具”基线 = 每轮把整页 outerHTML / innerText / 截图交给模型；
  “使用本工具” = 精简快照 / 增量快照 / MCP browse_run_task / browse_goal。

用法：
  python3 run.py data          # REST 采集单页、8 步流程、一次性任务
  python3 run.py mcp           # MCP stdio 采集（旧协议 2024-11-05 与新协议 2025-06-18）
  python3 run.py report        # 生成 report.md
"""
import base64
import json
import math
import os
import subprocess
import sys
import time
import urllib.parse
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
DATA = os.path.join(HERE, "data.json")
MCP_DATA = os.path.join(HERE, "mcp.json")
REPORT = os.path.join(HERE, "report.md")

sys.path.insert(0, "/tmp/tiktoken_lib")
import tiktoken  # noqa: E402

ENC_O = tiktoken.get_encoding("o200k_base")
ENC_C = tiktoken.get_encoding("cl100k_base")

BASE = os.environ.get("SB_BASE", "http://127.0.0.1:18780")
TOKEN_FILE = os.environ.get("SB_TOKEN_FILE", "/tmp/sb-bench-v8/token")
BIN = os.environ.get("SB_BIN", "/tmp/sb-v8")
CONFIG_DIR = os.environ.get("SB_CONFIG_DIR", "/tmp/sb-bench-v8")


def tok(text):
    if not text:
        return {"o200k": 0, "cl100k": 0}
    if not isinstance(text, str):
        # 与 MCP JSON-RPC 实际线上传输一致：紧凑 JSON（无多余空格）
        text = json.dumps(text, ensure_ascii=False, separators=(",", ":"))
    return {"o200k": len(ENC_O.encode(text)), "cl100k": len(ENC_C.encode(text))}


def openai_vision_tokens(w, h):
    scale = min(1.0, 2048.0 / max(w, h), 768.0 / min(w, h))
    sw, sh = max(1, int(round(w * scale))), max(1, int(round(h * scale)))
    tiles = math.ceil(sw / 512.0) * math.ceil(sh / 512.0)
    return 85 + 170 * tiles


def claude_vision_tokens(w, h):
    return math.ceil(w * h / 750.0)


def req(path, data=None, timeout=240):
    token = open(TOKEN_FILE).read().strip()
    headers = {"Authorization": "Bearer " + token}
    body = None
    if data is not None:
        body = json.dumps(data).encode("utf-8")
        headers["Content-Type"] = "application/json"
    r = urllib.request.Request(BASE + path, data=body, headers=headers,
                               method="POST" if data is not None else "GET")
    with urllib.request.urlopen(r, timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8"))


def task(steps, sid="bench", delta=False):
    opts = {"compact_dom": True}
    if delta:
        opts["delta"] = True
    return req("/api/task", {"task": "bench", "session_id": sid, "steps": steps,
                              "options": opts})


def evaluate(js):
    out = req("/api/evaluate", {"js": js})
    if not out.get("ok"):
        raise RuntimeError("evaluate failed: %r" % (out,))
    return out.get("value")


def screenshot_meta(sid):
    res = req("/api/screenshot?format=jpeg&quality=60&session_id=" + urllib.parse.quote(sid))
    if not res.get("ok"):
        raise RuntimeError("screenshot failed: %r" % (res,))
    w, h = res.get("width", 0), res.get("height", 0)
    return {
        "width": w, "height": h, "bytes": res.get("bytes", 0),
        "openai_vision_tokens": openai_vision_tokens(w, h) if w and h else 0,
        "claude_vision_tokens": claude_vision_tokens(w, h) if w and h else 0,
        "url": res.get("url", ""),
    }


def page_metrics(sid, url):
    html = evaluate("document.documentElement.outerHTML")
    inner = evaluate("document.body ? document.body.innerText : ''")
    if not isinstance(html, str):
        html = str(html)
    if not isinstance(inner, str):
        inner = str(inner)
    snap = req("/api/snapshot?session_id=" + urllib.parse.quote(sid))
    compact = snap.get("snapshot", "") if snap.get("ok") else ""
    shot = screenshot_meta(sid)
    return {
        "url": url,
        "html": dict(chars=len(html), **tok(html)),
        "inner_text": dict(chars=len(inner), **tok(inner)),
        "compact_snapshot": dict(chars=len(compact), **tok(compact)),
        "screenshot": shot,
    }


PAGES = [
    ("GitHub 首页", "https://github.com/"),
    ("GitHub Features 功能页", "https://github.com/features"),
    ("GitHub Pricing 定价页", "https://github.com/pricing"),
    ("Playwright 仓库页", "https://github.com/microsoft/playwright"),
]

FLOW = [
    {"action": "navigate", "url": "https://github.com/"},
    {"action": "wait", "target": "GitHub"},
    {"action": "navigate", "url": "https://github.com/features"},
    {"action": "wait", "target": "Features"},
    {"action": "navigate", "url": "https://github.com/pricing"},
    {"action": "wait", "target": "Pricing"},
    {"action": "navigate", "url": "https://github.com/microsoft/playwright"},
    {"action": "wait", "target": "Playwright"},
]


def run_data():
    print("== 1. 单页观察成本 ==")
    pages_out = []
    ts = int(time.time())
    for i, (name, url) in enumerate(PAGES):
        sid = "bench-page-%d-%d" % (ts, i)
        r = task([{"action": "navigate", "url": url}], sid=sid)
        if not r.get("success"):
            raise RuntimeError("navigate failed %s: %s" % (url, r.get("error")))
        m = page_metrics(sid, r["final"]["url"])
        m["name"] = name
        pages_out.append(m)
        print("  %-24s HTML %6d tok | 文本 %5d | 精简 %5d | 截图 %d×%d ~%d(GPT)/%d(Claude)" % (
            name, m["html"]["o200k"], m["inner_text"]["o200k"], m["compact_snapshot"]["o200k"],
            m["screenshot"]["width"], m["screenshot"]["height"],
            m["screenshot"]["openai_vision_tokens"], m["screenshot"]["claude_vision_tokens"]))

    print("== 2. 8 步四页面流程（逐步采集）==")
    flow_sid = "bench-flow-%d" % ts
    steps_out = []
    for i, step in enumerate(FLOW):
        # 单步执行开启 delta：换页/首次会回完整快照，同页只回元素级增量（与交互单步默认行为一致）
        r = task([step], sid=flow_sid, delta=True)
        if not r.get("success"):
            raise RuntimeError("flow step %d failed: %s" % (i, r.get("trace")))
        cur_url = r["final"]["url"]
        step_rec = {"index": i, "action": step["action"], "target": step.get("target", ""), "url": cur_url}
        shot = screenshot_meta(flow_sid)
        step_rec["screenshot"] = shot
        html = evaluate("document.documentElement.outerHTML") or ""
        inner = evaluate("document.body ? document.body.innerText : ''") or ""
        if not isinstance(html, str):
            html = str(html)
        if not isinstance(inner, str):
            inner = str(inner)
        step_rec["html"] = dict(chars=len(html), **tok(html))
        step_rec["inner_text"] = dict(chars=len(inner), **tok(inner))
        # 增量观察成本 = 这一步任务实际返回给模型的负载（delta_text 或完整 compact_json）
        dtext = r.get("delta_text") or r.get("final", {}).get("compact_json", "")
        step_rec["snapshot_delta"] = dict(chars=len(dtext), **tok(dtext))
        snap = req("/api/snapshot?session_id=" + urllib.parse.quote(flow_sid))
        compact = snap.get("snapshot", "") if snap.get("ok") else ""
        full_text = "页面: %s\n精简结构:\n%s" % (snap.get("url", ""), compact)
        step_rec["snapshot_full"] = dict(chars=len(full_text), **tok(full_text))
        steps_out.append(step_rec)
        print("  step%d %-8s -> %-42s 截图~%d | HTML %6d | full %5d | delta %4d" % (
            i, step["action"], cur_url[:42], shot["openai_vision_tokens"],
            step_rec["html"]["o200k"], step_rec["snapshot_full"]["o200k"],
            step_rec["snapshot_delta"]["o200k"]))

    one = task(FLOW, sid="bench-oneshot-%d" % ts)
    one_out = {
        "success": one.get("success"),
        "final_compact": tok(one.get("final", {}).get("compact_json", "")),
        "trace": tok(json.dumps(one.get("trace", []), ensure_ascii=False)),
        "elapsed_ms": one.get("metrics", {}).get("elapsed_ms", 0),
        "chars": len(one.get("final", {}).get("compact_json", "")),
    }
    out = {"ts": time.strftime("%Y-%m-%d %H:%M:%S"), "base": BASE,
           "pages": pages_out, "flow": steps_out, "oneshot_rest": one_out}
    json.dump(out, open(DATA, "w"), ensure_ascii=False, indent=2)
    print("saved", DATA)


def mcp_session(bin_path, protocol, extra_env=None):
    env = dict(os.environ)
    env["BF_CONFIG_DIR"] = CONFIG_DIR
    env["BF_PORT"] = os.environ.get("SB_PORT", "18780")
    if extra_env:
        env.update(extra_env)
    proc = subprocess.Popen([bin_path, "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, text=True, env=env)
    nxt = [0]

    def call(method, params=None):
        nxt[0] += 1
        proc.stdin.write(json.dumps({"jsonrpc": "2.0", "id": nxt[0], "method": method,
                                     "params": params or {}}, ensure_ascii=False) + "\n")
        proc.stdin.flush()
        return json.loads(proc.stdout.readline())

    init = call("initialize", {"protocolVersion": protocol, "capabilities": {},
                               "clientInfo": {"name": "bench", "version": "1"}})
    negotiated = init.get("result", {}).get("protocolVersion")
    return proc, call, negotiated


def close_proc(proc):
    try:
        proc.stdin.close()
        proc.wait(timeout=8)
    except Exception:
        proc.kill()


def run_mcp():
    ts = int(time.time())
    out = {}

    # ---- 旧协议 2024-11-05：纯文本 content（与历史版本客户端一致）----
    proc, call, ver = mcp_session(BIN, "2024-11-05")
    print("== 3. MCP 旧协议", ver, "browse_run_task（8 步流程，单次调用）==")
    res = call("tools/call", {"name": "browse_run_task",
                              "arguments": {"task": "browse 4 github pages", "steps": FLOW,
                                            "session_id": "bench-mcp-old-%d" % ts}})
    result = res.get("result", {})
    content = result.get("content", [])
    text = content[0]["text"] if content else ""
    old_run = {"is_error": result.get("isError"), "chars": len(text), **tok(text),
               "has_structured": "structuredContent" in result,
               "raw_payload": tok(result),
               "head": text[:400]}
    print("  isError=%s chars=%d o200k=%d cl100k=%d structured=%s" % (
        old_run["is_error"], old_run["chars"], old_run["o200k"], old_run["cl100k"], old_run["has_structured"]))

    goal = "打开 https://github.com/microsoft/playwright 并读取内容"
    res2 = call("tools/call", {"name": "browse_goal",
                               "arguments": {"goal": goal, "session_id": "bench-mcp-old-goal-%d" % ts}})
    r2 = res2.get("result", {})
    t2 = r2.get("content", [{}])[0].get("text", "")
    old_goal = {"goal": goal, "goal_tokens": tok(goal), "is_error": r2.get("isError"),
                "chars": len(t2), **tok(t2),
                "raw_payload": tok(r2), "head": t2[:400]}
    print("  goal: isError=%s chars=%d o200k=%d" % (old_goal["is_error"], old_goal["chars"], old_goal["o200k"]))
    close_proc(proc)
    out["legacy"] = {"protocol": ver, "run_task": old_run, "goal": old_goal}

    # ---- 新协议 2025-06-18：带 structuredContent（当前版本会同时返回 content + structuredContent）----
    proc, call, ver = mcp_session(BIN, "2025-06-18")
    print("== 4. MCP 新协议", ver, "browse_run_task（structuredContent 开销）==")
    res = call("tools/call", {"name": "browse_run_task",
                              "arguments": {"task": "browse 4 github pages", "steps": FLOW,
                                            "session_id": "bench-mcp-new-%d" % ts}})
    result = res.get("result", {})
    content = result.get("content", [])
    text = content[0]["text"] if content else ""
    structured = result.get("structuredContent")
    new_run = {"is_error": result.get("isError"), "chars": len(text), **tok(text),
               "has_structured": structured is not None,
               "structured": tok(structured) if structured is not None else None,
               "raw_payload": tok(result),
               "head": text[:200]}
    print("  isError=%s text=%d structured=%s raw=%d" % (
        new_run["is_error"], new_run["o200k"],
        new_run["structured"]["o200k"] if new_run["structured"] else 0,
        new_run["raw_payload"]["o200k"]))

    res2 = call("tools/call", {"name": "browse_goal",
                               "arguments": {"goal": goal, "session_id": "bench-mcp-new-goal-%d" % ts}})
    r2 = res2.get("result", {})
    t2 = r2.get("content", [{}])[0].get("text", "")
    st2 = r2.get("structuredContent")
    new_goal = {"goal": goal, "is_error": r2.get("isError"), "chars": len(t2), **tok(t2),
                "has_structured": st2 is not None,
                "structured": tok(st2) if st2 is not None else None,
                "raw_payload": tok(r2)}
    print("  goal: isError=%s text=%d structured=%s raw=%d" % (
        new_goal["is_error"], new_goal["o200k"],
        new_goal["structured"]["o200k"] if new_goal["structured"] else 0,
        new_goal["raw_payload"]["o200k"]))
    close_proc(proc)
    out["modern"] = {"protocol": ver, "run_task": new_run, "goal": new_goal}

    # ---- 优化前等价行为：BF_MCP_DUAL=1 + verbose=true（完整文本 + 完整轨迹结构化，双份）----
    proc, call, ver = mcp_session(BIN, "2025-06-18", {"BF_MCP_DUAL": "1"})
    print("== 5. 优化前等价（双份输出 + 完整轨迹）==")
    res = call("tools/call", {"name": "browse_run_task",
                              "arguments": {"task": "browse 4 github pages", "steps": FLOW,
                                            "session_id": "bench-mcp-dual-%d" % ts, "verbose": True}})
    result = res.get("result", {})
    text = result.get("content", [{}])[0].get("text", "")
    sc = result.get("structuredContent")
    dual_run = {"is_error": result.get("isError"), "chars": len(text), **tok(text),
                "structured": tok(sc) if sc is not None else None,
                "raw_payload": tok(result), "head": text[:200]}
    print("  run_task: text=%d structured=%s raw=%d" % (
        dual_run["o200k"], dual_run["structured"]["o200k"] if dual_run["structured"] else 0,
        dual_run["raw_payload"]["o200k"]))
    res2 = call("tools/call", {"name": "browse_goal",
                               "arguments": {"goal": goal, "session_id": "bench-mcp-dual-goal-%d" % ts, "verbose": True}})
    r2 = res2.get("result", {})
    t2 = r2.get("content", [{}])[0].get("text", "")
    st2 = r2.get("structuredContent")
    dual_goal = {"goal": goal, "is_error": r2.get("isError"), "chars": len(t2), **tok(t2),
                 "structured": tok(st2) if st2 is not None else None,
                 "raw_payload": tok(r2)}
    print("  goal: text=%d structured=%s raw=%d" % (
        dual_goal["o200k"], dual_goal["structured"]["o200k"] if dual_goal["structured"] else 0,
        dual_goal["raw_payload"]["o200k"]))
    close_proc(proc)
    out["dual"] = {"protocol": ver, "run_task": dual_run, "goal": dual_goal}

    json.dump(out, open(MCP_DATA, "w"), ensure_ascii=False, indent=2)
    print("saved", MCP_DATA)


def pct(base, v):
    if base == 0:
        return "0%"
    return "%.2f%%" % ((base - v) * 100.0 / base)


def rel(base, v):
    """以 base 为参照描述 v：更少写省，更多写多，持平。"""
    if base == 0:
        return "—"
    if v == base:
        return "持平"
    if v < base:
        return "省 %.1f%%" % ((base - v) * 100.0 / base)
    return "多 %.1f%%" % ((v - base) * 100.0 / base)


def run_report():
    d = json.load(open(DATA))
    m = json.load(open(MCP_DATA))
    L = []
    A = L.append
    A("# sight-browse 当前版本 Token 消耗实验（使用本工具 vs 不使用）\n")
    A("采集时间：%s；实例：%s（隔离配置目录 `/tmp/sb-bench-v8`，真实有头 Chromium，页面为 JS 渲染后的 DOM）。\n" % (d["ts"], d.get("base", BASE)))
    A("**口径**：只统计工具/页面返回给模型的可见负载，不含系统提示词、工具声明与历史消息。")
    A("文本 token 用 `tiktoken` 的 `o200k_base` / `cl100k_base` 实测；截图 token 用 OpenAI high-detail（85+170×tiles）与 Claude（ceil(w×h/750)）公式折算。")
    A("精简快照采用无键数组编码（`{\"u\":url,\"f\":\"i,r,n,p,t,v,c\",\"e\":[[...],...]}`，信息与对象数组完全一致，单页约省 28% token；`BF_SNAPSHOT_FORMAT=object` 可回退旧对象格式）。")
    A("交互单步 `browse_navigate` / `browse_click` / `browse_input` 默认只回相对上次观察的元素级增量（带 ref；换页/首次/失败/增量更大或 `full:true` 时回完整快照），`browse_run_task` / `browse_goal` 仍只回一次完整最终快照。\n")

    pages = d["pages"]
    A("## 1. 单页观察：不用本工具 vs 使用本工具\n")
    A("| 页面 | 整页 HTML（不用） | 可见文本（不用） | 截图 GPT 折算（不用） | 截图 Claude 折算（不用） | 精简快照（使用） | 快照 vs HTML | 快照 vs 截图GPT | 快照 vs 截图Claude |")
    A("|---|---:|---:|---:|---:|---:|---:|---:|---:|")
    for p in pages:
        A("| %s | %d | %d | %d | %d | %d | %s | %s | %s |" % (
            p["name"], p["html"]["o200k"], p["inner_text"]["o200k"],
            p["screenshot"]["openai_vision_tokens"], p["screenshot"]["claude_vision_tokens"],
            p["compact_snapshot"]["o200k"],
            rel(p["html"]["o200k"], p["compact_snapshot"]["o200k"]),
            rel(p["screenshot"]["openai_vision_tokens"], p["compact_snapshot"]["o200k"]),
            rel(p["screenshot"]["claude_vision_tokens"], p["compact_snapshot"]["o200k"])))
    A("")

    flow = d["flow"]
    sum_html = sum(s["html"]["o200k"] for s in flow)
    sum_text = sum(s["inner_text"]["o200k"] for s in flow)
    sum_shot_o = sum(s["screenshot"]["openai_vision_tokens"] for s in flow)
    sum_shot_c = sum(s["screenshot"]["claude_vision_tokens"] for s in flow)
    sum_full = sum(s["snapshot_full"]["o200k"] for s in flow)
    sum_delta = sum(s["snapshot_delta"]["o200k"] for s in flow)
    run_old = m["legacy"]["run_task"]["o200k"]
    goal_old = m["legacy"]["goal"]["o200k"]
    mr = m.get("modern", {})
    run_new = mr["run_task"]["raw_payload"]["o200k"]
    goal_new = mr["goal"]["raw_payload"]["o200k"]

    A("## 2. 8 步四页面流程（navigate / wait 交替，每轮都需要观察）\n")
    A("| 轮次 | 动作 | 页面 | 整页 HTML（不用） | 截图 GPT | 截图 Claude | 完整快照（使用） | 增量结果（使用） |")
    A("|---:|---|---|---:|---:|---:|---:|---:|")
    for s in flow:
        A("| %d | %s | %s | %d | %d | %d | %d | %d |" % (
            s["index"], s["action"], s["url"].replace("https://", "")[:38],
            s["html"]["o200k"], s["screenshot"]["openai_vision_tokens"],
            s["screenshot"]["claude_vision_tokens"],
            s["snapshot_full"]["o200k"], s["snapshot_delta"]["o200k"]))
    A("| **合计** | | | **%d** | **%d** | **%d** | **%d** | **%d** |" % (
        sum_html, sum_shot_o, sum_shot_c, sum_full, sum_delta))
    A("")
    A("| 方案（整个 8 步流程的总 token） | o200k | 相对整页 HTML | 相对截图(GPT) | 相对截图(Claude) |")
    A("|---|---:|---:|---:|---:|")
    rows = [
        ("不使用：每轮整页 HTML", sum_html),
        ("不使用：每轮可见文本", sum_text),
        ("不使用：每轮截图（GPT 公式）", sum_shot_o),
        ("不使用：每轮截图（Claude 公式）", sum_shot_c),
        ("使用：每轮完整精简快照", sum_full),
        ("使用：每轮默认增量结果", sum_delta),
        ("使用：MCP browse_run_task 单次整任务（旧协议文本）", run_old),
        ("使用：MCP browse_goal 单次（旧协议文本）", goal_old),
        ("使用：MCP browse_run_task 单次整任务（新协议单份结构化）", run_new),
        ("使用：MCP browse_goal 单次（新协议单份结构化）", goal_new),
    ]
    for name, v in rows:
        A("| %s | %d | %s | %s | %s |" % (name, v, rel(sum_html, v), rel(sum_shot_o, v), rel(sum_shot_c, v)))
    A("")

    oldr = m["legacy"]["run_task"]
    oldg = m["legacy"]["goal"]
    dual = m.get("dual", {})
    dr = dual.get("run_task", {})
    dg = dual.get("goal", {})
    def _tok(dct, *keys):
        cur = dct
        for k in keys:
            if not isinstance(cur, dict):
                return 0
            cur = cur.get(k, {})
        return cur.get("o200k", 0) if isinstance(cur, dict) else 0
    A("## 3. MCP 协议差异：旧协议纯文本 vs 新协议单份 structuredContent\n")
    A("同一任务分别用 `protocolVersion=2024-11-05`（只返回 text content）、优化前双份输出（`BF_MCP_DUAL=1` + `verbose=true`，等价旧实现：完整文本 + 完整轨迹结构化）与 `2025-06-18` 默认输出（content 仅一行摘要 + structuredContent 完整数据）调用：\n")
    A("| 调用 | 旧协议 text (o200k) | 新协议 content 摘要 | 新协议 structuredContent | 优化后完整响应 | 优化前等价完整响应（双份+完整轨迹） |")
    A("|---|---:|---:|---:|---:|---:|")
    A("| browse_run_task（8 步） | %d | %d | %d | %d | %d |" % (
        oldr["o200k"], mr["run_task"]["o200k"],
        _tok(mr["run_task"], "structured"), mr["run_task"]["raw_payload"]["o200k"],
        _tok(dr, "raw_payload")))
    A("| browse_goal（一句话） | %d | %d | %d | %d | %d |" % (
        oldg["o200k"], mr["goal"]["o200k"],
        _tok(mr["goal"], "structured"), mr["goal"]["raw_payload"]["o200k"],
        _tok(dg, "raw_payload")))
    A("")
    A("> 说明：优化后新协议（2025-06-18+）不再把整段文本与结构化结果同时塞给模型——`content` 只保留一行摘要（约 20–30 tok，图片块除外），完整快照只在 `structuredContent` 中出现一次；步骤轨迹默认只留 action/ok/target（失败步骤额外保留 error/detail），传 `verbose:true` 可返回 detail/耗时/重试。旧协议（2024-11-05）客户端仍收到完整纯文本，行为不变；仅读 `content` 的新协议客户端可设 `BF_MCP_DUAL=1` 恢复双份输出。表中 token 均按 JSON-RPC 线上紧凑 JSON 统计。\n")

    one = d["oneshot_rest"]
    A("## 4. REST 一次性任务（8 步）\n")
    A("- 成功：%s；耗时：%d ms；最终精简结构 %d tok（%d 字符）；trace %d tok。\n" % (
        one["success"], one["elapsed_ms"], one["final_compact"]["o200k"], one["chars"], one["trace"]["o200k"]))

    A("## 5. 结论\n")
    A("1. **使用本工具明显更省**：8 步流程 `browse_run_task` 单次调用 %d tok，相比每轮整页 HTML（%d）%s，相比每轮 Claude 截图折算（%d）%s，相比每轮 GPT 截图折算（%d）%s。" % (
        run_old, sum_html, rel(sum_html, run_old), sum_shot_c, rel(sum_shot_c, run_old), sum_shot_o, rel(sum_shot_o, run_old)))
    A("2. **不使用本工具的最便宜文本基线是可见文本（%d tok）**，但它没有元素角色/引用，无法据此点击或填写；使用本工具的默认增量结果 %d tok（比可见文本%s、比整页 HTML %s），完整快照 %d tok（比可见文本%s，因为保留了可交互元素 id/角色/名称）；单次 `browse_run_task` %d tok 比可见文本也%s。" % (
        sum_text, sum_delta, rel(sum_text, sum_delta), rel(sum_html, sum_delta),
        sum_full, rel(sum_text, sum_full), run_old, rel(sum_text, run_old)))
    A("3. **纯视觉（截图）在 GPT 折算下确实很便宜**：单页 1200×1279 截图 ≈ %d img-tok，8 轮累计 GPT %d / Claude %d；GPT 口径下累计截图约为默认增量结果的 %.2f 倍（更便宜），Claude 口径下则是默认增量结果的 %.2f 倍（更贵）。但截图只有像素，不能给出元素引用/角色与可定位结构；适合视觉确认，不适合作为唯一观察手段。" % (
        flow[0]["screenshot"]["openai_vision_tokens"], sum_shot_o, sum_shot_c,
        sum_shot_o / max(1, sum_delta), sum_shot_c / max(1, sum_delta)))
    prev_run = _tok(dr, "raw_payload") or mr["run_task"]["raw_payload"]["o200k"]
    prev_goal = _tok(dg, "raw_payload") or mr["goal"]["raw_payload"]["o200k"]
    A("4. **新协议优化后不再翻倍（双份负载消除）**：客户端协商 2025-06-18 时，`content` 只给约 20–30 tok 的摘要，完整数据仅在 `structuredContent` 中出现一次，步骤轨迹默认精简。`browse_run_task` 完整响应从优化前等价实现的 %d tok 降至 %d tok（%s，与旧协议纯文本 %d tok 基本持平）；`browse_goal` 从 %d 降至 %d（%s）。如需完整轨迹可传 `verbose:true`；仅读 content 的客户端可设 `BF_MCP_DUAL=1` 回退旧双份行为。" % (
        prev_run, mr["run_task"]["raw_payload"]["o200k"], rel(prev_run, mr["run_task"]["raw_payload"]["o200k"]),
        oldr["o200k"], prev_goal, mr["goal"]["raw_payload"]["o200k"],
        rel(prev_goal, mr["goal"]["raw_payload"]["o200k"])))
    A("")
    A("## 复现\n")
    A("```bash\nBF_ALLOW_EVALUATE=1 BF_CONFIG_DIR=/tmp/sb-bench-v8 BF_PORT=18780 /tmp/sb-v8 desktop &\nBF_CONFIG_DIR=/tmp/sb-bench-v8 /tmp/sb-v8 allow github.com example.com\nSB_CONFIG_DIR=/tmp/sb-bench-v8 SB_BIN=/tmp/sb-v8 python3 experiments/token-bench-v2/run.py data\nSB_CONFIG_DIR=/tmp/sb-bench-v8 SB_BIN=/tmp/sb-v8 python3 experiments/token-bench-v2/run.py mcp\npython3 experiments/token-bench-v2/run.py report\n```\n")
    open(REPORT, "w").write("\n".join(L))
    print("saved", REPORT)


if __name__ == "__main__":
    mode = sys.argv[1] if len(sys.argv) > 1 else ""
    if mode == "data":
        run_data()
    elif mode == "mcp":
        run_mcp()
    elif mode == "report":
        run_report()
    else:
        print(__doc__)
