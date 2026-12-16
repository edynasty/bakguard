# BakGuard

**Engineering backup discipline and deduplicated 3-2-1 vault for AI agents and humans.**

BakGuard replaces scattered, ad-hoc `.bak` / `.orig` / `*-before-YYYYMMDD` files with a deterministic pre-edit decision gate, content-addressed snapshot vault (`zstd` + optional `BKG1` AES-256-GCM encryption), SQLite FTS5 catalog search, safe atomic restore, and additive 3-2-1 replication to your AIO/NAS server and cloud drives.

---

## Why BakGuard?

AI coding and ops agents routinely create `nginx.conf.bak.20261216` or `.env.backup` before editing files—polluting working trees, leaking credentials into unexpected places, and offering no search, diff, retention, or off-host redundancy.

BakGuard solves this with:

- **Deterministic Decision Gate (`bakguard check`)**: Evaluates Git tracking/dirty state, existing unexpired snapshots, legacy backup filenames, and secret sensitivity—returning stable JSON and exit codes (`0`, `10`, `11`).
- **Local CAS Vault + FTS5 Catalog**: Deduplicates blobs by SHA-256, compresses with `zstd`, optionally encrypts with streaming `BKG1` AES-256-GCM, and indexes snapshots in `~/.local/share/bakguard/catalog.db` with full-text search.
- **Safe Recovery**: `diff` against disk, `--dry-run` preview, overlay restore by default (preserving newer files), explicit `--mirror`, automatic pre-restore safety snapshots, and on-demand blob hydration from remotes.
- **3-2-1 Replication**: Zero-deploy AIO storage (`sftp`, `webdav`, `s3`, `mount`), optional self-hosted `bakguard server` (Docker/systemd with Web UI & cloud offload), and mainstream cloud backends (`icloud`, `gdrive`, `gdrive-sync`, `onedrive`, `onedrive-sync`, `rclone`).
- **Native macOS Desktop App (`BakGuard.app`)**: Apple HIG macOS app (`desktop/`, Wails v2 + React/TypeScript) with frosted translucent sidebar, full `zh-CN`/`en` localization, Light/Dark/System themes, visual **Connectors Hub** (12 storage backends with live connection testing, `0600` secret storage, OAuth2 login, and one-click Push/Pull sync), live Policy Gate **New Backup** sheet (`⌘N`), Master-Detail Snapshots + Diff + Safe Restore, Legacy Scan & Adopt, and macOS System Settings.
- **Local Web Workbench (`bakguard ui`)**: Zero-dependency embedded loopback Web UI for humans to search snapshots, inspect color-coded unified diffs against disk, preview & confirm safe restores, trigger 3-2-1 remote syncs, and scan/adopt scattered `.bak` files—protected by strict loopback binding, per-session Bearer tokens, and DNS-rebinding/CSRF guards.
- **Agent-Safe Guardrails**: Human-only remote allowlist (`remote add`/`remove`), strict sensitive-data plaintext blocking (exit code `20`), secret redaction across output/errors, and cross-agent Rules, Skill, and opt-in `PreToolUse` hook installers.

---

## 3-2-1 Architecture Overview

```text
  Workstations / Dev Hosts (CLI + Agent Rules/Skill/Hook)
     ├─ Local CAS Vault (~/.local/share/bakguard/vault) + SQLite FTS5 Catalog
     │
     ├─► Tier 2: AIO / Homelab / NAS (LAN or Tailscale)
     │     ├─ Zero-deploy: sftp / webdav / s3 (MinIO/RustFS/Garage) / mount (SMB/NFS)
     │     └─ Optional: `bakguard server` (Docker / systemd + Web UI + server-side GC)
     │
     └─► Tier 3: Off-site Cloud (E2E BKG1 Encrypted)
           ├─ Direct client sync: icloud / gdrive / gdrive-sync / onedrive / onedrive-sync / webdav / s3 / rclone
           └─ Or server-to-cloud periodic offload (`offload:` in server.yaml)
```

---

## Quickstart

### 1. Build or Install

```bash
# Build from source (Go 1.26+)
make build
# Binary is at ./bin/bakguard (install to /usr/local/bin/bakguard or ~/.local/bin/bakguard)
```

### 2. Initialize Local Vault

```bash
# Unencrypted local vault (fast local workstation use)
bakguard init

# Or encrypted local vault (auto-generates 0600 32-byte keyfile in ~/.config/bakguard/credentials/local.key)
bakguard init --encrypt
```

### 3. Check, Save, Search, Diff, and Restore

