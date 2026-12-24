package catalog

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	_ "modernc.org/sqlite"
)

const canonicalTimeLayout = "2006-01-02T15:04:05.000000000Z"

// ErrNotFound indicates the requested snapshot was not found in the catalog.
var ErrNotFound = errors.New("catalog: snapshot not found")

// Catalog manages the pure-Go SQLite + FTS5 local index of snapshots and remotes.
type Catalog struct {
	db *sql.DB
}

// SnapshotSummary holds indexed summary metadata for a snapshot.
type SnapshotSummary struct {
	SnapshotID     string             `json:"snapshot_id"`
	CreatedAt      time.Time          `json:"created_at"`
	HostID         string             `json:"host_id"`
	Hostname       string             `json:"hostname,omitempty"`
	OS             string             `json:"os,omitempty"`
	SourcePath     string             `json:"source_path"`
	SourceType     string             `json:"source_type"`
	ProjectRoot    string             `json:"project_root,omitempty"`
	ProjectName    string             `json:"project_name,omitempty"`
	Reason         string             `json:"reason,omitempty"`
	Actor          string             `json:"actor,omitempty"`
	SessionID      string             `json:"session_id,omitempty"`
	Origin         string             `json:"origin,omitempty"`
	RetentionClass cas.RetentionClass `json:"retention_class"`
	ExpiresAt      *time.Time         `json:"expires_at,omitempty"`
	Tags           []string           `json:"tags,omitempty"`
	Sensitive      bool               `json:"sensitive"`
	ContentHash    string             `json:"content_hash"`
	TotalSize      int64              `json:"total_size"`
	FileCount      int                `json:"file_count"`
	HasLocalBlobs  bool               `json:"has_local_blobs"`
	Remotes        []string           `json:"remotes,omitempty"`
}

// FindQuery filters snapshot search queries against the catalog.
type FindQuery struct {
	Query          string
	SourcePath     string
	PathPrefix     string
	PathGlob       string
	Project        string
	HostID         string
	HostPrefix     string
	Actor          string
	Tag            string
	RetentionClass cas.RetentionClass
	ContentHash    string
	Sensitive      *bool
	HasLocalBlobs  *bool
	Since          time.Time
	Until          time.Time
	Remote         string
	Limit          int
}

// Stats reports aggregate snapshot and deduplicated blob statistics.
type Stats struct {
	SnapshotCount      int64                        `json:"snapshot_count"`
	LocalSnapshotCount int64                        `json:"local_snapshot_count"`
	RemoteOnlyCount    int64                        `json:"remote_only_count"`
	LocalOnlyCount     int64                        `json:"local_only_count"`
	TotalFileCount     int64                        `json:"total_file_count"`
	TotalLogicalSize   int64                        `json:"total_logical_size"`
	UniqueBlobCount    int64                        `json:"unique_blob_count"`
	UniqueBlobSize     int64                        `json:"unique_blob_size"`
	SensitiveCount     int64                        `json:"sensitive_count"`
	ByClass            map[cas.RetentionClass]int64 `json:"by_class,omitempty"`
}

// Open opens or initializes a SQLite FTS5 catalog database at dbPath.
func Open(dbPath string) (*Catalog, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("catalog open: empty db path")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		dir := filepath.Dir(dbPath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("catalog open: create dir %q: %w", dir, err)
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("catalog open: %w", err)
	}
	// SQLite handles concurrent goroutines cleanly with a single pooled writer connection.
	db.SetMaxOpenConns(1)

	if err := initDatabase(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("catalog open: %w", err)
	}
	return &Catalog{db: db}, nil
}

// Close closes the underlying SQLite database handle.
func (c *Catalog) Close() error {
	if c == nil || c.db == nil {
		return nil
	}
	return c.db.Close()
}

