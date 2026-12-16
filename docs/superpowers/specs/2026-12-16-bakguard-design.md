# BakGuard (`bakguard`) — AI-Native Engineering Backup & Recovery System Design

- **Repository (planned):** `github.com/edynasty/bakguard`
- **Local Workspace Path:** `/Users/tangxingpeng/IdeaProjects/me/bakguard`
- **Date:** 2026-12-16
- **Status:** Ready for Approval (Builder-Check Reviewed)

---

## 1. Intent & Why

AI coding and operations agents routinely leave unnecessary, scattered backup files (`Flower_SS_merged.yaml.bak.20261215`, `hooks.json.bak_20261203`, `*.orig`, `*.old`, `.agentrouter-headers-before-20261110.json`) directly inside project repositories, home directories, and system config folders — even when Git already tracks the file cleanly.

This causes four recurring engineering problems:
1. **Unnecessary churn**: Agents back up files already cleanly tracked by Git instead of relying on VCS.
2. **Workspace pollution**: Ad-hoc `.bak` files clutter git status, configs, and operational directories.
3. **Zero findability & lifecycle**: Backups have no structured metadata (why it was taken, which agent created it, what Git commit it came from, or when it should expire) and are hard to find, diff, or safely restore later.
4. **Fragmented storage & security risk**: Developers want local instant backups, private homelab/AIO server backups (via standard protocols or a lightweight self-hosted server), and mainstream personal cloud drive backups (iCloud Drive, Google Drive, OneDrive) — without leaking `.env` files or private keys in plaintext to third-party clouds.

**BakGuard** solves this as an open-source **CLI + Optional Self-Hosted Server + Cross-Agent Rules, Skill & Guardrail Hook** that applies software-engineering methodology to AI-assisted backups.

---

## 2. Goals, Non-Goals, and Anti-Goals

### Goals
- **Engineering Decision Gate (`check`)**: Deterministically decide whether a file or directory actually needs a backup based on Git state, existing identical snapshots, legacy-backup detection, and secret sensitivity.
- **Unified Content-Addressed Storage (CAS)**: Identical repository layout (`blobs/`, `manifests/`, `repo.json`, `locks/`) across local disk, generic private server protocols, `bakguard server`, and cloud drives, with SHA-256 deduplication, zstd compression, and streaming chunked AES-256-GCM encryption.
- **Three Storage Tiers (3-2-1 Ready)**:
  1. **Local Vault**: Offline-first local CAS + pure-Go SQLite FTS5 catalog.
  2. **Private Server / AIO**:
     - *Zero-deploy standard protocols*: SFTP, WebDAV, S3-compatible (MinIO / RustFS / Garage / Aliyun OSS / Cloudflare R2 / AWS S3), and mounted SMB/NFS/local paths.
     - *Optional enhanced server (`bakguard server`)*: Single Go binary + multi-arch Docker image (`linux/amd64` + `linux/arm64`) that points at the same AIO storage directory to add cross-machine real-time search API, scoped Bearer tokens, server-side GC/retention, optional server-to-cloud background replication, and a lightweight embedded Web UI.
  3. **Mainstream Personal Cloud Drives (First-Class Native + Long-Tail)**:
     - **iCloud Drive**: Native macOS CloudDocs discovery + `.icloud` evicted stub detection & `brctl download` hydration.
     - **Google Drive**: Two explicit modes — **Desktop Sync** (`gdrive-sync`, zero-auth auto-discovery) and **Native Drive API v3** (`gdrive`, non-sensitive least-privilege `drive.file` default or `drive.appdata`, OAuth2 PKCE, no paid CASA restricted-scope audit).
     - **OneDrive**: Two explicit modes — **Desktop Sync** (`onedrive-sync`, zero-auth auto-discovery) and **Native Microsoft Graph API** (`onedrive`, `Files.ReadWrite.AppFolder` Device Code Flow for personal accounts + optional M365 Business mode).
     - **Long-tail clouds**: Built-in WebDAV (Nutstore/坚果云, Nextcloud, OpenList/AList) and `rclone` adapter (Dropbox, Box, Mega, Proton Drive, 70+ providers).