```bash
# 1. Ask the decision gate before editing a critical or untracked file
bakguard check /etc/nginx/nginx.conf --json

# 2. Save a deduplicated snapshot with engineering context
bakguard save /etc/nginx/nginx.conf \
  --reason "before upstream keepalive tuning" \
  --class working \
  --tag nginx,prod

# 3. Search snapshots (local + synced remote-only index)
bakguard find "nginx" --tag nginx
bakguard list --class working
bakguard show <snapshot-id>

# 4. Inspect differences and restore safely
bakguard diff <snapshot-id>
bakguard restore <snapshot-id> --dry-run
bakguard restore <snapshot-id>
```

### 4. Adopt Legacy `.bak` Files

```bash
# Discover legacy *.bak*, *.backup*, *.orig, *.old, *-before-YYYYMMDD* files
bakguard scan ./infra

# Ingest into CAS vault and remove the legacy file only after read-back SHA-256 verification
bakguard adopt ./infra/docker-compose.yml.bak.20261216 \
  --reason "clean up legacy compose backup" \
  --prune-source
```

### 5. Install AI Agent Rules, Skill & Optional Hook

```bash
# Install Rules + Skill for Antigravity (default), Claude Code, Codex, Cursor, OpenCode, or all
bakguard agent install --harness all

# Optional: also install the deterministic PreToolUse guardrail hook (Antigravity / Claude Code)
bakguard agent install --harness antigravity --with-hook
bakguard agent status
```

### 6. Native macOS Desktop App (`BakGuard.app`)

```bash
# Build native BakGuard.app (requires Wails v2 + Node.js)
make app

# Build and install to ~/Applications/BakGuard.app
make app-install
open ~/Applications/BakGuard.app
```

### 7. Open the Local Web Workbench (Optional, Humans)

```bash
# Binds 127.0.0.1:<random-port> with a one-time session token and opens your browser
bakguard ui

# Or bind a fixed loopback port without opening a browser tab
bakguard ui --listen 127.0.0.1:8790 --no-open
```

---

## CLI Command & Exit-Code Reference

### Global Flags

- `--json`: Emit machine-readable JSON output.
- `--config <path>`: Override config file path (default `$BAKGUARD_CONFIG` or `~/.config/bakguard/config.yaml`).
- `-q, --quiet`: Suppress non-essential output.
- `-v, --verbose`: Enable verbose diagnostic output.
- `--actor <actor>`: Actor identity, e.g. `human` or `agent:antigravity` (overrides `BAKGUARD_ACTOR`).

### Exit Codes

| Exit Code | Meaning | Emitted By |
| :---: | :--- | :--- |
| `0` | Success (`SKIP`, `ALREADY_BACKED_UP`, `OPTIONAL_EPHEMERAL`, or normal command success) | All commands |
| `1` | Runtime, validation, I/O, auth, or verification error | All commands |
| `10` | `BACKUP_RECOMMENDED` (untracked/gitignored) or `BACKUP_REQUIRED` (outside Git) | `bakguard check` |
| `11` | `ADOPT_RECOMMENDED` (path matches legacy backup pattern) | `bakguard check` |
| `20` | `SENSITIVE_BLOCKED` (sensitive snapshot blocked from unencrypted remote) | `bakguard sync push`, `bakguard save --sync` |

### Core Commands

