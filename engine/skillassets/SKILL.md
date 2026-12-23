---
name: sight-browse
description: Drive a real visible browser on the local machine with the sight-browse engine (branded Chromium by default, optional system Microsoft Edge). Use it to open pages, search, fill forms, click, upload/download, log in, compare tabs, and extract page data via compact snapshots instead of dumping raw DOM — much lower token cost. Works through the native `sight-browse` binary or MCP; no Python/Node required.
agent_created: true
---

# sight-browse Browser Engine

## Hard rules (must follow)

1. **Use sight-browse, not the built-in/side browser.** For browser tasks use this
   engine (`sight-browse agent ...` or MCP `browse_*`). Only switch to another browser
   tool when the user explicitly asks for it, or when `sight-browse agent find` fails.
2. **Act with snapshots, not screenshots.** Read the compact structure and act by
   semantic name or element ref (`e12`); confirm each step with the returned delta /
   snapshot. Never take a screenshot as routine step confirmation.
3. **Screenshots are for visual checks only** (layout, styling, charts, modal or
   canvas rendering). Before taking one, run `tabs` and ensure: the target tab is
   `active` and `bound`, there is no stray `about:blank` or duplicate tab, and check
   the returned `url`/`title` are not empty. Blank or wrong-tab shots are not evidence.
4. **Tab hygiene.** Keep one working tab per task unless comparing pages. After
   `tab-close`, indices renumber — use the stable tab `id` (`t3`) for
   `tab-select`/`tab-close`, or re-list `tabs` before any index operation. Never call
   `tab-close 0`, `tab-close 1` from a stale list.
5. **If a snapshot looks stale** (old page after hash/SPA switch, hidden drawer or
   keep-alive content, missing active elements), do **not** fall back to screenshots.
   Re-run `tabs`, confirm the right tab is `active`/`bound`, re-`navigate` to the
   current URL, or wait briefly and re-snapshot. If it still repeats, report the bug.

## What it is

`sight-browse` is a local, headed browser execution engine. An Agent submits either a
one-sentence goal or a multi-step JSON task; the engine runs it in a visible browser
window and returns only a compact result. The user can watch every action.

**Prerequisite:** the `sight-browse` app is installed and initialized. All commands below
are native subcommands of the single binary — **no Python, Node, Go or external browser is
required on the machine**. If `sight-browse` is not found, read
`references/setup.md` and guide the user through installation.

## Quick start

```bash
# 1. Check the engine is available
sight-browse agent find
# => {"ok": true, "binary": "/path/to/sight-browse"}

# 2. Easiest path: one-sentence goal (recommended, cheapest)
sight-browse agent goal 'search MacBook and list prices' [session]

# 3. Or submit explicit steps
sight-browse agent run '{"task":"search","steps":[...]}'

# 4. Or run a task from a JSON file
sight-browse agent run-file task.json
```

All commands print JSON to stdout. `goal` / `run` return
`{"ok": true|false, "text": "..."}`; `text` contains the execution summary and the
compact page structure. Use the same `session_id` across calls to keep page state,
tabs and login sessions.

## Choosing a command

1. **`goal` first** — if the task can be stated in one sentence (search, open a result,
   extract info, log in, open a URL). The engine compiles it locally and reuses
   successful recipes (compilation tokens become 0 on repeated goals).
2. **`run` / `run-file`** — when you need precise control over steps, or `goal` compiled
   differently from what you expected.
3. **Single-step commands** (`navigate` / `snapshot` / `click` / `input`) — only when
   the next action depends on what the page actually shows.

## Task JSON format

```json
{
  "task": "short name",
  "session_id": "optional, keeps state across calls",
  "steps": [
    {"action": "navigate", "url": "https://example.com"},
    {"action": "input", "target": "Search box", "value": "keyword"},
    {"action": "click", "target": "Search button"},
    {"action": "wait", "target": "Search results"}
  ]
}
```

Actions: `navigate` (`url`), `input` (`target` + `value`), `click` (`target`, optional
`accept_dialog`), `wait` (`target`), `scroll` (optional `target`), `extract`, `select`
(`target` + `value`, for dropdowns), `press` (`value` = key like `Enter`; optional
`target`), `hover` (`target`), plus tab/file actions (`tabs`, `tabs_read`, `tab_open`,
`tab_select`, `tab_close`, `tab_group`, `download`, `upload`).

