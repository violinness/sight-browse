# sight-browse task examples

## One-sentence goals (recommended)

Describe the goal; the engine compiles it into steps locally and reuses successful
recipes. This is the cheapest path.

```bash
# Search and list prices
sight-browse agent goal 'search MacBook and list prices'

# Search and open the first/detail result
sight-browse agent goal 'search MacBook and open details'

# Login with credentials
sight-browse agent goal 'log in with username demo password secret'

# Explicit starting URL
sight-browse agent goal 'search iPhone and list prices' https://example.com/

# Keep session state between calls
sight-browse agent goal 'search MacBook and list prices' mysession
```

Supported intents: search, search+extract prices, search+open detail, login, extract
information, open URL. Submitting the same goal again hits the recipe cache
(compilation tokens become 0).

## Explicit steps (run)

### Search and extract

```bash
sight-browse agent run '{
  "task": "search and compare",
  "steps": [
    {"action": "navigate", "url": "https://example.com/"},
    {"action": "input", "target": "Search", "value": "MacBook"},
    {"action": "click", "target": "Search"},
    {"action": "wait", "target": "results"}
  ]
}'
```

Read product names and prices from the returned compact result.

### Open a detail page

```bash
sight-browse agent run '{
  "task": "open product details",
  "session_id": "shop",
  "steps": [
    {"action": "navigate", "url": "https://example.com/"},
    {"action": "input", "target": "Search", "value": "MacBook"},
    {"action": "click", "target": "Search"},
    {"action": "click", "target": "MacBook Air 13"}
  ]
}'
```

### Logged-in site (log in manually once)

```bash
# 1) User logs in once in the visible window
sight-browse login https://internal.example.com work

# 2) Later calls use the saved profile
BF_PROFILE=work sight-browse agent run '{
  "task": "view dashboard",
  "steps": [
    {"action": "navigate", "url": "https://internal.example.com/dashboard"},
    {"action": "wait", "target": "Dashboard"}
  ]
}'
```

### Step-by-step interaction

```bash
# 1. Open and observe
sight-browse agent navigate https://example.com s1
# 2. Decide what to type from the returned compact structure
sight-browse agent input "Search" "keyboard" s1
# 3. Click
sight-browse agent click "Search" s1
# 4. Confirm the result
sight-browse agent snapshot s1 --delta
```

### Fill a form

```bash
sight-browse agent run '{
  "task": "sign up form",
  "steps": [
    {"action": "navigate", "url": "https://example.com/signup"},
    {"action": "input", "target": "Username", "value": "demo"},
    {"action": "input", "target": "Email", "value": "demo@example.com"},
    {"action": "input", "target": "Password", "value": "xxx"},
    {"action": "click", "target": "Sign up"}
  ]
}'
```

## Tips

- Prefer `goal` when one sentence describes the task; use `run` for precise control.
- Use single-step commands only when the next action depends on the page content.
- Calls sharing a `session_id` share page state, tabs and login state.
- `target` must use the page's UI language (visible label, placeholder or aria-label).
