# BakGuard Backup Discipline (Always-On)

Use `bakguard` for pre-edit backups instead of ad-hoc files.

1. **No in-place ad-hoc backup files**:
   - NEVER create `*.bak*`, `*.backup*`, `*.orig`, `*.old`, or `*-before-YYYYMMDD*` files via file tools or shell commands (`cp`, `mv`, `>`, `tee`).
   - Do not create `.bakguard/` inside project repositories.
2. **Check before backing up or making risky edits**:
   - Run `bakguard check <path> --json`.
   - Exit `0` (`SKIP`, `ALREADY_BACKED_UP`, `OPTIONAL_EPHEMERAL`): do NOT duplicate backups. For dirty Git-tracked files prefer `git commit`/`git stash`; use `--class ephemeral` only before destructive edits.
   - Exit `10` (`BACKUP_REQUIRED` / `BACKUP_RECOMMENDED`): run `bakguard save <path> --reason "<why>" --actor agent:<name> --json`.
   - Exit `11` (`ADOPT_RECOMMENDED`): ingest legacy backups via `bakguard adopt <path> --reason "<why>" --actor agent:<name> --json`.
3. **Locate, inspect, and recover via CAS**:
   - Use `bakguard find <query> --json`, `bakguard show <id> --json`, `bakguard diff <id> --json`, and `bakguard restore <id> --dry-run --json` before `bakguard restore <id> --json`.
4. **Security boundaries (hard rules)**:
   - NEVER run `bakguard remote add`, `bakguard remote remove`, or pass `--allow-plaintext-sensitive`.
   - NEVER sync sensitive files (`.env`, keys, tokens) to unencrypted remotes (exit `20`).
5. **Full workflow**: Read the `bakguard` skill (`SKILL.md`) for retention tiers, `scan`/`adopt`, and 3-2-1 remote sync recipes.