// UpsertSnapshot inserts or updates a snapshot manifest and its entries, tags, and FTS5 row
// while preserving existing snapshot_remotes associations.
func (c *Catalog) UpsertSnapshot(m *cas.ManifestV1, hasLocalBlobs bool) error {
	if m == nil {
		return errors.New("catalog upsert: nil manifest")
	}
	if strings.TrimSpace(m.SnapshotID) == "" {
		return errors.New("catalog upsert: empty snapshot_id")
	}

	copyM := *m
	if copyM.SchemaVersion == 0 {
		copyM.SchemaVersion = cas.SchemaVersion
	}
	manifestBytes, err := json.Marshal(copyM)
	if err != nil {
		return fmt.Errorf("catalog upsert: marshal manifest: %w", err)
	}

	var expiresVal any
	if copyM.ExpiresAt != nil {
		expiresVal = formatCanonicalTime(*copyM.ExpiresAt)
	}

	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("catalog upsert: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`
		INSERT INTO snapshots (
			snapshot_id, schema_version, created_at, host_id, hostname, os,
			source_path, source_type, project_root, project_name,
			git_is_repo, git_branch, git_commit, git_dirty, git_file_tracked, git_file_ignored,
			reason, actor, session_id, origin, retention_class, expires_at,
			sensitive, content_hash, total_size, file_count, has_local_blobs, manifest_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(snapshot_id) DO UPDATE SET
			schema_version   = excluded.schema_version,
			created_at       = excluded.created_at,
			host_id          = excluded.host_id,
			hostname         = excluded.hostname,
			os               = excluded.os,
			source_path      = excluded.source_path,
			source_type      = excluded.source_type,
			project_root     = excluded.project_root,
			project_name     = excluded.project_name,
			git_is_repo      = excluded.git_is_repo,
			git_branch       = excluded.git_branch,
			git_commit       = excluded.git_commit,
			git_dirty        = excluded.git_dirty,
			git_file_tracked = excluded.git_file_tracked,
			git_file_ignored = excluded.git_file_ignored,
			reason           = excluded.reason,
			actor            = excluded.actor,
			session_id       = excluded.session_id,
			origin           = excluded.origin,
			retention_class  = excluded.retention_class,
			expires_at       = excluded.expires_at,
			sensitive        = excluded.sensitive,
			content_hash     = excluded.content_hash,
			total_size       = excluded.total_size,
			file_count       = excluded.file_count,
			has_local_blobs  = excluded.has_local_blobs,
			manifest_json    = excluded.manifest_json
	`,
		copyM.SnapshotID,
		copyM.SchemaVersion,
		formatCanonicalTime(copyM.CreatedAt),
		copyM.HostID,
		copyM.Hostname,
		copyM.OS,
		copyM.SourcePath,
		copyM.SourceType,
		copyM.ProjectRoot,
		copyM.ProjectName,
		boolToInt(copyM.Git.IsRepo),
		copyM.Git.Branch,
		copyM.Git.Commit,
		boolToInt(copyM.Git.Dirty),
		boolToInt(copyM.Git.FileTracked),
		boolToInt(copyM.Git.FileIgnored),
		copyM.Reason,
		copyM.Actor,
		copyM.SessionID,
		copyM.Origin,
		string(copyM.RetentionClass),
		expiresVal,
		boolToInt(copyM.Sensitive),
		copyM.ContentHash,
		copyM.TotalSize,
		copyM.FileCount,
		boolToInt(hasLocalBlobs),
		string(manifestBytes),
	)
	if err != nil {
		return fmt.Errorf("catalog upsert: write snapshot: %w", err)
	}

	if _, err := tx.Exec(`DELETE FROM snapshot_entries WHERE snapshot_id = ?`, copyM.SnapshotID); err != nil {
		return fmt.Errorf("catalog upsert: clear entries: %w", err)
	}
	if len(copyM.Entries) > 0 {
		entryStmt, err := tx.Prepare(`INSERT INTO snapshot_entries (snapshot_id, rel_path, size, sha256, is_symlink, sensitive) VALUES (?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return fmt.Errorf("catalog upsert: prepare entry stmt: %w", err)
		}
		for _, e := range copyM.Entries {
			if _, err := entryStmt.Exec(copyM.SnapshotID, e.RelPath, e.Size, e.SHA256, boolToInt(e.IsSymlink), boolToInt(e.Sensitive)); err != nil {
				_ = entryStmt.Close()
				return fmt.Errorf("catalog upsert: insert entry %q: %w", e.RelPath, err)
			}
		}
		if err := entryStmt.Close(); err != nil {
			return fmt.Errorf("catalog upsert: close entry stmt: %w", err)
		}
	}

	if _, err := tx.Exec(`DELETE FROM snapshot_tags WHERE snapshot_id = ?`, copyM.SnapshotID); err != nil {
		return fmt.Errorf("catalog upsert: clear tags: %w", err)
	}
	dedupedTags := dedupeStrings(copyM.Tags)
	if len(dedupedTags) > 0 {
		tagStmt, err := tx.Prepare(`INSERT INTO snapshot_tags (snapshot_id, tag) VALUES (?, ?)`)
		if err != nil {
			return fmt.Errorf("catalog upsert: prepare tag stmt: %w", err)
		}
		for _, tag := range dedupedTags {
			if _, err := tagStmt.Exec(copyM.SnapshotID, tag); err != nil {
				_ = tagStmt.Close()
				return fmt.Errorf("catalog upsert: insert tag %q: %w", tag, err)
			}
		}
		if err := tagStmt.Close(); err != nil {
			return fmt.Errorf("catalog upsert: close tag stmt: %w", err)
		}
	}

	if _, err := tx.Exec(`DELETE FROM snapshots_fts WHERE snapshot_id = ?`, copyM.SnapshotID); err != nil {
		return fmt.Errorf("catalog upsert: clear fts: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO snapshots_fts (snapshot_id, source_path, project_name, reason, tags, actor, host_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		copyM.SnapshotID,
		copyM.SourcePath,
		copyM.ProjectName,
		copyM.Reason,
		strings.Join(dedupedTags, " "),
		copyM.Actor,
		copyM.HostID,
	); err != nil {
		return fmt.Errorf("catalog upsert: insert fts: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("catalog upsert: commit: %w", err)
	}
	return nil
}

// SetHasLocalBlobs updates whether a snapshot's blobs exist in the local CAS vault.
func (c *Catalog) SetHasLocalBlobs(snapshotID string, hasLocal bool) error {
	res, err := c.db.Exec(`UPDATE snapshots SET has_local_blobs = ? WHERE snapshot_id = ?`, boolToInt(hasLocal), snapshotID)
	if err != nil {
		return fmt.Errorf("catalog set has_local_blobs: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("catalog set has_local_blobs: rows affected: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %s", ErrNotFound, snapshotID)
	}
	return nil
}

// MarkRemote records that snapshotID has been synced to remoteName at syncedAt.
func (c *Catalog) MarkRemote(snapshotID, remoteName string, syncedAt time.Time) error {
	if strings.TrimSpace(snapshotID) == "" || strings.TrimSpace(remoteName) == "" {
		return errors.New("catalog mark remote: snapshot_id and remote_name are required")
	}
	if syncedAt.IsZero() {
		syncedAt = time.Now().UTC()
	}

	var exists int
	if err := c.db.QueryRow(`SELECT 1 FROM snapshots WHERE snapshot_id = ?`, snapshotID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %s", ErrNotFound, snapshotID)
		}
		return fmt.Errorf("catalog mark remote: lookup snapshot: %w", err)
	}

	_, err := c.db.Exec(`
		INSERT INTO snapshot_remotes (snapshot_id, remote_name, synced_at)
		VALUES (?, ?, ?)
		ON CONFLICT(snapshot_id, remote_name) DO UPDATE SET synced_at = excluded.synced_at
	`, snapshotID, remoteName, formatCanonicalTime(syncedAt))
	if err != nil {
		return fmt.Errorf("catalog mark remote: %w", err)
	}
	return nil
}

// GetSnapshot retrieves the full manifest, has_local_blobs flag, and synced remote names.
func (c *Catalog) GetSnapshot(id string) (*cas.ManifestV1, bool, []string, error) {
	var manifestJSON string
	var hasLocal int
	err := c.db.QueryRow(`SELECT manifest_json, has_local_blobs FROM snapshots WHERE snapshot_id = ?`, id).Scan(&manifestJSON, &hasLocal)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return nil, false, nil, fmt.Errorf("catalog get snapshot: %w", err)
	}

	var m cas.ManifestV1
	if err := json.Unmarshal([]byte(manifestJSON), &m); err != nil {
		return nil, false, nil, fmt.Errorf("catalog get snapshot %s: parse manifest json: %w", id, err)
	}

	rows, err := c.db.Query(`SELECT remote_name FROM snapshot_remotes WHERE snapshot_id = ? ORDER BY remote_name ASC`, id)
	if err != nil {
		return nil, false, nil, fmt.Errorf("catalog get snapshot %s: query remotes: %w", id, err)
	}
	defer func() { _ = rows.Close() }()

	var remotes []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, false, nil, fmt.Errorf("catalog get snapshot %s: scan remote: %w", id, err)
		}
		remotes = append(remotes, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, nil, fmt.Errorf("catalog get snapshot %s: iterate remotes: %w", id, err)
	}

	return &m, hasLocal != 0, remotes, nil
}

// Find queries snapshots matching all non-zero filters in q, ordered newest first.
func (c *Catalog) Find(q FindQuery) ([]SnapshotSummary, error) {
	var (
		joins []string
		where []string
		args  []any
	)

	if ftsQuery := sanitizeFTS5Query(q.Query); ftsQuery != "" {
		joins = append(joins, `JOIN snapshots_fts f ON f.snapshot_id = s.snapshot_id`)
		where = append(where, `snapshots_fts MATCH ?`)
		args = append(args, ftsQuery)
	}
	if q.SourcePath != "" {
		where = append(where, `s.source_path = ?`)
		args = append(args, q.SourcePath)
	}
	if q.PathPrefix != "" {
		where = append(where, `s.source_path GLOB ?`)
		args = append(args, escapeSQLiteGlob(q.PathPrefix)+"*")
	}
	if q.PathGlob != "" {
		where = append(where, `s.source_path GLOB ?`)
		args = append(args, q.PathGlob)
	}
	if q.Project != "" {
		where = append(where, `s.project_name = ?`)
		args = append(args, q.Project)
	}
	if q.HostID != "" {
		where = append(where, `s.host_id = ?`)
		args = append(args, q.HostID)
	}
	if q.HostPrefix != "" {
		where = append(where, `s.host_id LIKE ? ESCAPE '\' AND s.host_id GLOB ?`)
		args = append(args, escapeSQLiteLike(q.HostPrefix)+"%", escapeSQLiteGlob(q.HostPrefix)+"*")
	}
	if q.Actor != "" {
		where = append(where, `s.actor = ?`)
		args = append(args, q.Actor)
	}
	if q.Tag != "" {
		where = append(where, `EXISTS (SELECT 1 FROM snapshot_tags t WHERE t.snapshot_id = s.snapshot_id AND t.tag = ?)`)
		args = append(args, q.Tag)
	}
	if q.RetentionClass != "" {
		where = append(where, `s.retention_class = ?`)
		args = append(args, string(q.RetentionClass))
	}
	if q.ContentHash != "" {
		where = append(where, `s.content_hash = ?`)
		args = append(args, q.ContentHash)
	}
	if q.Sensitive != nil {
		where = append(where, `s.sensitive = ?`)
		args = append(args, boolToInt(*q.Sensitive))
	}
	if q.HasLocalBlobs != nil {
		where = append(where, `s.has_local_blobs = ?`)
		args = append(args, boolToInt(*q.HasLocalBlobs))
	}
	if !q.Since.IsZero() {
		where = append(where, `s.created_at >= ?`)
		args = append(args, formatCanonicalTime(q.Since))
	}
	if !q.Until.IsZero() {
		where = append(where, `s.created_at <= ?`)
		args = append(args, formatCanonicalTime(q.Until))
	}
	if q.Remote != "" {
		where = append(where, `EXISTS (SELECT 1 FROM snapshot_remotes r WHERE r.snapshot_id = s.snapshot_id AND r.remote_name = ?)`)
		args = append(args, q.Remote)
	}

	var qb strings.Builder
	qb.WriteString(`SELECT s.snapshot_id, s.created_at, s.host_id, s.hostname, s.os, s.source_path, s.source_type,
		s.project_root, s.project_name, s.reason, s.actor, s.session_id, s.origin,
		s.retention_class, s.expires_at, s.sensitive, s.content_hash, s.total_size, s.file_count, s.has_local_blobs
		FROM snapshots s`)
	for _, j := range joins {
		qb.WriteByte(' ')
		qb.WriteString(j)
	}
	if len(where) > 0 {
		qb.WriteString(` WHERE `)
		qb.WriteString(strings.Join(where, " AND "))
	}
	qb.WriteString(` ORDER BY s.created_at DESC, s.snapshot_id DESC`)
	if q.Limit > 0 {
		qb.WriteString(` LIMIT ?`)
		args = append(args, q.Limit)
	}

	return c.querySummaries(qb.String(), args...)
}

// FindUnexpiredBySourceHash returns the newest local unexpired snapshot matching
// sourcePath and contentHash, or (nil, nil) if none exists.
func (c *Catalog) FindUnexpiredBySourceHash(sourcePath, contentHash string, now time.Time) (*SnapshotSummary, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	query := `SELECT s.snapshot_id, s.created_at, s.host_id, s.hostname, s.os, s.source_path, s.source_type,
		s.project_root, s.project_name, s.reason, s.actor, s.session_id, s.origin,
		s.retention_class, s.expires_at, s.sensitive, s.content_hash, s.total_size, s.file_count, s.has_local_blobs
		FROM snapshots s
		WHERE s.source_path = ? AND s.content_hash = ? AND s.has_local_blobs = 1
		  AND (s.expires_at IS NULL OR s.expires_at > ?)
		ORDER BY s.created_at DESC, s.snapshot_id DESC
		LIMIT 1`
	results, err := c.querySummaries(query, sourcePath, contentHash, formatCanonicalTime(now))
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return nil, nil
	}
	return &results[0], nil
}

