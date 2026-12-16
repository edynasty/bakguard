# Software-Engineering Backup Methodology for AI Agents

BakGuard treats pre-edit backups as a **deterministic software-engineering discipline**, not an ad-hoc file-copying reflex.

---

## 1. The Core Problem

When AI coding/ops agents modify sensitive or unversioned files (`nginx.conf`, `docker-compose.yml`, `.env`, systemd units, local scripts), they frequently create inline copies (`nginx.conf.bak`, `config.yaml.orig`, `env-before-20261216`). Those copies:

- Pollute repositories and system config directories (`sites-enabled/*.bak` can even break parsers!).
- Lack metadata (who created them, why, which Git commit they diverged from, or when to expire).
- Leak secrets when copied outside protected paths or synced to unencrypted cloud folders.
- Cannot be deduplicated, diffed uniformly, or hydrated across hosts.

BakGuard replaces inline `.bak` creation with three invariants:
1. **Never create legacy backup files** (`*.bak*`, `*.backup*`, `*.orig`, `*.old`, `*-before-YYYYMMDD*`) or `.bakguard/` inside projects.
2. **Consult the Decision Gate (`bakguard check <path> --json`)** before modifying critical or untracked targets.
3. **Store snapshots in the CAS vault** with explicit `--reason`, `--class`, and `--actor`, synced off-host over encrypted 3-2-1 remotes.

---

## 2. Deterministic Decision Gate (`bakguard check`)

`bakguard check <path> --json` evaluates four signals:
1. Whether an identical unexpired snapshot already exists in the local SQLite catalog (`content_hash` + `source_path`).
2. Whether the filename matches a legacy backup naming pattern (`IsLegacyBackupName`).
3. Git repository state (`IsRepo`, `FileTracked`, `FileIgnored`, `Dirty`, `Commit`).
4. Sensitivity classification (`Sensitive`, `SensitivityReasons`).

### Decision Matrix

| Verdict | Exit Code | Condition | Required Agent / Human Action |
| :--- | :---: | :--- | :--- |
| `SKIP` | `0` | Tracked in Git and working tree is clean | **Do not back up.** Git commit already preserves this exact state. |
| `ALREADY_BACKED_UP` | `0` | Identical unexpired local snapshot exists | **Do not duplicate.** Reference `existing_snapshot_id`. |
| `OPTIONAL_EPHEMERAL` | `0` | Tracked in Git with uncommitted local changes | Prefer `git commit` or `git stash`. Only save `--class ephemeral` (`7d`) before risky/destructive edits. |
| `BACKUP_RECOMMENDED` | `10` | Inside Git repo, but untracked or `.gitignore`d | Run `bakguard save <path> --reason "<why>" --class working --actor agent:<name> --json`. |
| `BACKUP_REQUIRED` | `10` | Outside any Git repository | Run `bakguard save <path> --reason "<why>" --class working --actor agent:<name> --json`. |
| `ADOPT_RECOMMENDED` | `11` | Matches legacy `*.bak*`, `*.orig`, `*.old`, `*-before-YYYYMMDD*` pattern | Run `bakguard adopt <path> --reason "<why>" --actor agent:<name> --json`. |

For directories, `bakguard check` evaluates every non-excluded file (skipping `.git`, `node_modules`, `vendor`, `.venv`, `target`, `dist`) and aggregates to the highest-precedence verdict (`BACKUP_REQUIRED` > `BACKUP_RECOMMENDED` > `ADOPT_RECOMMENDED` > `OPTIONAL_EPHEMERAL` > `ALREADY_BACKED_UP` > `SKIP`).

---

## 3. Retention Classes

Every snapshot carries a retention class and calculated `expires_at`:

| Class | Default TTL | Intended Use |
| :--- | :---: | :--- |
| `ephemeral` | `7d` | Short-lived scratch checkpoints before risky refactors on dirty Git-tracked files |
| `working` | `30d` (default) | Operational configs, `.env` files, untracked scripts, pre-edit safety points |
| `milestone` | `180d` | Schema migrations, major service upgrades, release cutovers, pre-hook backups |
| `archive` | Never expires | Compliance baselines, golden configurations, permanent records |

Remotes can override TTLs per class via `retention_overrides` in `config.yaml` during `bakguard prune --remote <name>`.

---

## 4. Sensitivity Classification & Exit Code `20`

BakGuard inspects both filenames and the first `64 KiB` of regular non-binary files:

