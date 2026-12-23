#!/usr/bin/env python3
"""
sight-browse Skill 桥接脚本。

封装对本地 sight-browse 二进制的调用，让 agent 无需了解 MCP 协议细节。
用法：
  sight.py find                          # 探测 sight-browse 二进制位置
  sight.py goal '<自然语言目标>' [session] # 一句话目标，引擎自动翻译执行（最省 token，推荐）
  sight.py run '<task-json>'             # 执行一个批量任务（需自己写 steps）
  sight.py run-file <json文件>            # 从文件读任务
  sight.py navigate <url> [session]      # 打开页面并返回精简结构
  sight.py snapshot [session]            # 当前页面精简结构
  sight.py snapshot [session] --delta    # 增量快照：只返回相对上次的变化（最省 token）
  sight.py screenshot [输出路径] [--full] [--selector CSS]  # 内置页面截图（不依赖桌面截屏）
  sight.py click <语义目标> [session]     # 点击
  sight.py input <目标> <值> [session]    # 输入
  sight.py tabs                          # 列出所有标签页
  sight.py tabs-read                     # 一次读取所有标签页精简内容（对标 @chrome）
  sight.py tab-open <url>                # 新开标签页
  sight.py tab-select <index>            # 切换标签页
  sight.py tab-close <index>             # 关闭标签页
  sight.py tab-group <组名>              # 逻辑分组当前标签页
  sight.py download <按钮名> [目录]       # 点击触发下载并保存到本机
  sight.py upload <输入框名> <本地文件> [selector]  # 上传；可选 CSS selector 精确定位上传框
  sight.py login-status                  # 查询登录态
  sight.py trust-status                  # 查询信任与合规策略（只读）
  sight.py setup                          # 配置 MCP 客户端

所有命令输出 JSON 到 stdout（便于 agent 解析）。
"""

import json
import os
import shutil
import subprocess
import sys
import threading
import urllib.error
import urllib.parse
import urllib.request

CONFIG_PATH = os.path.expanduser("~/.sight-browse/config.json")

IS_WINDOWS = os.name == "nt"
CREATE_NO_WINDOW = 0x08000000
CREATE_NEW_PROCESS_GROUP = 0x00000200


def _spawn_kwargs(new_group=False):
    """启动子进程的额外参数：Windows 上禁止弹出 console 窗口，保持无感。"""
    if not IS_WINDOWS:
        return {"start_new_session": True} if new_group else {}
    flags = CREATE_NO_WINDOW
    if new_group:
        flags |= CREATE_NEW_PROCESS_GROUP
    return {"creationflags": flags}


def _configured_port():
    """读取软件与 Skill 共用的端口配置，默认 18764（刻意避开 8080）。"""
    try:
        with open(CONFIG_PATH, encoding="utf-8") as f:
            port = int(json.load(f).get("port", 0))
            if 1024 <= port <= 65535:
                return port
    except Exception:
        pass
    return 18764


def serve_url():
    """常驻服务地址：环境变量 > 配置文件 > 默认端口。"""
    env = os.environ.get("SIGHT_BROWSE_URL") or os.environ.get("BROWSEFORGE_URL")
    if env:
        return env.rstrip("/")
    return "http://127.0.0.1:%d" % _configured_port()


SERVE_URL = serve_url()

TOKEN_PATH = os.path.expanduser("~/.sight-browse/token")


def auth_headers():
    """本地 REST 令牌：从软件自动生成的 token 文件读取，随请求发送。"""
    tok = os.environ.get("BF_TOKEN", "")
    if not tok:
        try:
            with open(TOKEN_PATH, encoding="utf-8") as f:
                tok = f.read().strip()
        except Exception:
            pass
    return {"Authorization": "Bearer " + tok} if tok else {}


# 二进制查找顺序：环境变量 → PATH → 常见安装位置
COMMON_PATHS = [
    os.path.expanduser("~/.local/bin/sight-browse"),
    "/usr/local/bin/sight-browse",
    os.path.expanduser("~/sight-browse/sight-browse"),
    os.path.join(os.environ.get("LOCALAPPDATA", ""), "Programs", "sight-browse", "sight-browse.exe"),
    os.path.join(os.environ.get("LOCALAPPDATA", ""), "sight-browse", "sight-browse.exe"),
]


