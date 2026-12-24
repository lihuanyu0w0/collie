# Context and lifecycle hooks for local plugins

A local plugin can contribute bounded context to the Router, signal built-in
Routines, and participate in offline Dream pre/post steps through declarative
`hooks` in `plugin.json` (schema v2).

Collie enforces strict per-plugin and global byte budgets, per-hook timeouts,
secret redaction, and a per-hook circuit breaker so a slow or failing plugin
never blocks the core loop.

## Declare hooks

Add a `hooks` object to `plugin.json` and validate with
`collie plugin validate --strict <dir>`:

```json
{
  "schema_version": 2,
  "id": "example-ext",
  "hooks": {
    "router_context": {
      "file": "prompts/router-snippet.md",
      "max_bytes": 2048
    },
    "routine_signals": {
      "events": ["morning_brief", "weekly_review", "stale_followup", "proactive_checkin"],
      "path": "/hooks/routine-signals",
      "timeout_ms": 3000
    },
    "dream_pre": {
      "path": "/hooks/dream-pre",
      "timeout_ms": 5000
    },
    "dream_post": {
      "path": "/hooks/dream-post",
      "timeout_ms": 10000
    }
  }
}
```

Each hook must declare **exactly one** transport:

- `path`: Loopback HTTP path served by the plugin's validated loopback `web_url`
  (reuses Collie's loopback-only proxy transport, no proxy env, no redirects).
- `cmd`: Argv array executed in the plugin directory with sanitized environment
  and process-group cleanup on timeout.
- `file`: Plugin-relative Markdown file (supported for `router_context` and
  `dream_pre`; symlinks escaping the plugin directory are rejected).

## Hook contracts and budgets

| Hook | Trigger | Input | Output | Per-plugin / Global cap | Max timeout |
| --- | --- | --- | --- | --- | --- |
| `router_context` | Generating `ROUTER.md` | Static file, `GET ?lang=...`, or `cmd` | Markdown appended under `## Extensions` | 2 KiB / 6 KiB | 1s |
| `routine_signals` | Built-in routine gate evaluation | `POST` / stdin JSON: `{"routine","now","since"}` | `{"fired":bool,"signals":["..."]}` (max 8/plugin) | 1 KiB / 4 KiB | 3s |
| `dream_pre` | Building `dream/input.md` and dream prompt | `POST` / stdin JSON: `{"date","since","dream_ext_dir"}` (or static Markdown `file`) | `{"input_markdown":"...","prompt_appendix":"..."}` (plus up to 256 KiB in `dream_ext_dir`) | `input_markdown`: 8 KiB / 16 KiB; `prompt_appendix`: 2 KiB / 4 KiB | 5s |
| `dream_post` | Async after successful Dream | `POST` / stdin JSON: `{"date","ok","journal_path","journal_text"}` | `{"proposals":[{"text":"...","options":["..."]}]}` (max 3/plugin, 5 global) | 4 KiB / 8 KiB | 10s |

## Safety and fault isolation

- **Concurrent and non-blocking**: Plugins are invoked concurrently in
  deterministic ID order with individual timeouts. Any timeout, non-200 status,
  invalid JSON, or response over 64 KiB is logged and skipped.
- **Circuit breaker**: After 3 consecutive failures, a plugin's hook enters a
  15-minute cooldown and is skipped until the cooldown expires. Status is
  surfaced in `collie plugin info` and `collie plugin doctor`.
- **Sanitization and guardrails**: All hook text is UTF-8 validated, secret-redacted,
  and truncated on UTF-8 rune boundaries with `... [truncated]`. `dream_pre`
  appendices are wrapped in a read-only/silent dream guardrail, and `dream_post`
  proposals are recorded strictly as silent confirmation cards (no direct
  external push notifications).
- **Upgrade confirmation**: Adding or modifying any hook in `plugin.json`
  requires explicit confirmation during `collie plugin update`.