- **Agent-First Ergonomics & Findability**:
  - Every CLI command supports `--json` with deterministic exit codes and machine-actionable fields.
  - Fast search (`find`) across local and synced remote-only snapshots by original path, glob, project, host, reason, actor, tag, retention class, hash, and time range; direct `diff` against disk; atomic checksum-verified `restore` (fetching remote blobs on demand when needed) with automatic pre-restore safety snapshot.
  - `scan` & `adopt` to discover and safely ingest legacy scattered `.bak`/`.orig`/`.old` files into the managed vault.
- **Cross-Agent Rules, Skill & Guardrail**:
  - One-command `bakguard agent install` installing concise Rules, full `SKILL.md`, and opt-in PreToolUse guardrail hook (`bakguard hook pre-tool`).

### Non-Goals
- Whole-disk / OS bare-metal image backups (use Time Machine, Proxmox Backup Server, or Restic).
- Replacing Git for normal version control of tracked source files.
- Real-time continuous folder synchronization daemon (like Syncthing).
- Maintaining 70 custom cloud provider SDKs in-tree.

### Anti-Goals
- **No workspace littering**: Never create `.bakguard/` inside user project repositories by default.
- **No silent secret leakage**: Never upload detected sensitive files (`.env`, private keys, credentials) to any unencrypted remote/cloud by default; never allow agents to pass arbitrary unregistered remote URLs (remote allowlist only).
- **No destructive restore/adopt/gc**: Never overwrite on restore without a pre-restore safety snapshot, never delete source files on `adopt --prune-source` without read-back SHA-256 verification, and never run unsafe multi-host GC on eventually-consistent Desktop Sync folders.
- **No bloated Rules**: Always-on rule stays under ~60 lines (~600 tokens); full SOP lives in on-demand `SKILL.md`.

---

## 3. Approaches Considered

| Approach | Summary | Trade-offs | Status |
| :--- | :--- | :--- | :--- |
| **A: Unified CAS + Generic Protocols + `rclone` + Optional Server** | Local CAS + SFTP/WebDAV/S3/sync-dir + `rclone` for cloud APIs + optional server. | Lowest maintenance, but makes Google Drive & OneDrive headless API feel second-class (requires external `rclone`). | Refined into **A+** |
| **A+ (Selected): Unified CAS + Native Top-3 Clouds + AIO Generic Protocols + Optional Server + `rclone` Long-Tail** | Same CAS core and AIO dual-mode, PLUS first-class native iCloud, Google Drive (`drive.file` non-sensitive), and OneDrive (`AppFolder` Device Code), with WebDAV + `rclone` covering the long tail. | Best out-of-the-box developer UX for mainstream clouds without CASA restricted-scope audit burden; works offline; AIO works Day 1 via standard protocols and upgrades cleanly to Docker Server. | **Selected** |
| **B: Full Native SDKs for All Cloud Drives** | Build native OAuth2 SDKs in-tree for every cloud drive without `rclone`. | Unbounded SDK & OAuth maintenance burden; iCloud still requires local sync directory anyway. | Rejected |
| **C: Server-First Centralized Architecture** | CLI talks only to a mandatory private server; server pushes to clouds. | High adoption barrier for solo open-source users and poor offline behavior. (In A+, running `bakguard server` with server-to-cloud offload gives this workflow optionally.) | Rejected as mandatory |

---

## 4. Constraints & Decisions

