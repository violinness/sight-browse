#!/usr/bin/env python3
"""
sight-browse token 节省实验。

严谨性说明：
- 文本 token 用 tiktoken 真实分词统计（o200k_base / cl100k_base）；
- 图片 token 按厂商公式折算：OpenAI high-detail（85 + 170* tiles，缩放到 <=2048 且短边 <=768）、
  Claude（ceil(w*h/750)）；
- 所有页面数据来自真实运行的 Edge 内核（sight-browse 本地服务），页面为 JS 渲染后的 DOM；
- 统计的是工具返回给模型的可见负载，不含各家系统提示词（两种方案都不含，口径一致）。

用法：
  python3 run.py data          # 通过本地 REST 采集页面数据（需桌面实例运行且 BF_ALLOW_EVALUATE=1）
  python3 run.py mcp           # 用 MCP stdio 采集 browse_run_task / browse_goal 的实际返回文本
  python3 run.py report        # 汇总 data.json + mcp.json -> report.md 与终端表格
"""
import base64
import json
import math
import os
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

TOKEN_FILE = os.path.expanduser("~/.sight-browse/token")
BASE = "http://127.0.0.1:18764"


def tok(text):
    if not text:
        return 0
    return {"o200k": len(ENC_O.encode(text)), "cl100k": len(ENC_C.encode(text))}


def openai_vision_tokens(w, h):
    """GPT-4o / 4.1 high-detail image token formula."""
    scale = min(1.0, 2048.0 / max(w, h), 768.0 / min(w, h))
    sw, sh = max(1, int(round(w * scale))), max(1, int(round(h * scale)))
    tiles = math.ceil(sw / 512.0) * math.ceil(sh / 512.0)
    return 85 + 170 * tiles


def claude_vision_tokens(w, h):
    return math.ceil(w * h / 750.0)


def req(path, data=None, timeout=180):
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


def task(steps, sid="bench"):
    return req("/api/task", {"task": "bench", "session_id": sid, "steps": steps,
                              "options": {"compact_dom": True}})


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
        print("  %-22s HTML %6d tok | 文本 %5d tok | 精简 %5d tok | 截图 %d×%d ~%d(GPT)/%d(Claude) img-tok" % (
            name, m["html"]["o200k"], m["inner_text"]["o200k"], m["compact_snapshot"]["o200k"],
            m["screenshot"]["width"], m["screenshot"]["height"],
            m["screenshot"]["openai_vision_tokens"], m["screenshot"]["claude_vision_tokens"]))

    print("== 2. 8 步四页面流程（逐步采集）==")
    flow_sid = "bench-flow-%d" % ts
    steps_out = []
    prev_html = None
    for i, step in enumerate(FLOW):
        r = task([step], sid=flow_sid)
        if not r.get("success"):
            raise RuntimeError("flow step %d failed: %s" % (i, r.get("trace")))
        cur_url = r["final"]["url"]
        step_rec = {"index": i, "action": step["action"], "target": step.get("target", ""),
                    "url": cur_url}
        # 截图（每轮观察）
        shot = screenshot_meta(flow_sid)
        step_rec["screenshot"] = shot
        # 整页 HTML / 可见文本（每轮观察）
        html = evaluate("document.documentElement.outerHTML") or ""
        inner = evaluate("document.body ? document.body.innerText : ''") or ""
        if not isinstance(html, str):
            html = str(html)
        if not isinstance(inner, str):
            inner = str(inner)
        step_rec["html"] = dict(chars=len(html), **tok(html))
        step_rec["inner_text"] = dict(chars=len(inner), **tok(inner))
        # 我们：完整精简快照（MCP browse_snapshot 文本 = 前缀 + compact）
        snap = req("/api/snapshot?session_id=" + urllib.parse.quote(flow_sid))
        compact = snap.get("snapshot", "") if snap.get("ok") else ""
        full_text = "页面: %s\n精简结构:\n%s" % (snap.get("url", ""), compact)
        step_rec["snapshot_full"] = dict(chars=len(full_text), **tok(full_text))
        # 我们：增量快照（MCP browse_snapshot delta=true 文本）
        dlt = req("/api/snapshot?session_id=" + urllib.parse.quote(flow_sid) + "&delta=1")
        dtext = dlt.get("text", "") if dlt.get("ok") else ""
        step_rec["snapshot_delta"] = dict(chars=len(dtext), **tok(dtext))
        steps_out.append(step_rec)
        print("  step%d %-8s -> %-45s 截图~%d img-tok | HTML %6d tok | full %5d tok | delta %4d tok" % (
            i, step["action"], cur_url[:45], shot["openai_vision_tokens"],
            step_rec["html"]["o200k"], step_rec["snapshot_full"]["o200k"],
            step_rec["snapshot_delta"]["o200k"]))

    # 完整 8 步一次性任务（REST 结果里的最终精简 + trace，作为单次任务负载的近似；精确 MCP 文本见 mcp.json）
    one = task(FLOW, sid="bench-oneshot-%d" % ts)
    one_out = {
        "success": one.get("success"),
        "final_compact": tok(one.get("final", {}).get("compact_json", "")),
        "trace": tok(json.dumps(one.get("trace", []), ensure_ascii=False)),
        "elapsed_ms": one.get("metrics", {}).get("elapsed_ms", 0),
        "chars": len(one.get("final", {}).get("compact_json", "")),
    }

    out = {"ts": time.strftime("%Y-%m-%d %H:%M:%S"), "pages": pages_out,
           "flow": steps_out, "oneshot_rest": one_out}
    json.dump(out, open(DATA, "w"), ensure_ascii=False, indent=2)
    print("saved", DATA)


