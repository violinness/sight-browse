# Get help / 获取帮助

**English** · [简体中文](./SUPPORT.zh-CN.md)

sight-browse is distributed as a public source-available release. This repository is read-only and does not accept PRs or issue-based support; use the checklist below to resolve common problems.

## Quick checklist

| Symptom | What to do |
|---|---|
| macOS says "cannot be opened because the developer cannot be verified" | Right-click the app → **Open**, or allow it in **System Settings → Privacy & Security**. Builds are ad-hoc signed, not notarized. |
| First launch downloads Chromium (~300 MB) | Required once. If the official CDN fails, the launcher automatically falls back to a mirror. Run `sight-browse status` to check readiness, `sight-browse update` to repair. |
| Agent cannot find the browser | Restart your Agent / MCP client after installation. Verify with `sight-browse setup` or check `mcpServers` in your client config. |
| A site is blocked as unauthorized | After confirming you are allowed to use it, run `sight-browse allow <domain>` as yourself, or use the in-window consent page while a task runs (allow once applies to the current task only). Review with `sight-browse trust`. |
| A purchase / submit / message click is paused | This is the human approval gate. Review the visible browser window and run `sight-browse approve [once\|always]` or `sight-browse reject`. |
| Port / duplicate instance | Run `sight-browse instance` to see the single running instance; change with `sight-browse port <port>` then restart. Duplicate launches reuse the existing window. |
| REST call returns 401 | Every `/api` request needs the local token: `curl -H "Authorization: Bearer $(cat ~/.sight-browse/token)" ...`. The Skill script sends it automatically. |
| Browser window closed | Double-click **Sight Browse** or run `sight-browse desktop`. The window is always headed and never auto-closes. |
| Can't close the app / it stays in the background | Just **close the browser window** — the service auto-exits. Or run `sight-browse quit`, or press `Cmd+Q` in the app. All paths close the service and free the port. |
| Need the Skill for another Agent | Run `sight-browse skill [directory]` to export the exact Skill version bundled with your installed binary, or download `sight-browse-1.4.8-skill.zip` from [Releases](https://github.com/violinness/sight-browse/releases/latest). |

## Useful commands

```
sight-browse status              # runtime readiness
sight-browse doctor              # one-shot self-check with fixes
sight-browse logs [lines]        # unified log at ~/.sight-browse/logs/engine.log
sight-browse update              # repair / update Chromium runtime
sight-browse trust               # show consent and compliance policy
sight-browse desktop             # open the visible browser window
sight-browse skill [dir]         # export the bundled Skill
```

For usage details, see [DISTRIBUTION.md](./DISTRIBUTION.md) (中文) and [README.md](./README.md). Licensing and permitted use are defined in [LICENSE](./LICENSE).
