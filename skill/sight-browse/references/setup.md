# sight-browse installation and setup

Use this file when `sight-browse agent find` reports the command is missing or returns
`ok: false`. Guide the user through installing the app.

**No Python / Node / Go is required.** Every Skill command is a native subcommand of the
single `sight-browse` binary (`sight-browse agent ...`). Installing the app is enough.

## Install (one time)

Download the platform package from GitHub Releases:

- macOS: `sight-browse-1.4.10-mac.pkg` (universal — Apple silicon + Intel; installs to
  `/Applications` and `/usr/local/bin`)
- Windows: `sight-browse-1.4.10-setup.exe` (native installer)
- Linux: `sight-browse-1.4.10-linux` (single binary)

### macOS one-line install (recommended)

```bash
curl -L -o /tmp/sight-browse-1.4.10-mac.pkg https://github.com/violinness/sight-browse/releases/download/v1.4.10/sight-browse-1.4.10-mac.pkg && sudo installer -pkg /tmp/sight-browse-1.4.10-mac.pkg -target /
```

Then launch the app once (or run `sight-browse install`) to write the CLI, register MCP
clients and prepare the browser runtime.

### First-run runtime

The browser runtime (Playwright driver + Chromium, ~300–500 MB) is downloaded on first
launch / `sight-browse init`; an automatic mirror fallback is used if the official
CDN fails. After that it runs offline. If Chromium is unavailable but Microsoft Edge is
installed, the engine automatically falls back to Edge.

## Verify

```bash
sight-browse version
sight-browse agent find
```

Expected: `sight-browse 1.4.10 ...` and `{"ok": true, "binary": "..."}`.

## Binary locations

- macOS: `/usr/local/bin/sight-browse` (app in `/Applications/Sight Browse.app`);
  `sight-browse install` also writes `~/.local/bin/sight-browse` (where MCP configs point).
- Windows: `%LOCALAPPDATA%\Programs\sight-browse\sight-browse.exe` (already added to PATH).
- Linux: put the binary on your PATH, e.g. `~/.local/bin/sight-browse`.

If the command is not on PATH, call the absolute path with the `agent` subcommand, or
add its directory to PATH.

## Troubleshooting

- **First-run download fails**: check connectivity; the engine retries with domestic
  mirrors. Run `sight-browse init` later, or set `BF_BROWSER=edge` to use system Edge.
- **macOS "unknown developer" warning**: the package is unsigned; install via the
  one-line `curl` + `installer` command above (or right-click → Open).
- **Windows PowerShell cannot find the command**: reopen the terminal after install so
  the updated user PATH takes effect.
- **The browser is always visible**: there is no headless mode; after a task finishes
  the window stays open so the user can inspect it.