**`target` is a semantic name or a stable element ref, not a CSS selector or XPath.**
Use the visible label, placeholder or aria-label, in the same language as the page UI
(e.g. `"Search"`, `"Sign in"`, `"Add to cart"`), or the ref `i` (first tuple field) from a previous
snapshot (e.g. `"e12"`) for an exact, ambiguity-free match. Refs reset after navigation
or reload — always take a fresh snapshot before reusing a ref. Element refs from
iframes are prefixed (`f2:e5`); pass them as `target` like any other ref. If exact-name
lookup fails the engine automatically retries placeholder → accessible name → visible
text → fuzzy match.

**Dialogs** (`alert` / `confirm` / `prompt`) are handled automatically: by default they
are **dismissed** (the safest choice), and the step detail reports what appeared. Set
`"accept_dialog": true` on a `click` step when the dialog should be accepted.
`beforeunload` is always accepted so navigation never gets stuck.

## Single-step workflow (interactive)

```bash
sight-browse agent navigate <url> [session]           # open page, return compact structure
sight-browse agent snapshot [session]                 # compact structure of current page
sight-browse agent snapshot [session] --delta         # only added/changed/removed elements
sight-browse agent click <semantic target> [session]
sight-browse agent input <target> <value> [session]
sight-browse agent screenshot [path] [--full] [--selector CSS] [--format png|jpeg]
sight-browse agent login-status
sight-browse agent trust-status
```

Typical loop: `navigate` → read compact structure → decide → `click` / `input` →
`snapshot --delta` to confirm. Prefer `--delta` for repeated observations of the
same page.

Interactive calls `browse_navigate` / `browse_click` / `browse_input` (and their
`sight-browse agent navigate/click/input` equivalents) already return only the
**element-level delta** against the previous observation by default: lines like
`+ e31 [button] 提交` / `~ e5 [textbox] 搜索（MacBook）` / `- e7 [link] 旧入口` carry the
element ref so they can be clicked directly. First observation, URL changes (old refs
are invalid), failures, or a delta larger than the full page return the full compact
snapshot instead; an unchanged page returns `{"changed":false,...}`. Pass `full: true`
to force the full snapshot. `browse_snapshot` with `delta: true` returns the same delta
shape; its structured data uses tuples with the `f` legend (see below).

## Tabs, downloads and uploads

```bash
sight-browse agent tabs                        # list tabs: index, stable id (t1/t2), url, title, active, bound
sight-browse agent tabs-read                   # read all tabs at once (best for comparison)
sight-browse agent tab-open <url>              # url required; never creates about:blank tabs
sight-browse agent tab-select <index|id>
sight-browse agent tab-close <index|id>        # prefer id (e.g. t3): indices renumber after close
sight-browse agent tab-group <name>
sight-browse agent download <button name> [dir]
sight-browse agent upload <input name> <local file> [selector]
```

For comparing information across multiple pages, prefer one `tabs-read` over repeated
`navigate` + `snapshot`.

## Network data

Pages often fetch their real data via XHR/fetch. Instead of scraping rendered DOM, read
the captured responses:

- MCP: `browse_network` (`op`: `list` | `clear`, optional `filter` = URL substring,
  `limit`). Entries include URL, status, type and the JSON/text body, newest first.

For long tasks, `browse_run_task` accepts `async: true` and returns a `task_id`;
poll `browse_task_status` for `queued` / `running` / `cancelling` / `done` / `failed` /
`cancelled` and the final result. Cancel with `browse_task_cancel` (`task_id`): queued
tasks stop immediately, running tasks stop after the current step.

MCP clients negotiating protocol `2025-06-18` or newer also receive
`structuredContent`: `{ok:true, tool, data}` on success, or
`{ok:false, tool, error:{code, message}}` on failure, with codes such as
`DOMAIN_NOT_ALLOWED`, `ROBOTS_DISALLOWED`, `ELEMENT_NOT_FOUND`, `TIMEOUT`,
`NO_PAGE`, `TASK_NOT_FOUND`, `TASK_CANCELLED`, `INVALID_ARGUMENT`.
In that mode `content` is only a one-line summary (images are kept); the full
result appears once in `structuredContent`, never duplicated. Step traces only
keep action/ok/target by default (`error`/`detail` are kept for failed steps);
pass `verbose: true` to `browse_run_task` / `browse_goal` / `browse_task_status`
for full per-step detail, locate, retries and elapsed time. Set `BF_MCP_DUAL=1`
only when a new-protocol client reads `content` alone.
Older clients (`2024-11-05`) keep receiving plain text content only.

