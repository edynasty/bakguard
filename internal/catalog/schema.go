package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const currentSchemaVersion = 1

const schemaDDL = `
CREATE TABLE IF NOT EXISTS snapshots (
    snapshot_id      TEXT PRIMARY KEY,
    schema_version   INTEGER NOT NULL,
    created_at       TEXT NOT NULL,
    host_id          TEXT NOT NULL,
    hostname         TEXT NOT NULL DEFAULT '',
    os               TEXT NOT NULL DEFAULT '',
    source_path      TEXT NOT NULL,
    source_type      TEXT NOT NULL,
    project_root     TEXT NOT NULL DEFAULT '',
    project_name     TEXT NOT NULL DEFAULT '',
    git_is_repo      INTEGER NOT NULL DEFAULT 0,
    git_branch       TEXT NOT NULL DEFAULT '',
    git_commit       TEXT NOT NULL DEFAULT '',
    git_dirty        INTEGER NOT NULL DEFAULT 0,
    git_file_tracked INTEGER NOT NULL DEFAULT 0,
    git_file_ignored INTEGER NOT NULL DEFAULT 0,
    reason           TEXT NOT NULL DEFAULT '',
    actor            TEXT NOT NULL DEFAULT '',
    session_id       TEXT NOT NULL DEFAULT '',
    origin           TEXT NOT NULL DEFAULT '',
    retention_class  TEXT NOT NULL,
    expires_at       TEXT,
    sensitive        INTEGER NOT NULL DEFAULT 0,
    content_hash     TEXT NOT NULL,
    total_size       INTEGER NOT NULL DEFAULT 0,
    file_count       INTEGER NOT NULL DEFAULT 0,
    has_local_blobs  INTEGER NOT NULL DEFAULT 1,
    manifest_json    TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_snapshots_created_at ON snapshots(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_snapshots_source_hash ON snapshots(source_path, content_hash);
CREATE INDEX IF NOT EXISTS idx_snapshots_host_id ON snapshots(host_id);
CREATE INDEX IF NOT EXISTS idx_snapshots_project_name ON snapshots(project_name);
CREATE INDEX IF NOT EXISTS idx_snapshots_retention_class ON snapshots(retention_class);
CREATE INDEX IF NOT EXISTS idx_snapshots_expires_at ON snapshots(expires_at);

CREATE TABLE IF NOT EXISTS snapshot_entries (
    snapshot_id TEXT NOT NULL REFERENCES snapshots(snapshot_id) ON DELETE CASCADE,
    rel_path    TEXT NOT NULL,
    size        INTEGER NOT NULL DEFAULT 0,
    sha256      TEXT NOT NULL DEFAULT '',
    is_symlink  INTEGER NOT NULL DEFAULT 0,
    sensitive   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (snapshot_id, rel_path)
);

CREATE INDEX IF NOT EXISTS idx_snapshot_entries_sha256 ON snapshot_entries(sha256);

CREATE TABLE IF NOT EXISTS snapshot_tags (
    snapshot_id TEXT NOT NULL REFERENCES snapshots(snapshot_id) ON DELETE CASCADE,
    tag         TEXT NOT NULL,
    PRIMARY KEY (snapshot_id, tag)
);

CREATE INDEX IF NOT EXISTS idx_snapshot_tags_tag ON snapshot_tags(tag);

CREATE TABLE IF NOT EXISTS snapshot_remotes (
    snapshot_id TEXT NOT NULL REFERENCES snapshots(snapshot_id) ON DELETE CASCADE,
    remote_name TEXT NOT NULL,
    synced_at   TEXT NOT NULL,
    PRIMARY KEY (snapshot_id, remote_name)
);

CREATE VIRTUAL TABLE IF NOT EXISTS snapshots_fts USING fts5(
    snapshot_id UNINDEXED,
    source_path,
    project_name,
    reason,
    tags,
    actor,
    host_id
);
`

const initBusyMaxAttempts = 25

func isTransientBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked") ||
		strings.Contains(msg, "sqlite_busy")
}

func initDatabase(db *sql.DB) error {
	var lastErr error
	for attempt := range initBusyMaxAttempts {
		lastErr = initDatabaseOnce(db)
		if lastErr == nil {
			return nil
		}
		if !isTransientBusyError(lastErr) || attempt == initBusyMaxAttempts-1 {
			return lastErr
		}
		delay := time.Duration(attempt+1) * 15 * time.Millisecond
		if delay > 200*time.Millisecond {
			delay = 200 * time.Millisecond
		}
		time.Sleep(delay)
	}
	return lastErr
}

func initDatabaseOnce(db *sql.DB) error {
	// Configure busy_timeout first so any subsequent WAL switch or schema migration waits cleanly.
	for _, pragma := range []string{
		"PRAGMA busy_timeout=15000;",
		"PRAGMA foreign_keys=ON;",
	} {
		if _, err := db.Exec(pragma); err != nil {
			return fmt.Errorf("exec %s: %w", pragma, err)
		}
	}

	var journalMode string
	if err := db.QueryRow("PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		return fmt.Errorf("read journal_mode: %w", err)
	}
	if !strings.EqualFold(journalMode, "wal") && !strings.EqualFold(journalMode, "memory") {
		if _, err := db.Exec("PRAGMA journal_mode=WAL;"); err != nil {
			return fmt.Errorf("exec PRAGMA journal_mode=WAL;: %w", err)
		}
	}

	var version int
	if err := db.QueryRow("PRAGMA user_version;").Scan(&version); err != nil {
		return fmt.Errorf("read user_version: %w", err)
	}
	if version > currentSchemaVersion {
		return fmt.Errorf("unsupported catalog schema version %d (want <= %d)", version, currentSchemaVersion)
	}
	if version == currentSchemaVersion {
		return nil
	}

	// Acquire a write lock upfront via BEGIN IMMEDIATE so concurrent opens queue on busy_timeout
	// instead of triggering SQLite's deferred SHARED->RESERVED deadlock error.
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection for schema migration: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE;"); err != nil {
		return fmt.Errorf("begin schema migration: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, "ROLLBACK;")
		}
	}()

	if err := conn.QueryRowContext(ctx, "PRAGMA user_version;").Scan(&version); err != nil {
		return fmt.Errorf("re-read user_version: %w", err)
	}
	if version > currentSchemaVersion {
		return fmt.Errorf("unsupported catalog schema version %d (want <= %d)", version, currentSchemaVersion)
	}
	if version == currentSchemaVersion {
		if _, err := conn.ExecContext(ctx, "COMMIT;"); err != nil {
			return fmt.Errorf("commit noop schema migration: %w", err)
		}
		committed = true
		return nil
	}

	if _, err := conn.ExecContext(ctx, schemaDDL); err != nil {
		return fmt.Errorf("apply schema DDL: %w", err)
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d;", currentSchemaVersion)); err != nil {
		return fmt.Errorf("set user_version: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "COMMIT;"); err != nil {
		return fmt.Errorf("commit schema migration: %w", err)
	}
	committed = true
	return nil
}