### Decided by User / Context
- **Open-source project** at `/Users/tangxingpeng/IdeaProjects/me/bakguard` (`github.com/edynasty/bakguard`).
- **Three backup tiers**: Local, Private Server (AIO via generic protocols + optional lightweight server), Mainstream Cloud Drives (iCloud Drive, Google Drive, OneDrive + long tail).
- **AIO hardware/runtime context**: User's AIO is x86_64 (`linux/amd64`, Proxmox VE 9 + fnOS NAS + Docker + Tailscale), while dev laptop is Apple Silicon (`darwin/arm64`). Go cross-compilation and multi-arch Docker builds (`linux/amd64`, `linux/arm64`) are mandatory.
- **Local agent installation**: Install Rules to `~/.gemini/config/rules/` and Skill to `~/.agents/skills/bakguard/` (plus support for Claude Code, Codex, Cursor, OpenCode).

### Architect Calls Made (Reviewable by User)
1. **Project Name & Stack**: `bakguard`, Go 1.24+, single binary (CLI + Server), pure-Go SQLite (`modernc.org/sqlite`, zero CGO), `klauspost/compress/zstd`, stdlib `crypto/aes` + `golang.org/x/crypto/argon2`, `pkg/sftp`, stdlib `net/http` for WebDAV/S3 SigV4/GDrive/OneDrive, `cobra`, `yaml.v3`, `oklog/ulid/v2`.
2. **Default Paths**:
   - Config: `~/.config/bakguard/config.yaml` (`BAKGUARD_CONFIG` / `--config`)
   - Local vault & catalog: `~/.local/share/bakguard/` (`vault/` + `catalog.db`, `BAKGUARD_DATA_DIR`)
   - Credentials & keyfiles: `~/.config/bakguard/credentials/` (`0700` dir, `0600` files, never logged/emitted in `--json`).
3. **Encryption & Key Topology (Reconciling Mode 1, Mode 2, Zero-Migration, and Server-to-Cloud Offload)**:
   - **Independent per-repo DEK**: Local vault (default unencrypted for zero-friction offline use; `--encrypt` opt-in) and each remote have their own `repo.json` & DEK (stored locally as `0600` keyfile under `~/.config/bakguard/credentials/<remote>.key` or unlocked via `BAKGUARD_KEYFILE` / `BAKGUARD_PASSPHRASE` env var — no CGO keychain dependency required for unattended agent/cron/Docker operation). When two repos share the same `key_id`, `syncer` copies raw blobs; otherwise it streams decrypt → SHA-256 verify → re-encrypt with target DEK.
   - **Mode 1 (Client-side E2E Encrypted — default for all Cloud & untrusted passive remotes)**: Both `blobs/` and `manifests/` are encrypted in streaming `BKG1` envelopes before leaving localhost.
   - **Mode 2 (Trusted Private Server — `bakguard server` over HTTPS/Tailscale)**: Clients send zstd-compressed plaintext `BKG1` blobs (`flags: zstd`) + JSON manifests over TLS + Bearer token. Server verifies `SHA-256(decompressed)` on `PUT /api/v1/blobs/{sha256}`, optionally encrypts blobs at rest using `server.yaml`'s `at_rest_keyfile`, and indexes JSON manifests into `server-index.db`.
   - **Zero-Migration Upgrade Rule on AIO**:
     - If an AIO directory started unencrypted via SFTP/WebDAV/SMB (trusted LAN/Tailscale), pointing `bakguard server` at it indexes all existing `manifests/` and serves `blobs/` with zero migration.
     - If an AIO directory started in Mode 1 (E2E encrypted), pointing `bakguard server` at it works in two explicit modes: (a) **indexed mode** if `repo_keyfile` is provided in `server.yaml` (explicitly granting the trusted AIO server read access to decrypt and index manifests), or (b) **opaque blob-relay mode** without the keyfile (server stores/serves encrypted blobs and manifests without indexing metadata).
   - **Server-to-Cloud Offload**: Downstream cloud remotes configured in `server.yaml` use their own E2E encryption key (`cloud_keyfile` / passphrase). `bakguard server export-recovery-kit` exports the disaster-recovery key & remote config so backups can be restored directly from Cloud even if the AIO is lost.
