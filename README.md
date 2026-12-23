<p align="center">
  <a href="./logo.png"><img src="./logo.png" width="140" alt="Sight Browse" /></a>
</p>

<p align="center">
  <strong>English</strong> · <a href="./README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-Source--Available-orange.svg" alt="License" /></a>
  <a href="https://github.com/violinness/sight-browse/actions/workflows/ci.yml"><img src="https://github.com/violinness/sight-browse/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="https://github.com/violinness/sight-browse/releases/latest"><img src="https://img.shields.io/github/v/release/violinness/sight-browse?label=release" alt="Release" /></a>
  <img src="https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-blue.svg" alt="Platforms" />
</p>

<p align="center">
  <strong><a href="https://github.com/violinness/sight-browse/releases/latest">Download sight-browse</a></strong> &nbsp;·&nbsp; <a href="./DISTRIBUTION.md">Docs</a> &nbsp;·&nbsp; <a href="./CONTRIBUTING.md">License &amp; Rules</a> &nbsp;·&nbsp; <a href="./SUPPORT.md">Get help</a>
</p>

<p align="center">
  <a href="https://github.com/violinness/sight-browse/releases/tag/v1.4.8">★ Public Release v1.4.8 · 2026.12.23 · macOS / Windows / Linux, no login required</a>
</p>

# sight-browse · A local browser runtime for AI Agents

A **single-binary** browser execution engine. An Agent states a goal in one sentence; the engine compiles it into steps, runs them in a real visible browser window (branded Chromium on macOS; system Microsoft Edge on Windows), and returns only a compact result. Runs entirely on your machine — **no API keys, no external services, no cloud**.

- **One installer + one Skill.** Install the desktop app, hand the Skill to any Agent, and it can drive the same visible window you use manually.
- **Works with every Agent.** MCP, Skill script, CLI and REST all talk to the same engine — not locked to one vendor's browser extension.
- **Token-efficient by design.** Goal-level compilation, compact DOM, incremental updates, playbook memory and cross-tab aggregation cut round trips from N to 1.
- **Trust-first.** Honest UA, per-site consent, `robots.txt` pre-check, pacing, challenge stop and human approval for sensitive actions.

> ## Before you use: [LICENSE](./LICENSE) · [CONTRIBUTING](./CONTRIBUTING.md)
>
> This project is **Source-Available**, **not open source**, and the repository is **read-only (no PRs or code contributions)**.
>
> | Permitted | Prohibited without written permission |
> |---|---|
> | Read, download, study and research | Large-scale scraping of unauthorized third-party sites |
> | Automation of your own systems and internal consoles | Bypassing CAPTCHAs / anti-bot / access controls, or modifying this software to do so |
> | Testing and automation on sites you are authorized to use | Commercial use, resale, SaaS redistribution, or removing attribution |
>
> This software provides **no anti-detection or anti-bot evasion capability** and is supplied "as is"; you are responsible for compliant use.

---

## 1. Quick start: one installer + one Skill

> **Direct download (public, no login)**: https://github.com/violinness/sight-browse/releases/latest
> All installers, the Skill bundle and bare binaries are published as GitHub Release assets with `SHA256SUMS.txt`.

| Deliverable | Files | Purpose |
|---|---|---|
| **Installer** (pick one) | `sight-browse-1.4.8-mac.pkg` (macOS, auto-installs to `/Applications` + CLI to `/usr/local/bin`) or `sight-browse-1.4.8-setup.exe` (Windows) | Installs the app, CLI and MCP registration; all platforms default to branded Chromium with the project icon and a Bing start page |
| **One Skill** | `sight-browse-1.4.8-skill.zip` | Unzip and give to your Agent so it can call the local browser |

1. Install the package (macOS: run `.pkg` for an automatic install to `/Applications` + `/usr/local/bin`; Windows: run `.exe`). All platforms default to branded Chromium (Dock/taskbar show the Sight Browse project icon; start page is Bing, reachable in China and abroad). Missing browser runtimes are downloaded on first launch (with automatic mirror fallback); force a specific engine with `BF_BROWSER=edge` or `BF_BROWSER=chromium`.
2. Give `sight-browse-1.4.8-skill.zip` to your Agent. The installer already registers MCP for WorkBuddy / Claude / Cursor / Windsurf — restart the Agent to discover the tools.
3. Double-click **Sight Browse** to open a normal Sight Browse window with the project icon and Bing start page with an address bar and tabs. You can browse manually; when the Agent runs a task, it operates in **that same visible window**.

> macOS ad-hoc builds are not notarized: if prompted "developer cannot be verified", right-click → **Open**.
> You can also export the exact bundled Skill anytime with `sight-browse skill [directory]`.

**Linux:** grab `sight-browse-1.4.8-linux`, run `./sight-browse install`, then `./sight-browse desktop`.

---

## 2. Calling from an Agent

### A. Skill (simplest)

Install `sight-browse-1.4.8-skill.zip` into the Agent's skills directory, then:

```bash
python3 scripts/sight.py goal "Search for MacBook and list prices"
```