- **Filename patterns**: `.env`, `.env.*`, `.netrc`, `.npmrc`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.kubeconfig`, `id_rsa*`, `id_ed25519*`, `*secret*`, `*credential*`, `*token*`.
- **Content patterns**: PEM private key headers (`-----BEGIN ... PRIVATE KEY-----`), known API token formats (`ghp_`, `github_pat_`, `sk-`, `AKIA`, `AIza`, `xox*-`), and non-placeholder assignments (`password=...`, `api_key=...`, `secret:...`, etc., ignoring comments and placeholders like `<token>`, `$ENV_VAR`, `changeme`, `redacted`).

When `manifest.Sensitive == true`:
- `bakguard sync push` and `bakguard save --sync` **abort before uploading any blob or manifest** with **exit code `20`** (`SENSITIVE_BLOCKED`) if the target remote is unencrypted, unless:
  - The remote is `type: server` with `trust_private: true` (a TLS-authenticated private AIO server), OR
  - A human explicitly passes `--allow-plaintext-sensitive` (strictly forbidden in agent mode).
- Sensitivity reason tags never record raw secret values.

---

## 5. Agent-Mode Guardrails

Agent mode is active whenever `--actor agent` / `--actor agent:<name>` (or `BAKGUARD_ACTOR=agent:...`) is set, or `BAKGUARD_AGENT_MODE=1` / `true`.

In agent mode, BakGuard hard-blocks mutating security/allowlist operations:
- `bakguard remote add` / `bakguard remote remove`
- `bakguard auth login` / `bakguard auth logout`
- `bakguard server token create` / `bakguard server export-recovery-kit`
- `bakguard sync --allow-plaintext-sensitive`

All other workflows (`check`, `save`, `find`, `list`, `show`, `diff`, `restore`, `scan`, `adopt`, `sync push/pull`, `verify`, `prune`, `gc`) work seamlessly with `--json` output and automatic secret redaction.

---

## 6. Cross-Agent Rules, Skill & Opt-In Guardrail Hook

Install BakGuard's embedded discipline assets across AI coding harnesses with one command:

```bash
# Install Rules + Skill (safe, zero-overhead default)
bakguard agent install --harness all

# Preview paths without modifying disk
bakguard agent install --harness all --dry-run

# Inspect current installation across all harnesses
bakguard agent status
```

Installed locations by harness:

| Harness | Rule File | Skill File | Optional Hook Config (`--with-hook`) |
| :--- | :--- | :--- | :--- |
| `antigravity` | `~/.gemini/config/rules/bakguard-backup-discipline.md` | `~/.agents/skills/bakguard/SKILL.md` | `~/.gemini/config/hooks.json` (`bakguard-guardrail` key) |
| `claude` | `~/.claude/rules/bakguard-backup-discipline.md` | `~/.claude/skills/bakguard/SKILL.md` | `~/.claude/settings.json` (`hooks.PreToolUse` entry) |
| `codex` | `~/.codex/rules/bakguard-backup-discipline.md` | `~/.agents/skills/bakguard/SKILL.md` | — |
| `cursor` | `~/.cursor/rules/bakguard-backup-discipline.mdc` | `~/.agents/skills/bakguard/SKILL.md` | — |
| `opencode` | `~/.config/opencode/rules/bakguard-backup-discipline.md` | `~/.agents/skills/bakguard/SKILL.md` | — |

### Opt-In `PreToolUse` Guardrail Hook (`--with-hook`)

For Antigravity and Claude Code, passing `--with-hook` installs a deterministic `PreToolUse` hook backed by `bakguard hook pre-tool --harness <antigravity|claude>`:

- Inspects file write/edit tool calls (`write_file`, `edit_file`, `write_to_file`, `replace_file_content`, `multi_replace_file_content`, `mcp_agy-fast_fast_apply_edits`, `Write`, `Edit`, `MultiEdit`) and shell commands (`run_command`, `Bash`, including `cp`, `mv`, `install`, `tee`, shell redirections `>`, `>>`, `>|`, `&>`, and `sh -c`/`env -S` wrappers).
- Denies creating legacy backup filenames (`*.bak*`, `*.backup*`, `*.orig`, `*.old`, `*-before-YYYYMMDD*`) and instructs the agent to run `bakguard check` and `bakguard save` instead.
- Before modifying an existing hook config file (`hooks.json` or `settings.json`), `bakguard agent install --with-hook` automatically takes a `milestone` backup snapshot of that hook config in your local BakGuard vault.
- Uninstalling (`bakguard agent uninstall --harness <name>`) removes only BakGuard's rule, skill, and hook entry while preserving all sibling hooks and settings.