4. **Streaming Chunked `BKG1` Format (No RAM Ceiling)**:
   - `BKG1` uses streaming framed AES-256-GCM (1 MiB chunks, Rogaway STREAM construction) so multi-hundred-MB files (DB dumps, configs, archives) encrypt/decrypt/verify with bounded ~2 MiB memory. Soft safety cap defaults to `1 GiB` per file (`max_file_size` configurable) to stop agents from accidentally snapshotting huge VM images/ISOs.
5. **Multi-Host GC Safety**:
   - `Store` exposes an optional `AtomicLocker` interface (`PutIfAbsent` via `O_CREATE|O_EXCL` on Local/SFTP and `If-None-Match: *` on S3/WebDAV).
   - **Desktop Sync remotes (`icloud`, `gdrive-sync`, `onedrive-sync`)** disallow multi-host `gc` by default (preventing eventual-consistency deletion races) unless `--force-single-host` is passed, and passive remotes use a `24h` default grace window (`1h` on single-host local vault and `bakguard server`). Authoritative multi-host GC runs on `bakguard server`.
6. **Additive 3-2-1 Sync, Per-Tier Retention & Remote-Only Catalog**:
   - `bakguard sync` is strictly **additive** (union-merge): pruning local ephemeral snapshots never auto-deletes AIO or cloud copies; remote pruning is explicit (`bakguard prune --remote <name>`).
   - Each remote may define per-tier retention TTL overrides in `config.yaml` (falling back to `ManifestV1.expires_at`).
   - `catalog.db` tracks `has_local_blobs` and `snapshot_remotes`. `bakguard sync --pull-index` imports manifests from other hosts into local `catalog.db` as remote-only entries; `find` searches them seamlessly, and `diff`/`restore` fetches required blobs on demand from the closest available remote (`local` → `server`/AIO → `cloud`).
