# Declarative UI slots and embedded sidebar pages for local plugins

A local plugin can extend Collie's web UI declaratively without injecting custom
JavaScript or HTML into the main app. Collie owns all DOM rendering, styling,
events, and security boundaries. Plugins supply JSON data over their existing
authenticated loopback proxy (`/plugins/<id>/`).

## Embedded sidebar pages and badges

Extend `sidebar` in `plugin.json` to embed a plugin's own web UI inside Collie's
main view area (`#/plugin/<id>` and `#/plugin/<id>/<subpath>`) and show a live
unread count or subtitle in the sidebar.

```json
{
  "schema_version": 2,
  "id": "tracker",
  "web_url": "http://127.0.0.1:9120",
  "sidebar": {
    "enabled": true,
    "title": "Tracker",
    "title_zh": "追踪板",
    "icon": "activity",
    "path": "/",
    "display": "embed",
    "badge_path": "/ui/badge"
  }
}
```

| Field | Meaning |
| --- | --- |
| `display` | Optional. `"tab"` (default, opens in a new tab) or `"embed"` (renders a sandboxed same-origin iframe inside Collie). Embed mode requires a validated loopback `web_url` proxy and a safe root-relative `path`. |
| `title_zh` | Optional Chinese sidebar label (single line, up to 32 characters). Falls back to `title`. |
| `badge_path` | Optional safe absolute path under the plugin proxy polled for `{ "count": 3, "subtitle": "2 open" }`. |
| `badge_count` / `badge_subtitle` | Optional fields returned by `status_cmd` JSON under `sidebar` for plugins that prefer probe-driven badges. |

### Embedded iframe sandbox and `postMessage` bridge

Embedded pages run inside `<iframe sandbox="allow-scripts allow-same-origin allow-forms">`
served exclusively through `/plugins/<id>/`. Collie accepts only three
same-origin `postMessage` commands from the active iframe:

- `{ "type": "collie:navigate", "entry_id": "e12" }` (or `"worker"` / `"pane_id"`): navigates the main Collie view.
- `{ "type": "collie:toast", "message": "Saved" }`: displays a plain-text toast (up to 160 characters).
- `{ "type": "collie:theme" }`: requests a `{ "type": "collie:theme", "theme": "light"|"dark", "lang": "en"|"zh" }` update (also pushed automatically on iframe load and theme/language changes).

## Declarative `ui_slots`

Declare optional slots under `ui_slots` in `plugin.json`. The Hub exposes
`ui_slots` in `GET /api/super/plugins` only when the plugin is enabled,
connected, and backed by a validated loopback `web_proxy_url`.

```json
{
  "ui_slots": {
    "card_badges": [
      {
        "id": "tag",
        "targets": ["pending_item", "worker_row"],
        "meta_key": "tracker.id",
        "resolve_path": "/ui/badges",
        "click_action": "open_sidebar"
      }
    ],
    "sidebar_groupers": [
      {
        "id": "by-group",
        "label": "Group by tracker",
        "label_zh": "按追踪项分组",
        "meta_key": "tracker.id",
        "groups_path": "/ui/groups",
        "default_enabled": false
      }
    ],
    "entity_actions": [
      {
        "id": "assign-group",
        "targets": ["worker_header", "session_header"],
        "kind": "select",
        "label": "Group",
        "label_zh": "所属分组",
        "meta_key": "tracker.id",
        "options_path": "/ui/options",
        "submit_path": "/ui/assign"
      }
    ]
  }
}
```

### 1. `card_badges` (max 4 per plugin)

Renders plain-text badges on `pending_item`, `worker_row`, or `session_row`
cards using the entity's `meta[meta_key]` value.

- If `resolve_path` is omitted, Collie displays the raw metadata value directly.
- If `resolve_path` is set, Collie batches up to 64 distinct values (150 ms
  debounce, 10 s cache) via `GET /plugins/<id><resolve_path>?values=v1,v2&lang=en`
  and expects `{ "badges": { "v1": { "label": "Alpha", "tone": "accent|warn|muted", "href": "#/plugin/tracker/v1" } } }`.
  A failed request clears stale cached badges.
- `click_action`: `"none"` (default), `"open_sidebar"`, or `"goto_entry"`.

### 2. `sidebar_groupers` (max 2 per plugin)

Adds a grouping selector to the live sessions list in the sidebar (alongside
the default flat view). Collie fetches `GET /plugins/<id><groups_path>?lang=en`
and expects:

```json
{
  "groups": [
    { "key": "g-1", "title": "Alpha", "order": 10, "href": "#/plugin/tracker/g-1" }
  ],
  "ungrouped_title": "Other"
}
```

Collie handles grouping, ordering, and rendering using escaped plain text only.

### 3. `entity_actions` (max 4 per plugin)

Mounts lightweight declarative controls in `worker_header`, `session_header`, or
`pending_item`:

- `kind: "select"`: fetches `{ "options": [{ "value": "g-1", "label": "Alpha" }] }`
  from `options_path` on focus/open, then posts `{ entity_kind, entity_id, meta_key, value }`
  to `submit_path` (or falls back to `PATCH /api/super/entities/{kind}/{id}/meta`
  when `submit_path` is omitted and `meta_key` is set).
- `kind: "button"`: supports `action`: `"submit"` (default, requires `submit_path`),
  `"open_sidebar"`, or `"goto_entry"`.

## Security and limits

- **No plugin JS or HTML in the main SPA**: all labels, titles, subtitles, and
  badge values are rendered strictly as plain text (`textContent`).
- **Strict navigation allowlist**: slot `href` values must start with
  `#/plugin/<id>` and contain no path traversal or control characters.
- **Same-origin loopback proxy only**: all slot requests use
  `credentials: "same-origin"`, `redirect: "error"`, require
  `application/json`, cap response bodies at 256 KiB, and time out after 10 s.
- **Upgrade confirmation**: enabling `sidebar.display="embed"`, adding or
  changing `sidebar.badge_path`, or adding/modifying any `ui_slots` entry
  requires explicit confirmation during `collie plugin update`.
- **Zero overhead when unused**: when no connected plugin declares `ui_slots`
  or `sidebar.badge_path`, Collie skips all slot queries, timers, and DOM work.
