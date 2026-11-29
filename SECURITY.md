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

- **Self-hosted & zero telemetry**: Collie runs locally on your own machines with an embedded SQLite database and embedded Web UI—no external CDN and no third-party cloud relay.
- **Credentials & config boundaries**: Device tokens are revocable per device; integration secrets are stored locally with `0600` permissions (`~/.collie/secrets.json`). Collie does not overwrite existing global agent configs (`~/.claude/settings.json`, `~/.codex/config.toml`) and does not scrape private web OAuth endpoints.
- **Network exposure**: Hub traffic defaults to plain HTTP on your LAN. For cross-network access, place the hub behind Tailscale, a VPN, or an HTTPS reverse proxy (`--url https://…`).

## Reporting a Vulnerability

Please do **not** open a public GitHub issue for suspected security vulnerabilities.

Instead, report privately via [GitHub Security Advisories](https://github.com/lihuanyu0w0/collie/security/advisories/new) with reproduction steps, affected component, and impact assessment. We will acknowledge reports promptly and coordinate a fix before public disclosure.