The script auto-detects the local binary; no MCP configuration needed. Supports `goal` / `run` / `navigate` / `snapshot` / `click` / `input` / `login-status` / `trust-status` / tab and file commands.

### B. MCP (native tool discovery)

`./sight-browse setup` registers itself with Claude Desktop / Cursor / Windsurf, or configure manually:

```json
{
  "mcpServers": {
    "sight-browse": {
      "command": "/absolute/path/to/sight-browse",
      "args": ["mcp"]
    }
  }
}
```

MCP clients negotiating protocol `2025-06-18` or newer also receive `structuredContent` (`{ok, tool, data}` / `{ok:false, error:{code, message}}`); in that mode `content` is only a one-line summary so the snapshot is never sent twice (pass `verbose: true` for full step traces, or `BF_MCP_DUAL=1` to restore dual output). Older `2024-11-05` clients keep receiving plain text only.

| Tool | Purpose |
|---|---|
| **`browse_goal`** | **Preferred**: one natural-language goal, compiled and executed by the engine |
| `browse_run_task` | Explicit multi-step task when `goal` is not suitable |
| `browse_navigate` / `browse_snapshot` / `browse_click` / `browse_input` | Single-step interaction with `session_id` state |
| `browse_login_status` | Inspect the current login profile |
| `browse_trust_status` | Read-only view of consent and compliance policy |
| `browse_tabs` / `browse_tabs_read` | Tab management and one-call cross-tab aggregation (like `@chrome`) |
| `browse_file` | File download / upload |
| `browse_network` | Captured XHR/fetch/document responses (URL, status, JSON/text body) to read API data directly |
| `browse_task_status` | Status/result of background tasks submitted with `browse_run_task` + `async: true` (queued / running / cancelling / done / failed / cancelled) |
| `browse_task_cancel` | Cancel a background task: queued tasks stop immediately, running tasks stop after the current step |

### C. REST API

Loopback-only, with a per-install random local token (generated at `~/.sight-browse/token`, mode 0600). Every `/api` call requires the header; cross-origin wildcard CORS is disabled.

```bash
TOKEN=$(cat ~/.sight-browse/token)
curl -X POST http://127.0.0.1:18764/api/goal \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"goal":"Search for MacBook and list prices"}'
```

`/api/evaluate` (arbitrary JavaScript) is disabled by default; enable explicitly with `BF_ALLOW_EVALUATE=1` only when debugging, and it still requires the token.

---

## 3. Task format

**Preferred — `goal`, one sentence, compiled automatically:**

```json
{"goal": "Search for MacBook and list prices", "session_id": "optional"}
```

Supported intents: search, search + extract prices, search + open detail, login, extract, open URL. Repeated goals hit playbook memory with zero compile tokens.

**Explicit — `run` with steps:**

```json
{
  "task": "Search products",
  "session_id": "optional, keeps page and login state across calls",
  "steps": [
    { "action": "navigate", "url": "https://example.com" },
    { "action": "input",    "target": "search box", "value": "MacBook" },
    { "action": "click",    "target": "search button" },
    { "action": "wait",     "target": "search results" }
  ]
}
```

`target` uses **semantic names** (element text, placeholder, aria-label) or a **stable ref** from a previous snapshot (e.g. `e12`), not CSS selectors. `action` supports `navigate` / `input` / `click` / `wait` / `scroll` / `extract` / `select` / `press` / `hover` / `tabs` / `tab_open` / `tab_select` / `tab_close` / `tabs_read` / `tab_group` / `download` / `upload`. A `click` step can set `"accept_dialog": true` to accept a `confirm`/`alert` (dialogs are dismissed by default and reported in the step detail).

---

## 4. At a glance

| Capability | What it does |
|---|---|
| Goal-level interface | Natural-language goal compiled into steps; playbook memory makes repeat goals free |
| Batch execution | Submit N steps once; Agent round trips drop from N to 1 |
| Compact DOM | Returns interactive elements only, strips noise, short-key serialization |
| Semantic locator | Multi-strategy fallback with uniqueness validation (no blind `.First()`) |
| Incremental updates | Suppresses full DOM re-send when page structure is unchanged |
| Failure recovery | Retry, locator fallback, checkpoint-style error return |
| Login reuse | `sight-browse login <url> <profile>`, then `BF_PROFILE=<profile>` |
| Trust & compliance | Honest UA, per-site consent, `robots.txt` pre-check, pacing, challenge stop, human approval for sensitive actions |
| Multi-tab | List/open/select/close/group tabs and aggregate all tabs in one low-token call |
| File transfer | Click-triggered downloads and local file uploads |
| Credential safety | Passwords never persisted to playbooks; redacted from traces and results |

---

## 5. CLI reference

