# Declarative CLI subcommands for local plugins

A local plugin can declare top-level `collie <name>` subcommands in `plugin.json`.
Collie discovers enabled plugins directly from local disk without requiring the Hub
to be running, lists them under `Plugin commands:` in `collie --help` and
`collie help`, and forwards execution (including `collie help <name>`) to the
plugin's executable.

## Declare a subcommand

Add `cli_commands` to `plugin.json` (recommended with `"schema_version": 2`; as
an additive manifest field, `cli_commands` is accepted on both `schema_version` 1
/ omitted and `schema_version` 2, matching existing additive fields such as
`sidebar` and `message_actions`) and validate it with
`collie plugin validate --strict ./my-plugin`:

```json
{
  "schema_version": 2,
  "id": "my-tool",
  "name": "My Tool",
  "description": "Local helper commands",
  "kind": "service",
  "version": "1.0.0",
  "permissions": {
    "access": "read_only"
  },
  "cli_commands": [
    {
      "name": "mytool",
      "summary": "Run local helper actions",
      "summary_zh": "运行本地辅助命令",
      "cmd": ["${PLUGIN_DIR}/bin/mytool"],
      "timeout_sec": 15,
      "stdin": true
    }
  ]
}
```

Each plugin can declare up to four `cli_commands`.

| Field | Meaning |
| --- | --- |
| `name` | Required subcommand name matching `^[a-z][a-z0-9-]{1,23}$`. Must be unique within the plugin and must not collide with built-in or reserved Collie commands. |
| `summary` | Required single-line plain-text summary shown in `collie --help` (max 80 characters, no control characters). |
| `summary_zh` | Optional Chinese summary with the same constraints. Used when the CLI locale is Chinese; falls back to `summary`. |
| `cmd` | Required non-empty argv array (no shell strings or shell metacharacters in `cmd[0]`). Supports `${PLUGIN_DIR}`, `${CONFIG_FILE}`, `${COLLIE_DIR}`, and `${UID}` placeholders. |
| `timeout_sec` | Optional execution timeout in seconds (`1..60`, default `15`). |
| `stdin` | Optional boolean (default `true`). When `true`, forwards caller stdin (supports pipes and heredocs). When `false`, disconnects stdin. |

## Precedence and conflict handling

Built-in commands always take precedence and cannot be overridden by plugins.
`collie plugin validate`, `collie plugin add` preview, and runtime dispatch reject
any reserved command name (`reply`, `spawn`, `plugin`, `serve`, `node`, `version`,
`_bridge`, `_herdr-guard`, `help`, and reserved plugin IDs).

- **`collie plugin add` preview**: blocks installation if a declared subcommand
  conflicts with any already-installed plugin (including disabled plugins) or
  another plugin in the same pack.
- **`collie plugin enable` / `start`**: blocks enabling a plugin if any of its
  declared `cli_commands` conflict with an already-enabled plugin.
- **Runtime discovery & `collie plugin doctor`**: skips disabled plugins and
  manifests with insecure permissions. If two enabled plugins declare the same
  subcommand name (for example, edited directly on disk), the lexicographically
  smaller plugin ID wins, a warning is written to stderr, and
  `collie plugin doctor` flags the conflict.

## Execution environment and isolation

When `collie <name> [args...]` matches an enabled plugin command:

- **Arguments, I/O, and exit code**: all arguments after `<name>` are appended
  verbatim to `cmd`, `stdout` and `stderr` are attached directly, `stdin` is
  forwarded unless `"stdin": false`, and the subprocess exit code is returned to
  the caller.
- **Timeout and process group cleanup**: on Unix, the command runs in its own
  process group (`Setpgid`). If it exceeds `timeout_sec`, Collie sends `SIGKILL`
  to the entire process group to prevent orphan child processes and exits with
  code `124`.
- **Controlled environment**: Hub secrets and internal control variables
  (`COLLIE_TOKEN`, `COLLIE_ADDR`, etc.) are stripped. Collie injects
  `COLLIE_PLUGIN_ID`, `COLLIE_PLUGIN_DIR`, `COLLIE_CONFIG_FILE`, `COLLIE_DIR`,
  best-effort `COLLIE_HUB_URL` (if a local Hub address or node config exists),
  and passes through `HERDR_PANE_ID` when present.
- **Upgrade safety**: adding or modifying a `cli_commands` entry's `cmd` during a
  plugin update is flagged as a high-severity command change and requires explicit
  user confirmation.