// FindUnexpiredSnapshotID implements policy.UnexpiredLookup, returning the matching
// local unexpired snapshot ID and true when found, or ("", false, nil) otherwise.
func (c *Catalog) FindUnexpiredSnapshotID(sourcePath, contentHash string, now time.Time) (string, bool, error) {
	sum, err := c.FindUnexpiredBySourceHash(sourcePath, contentHash, now)
	if err != nil {
		return "", false, err
	}
	if sum == nil {
		return "", false, nil
	}
	return sum.SnapshotID, true, nil
}

// ListExpired returns all snapshots whose expires_at timestamp is at or before now.
func (c *Catalog) ListExpired(now time.Time) ([]SnapshotSummary, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	query := `SELECT s.snapshot_id, s.created_at, s.host_id, s.hostname, s.os, s.source_path, s.source_type,
		s.project_root, s.project_name, s.reason, s.actor, s.session_id, s.origin,
		s.retention_class, s.expires_at, s.sensitive, s.content_hash, s.total_size, s.file_count, s.has_local_blobs
		FROM snapshots s
		WHERE s.expires_at IS NOT NULL AND s.expires_at <= ?
		ORDER BY s.expires_at ASC, s.created_at ASC`
	return c.querySummaries(query, formatCanonicalTime(now))
}