```
sight-browse install            Configure CLI + MCP + browser runtime
sight-browse desktop            Open the visible browser window manually
sight-browse skill [dir]        Export the bundled Skill for an Agent
sight-browse init [--force]     Download browser and driver
sight-browse update [--force]   Update / repair runtime to the pinned version
sight-browse status             Show version, readiness and cache size
sight-browse doctor             One-shot self-check: runtime, port, token, trust, logs, MCP
sight-browse logs [lines]       Show the unified log (~/.sight-browse/logs/engine.log)
sight-browse setup              Register MCP clients automatically
sight-browse login <url> [p]    Headed login and save profile
sight-browse allow <domain>...  Grant per-site consent
sight-browse deny <domain>...   Explicitly deny a domain
sight-browse unallow <domain>... Revoke a grant / denial
sight-browse approve [once|always] Approve a pending sensitive action
sight-browse reject             Reject a pending sensitive action
sight-browse approvals          List long-term approved sensitive actions
sight-browse unapprove <domain> [type] Revoke a long-term approval
sight-browse trust              Show trust and compliance policy
sight-browse goal "<goal>"      Compile and run a one-sentence goal
sight-browse serve              REST API only (default 18764)
sight-browse port [n]           Show / set the resident port (default 18764)
sight-browse start [url]        Show / set the start page (default restores)
sight-browse token              Print the local REST token
sight-browse instance           Show the single running instance and its URL
sight-browse quit               Close the running instance (browser window + service)
sight-browse mcp                MCP server (stdio)
sight-browse version            Print version
```

**No dashboard or demo site is bundled** — the default window starts at Bing (reachable in China and abroad, not a self-written page), configurable with `sight-browse start <url>`. Only the approval page and the domain-consent page remain.

**Security by default.** The REST server binds `127.0.0.1` only, requires a per-install random local token on every `/api` call, and disables wildcard CORS. Arbitrary-JS evaluation is off unless you explicitly opt in. Navigation is checked at the request layer (covers redirects, link clicks and new tabs), not just at the initial URL. Credentials are redacted from every response and never persisted.

**The browser is always headed** — you see the real window open, click and type, and it stays open after a task finishes. No headless mode. Only one resident instance is allowed: launching `desktop`/`serve` twice reuses the existing window instead of opening another or grabbing a port. The page viewport follows the real window size, and branded Chromium is the default on all platforms and uses the project icon in the Dock/taskbar (`BF_BROWSER=edge` switches to system Microsoft Edge and its icon). The port is configurable via `sight-browse port <n>` or `~/.sight-browse/config.json` (default 18764, deliberately avoiding 8080); `BF_PORT` overrides temporarily. Common env vars: `BF_PORT`, `BF_START_PAGE`, `BF_PROFILE`, `BF_BROWSER` (defaults to `chromium`; set to `edge` to switch to system Microsoft Edge). Diagnostics go to `~/.sight-browse/logs/engine.log`; `sight-browse doctor` summarizes common problems with fixes.

---

## 6. Project layout

```
sight-browse/
├── engine/                     Go engine (single-binary source)
│   ├── compiler.go             Goal → steps compiler + playbook memory
│   ├── executor.go             Batch scheduling, locator, incremental DOM, recovery
│   ├── browser_pwgo.go         Playwright Go Chromium driver
│   ├── trust.go / approval.go  Per-site consent, robots, pacing, human approval
│   ├── secrets.go              Credential collection and redaction
│   ├── install.go              Installer bootstrap + bundled Skill export
│   ├── mcp.go / main.go        MCP server / CLI / REST
│   └── runtime.go              init / update / status
├── packaging/                  Native installers, icons and CI resources
├── skill/sight-browse/         Universal Agent Skill (SKILL.md + bridge script)
├── dist/                       Installers, Skill bundle, four-platform binaries
├── web/                        Approval and domain-consent page assets (serve mode)
├── LICENSE / CONTRIBUTING.md   License and rules
├── SUPPORT.md / SUPPORT.zh-CN.md  Help and FAQ
└── DISTRIBUTION.md             Full user guide (中文)
```

---

## 7. Trust & compliance (aligned with GPT browser Agents)

GPT's browser Agent does not make bot detection disappear. It makes its identity **verifiable**, asks for **per-site user consent**, and **plays by the rules** so sites choose to allow it. sight-browse follows the same path:

| GPT's approach | sight-browse equivalent |
|---|---|
| `ChatGPT-User` UA / per-site consent | Real Chromium UA + `SightBrowse/1.2 (+authorized-agent)`; the user grants consent via the in-window consent page or `sight-browse allow <domain>` |
| Respect `robots.txt`, rate limits | Pre-check `robots.txt` (product-specific group before `*`), 600 ms minimum step interval, step cap, one site at a time |
| Human in the loop, never force through | Pause on CAPTCHA / 403 / 429 / challenge pages and hand the visible window back to you |

**Third-party domains are denied by default**; grants live in `~/.sight-browse/trust.json` (0600). `localhost` / `127.0.0.1` and the local demo domain are allowed by default. Agents only get read-only `browse_trust_status` and cannot grant access themselves.

Web Bot Auth's cryptographic verification depends on OpenAI's CDN partnerships and cannot be replicated by an independent project; sites that categorically block third-party Agents will still block both GPT and sight-browse. **No anti-detection, fingerprint spoofing, proxy rotation or CAPTCHA solving** is included — see [LICENSE](./LICENSE).

Full user guide: [DISTRIBUTION.md](./DISTRIBUTION.md) · Help: [SUPPORT.md](./SUPPORT.md)