def find_binary():
    """返回 sight-browse 二进制绝对路径，找不到返回 None。"""
    env = os.environ.get("SIGHT_BROWSE_BIN") or os.environ.get("BROWSEFORGE_BIN")
    if env and os.path.isfile(env):
        return env
    found = shutil.which("sight-browse")
    if found:
        return os.path.abspath(found)
    for p in COMMON_PATHS:
        if p and os.path.isfile(p):
            return os.path.abspath(p)
    return None


class MCPClient:
    """轻量 MCP stdio 客户端：启动 sight-browse mcp，发 JSON-RPC。"""

    def __init__(self, binary, env_extra=None):
        env = os.environ.copy()
        if env_extra:
            env.update(env_extra)
        self.proc = subprocess.Popen(
            [binary, "mcp"],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
            text=True, env=env, bufsize=1, **_spawn_kwargs(),
        )
        self.req_id = 0

    def call(self, method, params=None, timeout=1800):
        self.req_id += 1
        req = {"jsonrpc": "2.0", "id": self.req_id, "method": method}
        if params is not None:
            req["params"] = params
        self.proc.stdin.write(json.dumps(req, ensure_ascii=False) + "\n")
        self.proc.stdin.flush()
        # 看门狗：子进程卡死时杀掉它，避免 readline 永久阻塞。
        watchdog = threading.Timer(timeout, self.proc.kill)
        watchdog.daemon = True
        watchdog.start()
        try:
            while True:
                line = self.proc.stdout.readline()
                if not line:
                    raise RuntimeError("sight-browse 无响应（可能未运行 init）")
                try:
                    resp = json.loads(line)
                except json.JSONDecodeError:
                    continue
                if resp.get("id") == self.req_id:
                    return resp
        finally:
            watchdog.cancel()

    def tool(self, name, arguments):
        resp = self.call("tools/call", {"name": name, "arguments": arguments})
        if "error" in resp:
            return {"ok": False, "error": resp["error"]}
        content = resp.get("result", {}).get("content", [])
        text = content[0].get("text", "") if content else ""
        is_err = resp.get("result", {}).get("isError", False)
        return {"ok": not is_err, "text": text}

    def close(self):
        try:
            self.proc.terminate()
            self.proc.wait(timeout=3)
        except Exception:
            try:
                self.proc.kill()
            except Exception:
                pass


def serve_alive():
    """检测常驻 serve 是否在运行。"""
    try:
        req = urllib.request.Request(SERVE_URL + "/api/health", headers=auth_headers())
        with urllib.request.urlopen(req, timeout=2) as r:
            return r.status == 200
    except Exception:
        return False


def rest_task(task):
    """通过常驻 serve 执行任务（会话状态在 serve 进程内保持）。"""
    req = urllib.request.Request(
        SERVE_URL + "/api/task",
        data=json.dumps(task, ensure_ascii=False).encode("utf-8"),
        headers=dict({"Content-Type": "application/json"}, **auth_headers()), method="POST")
    # 浏览器任务可能跑很久（页面加载、人工审批），超时给足 30 分钟。
    with urllib.request.urlopen(req, timeout=1800) as r:
        return json.loads(r.read().decode("utf-8"))


def rest_snapshot(session, delta=False):
    qs = urllib.parse.urlencode({"session_id": session, "delta": "1" if delta else "0"})
    req = urllib.request.Request(SERVE_URL + "/api/snapshot?" + qs, headers=auth_headers())
    with urllib.request.urlopen(req, timeout=30) as r:
        return json.loads(r.read().decode("utf-8"))


def rest_screenshot(params):
    """调用软件内置截图接口（浏览器内核直接取图，窗口不在前台也能拍）。"""
    qs = urllib.parse.urlencode(params)
    req = urllib.request.Request(SERVE_URL + "/api/screenshot?" + qs, headers=auth_headers())
    with urllib.request.urlopen(req, timeout=90) as r:
        return json.loads(r.read().decode("utf-8"))