7. **Cloud Drive Interoperability & Account Scopes**:
   - Desktop Sync (`gdrive-sync`, `onedrive-sync`) and Native API (`gdrive`, `onedrive`) are **distinct, explicitly non-interoperable remote types** (because Google `drive.file` only sees files created by that exact OAuth Client ID, and `drive.appdata` is invisible to Desktop Sync).
   - Native Google Drive defaults to `drive.file` (user-visible `BakGuard/` folder, non-sensitive scope, no CASA audit; `drive.appdata` optional). BYO Google Desktop OAuth accepts both `client_id` and `client_secret` (required by Google's token endpoint even with PKCE), plus build-time ldflags support for an official public client.
   - Native OneDrive defaults to `account_type: personal` (`/me/drive/special/approot`, `Files.ReadWrite.AppFolder`, Device Code Flow — works over SSH), with optional `account_type: business` (`/me/drive/root:/Apps/BakGuard`, `Files.ReadWrite`) for M365 Work/School.
8. **Directory Snapshot Semantics**:
   - `restore` on an existing directory defaults to **overlay** (safe: updates snapshot files, leaves newer unrelated files intact); `--mirror` is explicit opt-in and previewed in `--dry-run`.
   - `save <dir>` skips default VCS/build/dependency clutter (`.git/`, `node_modules/`, `vendor/`, `.venv/`, `target/`, `dist/`; override with `--no-default-excludes` / `--exclude`) while **explicitly including gitignored config/secret files like `.env`**. Symlinks are stored as symlink entries (never dereferenced outside root) and target-validated on restore.
   - `check <dir>` returns both a per-file breakdown and an aggregate worst-case verdict (`BACKUP_REQUIRED` > `BACKUP_RECOMMENDED` > `ADOPT_RECOMMENDED` > `OPTIONAL_EPHEMERAL` > `ALREADY_BACKED_UP` > `SKIP`).
9. **Agent Boundary & Guardrail Hook**:
   - `bakguard save` is local-only by default; optional `auto_sync_remotes` in `config.yaml` runs best-effort post-save sync without ever failing the local save.
   - Human-only actions (`remote add/remove`, `--allow-plaintext-sensitive`) reject execution if `--actor agent:*` or `BAKGUARD_AGENT_MODE=1` is set.
   - Guardrail hook is a fast native subcommand `bakguard hook pre-tool --harness antigravity|claude`, inspecting both file-write tool paths and shell `cp`/`mv` backup patterns. `bakguard agent install` installs Rules + `SKILL.md` by default; wiring `hooks.json` / `~/.claude/settings.json` is strictly opt-in via `--with-hook` (backing up the existing hook file via `bakguard` itself and merging only the `"bakguard-guardrail"` key).
10. **Phased Delivery into One Complete Open-Source Release**:
    - Built in two verified milestones inside the same repository so M1 is immediately runnable end-to-end and M2 completes the full open-source release:
      - **Milestone 1 (Core CLI + Local + AIO Generic Protocols + Cloud Sync-Dir + Agent Kit)**: Streaming `BKG1` CAS, SQLite FTS5 catalog, decision gate, `save`/`find`/`show`/`diff`/`restore`/`scan`/`adopt`/`verify`/`prune`/`gc`, Local/Mount/iCloud/GDrive-Sync/OneDrive-Sync/SFTP/WebDAV/S3/`rclone` adapters, `agent install` + `hook pre-tool`, unit & backend contract tests.
      - **Milestone 2 (Native Cloud OAuth2 APIs + AIO Self-Hosted Server & Web UI + Multi-Arch Docker & Docs)**: Native Google Drive REST v3 (`drive.file`) + OneDrive Graph (`AppFolder` Device Code) + `auth` commands, `bakguard server` (HTTP API v1, RBAC tokens, reindexer, server-to-cloud offload, embedded Web UI), multi-arch `Dockerfile` + `docker-compose.yml`, docs (`README.md`, `aio-setup.md`, `cloud-setup.md`, `methodology.md`), CI workflow, and live local install to `~/.gemini/config/rules/` + `~/.agents/skills/bakguard/`.

---

## 5. Core Technical Design

### 5.1 Storage Abstraction & Unified CAS Format

```go
type Store interface {
    Name() string
    Type() string // local, mount, icloud, gdrive-sync, gdrive, onedrive-sync, onedrive, sftp, webdav, s3, server, rclone
    Put(ctx context.Context, key string, r io.Reader, size int64) error
    Get(ctx context.Context, key string) (io.ReadCloser, error)
    Stat(ctx context.Context, key string) (ObjectInfo, error)
    List(ctx context.Context, prefix string) ([]ObjectInfo, error)
    Delete(ctx context.Context, key string) error
    Ping(ctx context.Context) error
}

// Optional interface implemented by Local, SFTP, S3, WebDAV for atomic lock creation.
type AtomicLocker interface {
    PutIfAbsent(ctx context.Context, key string, r io.Reader, size int64) error
}
```

#### Unified Repository Layout (`schema_version: 1`)
```text
<repo-root>/
├── repo.json                              # repo_id, schema_version, encryption {mode, key_id, kdf, salt, wrapped_dek}
├── blobs/
│   └── sha256/
│       └── <h[0:2]>/<h[2:4]>/<sha256>     # Streaming BKG1 envelope (zstd + optional chunked AES-256-GCM)
├── manifests/
│   └── <host_id>/
│       └── <snapshot_id>.json             # Plain JSON or BKG1 encrypted JSON envelope
└── locks/
    └── gc-<lock_id>.json                  # Advisory/atomic GC lock {lock_id, host_id, pid, created_at, expires_at}
```

#### Streaming `BKG1` Wire Format (Bounded RAM, Tamper-Proof)
- Header:
  - Bytes `0..3`: Magic `BKG1`
  - Byte `4`: Version `0x01`
  - Byte `5`: Flags (`bit 0`: zstd compressed, `bit 1`: AES-256-GCM chunk-encrypted)
  - Bytes `6..9`: `uint32_be` plaintext chunk size (default `1048576` = 1 MiB)
  - If encrypted: Bytes `10..17`: 8-byte CSPRNG `nonce_prefix`
- Body (when encrypted): sequence of frames `[4B uint32_be frame_len][1B frame_flags (bit 0 = is_final)][ciphertext + 16B GCM tag]`:
  - Per-chunk 12-byte nonce: `nonce_prefix (8B) || uint32_be(chunk_index)`
  - Per-chunk AAD: `"bkg1:" + objectKey + ":" + strconv.Itoa(chunk_index) + (is_final ? ":final" : "")`
  - Rejects reordering, truncation, extension, and cross-key blob swapping while streaming with ~2 MiB peak RAM.
- Body (when unencrypted): raw (or zstd-compressed) stream immediately after byte 9.

#### Snapshot Manifest Schema (`ManifestV1`)
```json
{
  "schema_version": 1,
  "snapshot_id": "01K5X8M4R9A2B3C4D5E6F7G8H9",
  "created_at": "2026-12-16T03:00:00Z",
  "host_id": "macbook-pro-m4",
  "hostname": "tang-mac.local",
  "os": "darwin",
  "source_path": "/Users/tangxingpeng/IdeaProjects/me/aio/Flower_SS_merged.yaml",
  "source_type": "file",
  "project_root": "/Users/tangxingpeng/IdeaProjects/me/aio",
  "project_name": "aio",
  "git": {
    "is_repo": true,
    "branch": "main",
    "commit": "a1b2c3d4",
    "dirty": true,
    "file_tracked": false,
    "file_ignored": true
  },
  "reason": "before updating krtls proxy urltest routing rules",
  "actor": "agent:antigravity",
  "session_id": "9005d94d",
  "origin": "agent",
  "retention_class": "working",
  "expires_at": "2027-01-15T03:00:00Z",
  "tags": ["aio", "proxy-config"],
  "sensitive": true,
  "sensitivity_reasons": ["secret_token_pattern"],
  "content_hash": "sha256:...",
  "total_size": 226940,
  "file_count": 1,
  "entries": [
    {
      "rel_path": "Flower_SS_merged.yaml",
      "mode": 420,
      "mod_time": "2026-12-15T13:58:00Z",
      "size": 226940,
      "sha256": "e3b0c442...",
      "is_symlink": false,
      "sensitive": true
    }
  ]
}
```

### 5.2 Engineering Decision Gate (`bakguard check <path>`)

| Verdict | Exit Code | Condition | Action |
| :--- | :---: | :--- | :--- |
| `SKIP` | `0` | Inside Git repo, tracked, clean working tree, not a legacy backup file. | Do not back up; Git commit `<sha>` already preserves this file. |
| `ALREADY_BACKED_UP` | `0` | Identical `content_hash` already exists in local vault for this `source_path` and is unexpired. | Reuse existing `snapshot_id`. |
| `OPTIONAL_EPHEMERAL` | `0` | Inside Git repo, tracked, with uncommitted local modifications (`dirty`). | Prefer `git commit`/`git stash`; only call `bakguard save --class ephemeral` before a destructive edit. |
| `BACKUP_RECOMMENDED` | `10` | Inside Git repo, untracked or gitignored (`.env`, local configs, ops exports). | Run `bakguard save <path> --reason ... --class working`. |
| `BACKUP_REQUIRED` | `10` | Outside any Git repository (`~/.gemini/config/hooks.json`, `/etc/nginx/...`). | Run `bakguard save <path> --reason ... --class working`. |
| `ADOPT_RECOMMENDED` | `11` | Matches legacy ad-hoc backup naming (`*.bak*`, `*.backup*`, `*.orig`, `*.old`, `*-before-YYYYMMDD*`). | Run `bakguard adopt <path>`. |

**Sensitivity Classifier**:
- Filename patterns: `.env`, `.env.*`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `id_rsa*`, `id_ed25519*`, `*secret*`, `*credential*`, `*token*`, `*.kubeconfig`, `.netrc`, `.npmrc`.
- Content scan (first 64 KB of non-binary text): PEM private key headers, common API/cloud token formats, high-density `password:`/`secret:`/`api_key:` assignments.
- When `sensitive == true`: `sync` / `save --sync` blocks upload to any unencrypted remote (except TLS-authenticated `bakguard server` with `trust_private: true`) with exit code `20` (`ERR_SENSITIVE_PLAINTEXT_BLOCKED`).

### 5.3 Retention Classes, Catalog, Scan/Adopt & CLI Surface

- **Retention Classes**: `ephemeral` (`7d`), `working` (`30d`), `milestone` (`180d`), `archive` (no expiry).
- **SQLite FTS5 Catalog (`catalog.db`)**: tables `snapshots` (includes `has_local_blobs`), `snapshot_entries`, `snapshot_tags`, `snapshot_remotes`, and `snapshots_fts`.
- **CLI Commands** (all support `--json`, `--config`, `--quiet`, `--verbose`):
  - `init`, `check`, `save`, `find`, `list`, `show`, `diff`, `restore`
  - `scan`, `adopt`
  - `remote add|list|test|remove`, `auth login|status|logout`
  - `sync [push|pull]`, `verify`, `prune`, `gc`
  - `server start|export-recovery-kit|token create`
  - `agent install|status|uninstall`, `hook pre-tool`

### 5.4 Self-Hosted Server (`bakguard server`)

- Single Go binary (`bakguard server start`) + multi-arch `Dockerfile` (`linux/amd64` + `linux/arm64`) + `deploy/docker-compose.yml` + `deploy/systemd/bakguard-server.service`.
- Multi-token Bearer auth (`sha256` token hashes, `read`/`write`/`admin` scopes, optional `host_prefix` isolation).
- HTTP API v1:
  - `GET /api/v1/health`
  - `HEAD|PUT|GET /api/v1/blobs/{sha256}` (validates 64-hex SHA-256, verifies decompressed SHA-256 on Mode 2 uploads)
  - `POST|GET /api/v1/snapshots`, `GET|DELETE /api/v1/snapshots/{id}`
  - `GET /api/v1/stats`, `POST /api/v1/gc`, `POST /api/v1/admin/reindex`
- Optional downstream cloud offload worker (`server.yaml` `offload` config) replicating encrypted snapshots to `gdrive`/`onedrive`/`s3`/`webdav`/`rclone`.
- Embedded zero-CDN Web UI (`embed.FS`): token login, host/project/reason search, snapshot inspector, storage & dedup stats.

### 5.5 Cross-Agent Integration (`agent install` & `hook pre-tool`)

- **Always-On Rule (`bakguard-backup-discipline.md`, <= 50 lines)**: bans in-place `*.bak*`/`*.orig`/`*.old`, mandates `bakguard check` → `bakguard save --reason`, mandates `bakguard find`/`diff`/`restore`, bans unapproved remotes & plaintext sensitive overrides.
- **On-Demand Skill (`skills/bakguard/SKILL.md`)**: complete decision tree, JSON command recipes, retention guide, `scan`/`adopt` runbook, restore checklist, AIO/Cloud sync guide.
- **Opt-In PreToolUse Guardrail (`bakguard hook pre-tool --harness antigravity|claude`)**:
  - Antigravity `hooks.json` schema (`PreToolUse`, matcher `write_file|edit_file|run_command|mcp_agy-fast_fast_apply_edits`, emits strict camelCase `{"decision":"deny","reason":"..."}`).
  - Claude Code `PreToolUse` schema (`Write|Edit|Bash`).
  - Installed only when `--with-hook` is passed; safely merges only the `"bakguard-guardrail"` entry after backing up existing config via `bakguard`.

---

## 6. Project Structure

```text
bakguard/
├── cmd/bakguard/main.go
├── internal/
│   ├── cli/                         # Cobra commands, --json envelope, exit codes
│   ├── config/                      # YAML config, remote allowlist, defaults
│   ├── crypto/                      # Streaming BKG1 chunked AEAD, Argon2id, zstd
│   ├── cas/                         # Repo init, blob Put/Get/Verify, manifest I/O, locks
│   ├── catalog/                     # Pure-Go SQLite + FTS5 catalog & queries
│   ├── policy/                      # Decision gate (Git + sensitivity + dedup + legacy)
│   ├── snapshot/                    # Save, diff, atomic restore, scan, adopt, prune, gc
│   ├── syncer/                      # Additive delta push/pull, multi-host index sync
│   ├── store/                       # Store & AtomicLocker + adapters:
│   │   ├── local/                   # Local / mounted SMB/NFS
│   │   ├── icloud/                  # macOS iCloud Drive + .icloud stub hydration
│   │   ├── gdrive/                  # Google Drive Desktop Sync + REST v3 (drive.file/appdata PKCE)
│   │   ├── onedrive/                # OneDrive Desktop Sync + Graph API (AppFolder Device Code + Business)
│   │   ├── sftp/                    # SSH/SFTP adapter
│   │   ├── webdav/                  # WebDAV adapter
│   │   ├── s3/                      # S3-compatible SigV4 adapter
│   │   ├── serverclient/            # HTTP(S) client for bakguard server
│   │   ├── rclone/                  # rclone CLI bridge adapter
│   │   └── storetest/               # Reusable backend contract test suite
│   ├── server/                      # HTTP API v1, auth, reindexer, cloud offload, embedded Web UI
│   └── agentkit/                    # Embedded Rules, SKILL.md, hook pre-tool, multi-harness installer
├── deploy/
│   ├── Dockerfile                   # Multi-arch linux/amd64 + linux/arm64
│   ├── docker-compose.yml           # Ready-to-run AIO compose template
│   └── systemd/bakguard-server.service
├── docs/
│   ├── superpowers/specs/
│   ├── aio-setup.md
│   ├── cloud-setup.md
│   └── methodology.md
├── .github/workflows/ci.yml
├── Makefile
├── README.md
└── LICENSE                          # MIT
```

---

## 7. Security Model Summary

1. **Remote Allowlist**: Agents can only target remotes pre-registered in `config.yaml`; `remote add/remove` rejects agent mode.
2. **Sensitive-File Plaintext Block**: Exit code `20` if a sensitive file is synced to an unencrypted remote; override rejected in agent mode.
3. **Least-Privilege Cloud OAuth**: Google Drive uses non-sensitive `drive.file`/`drive.appdata`; OneDrive personal uses `Files.ReadWrite.AppFolder`.
4. **Streaming Chunked AEAD**: AES-256-GCM with per-chunk nonce and `objectKey:chunkIdx[:final]` AAD prevents eavesdropping, tampering, truncation, and blob swapping.
5. **Path & Symlink Safety**: Strict relative-path normalization, no `..` traversal, symlink target validation.
6. **Zero Secret Leakage**: Tokens, passphrases, and keys are redacted from logs, errors, and `--json` outputs.

---

## 8. What's Left to the Builder

- Exact Go helper structure for minimal S3 SigV4 signing (prefer stdlib `net/http` + HMAC-SHA256 SigV4 to keep binary small and dependency-lean).
- Exact visual polish of the zero-CDN embedded Web UI.
- Exact SQLite schema migration numbering (`PRAGMA user_version`) and test fixture helpers.
- Exact GitHub Actions CI matrix steps.
