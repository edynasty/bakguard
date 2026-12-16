---
name: bakguard
description: Engineering backup discipline using bakguard CLI — deterministic check gate, deduplicated CAS snapshots, search/diff/restore, legacy backup adoption, and encrypted 3-2-1 remote sync.
---

# BakGuard Agent Runbook

Always prefer `--json` for machine-readable output and deterministic exit codes.
Never leave `*.bak*`, `*.backup*`, `*.orig`, `*.old`, or `*-before-YYYYMMDD*` files in workspaces or system directories.

## 1. Decision Gate (`bakguard check <path> --json`)

Run `bakguard check <path> --json` before modifying critical configs or untracked files:

| Verdict | Exit Code | Meaning | Required Agent Action |
| :--- | :---: | :--- | :--- |
| `SKIP` | `0` | Git-tracked and clean | Do NOT back up; Git already preserves it. |
| `ALREADY_BACKED_UP` | `0` | Identical unexpired local snapshot exists | Reuse `existing_snapshot_id`. Do NOT duplicate. |
| `OPTIONAL_EPHEMERAL` | `0` | Git-tracked with uncommitted edits | Prefer `git commit` or `git stash`; save `--class ephemeral` only before risky edits. |
| `BACKUP_RECOMMENDED` | `10` | Git-ignored or untracked inside repo | Run `bakguard save <path> --reason "<why>" --class working --actor agent:<name> --json`. |
| `BACKUP_REQUIRED` | `10` | Outside any Git repository | Run `bakguard save <path> --reason "<why>" --class working --actor agent:<name> --json`. |
| `ADOPT_RECOMMENDED` | `11` | Legacy `*.bak*` / `*.orig` / `*.old` file | Run `bakguard adopt <path> --reason "adopt legacy backup" --actor agent:<name> --json`. |
| `SENSITIVE_BLOCKED` | `20` | Sensitive snapshot pushed to unencrypted remote | Use an encrypted remote or `trust_private` server; NEVER pass `--allow-plaintext-sensitive`. |

## 2. Core `--json` Command Recipes

```bash
# Initialize vault (once per host; add --encrypt for encrypted local vault)
bakguard init --json

# Check whether a file or directory needs backup
bakguard check /etc/nginx/nginx.conf --json

# Save snapshot with reason, retention class, tags, and actor
bakguard save /path/to/file --reason "before proxy rule refactor" --class working --tag ops --actor agent:antigravity --json

# Search snapshots across local and synced remote-only index
bakguard find "nginx" --tag ops --limit 20 --json
bakguard list --class working --json
bakguard show <snapshot-id> --json

# Diff snapshot against disk and restore safely
bakguard diff <snapshot-id> --json
bakguard restore <snapshot-id> --dry-run --json
bakguard restore <snapshot-id> --json

# Discover and adopt scattered legacy backups
bakguard scan /path/to/dir --json
bakguard adopt /path/to/foo.yaml.bak.20261216 --prune-source --reason "migrate legacy bak" --actor agent:antigravity --json
```

## 3. Retention Classes

- `ephemeral` (`7d`): short-lived scratch safety points before risky refactors on dirty Git files.
- `working` (`30d`, default): operational configs, `.env` files, scripts, untracked assets.
- `milestone` (`180d`): major upgrades, schema migrations, stable baseline checkpoints.
- `archive` (no expiry): permanent compliance/release baselines.

## 4. Safe Restore Checklist

1. Locate the exact snapshot using `bakguard find` and verify metadata with `bakguard show <id> --json`.
2. Inspect differences first: `bakguard diff <id> --json` (or `--to <alternate-path>`).
3. Preview changes: `bakguard restore <id> --dry-run --json`.
4. Directory restores default to **overlay** (updating snapshot files without deleting newer unrelated files). Use `--mirror` only when exact deletion of extra files is intended and verified via `--dry-run`.
5. `bakguard restore` automatically takes a pre-restore safety snapshot when overwriting an existing target, and hydrates remote-only blobs on demand from configured remotes (`server` -> private -> cloud).

## 5. AIO & Cloud Sync Workflow (3-2-1)

- **Allowlist enforcement**: Remotes are registered by humans only (`bakguard remote add ...`); agents are forbidden from running `remote add`, `remote remove`, or `--allow-plaintext-sensitive`.
- **Inspect remotes**: `bakguard remote list --json` and `bakguard remote test <name> --json`.
- **Additive sync**:
  - Push local snapshots: `bakguard sync push --remote <name> --json`
  - Pull cross-host index only (for `find` + on-demand `restore`): `bakguard sync pull --remote <name> --pull-index --json`
  - Pull full snapshots locally: `bakguard sync pull --remote <name> --json`
- **Sensitive files**: Files matching secret patterns (`.env`, `*.pem`, `*.key`, token assignments) are marked `sensitive: true`. Pushing them to unencrypted remotes fails with exit code `20`.
- **Maintenance**: `bakguard verify --json`, `bakguard prune --dry-run --json`, `bakguard gc --dry-run --json` (note Desktop Sync remotes require `--force-single-host` for GC).