Screenshots can be annotated with the same element refs: pass `mark: true` to
`browse_screenshot` (or `--mark` on the CLI) to get a picture with ref labels drawn on
top, so a multimodal model can match what it sees to what it can click.

## Seeing the page (built-in screenshots — visual checks only)

Use the engine's own screenshot instead of OS/desktop capture — it renders directly
from the browser core, works when the window is minimized/occluded/behind other windows,
and launches the browser automatically if needed. **Only for visual verification**
(layout, styling, charts, modals); for actions and assertions use snapshots and deltas.
The screenshot targets the session-bound tab; verify the returned `url`/`title` before
trusting it, and fix tab state first if they are blank.

- MCP: `browse_screenshot` (optional `full_page`, `selector`, `format`, `quality`, `path`)
- CLI: `sight-browse agent screenshot [path] [--full] [--selector CSS]` (prints path and dimensions)

## Sensitive-action approval

Clicking sensitive buttons (submit order / pay / buy now / send message / delete /
submit / checkout) **pauses automatically** and shows an approval page in the visible
browser window. The user can decide there or via:

```bash
sight-browse approve [once|always]
sight-browse reject
```

- The Agent call blocks until the user decides or the timeout expires (default 120 s,
  then rejected).
- Relay the approval request to the user; **never approve on the user's behalf or try
  to bypass it**. "Always" applies only to that domain + action keyword.
- Long-term approvals can be reviewed or revoked by the user:
  `sight-browse approvals` / `sight-browse unapprove <domain> [type]`.

## Trust and compliance

The engine enforces per-domain authorization, robots.txt pre-checks, rate limiting, and
stops on anti-bot challenges:

- Accessing an unauthorized domain is refused with a hint `sight-browse allow <domain>`.
  While a task is running the user may also grant it from the consent page that opens
  in the visible window (allow once / always / deny).
  **Tell the user and let them grant it; do not grant it yourself.**
- The User-Agent is a truthful Chromium/Edge UA plus `SightBrowse/...`; no stealth or
  fingerprint spoofing.
- On CAPTCHA / 403 / 429 / challenge pages, stop and hand the visible window to the
  user. **Never try to bypass or auto-solve CAPTCHAs.**

## Logged-in sites

1. Ask the user to log in once: `sight-browse login <url> <profile>` (opens a headed window).
2. Prefix later commands with `BF_PROFILE=<profile>`.
3. Check with `sight-browse agent login-status`.

## Reading results

The `text` field of `run` / `goal` / `navigate` contains Chinese labels from the engine:

- `成功: true|false` — whether all steps succeeded
- `交互轮次: N → 1` / `Token: A → B (省 X%)` — efficiency summary
- `最终页面: <url>` — final page URL
- `精简结果: {...}` — compact structure with only interactive/semantic elements:
  `{"u":url,"f":"i,r,n,p,t,v,c","e":[["e12","button","Sign in"],...]}`.
  `f` is the field order for every tuple in `e`: `i` stable ref, `r` role, `n` name,
  `p` placeholder, `t` text, `v` value, `c` checked. Trailing empty fields are omitted
  (a 3-item tuple only has `i,r,n`); empty middle fields are `""`. Set
  `BF_SNAPSHOT_FORMAT=object` to get the older `{"i":...,"r":...}` object form instead.
- Delta results: text lines use `+ e12 [role] name` / `~ e5 [role] name` / `- e7 [role] name`;
  `structuredContent.data.delta` uses the same tuple legend in `added` / `changed` /
  `removed` arrays plus `summary`, `unchanged`, `total`.

On failure, `text` includes `失败步骤: <action> <target> - <reason>`; adjust the task
or inspect the page. If a target cannot be located:

1. Make sure `target` is semantic text, not a selector.
2. Run `sight-browse agent snapshot` to see the real element names on the page.
3. Wait for load if needed (`wait` step or retry).
4. Re-observe and retry with the new names.

## Resources

- `sight-browse agent <command>` — all browser operations (native binary, recommended).
- `references/setup.md` — installation and troubleshooting when the binary is missing.
- `references/examples.md` — more task examples (search, forms, login, multi-step).
