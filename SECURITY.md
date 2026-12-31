# Security Policy

## Official Sources & Anti-Impersonation

To protect against impersonation sites and trojanized downloads, obtain Collie **only** from these official sources:

- **Source repository**: `https://github.com/lihuanyu0w0/collie`
- **Homepage & installer script**: `https://lihuanyu0w0.github.io/collie/` (`https://lihuanyu0w0.github.io/collie/install.sh`)
- **Prebuilt binaries & checksums**: `https://github.com/lihuanyu0w0/collie/releases`

> **Warning**: Collie does **not** distribute a native Windows `.exe` installer, does **not** have any third-party mirror, download portal, or alternate domain, and does **not** require a native desktop app. On Windows, run the official Linux binary inside **WSL2** or connect via Chrome / Edge to your hub URL.

## Verifying Downloads

Every GitHub Release ships four prebuilt binaries (`collie-darwin-arm64`, `collie-darwin-amd64`, `collie-linux-amd64`, `collie-linux-arm64`) alongside `checksums.txt`. The official `install.sh` and `collie update` verify SHA-256 checksums automatically before installing. To verify manually:

```sh
curl -fsSLO https://github.com/lihuanyu0w0/collie/releases/latest/download/checksums.txt
shasum -a 256 -c --ignore-missing checksums.txt
```

## Security Model & Network Scope

Collie separates its **local-first core** from **optional third-party cloud channels** so deployments can choose the exact network boundary they need:

- **Local-first core (zero third-party cloud relay)**:
  - By default, Collie runs entirely on your own machines with an embedded SQLite database, an embedded Web UI (no external CDN), and zero telemetry.
  - Multi-machine nodes and Peer-to-Peer Pals connect directly between your own Hubs (over LAN, VPN, or Tailscale) without any third-party relay server.
  - To enforce a strict local-only boundary at deployment time, set `COLLIE_LOCAL_ONLY=1` (disables registration, polling, webhooks, and configuration endpoints for all built-in third-party cloud integrations while keeping the local core and P2P Pals active), or selectively disable specific integration kinds with `COLLIE_DISABLED_INTEGRATIONS` (comma-separated, e.g., `COLLIE_DISABLED_INTEGRATIONS=wechat,telegram`).
- **Optional third-party cloud IM & service channels (vendor-relayed, not end-to-end encrypted)**:
  - Built-in IM channels (Feishu / Lark, Telegram, WeChat) and optional outbound webhooks or hosted code-forge connectors are **off by default** and opt-in.
  - When enabled, messages, replies, and notifications sent through these channels traverse the respective vendor's official cloud endpoints (such as `open.feishu.cn` / `open.larksuite.com`, `api.telegram.org`, `ilinkai.weixin.qq.com`) over TLS. These channels are **not end-to-end encrypted** between Collie and your client device; relayed content is processed by the vendor platform under its own terms.
  - Outbound secret-leak prevention (DLP) runs across external outbound paths (IM replies/notices, feedback-group replies, code-forge comments, local `lark-cli` fallback, webhooks, and peer messages) to block accidental disclosure of registered local secrets, Hub access tokens, private keys, and high-confidence credentials without logging plaintext secrets.
  - Sender allowlists default to fail-closed (for Feishu, empty allowlists reject inbound messages outside the explicit 2-minute pairing window). Approval cards bound to external actions require an explicit card callback from the channel where that card was delivered and cannot be activated by plain-text digits.
- **Credentials & config boundaries**: Device tokens are revocable per device; integration secrets are stored locally with `0600` permissions (`~/.collie/secrets.json`). Collie does not overwrite existing global agent configs (`~/.claude/settings.json`, `~/.codex/config.toml`) and does not scrape private web OAuth endpoints.
- **Network exposure**: Hub traffic defaults to plain HTTP on your LAN. For cross-network access, place the hub behind Tailscale, a VPN, or an HTTPS reverse proxy (`--url https://…`).

## Reporting a Vulnerability

Please do **not** open a public GitHub issue for suspected security vulnerabilities.

Instead, report privately via [GitHub Security Advisories](https://github.com/lihuanyu0w0/collie/security/advisories/new) with reproduction steps, affected component, and impact assessment. We will acknowledge reports promptly and coordinate a fix before public disclosure.