// DeleteSnapshot removes a snapshot and its associated entries, tags, remotes, and FTS5 record.
func (c *Catalog) DeleteSnapshot(id string) error {
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("catalog delete snapshot: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM snapshots_fts WHERE snapshot_id = ?`, id); err != nil {
		return fmt.Errorf("catalog delete snapshot %s: delete fts: %w", id, err)
	}
	if _, err := tx.Exec(`DELETE FROM snapshots WHERE snapshot_id = ?`, id); err != nil {
		return fmt.Errorf("catalog delete snapshot %s: delete row: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("catalog delete snapshot %s: commit: %w", id, err)
	}
	return nil
}

// Stats computes aggregate snapshot counts and deduplicated blob statistics.
func (c *Catalog) Stats() (Stats, error) {
	var st Stats
	err := c.db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN s.has_local_blobs = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN s.has_local_blobs = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN s.has_local_blobs = 1 AND NOT EXISTS (SELECT 1 FROM snapshot_remotes sr WHERE sr.snapshot_id = s.snapshot_id) THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(s.file_count), 0),
			COALESCE(SUM(s.total_size), 0),
			COALESCE(SUM(CASE WHEN s.sensitive = 1 THEN 1 ELSE 0 END), 0)
		FROM snapshots s
	`).Scan(
		&st.SnapshotCount,
		&st.LocalSnapshotCount,
		&st.RemoteOnlyCount,
		&st.LocalOnlyCount,
		&st.TotalFileCount,
		&st.TotalLogicalSize,
		&st.SensitiveCount,
	)
	if err != nil {
		return Stats{}, fmt.Errorf("catalog stats: aggregate snapshots: %w", err)
	}

	err = c.db.QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(blob_size), 0)
		FROM (
			SELECT MAX(size) AS blob_size
			FROM snapshot_entries
			WHERE sha256 != ''
			GROUP BY sha256
		)
	`).Scan(&st.UniqueBlobCount, &st.UniqueBlobSize)
	if err != nil {
		return Stats{}, fmt.Errorf("catalog stats: aggregate blobs: %w", err)
	}

	rows, err := c.db.Query(`SELECT retention_class, COUNT(*) FROM snapshots GROUP BY retention_class`)
	if err != nil {
		return Stats{}, fmt.Errorf("catalog stats: group by class: %w", err)
	}
	defer func() { _ = rows.Close() }()

	st.ByClass = make(map[cas.RetentionClass]int64)
	for rows.Next() {
		var cls string
		var cnt int64
		if err := rows.Scan(&cls, &cnt); err != nil {
			return Stats{}, fmt.Errorf("catalog stats: scan class count: %w", err)
		}
		st.ByClass[cas.RetentionClass(cls)] = cnt
	}
	if err := rows.Err(); err != nil {
		return Stats{}, fmt.Errorf("catalog stats: iterate class counts: %w", err)
	}
	return st, nil
}