def ensure_serve(binary):
    """若 serve 未运行，后台启动它（单步交互需要常驻进程保持会话）。"""
    if serve_alive():
        return True
    try:
        subprocess.Popen([binary, "serve"],
                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                         **_spawn_kwargs(new_group=True))
        import time
        for _ in range(20):
            time.sleep(0.5)
            if serve_alive():
                return True
    except Exception:
        pass
    return False


def out(obj):
    print(json.dumps(obj, ensure_ascii=False, indent=2))


def main():
    argv = sys.argv[1:]
    if not argv:
        out({"ok": False, "error": "缺少命令。运行 sight.py --help 查看用法。"})
        return

    cmd = argv[0]
    binary = find_binary()

    # find 命令不依赖二进制运行
    if cmd == "find":
        out({"ok": binary is not None, "binary": binary})
        return

    if cmd == "setup":
        if not binary:
            out({"ok": False, "error": "未找到 sight-browse，请先安装软件并运行 sight-browse init"})
            return
        r = subprocess.run([binary, "setup"], capture_output=True, text=True, **_spawn_kwargs())
        out({"ok": r.returncode == 0, "output": r.stdout + r.stderr})
        return

    if not binary:
        out({"ok": False, "error": "未找到 sight-browse 二进制。请先安装软件并运行 sight-browse init。设置 SIGHT_BROWSE_BIN 可指定路径。"})
        return

    if cmd == "screenshot":
        if not ensure_serve(binary):
            out({"ok": False, "error": "无法启动 sight-browse serve"})
            return
        rest_args = list(argv[1:])
        out_path = ""
        params = {}
        i = 0
        while i < len(rest_args):
            a = rest_args[i]
            if a in ("--full", "--full-page"):
                params["full_page"] = "1"
            elif a == "--mark":
                params["mark"] = "1"
            elif a in ("--selector", "--format") and i + 1 < len(rest_args):
                params[a.lstrip("-")] = rest_args[i + 1]
                i += 1
            elif not a.startswith("-") and not out_path:
                out_path = a
            i += 1
        try:
            res = rest_screenshot(params)
        except Exception as e:
            out({"ok": False, "error": str(e)})
            return
        if not res.get("ok"):
            out({"ok": False, "error": res.get("error", "截图失败")})
            return
        import base64
        import tempfile
        if not out_path:
            ext = ".jpg" if res.get("mime") == "image/jpeg" else ".png"
            out_path = os.path.join(tempfile.gettempdir(), "sight-browse-screenshot" + ext)
        try:
            with open(out_path, "wb") as f:
                f.write(base64.b64decode(res.get("image_base64", "")))
        except Exception as e:
            out({"ok": False, "error": "保存截图失败: %s" % e})
            return
        out({"ok": True, "path": os.path.abspath(out_path), "url": res.get("url", ""),
             "title": res.get("title", ""), "width": res.get("width", 0),
             "height": res.get("height", 0), "mime": res.get("mime", "")})
        return

    # 单步交互命令走常驻 serve 的 REST（会话状态跨命令保持）
    tab_cmds = ("tabs", "tabs-read", "tab-open", "tab-select", "tab-close", "tab-group",
                "download", "upload")
    if cmd in ("navigate", "snapshot", "click", "input") + tab_cmds:
        # 先校验参数，避免 IndexError 把 JSON 输出变成 Python traceback。
        required = {"navigate": 2, "click": 2, "input": 3, "tab-open": 2, "tab-select": 2,
                    "tab-close": 2, "tab-group": 2, "download": 2, "upload": 3}
        if cmd in required and len(argv) < required[cmd]:
            out({"ok": False, "error": "参数不足: %s 至少需要 %d 个参数" % (cmd, required[cmd] - 1)})
            return
        if not ensure_serve(binary):
            out({"ok": False, "error": "无法启动 sight-browse serve（单步交互需要它保持会话）"})
            return
        try:
            sid = argv[2] if cmd == "navigate" and len(argv) > 2 else \
                  (argv[3] if cmd == "input" and len(argv) > 3 else
                   (argv[2] if cmd == "click" and len(argv) > 2 else
                    (argv[1] if cmd == "snapshot" and len(argv) > 1 else "default")))
            if cmd == "navigate":
                res = rest_task({"task": "navigate", "session_id": sid,
                                 "steps": [{"action": "navigate", "url": argv[1]}],
                                 "options": {"compact_dom": True}})
                out({"ok": res.get("success", False), "text": "已打开: " + res.get("final", {}).get("url", "") + "\n精简结构:\n" + res.get("final", {}).get("compact_json", "")})
            elif cmd == "snapshot":
                delta = "--delta" in argv[1:]
                snap_args = [a for a in argv[1:] if not a.startswith("--")]
                sid = snap_args[0] if snap_args else "default"
                res = rest_snapshot(sid, delta=delta)
                out({"ok": res.get("ok", False), "text": (res.get("text") or res.get("snapshot") or res.get("error", ""))})
            elif cmd == "click":
                res = rest_task({"task": "click", "session_id": sid,
                                 "steps": [{"action": "click", "target": argv[1]}],
                                 "options": {"compact_dom": True}})
                out({"ok": res.get("success", False), "text": "已点击: " + argv[1] + " -> " + res.get("final", {}).get("url", "")})
            elif cmd == "input":
                res = rest_task({"task": "input", "session_id": sid,
                                 "steps": [{"action": "input", "target": argv[1], "value": argv[2]}],
                                 "options": {"compact_dom": True}})
                out({"ok": res.get("success", False), "text": "已输入: " + argv[1]})
            elif cmd in tab_cmds:
                act = {
                    "tabs": {"action": "tabs"},
                    "tabs-read": {"action": "tabs_read"},
                    "tab-open": {"action": "tab_open", "url": argv[1] if len(argv) > 1 else ""},
                    "tab-select": {"action": "tab_select", "index": int(argv[1]) if len(argv) > 1 and argv[1].lstrip('-').isdigit() else 0},
                    "tab-close": {"action": "tab_close", "index": int(argv[1]) if len(argv) > 1 and argv[1].lstrip('-').isdigit() else 0},
                    "tab-group": {"action": "tab_group", "value": argv[1] if len(argv) > 1 else ""},
                    "download": {"action": "download", "target": argv[1] if len(argv) > 1 else "",
                                 "value": argv[2] if len(argv) > 2 else ""},
                    "upload": {"action": "upload", "target": argv[1] if len(argv) > 1 else "",
                               "file": argv[2] if len(argv) > 2 else "",
                               "selector": argv[3] if len(argv) > 3 else ""},
                }[cmd]
                res = rest_task({"task": cmd, "session_id": sid, "steps": [act],
                                 "options": {"compact_dom": True}})
                ok = res.get("success", False)
                text = res.get("final", {}).get("compact_json", "")
                if not ok:
                    text += "\n" + str(res.get("error") or "")
                out({"ok": ok, "text": text})
        except Exception as e:
            out({"ok": False, "error": str(e)})
        return

    # 批量任务与状态查询走 MCP（一次性进程）
    client = MCPClient(binary)
    try:
        if cmd == "goal":
            # 一句话目标：让引擎自动翻译成步骤（最省 token）
            goal_text = argv[1] if len(argv) > 1 else ""
            sid = argv[2] if len(argv) > 2 else "default"
            if not goal_text:
                out({"ok": False, "error": "缺少目标描述。例: sight.py goal '搜索 MacBook 并列出价格'"})
                return
            r = client.tool("browse_goal", {"goal": goal_text, "session_id": sid})
        elif cmd == "run":
            task = json.loads(argv[1]) if len(argv) > 1 else {}
            r = client.tool("browse_run_task", task)
        elif cmd == "run-file":
            with open(argv[1], encoding="utf-8") as f:
                task = json.load(f)
            r = client.tool("browse_run_task", task)
        elif cmd == "login-status":
            r = client.tool("browse_login_status", {})
        elif cmd == "trust-status":
            r = client.tool("browse_trust_status", {})
        else:
            out({"ok": False, "error": "未知命令: " + cmd})
            return
        out(r)
    finally:
        client.close()


if __name__ == "__main__":
    main()