def run_mcp():
    import subprocess
    sid = "bench-mcp-%d" % int(time.time())
    proc = subprocess.Popen(["/tmp/sight-browse-131", "mcp"], stdin=subprocess.PIPE,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    nxt = [0]

    def call(method, params=None):
        nxt[0] += 1
        proc.stdin.write(json.dumps({"jsonrpc": "2.0", "id": nxt[0], "method": method,
                                     "params": params or {}}, ensure_ascii=False) + "\n")
        proc.stdin.flush()
        return json.loads(proc.stdout.readline())

    call("initialize", {})
    print("== 3. MCP browse_run_task（8 步流程，单次调用）==")
    res = call("tools/call", {"name": "browse_run_task",
                              "arguments": {"task": "browse 4 github pages", "steps": FLOW,
                                            "session_id": sid}})
    content = res.get("result", {}).get("content", [])
    text = content[0]["text"] if content else ""
    run_out = {"is_error": res.get("result", {}).get("isError"), "chars": len(text), **tok(text),
               "head": text[:400]}
    print("  isError=%s chars=%d o200k=%d cl100k=%d" % (
        run_out["is_error"], run_out["chars"], run_out["o200k"], run_out["cl100k"]))

    print("== 4. MCP browse_goal（一句话目标，单次调用）==")
    goal = "打开 https://github.com/microsoft/playwright 并读取内容"
    res2 = call("tools/call", {"name": "browse_goal",
                               "arguments": {"goal": goal, "session_id": sid + "-goal"}})
    text2 = res2.get("result", {}).get("content", [{}])[0].get("text", "")
    goal_out = {"goal": goal, "goal_tokens": tok(goal),
                "is_error": res2.get("result", {}).get("isError"),
                "chars": len(text2), **tok(text2), "head": text2[:400]}
    print("  isError=%s chars=%d o200k=%d cl100k=%d" % (
        goal_out["is_error"], goal_out["chars"], goal_out["o200k"], goal_out["cl100k"]))

    try:
        proc.stdin.close()
        proc.wait(timeout=8)
    except Exception:
        proc.kill()
    json.dump({"run_task": run_out, "goal": goal_out}, open(MCP_DATA, "w"),
              ensure_ascii=False, indent=2)
    print("saved", MCP_DATA)


if __name__ == "__main__":
    mode = sys.argv[1] if len(sys.argv) > 1 else ""
    if mode == "data":
        run_data()
    elif mode == "mcp":
        run_mcp()
    else:
        print(__doc__)