// HasBlobForHostPrefix reports whether sha256Hex is referenced by at least one
// indexed snapshot whose host_id starts with hostPrefix.
func (c *Catalog) HasBlobForHostPrefix(sha256Hex, hostPrefix string) (bool, error) {
	rows, err := c.db.Query(`
		SELECT DISTINCT s.host_id
		FROM snapshot_entries e
		JOIN snapshots s ON s.snapshot_id = e.snapshot_id
		WHERE e.sha256 = ?
	`, sha256Hex)
	if err != nil {
		return false, fmt.Errorf("catalog has blob for host prefix: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var hostID string
		if err := rows.Scan(&hostID); err != nil {
			return false, fmt.Errorf("catalog has blob for host prefix: scan: %w", err)
		}
		if hostPrefix == "" || strings.HasPrefix(hostID, hostPrefix) {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("catalog has blob for host prefix: iterate: %w", err)
	}
	return false, nil
}

// AllowedBlobsForHostPrefix returns a map of unique blob SHA-256 -> logical size
// referenced by snapshots whose host_id starts with hostPrefix.
func (c *Catalog) AllowedBlobsForHostPrefix(hostPrefix string) (map[string]int64, error) {
	rows, err := c.db.Query(`
		SELECT s.host_id, e.sha256, MAX(e.size)
		FROM snapshot_entries e
		JOIN snapshots s ON s.snapshot_id = e.snapshot_id
		WHERE e.sha256 != ''
		GROUP BY s.host_id, e.sha256
	`)
	if err != nil {
		return nil, fmt.Errorf("catalog allowed blobs for host prefix: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]int64)
	for rows.Next() {
		var hostID, sha string
		var sz int64
		if err := rows.Scan(&hostID, &sha, &sz); err != nil {
			return nil, fmt.Errorf("catalog allowed blobs for host prefix: scan: %w", err)
		}
		if hostPrefix != "" && !strings.HasPrefix(hostID, hostPrefix) {
			continue
		}
		if prev, ok := out[sha]; !ok || sz > prev {
			out[sha] = sz
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("catalog allowed blobs for host prefix: iterate: %w", err)
	}
	return out, nil
}

func (c *Catalog) querySummaries(query string, args ...any) ([]SnapshotSummary, error) {
	rows, err := c.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("catalog query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SnapshotSummary
	for rows.Next() {
		var (
			s          SnapshotSummary
			createdStr string
			expiresStr sql.NullString
			retClass   string
			sensInt    int
			localInt   int
		)
		if err := rows.Scan(
			&s.SnapshotID,
			&createdStr,
			&s.HostID,
			&s.Hostname,
			&s.OS,
			&s.SourcePath,
			&s.SourceType,
			&s.ProjectRoot,
			&s.ProjectName,
			&s.Reason,
			&s.Actor,
			&s.SessionID,
			&s.Origin,
			&retClass,
			&expiresStr,
			&sensInt,
			&s.ContentHash,
			&s.TotalSize,
			&s.FileCount,
			&localInt,
		); err != nil {
			return nil, fmt.Errorf("catalog scan summary: %w", err)
		}

		parsedCreated, err := time.Parse(time.RFC3339Nano, createdStr)
		if err != nil {
			return nil, fmt.Errorf("catalog parse created_at %q: %w", createdStr, err)
		}
		s.CreatedAt = parsedCreated.UTC()
		s.RetentionClass = cas.RetentionClass(retClass)
		s.Sensitive = sensInt != 0
		s.HasLocalBlobs = localInt != 0
		if expiresStr.Valid && expiresStr.String != "" {
			parsedExp, err := time.Parse(time.RFC3339Nano, expiresStr.String)
			if err != nil {
				return nil, fmt.Errorf("catalog parse expires_at %q: %w", expiresStr.String, err)
			}
			t := parsedExp.UTC()
			s.ExpiresAt = &t
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("catalog iterate summaries: %w", err)
	}

	if err := c.attachTagsAndRemotes(out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Catalog) attachTagsAndRemotes(items []SnapshotSummary) error {
	if len(items) == 0 {
		return nil
	}

	idxByID := make(map[string]int, len(items))
	placeholders := make([]string, len(items))
	args := make([]any, len(items))
	for i := range items {
		idxByID[items[i].SnapshotID] = i
		placeholders[i] = "?"
		args[i] = items[i].SnapshotID
	}
	inClause := strings.Join(placeholders, ",")

	tagRows, err := c.db.Query(
		fmt.Sprintf(`SELECT snapshot_id, tag FROM snapshot_tags WHERE snapshot_id IN (%s) ORDER BY tag ASC`, inClause),
		args...,
	)
	if err != nil {
		return fmt.Errorf("catalog query tags: %w", err)
	}
	defer func() { _ = tagRows.Close() }()

	for tagRows.Next() {
		var id, tag string
		if err := tagRows.Scan(&id, &tag); err != nil {
			return fmt.Errorf("catalog scan tag: %w", err)
		}
		if idx, ok := idxByID[id]; ok {
			items[idx].Tags = append(items[idx].Tags, tag)
		}
	}
	if err := tagRows.Err(); err != nil {
		return fmt.Errorf("catalog iterate tags: %w", err)
	}

	remRows, err := c.db.Query(
		fmt.Sprintf(`SELECT snapshot_id, remote_name FROM snapshot_remotes WHERE snapshot_id IN (%s) ORDER BY remote_name ASC`, inClause),
		args...,
	)
	if err != nil {
		return fmt.Errorf("catalog query remotes: %w", err)
	}
	defer func() { _ = remRows.Close() }()

	for remRows.Next() {
		var id, rem string
		if err := remRows.Scan(&id, &rem); err != nil {
			return fmt.Errorf("catalog scan remote: %w", err)
		}
		if idx, ok := idxByID[id]; ok {
			items[idx].Remotes = append(items[idx].Remotes, rem)
		}
	}
	if err := remRows.Err(); err != nil {
		return fmt.Errorf("catalog iterate remotes: %w", err)
	}
	return nil
}

// sanitizeFTS5Query quotes every whitespace-separated term so FTS5 syntax
// operators and punctuation (., /, -, :, ") never cause syntax errors.
func sanitizeFTS5Query(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(fields))
	for _, f := range fields {
		prefix := false
		if strings.HasSuffix(f, "*") && len(f) > 1 {
			prefix = true
			f = strings.TrimSuffix(f, "*")
		}
		cleaned := strings.ReplaceAll(f, `"`, "")
		if cleaned == "" {
			continue
		}
		tok := `"` + cleaned + `"`
		if prefix {
			tok += "*"
		}
		quoted = append(quoted, tok)
	}
	return strings.Join(quoted, " ")
}

func escapeSQLiteLike(prefix string) string {
	var b strings.Builder
	b.Grow(len(prefix))
	for i := 0; i < len(prefix); i++ {
		switch prefix[i] {
		case '\\', '%', '_':
			b.WriteByte('\\')
			b.WriteByte(prefix[i])
		default:
			b.WriteByte(prefix[i])
		}
	}
	return b.String()
}

func escapeSQLiteGlob(prefix string) string {
	var b strings.Builder
	b.Grow(len(prefix))
	for i := 0; i < len(prefix); i++ {
		switch prefix[i] {
		case '*', '?', '[':
			b.WriteByte('[')
			b.WriteByte(prefix[i])
			b.WriteByte(']')
		default:
			b.WriteByte(prefix[i])
		}
	}
	return b.String()
}

func formatCanonicalTime(t time.Time) string {
	return t.UTC().Format(canonicalTimeLayout)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