| Command | Purpose |
| :--- | :--- |
| `bakguard init [--encrypt] [--keyfile] [--passphrase-env]` | Initialize `config.yaml`, `host_id`, local CAS vault, and SQLite catalog |
| `bakguard check <path>` | Run deterministic decision gate (`--json` recommended for agents) |
| `bakguard save <path> [--reason] [--class] [--tag] [--exclude] [--sync]` | Capture file/symlink/directory snapshot |
| `bakguard find [query] [--path] [--project] [--host] [--actor] [--tag] [--class] [--hash] [--remote] [--since] [--until] [--limit]` | Search local and remote-only snapshots |
| `bakguard list` (`ls`) `[--project] [--host] [--actor] [--tag] [--class] [--remote] [--limit]` | List recent snapshots |
| `bakguard show <snapshot-id>` | Show full `ManifestV1` metadata, local blob status, and synced remotes |
| `bakguard diff <snapshot-id> [--to]` | Unified diff against current file/directory on disk |
| `bakguard restore <snapshot-id> [--to] [--dry-run] [--mirror] [--no-safety-backup]` | Atomic restore with automatic pre-restore safety snapshot and remote blob hydration |
| `bakguard scan [dir]` | Find legacy ad-hoc backup files |
| `bakguard adopt <path>... [--reason] [--class] [--tag] [--prune-source] [--source-path] [--dry-run]` | Ingest legacy backups into CAS |
| `bakguard remote {add,list,test,remove}` | Manage pre-registered remotes (`add`/`remove` are human-only) |
| `bakguard auth {login,status,logout}` | Manage OAuth2 credentials (`gdrive`, `onedrive`; `login`/`logout` are human-only) |
| `bakguard sync [push\|pull] [--remote] [--all] [--pull-index] [--snapshot] [--allow-plaintext-sensitive]` | Additive union-merge sync between local vault and remotes |
| `bakguard verify [snapshot-id] [--remote]` | Verify manifests, `BKG1` AEAD tags, and plaintext SHA-256 digests |
| `bakguard prune [--remote] [--dry-run] [--class] [--before] [--id]` | Delete expired or explicitly named snapshot manifests |
| `bakguard gc [--remote] [--dry-run] [--grace] [--force-single-host]` | Garbage-collect unreferenced blobs past grace window |
| `bakguard server {start,token create,export-recovery-kit}` | Run and administer the self-hosted AIO server |
| `bakguard ui [--listen 127.0.0.1:0] [--no-open]` | Launch the loopback-only local Web Workbench (human-only; search, visual diff, dry-run/confirmed restore, sync, scan & adopt) |
| `bakguard agent {install,status,uninstall}` | Install/inspect/remove cross-agent Rules, Skill, and opt-in hooks |
| `bakguard hook pre-tool --harness {antigravity,claude}` | PreToolUse stdin/stdout guardrail evaluator |

---

## Security Model

1. **Human-Only Remote Allowlist**: AI agents (`--actor agent:*` or `BAKGUARD_AGENT_MODE=1`) cannot register or remove remotes (`remote add`, `remote remove`), create server tokens (`server token create`), export recovery kits (`server export-recovery-kit`), run interactive OAuth (`auth login`/`logout`), or pass `--allow-plaintext-sensitive`. Agents may only sync to remotes pre-approved by a human.
2. **Sensitive-Data Detection & Exit Code 20**: Files matching secret filename patterns (`.env`, `.env.*`, `.netrc`, `.npmrc`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.kubeconfig`, `id_rsa*`, `id_ed25519*`, `*secret*`, `*credential*`, `*token*`) or text secret patterns (PEM private keys, `ghp_`/`github_pat_`/`sk-`/`AKIA`/`AIza`/`xox*-` tokens, non-placeholder password/token assignments) are tagged `sensitive: true`. Pushing them to unencrypted remotes fails **before any upload** with exit code `20` (unless the target is a `server` remote explicitly configured with `trust_private: true` on a private/TLS-authenticated network).
3. **End-to-End `BKG1` Client-Side Encryption**: Remote stores with `--encrypt` encrypt blobs and manifests client-side using AES-256-GCM (1 MiB chunks, per-blob CSPRNG 8-byte nonce prefix + 4-byte chunk counter, AAD bound to canonical object key, optional Argon2id passphrase wrapping). Cloud drives and untrusted servers see only ciphertext and content-addressed filenames.
4. **Secret Redaction & File Modes**: Config files (`config.yaml`), keyfiles, OAuth tokens, `host_id`, and recovery kits are written atomically with `0600` permissions inside `0700` credential directories. Registered tokens, passphrases, and DEKs are automatically redacted from CLI/JSON/server log output.
5. **Safe GC Locking**: Garbage collection verifies manifest readability across the entire repository, enforces a grace window (`1h` local/server, `24h` object/remote), uses atomic `PutIfAbsent` leases on POSIX/S3/SFTP/WebDAV, and blocks GC on eventually-consistent desktop sync folders (`icloud`, `gdrive-sync`, `onedrive-sync`) unless `--force-single-host` is explicitly passed.

---

## Documentation

- [Engineering Backup Methodology & Agent Workflow](docs/methodology.md) — Decision gate matrix, retention classes, sensitivity rules, and cross-agent Rules/Skill/Hook setup.
- [AIO / Homelab / NAS Setup Guide](docs/aio-setup.md) — Zero-deploy SFTP/WebDAV/S3/SMB setup, zero-migration upgrade to `bakguard server` Docker/systemd, Mode 1 vs Mode 2 encryption, cloud offload, and disaster recovery kits.
- [Mainstream Cloud Drives Setup Guide](docs/cloud-setup.md) — iCloud Drive, Google Drive (Desktop Sync vs Native `drive.file` PKCE), OneDrive (Desktop Sync vs Native `AppFolder` Device Code Flow + M365 Business), WebDAV, and `rclone`.
