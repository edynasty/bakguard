package snapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/bakguard/internal/cas"
)

// RestoreOptions configures snapshot restoration to the local filesystem.
type RestoreOptions struct {
	SnapshotID     string
	To             string
	DryRun         bool
	Mirror         bool
	NoSafetyBackup bool
	Actor          string
	SessionID      string
}

// RestoreResult summarizes what Restore modified or would modify (in DryRun).
type RestoreResult struct {
	SnapshotID       string   `json:"snapshot_id"`
	TargetPath       string   `json:"target_path"`
	SourceType       string   `json:"source_type"`
	DryRun           bool     `json:"dry_run"`
	Mirror           bool     `json:"mirror"`
	SafetySnapshotID string   `json:"safety_snapshot_id,omitempty"`
	RestoredFiles    []string `json:"restored_files,omitempty"`
	RestoredSymlinks []string `json:"restored_symlinks,omitempty"`
	DeletedFiles     []string `json:"deleted_files,omitempty"`
}

// Restore restores snapshotID to opts.To (or manifest.SourcePath) after validating all
// manifest paths and symlink targets, taking an automatic pre-restore safety snapshot
// when the destination already exists.
func (e *Engine) Restore(ctx context.Context, opts RestoreOptions) (*RestoreResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil {
		return nil, errors.New("snapshot restore: nil engine")
	}

	m, hasLocal, err := e.resolveManifest(ctx, opts.SnapshotID)
	if err != nil {
		return nil, fmt.Errorf("snapshot restore: %w", err)
	}

	// Review Focus #2: validate EVERY rel_path, symlink target, and SHA-256 BEFORE touching disk.
	if err := validateManifestEntries(m); err != nil {
		return nil, fmt.Errorf("snapshot restore: %w", err)
	}

	dest := strings.TrimSpace(opts.To)
	if dest == "" {
		dest = m.SourcePath
	}
	if strings.TrimSpace(dest) == "" {
		return nil, errors.New("snapshot restore: empty target path")
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return nil, fmt.Errorf("snapshot restore: resolve destination %q: %w", dest, err)
	}

	if m.SourceType != "dir" {
		return e.restoreSingle(ctx, m, hasLocal, absDest, opts)
	}
	return e.restoreDir(ctx, m, hasLocal, absDest, opts)
}

func (e *Engine) restoreSingle(ctx context.Context, m *cas.ManifestV1, hasLocal bool, absDest string, opts RestoreOptions) (*RestoreResult, error) {
	entry := m.Entries[0]
	targetPath := absDest
	destInfo, statErr := os.Lstat(targetPath)
	if statErr == nil && destInfo.IsDir() {
		if strings.TrimSpace(opts.To) == "" {
			return nil, fmt.Errorf("snapshot restore: cannot overwrite directory %q with single file snapshot", targetPath)
		}
		targetPath = filepath.Join(targetPath, filepath.Base(entry.RelPath))
		destInfo, statErr = os.Lstat(targetPath)
	}
	if statErr != nil && !os.IsNotExist(statErr) {
		return nil, fmt.Errorf("snapshot restore: stat %q: %w", targetPath, statErr)
	}
	if statErr == nil && destInfo.IsDir() {
		return nil, fmt.Errorf("snapshot restore: destination %q is a directory", targetPath)
	}

	res := &RestoreResult{
		SnapshotID: m.SnapshotID,
		TargetPath: targetPath,
		SourceType: m.SourceType,
		DryRun:     opts.DryRun,
		Mirror:     opts.Mirror,
	}
	if entry.IsSymlink {
		res.RestoredSymlinks = []string{entry.RelPath}
	} else {
		res.RestoredFiles = []string{entry.RelPath}
	}
	if opts.DryRun {
		return res, nil
	}

	if !opts.NoSafetyBackup && statErr == nil {
		safetyM, err := e.Save(ctx, SaveOptions{
			Path:           targetPath,
			Reason:         "pre-restore safety snapshot before restoring " + m.SnapshotID,
			RetentionClass: cas.RetentionWorking,
			Actor:          opts.Actor,
			SessionID:      opts.SessionID,
		})
		if err != nil {
			return nil, fmt.Errorf("snapshot restore: safety snapshot failed: %w", err)
		}
		res.SafetySnapshotID = safetyM.SnapshotID
	}

	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return nil, fmt.Errorf("snapshot restore: mkdir parent of %q: %w", targetPath, err)
	}
	if err := e.writeRestoredEntry(ctx, m.SnapshotID, hasLocal, entry, targetPath); err != nil {
		return nil, fmt.Errorf("snapshot restore: %w", err)
	}
	return res, nil
}

func (e *Engine) restoreDir(ctx context.Context, m *cas.ManifestV1, hasLocal bool, absDest string, opts RestoreOptions) (*RestoreResult, error) {
	destInfo, statErr := os.Lstat(absDest)
	if statErr != nil && !os.IsNotExist(statErr) {
		return nil, fmt.Errorf("snapshot restore: stat %q: %w", absDest, statErr)
	}
	if statErr == nil {
		if destInfo.Mode()&os.ModeSymlink != 0 || !destInfo.IsDir() {
			return nil, fmt.Errorf("snapshot restore: destination %q exists and is not a directory", absDest)
		}
		manifestSyms := make(map[string]string)
		manifestNonSyms := make(map[string]struct{})
		for _, entry := range m.Entries {
			if entry.IsSymlink {
				manifestSyms[entry.RelPath] = entry.SymlinkTarget
			} else {
				manifestNonSyms[entry.RelPath] = struct{}{}
			}
		}
		// Ensure no pre-existing symlink inside absDest can be traversed by any restored entry
		// or by any restored symlink's target chain.
		for _, entry := range m.Entries {
			if err := ensureNoParentSymlinks(absDest, entry.RelPath); err != nil {
				return nil, fmt.Errorf("snapshot restore: %w", err)
			}
			entryPath := filepath.Join(absDest, filepath.FromSlash(entry.RelPath))
			if info, err := os.Lstat(entryPath); err == nil && info.IsDir() {
				return nil, fmt.Errorf("snapshot restore: existing directory blocks file/symlink %q", entry.RelPath)
			}
			if entry.IsSymlink {
				if err := resolveSymlinkWithinRoot(m.SourceType, entry.RelPath, entry.SymlinkTarget, manifestSyms, manifestNonSyms, absDest); err != nil {
					return nil, fmt.Errorf("snapshot restore: %w", err)
				}
			}
		}
	}

	res := &RestoreResult{
		SnapshotID: m.SnapshotID,
		TargetPath: absDest,
		SourceType: m.SourceType,
		DryRun:     opts.DryRun,
		Mirror:     opts.Mirror,
	}

	manifestSet := make(map[string]cas.Entry, len(m.Entries))
	gitManaged := false
	for _, entry := range m.Entries {
		manifestSet[entry.RelPath] = entry
		if entry.RelPath == ".git" || strings.HasPrefix(entry.RelPath, ".git/") {
			gitManaged = true
		}
		if entry.IsSymlink {
			res.RestoredSymlinks = append(res.RestoredSymlinks, entry.RelPath)
		} else {
			res.RestoredFiles = append(res.RestoredFiles, entry.RelPath)
		}
	}

	if opts.Mirror && statErr == nil {
		deleted, err := collectMirrorDeletions(absDest, manifestSet, gitManaged)
		if err != nil {
			return nil, fmt.Errorf("snapshot restore: scan mirror deletions: %w", err)
		}
		res.DeletedFiles = deleted
	}

	if opts.DryRun {
		return res, nil
	}

	if !opts.NoSafetyBackup && statErr == nil {
		safetyM, err := e.Save(ctx, SaveOptions{
			Path:           absDest,
			Reason:         "pre-restore safety snapshot before restoring " + m.SnapshotID,
			RetentionClass: cas.RetentionWorking,
			Actor:          opts.Actor,
			SessionID:      opts.SessionID,
		})
		if err != nil {
			return nil, fmt.Errorf("snapshot restore: safety snapshot failed: %w", err)
		}
		res.SafetySnapshotID = safetyM.SnapshotID
	}

	if err := os.MkdirAll(absDest, 0o755); err != nil {
		return nil, fmt.Errorf("snapshot restore: create target dir %q: %w", absDest, err)
	}

	for _, entry := range m.Entries {
		if err := ensureNoParentSymlinks(absDest, entry.RelPath); err != nil {
			return nil, fmt.Errorf("snapshot restore: %w", err)
		}
		entryPath := filepath.Join(absDest, filepath.FromSlash(entry.RelPath))
		if err := os.MkdirAll(filepath.Dir(entryPath), 0o755); err != nil {
			return nil, fmt.Errorf("snapshot restore: mkdir for %q: %w", entry.RelPath, err)
		}
		if err := e.writeRestoredEntry(ctx, m.SnapshotID, hasLocal, entry, entryPath); err != nil {
			return nil, fmt.Errorf("snapshot restore %q: %w", entry.RelPath, err)
		}
	}

	if opts.Mirror && len(res.DeletedFiles) > 0 {
		for _, rel := range res.DeletedFiles {
			p := filepath.Join(absDest, filepath.FromSlash(rel))
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return nil, fmt.Errorf("snapshot restore: delete extra %q: %w", rel, err)
			}
		}
	}
	return res, nil
}

func (e *Engine) writeRestoredEntry(ctx context.Context, snapshotID string, hasLocal bool, entry cas.Entry, entryPath string) error {
	if entry.IsSymlink {
		parent := filepath.Dir(entryPath)
		tmpProbe, err := os.CreateTemp(parent, ".bakguard-sym-*")
		if err != nil {
			return fmt.Errorf("allocate temp symlink path: %w", err)
		}
		tmpLink := tmpProbe.Name()
		_ = tmpProbe.Close()
		_ = os.Remove(tmpLink)

		if err := os.Symlink(entry.SymlinkTarget, tmpLink); err != nil {
			return fmt.Errorf("create temp symlink: %w", err)
		}
		if err := os.Rename(tmpLink, entryPath); err != nil {
			_ = os.Remove(tmpLink)
			return fmt.Errorf("rename symlink %q: %w", entryPath, err)
		}
		return nil
	}

	parent := filepath.Dir(entryPath)
	tmpFile, err := os.CreateTemp(parent, ".bakguard-restore-*")
	if err != nil {
		return fmt.Errorf("create temp file in %q: %w", parent, err)
	}
	tmpPath := tmpFile.Name()
	cleaned := false
	cleanup := func() {
		if !cleaned {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
			cleaned = true
		}
	}
	defer cleanup()

	h := sha256.New()
	if err := e.fetchBlob(ctx, snapshotID, hasLocal, entry.SHA256, io.MultiWriter(tmpFile, h)); err != nil {
		return err
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if gotSHA != entry.SHA256 {
		return fmt.Errorf("%w: restored file %q sha256 %s != %s", cas.ErrBlobChecksumMismatch, entry.RelPath, gotSHA, entry.SHA256)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}

	mode := fs.FileMode(entry.Mode) & 0o777
	if mode == 0 {
		mode = 0o644
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if !entry.ModTime.IsZero() {
		_ = os.Chtimes(tmpPath, entry.ModTime, entry.ModTime)
	}
	if err := os.Rename(tmpPath, entryPath); err != nil {
		return fmt.Errorf("atomic rename to %q: %w", entryPath, err)
	}
	cleaned = true
	return nil
}

func validateManifestEntries(m *cas.ManifestV1) error {
	if m == nil {
		return errors.New("nil manifest")
	}
	if m.SourceType != "dir" && len(m.Entries) != 1 {
		return fmt.Errorf("single-entry snapshot has %d entries", len(m.Entries))
	}

	seen := make(map[string]struct{}, len(m.Entries))
	dirPrefixes := make(map[string]struct{})
	filePaths := make(map[string]struct{})
	manifestSyms := make(map[string]string)

	for _, entry := range m.Entries {
		if err := validateManifestRelPath(entry.RelPath); err != nil {
			return err
		}
		if _, dup := seen[entry.RelPath]; dup {
			return fmt.Errorf("duplicate manifest rel_path %q", entry.RelPath)
		}
		seen[entry.RelPath] = struct{}{}

		if _, asDir := dirPrefixes[entry.RelPath]; asDir {
			return fmt.Errorf("conflicting file/directory rel_path %q", entry.RelPath)
		}
		filePaths[entry.RelPath] = struct{}{}

		for dir := path.Dir(entry.RelPath); dir != "." && dir != ""; dir = path.Dir(dir) {
			if _, asFile := filePaths[dir]; asFile {
				return fmt.Errorf("conflicting file/directory rel_path %q vs %q", dir, entry.RelPath)
			}
			dirPrefixes[dir] = struct{}{}
		}

		if entry.IsSymlink {
			if err := checkSymlinkTargetSyntax(entry.RelPath, entry.SymlinkTarget); err != nil {
				return err
			}
			manifestSyms[entry.RelPath] = entry.SymlinkTarget
		} else {
			if !cas.IsValidSHA256Hex(entry.SHA256) {
				return fmt.Errorf("invalid sha256 %q for entry %q", entry.SHA256, entry.RelPath)
			}
		}
	}

	for _, entry := range m.Entries {
		if !entry.IsSymlink {
			continue
		}
		if err := resolveSymlinkWithinRoot(m.SourceType, entry.RelPath, entry.SymlinkTarget, manifestSyms, nil, ""); err != nil {
			return err
		}
	}
	return nil
}

func validateManifestRelPath(relPath string) error {
	if relPath == "" {
		return errors.New("empty rel_path")
	}
	if strings.ContainsRune(relPath, '\x00') {
		return fmt.Errorf("NUL byte in rel_path %q", relPath)
	}
	if strings.ContainsRune(relPath, '\\') {
		return fmt.Errorf("backslash in rel_path %q", relPath)
	}
	if strings.HasPrefix(relPath, "/") || filepath.IsAbs(relPath) || filepath.VolumeName(relPath) != "" {
		return fmt.Errorf("absolute rel_path not allowed: %q", relPath)
	}
	if relPath == "." || relPath == ".." {
		return fmt.Errorf("invalid rel_path %q", relPath)
	}
	for _, seg := range strings.Split(relPath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("path traversal segment %q in rel_path %q", seg, relPath)
		}
	}
	cleaned := path.Clean(relPath)
	if cleaned != relPath || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return fmt.Errorf("unclean or escaping rel_path %q", relPath)
	}
	return nil
}

const maxSymlinkDepth = 40

func checkSymlinkTargetSyntax(relPath, target string) error {
	if target == "" {
		return fmt.Errorf("empty symlink target for %q", relPath)
	}
	if strings.ContainsRune(target, '\x00') {
		return fmt.Errorf("NUL byte in symlink target for %q", relPath)
	}
	if strings.HasPrefix(target, "/") || strings.HasPrefix(target, "\\") || filepath.IsAbs(target) || filepath.VolumeName(target) != "" {
		return fmt.Errorf("absolute symlink target %q rejected for %q", target, relPath)
	}
	return nil
}

func splitRelSegments(rel string) []string {
	if rel == "" || rel == "." {
		return nil
	}
	parts := strings.Split(rel, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" && p != "." {
			out = append(out, p)
		}
	}
	return out
}

// resolveSymlinkWithinRoot walks target segment-by-segment from relPath's directory,
// expanding any symlink encountered in manifestSyms or (when diskRoot != "") on disk
// under diskRoot, rejecting root escapes, absolute targets, and symlink cycles.
func resolveSymlinkWithinRoot(
	sourceType string,
	relPath string,
	target string,
	manifestSyms map[string]string,
	manifestNonSyms map[string]struct{},
	diskRoot string,
) error {
	if err := checkSymlinkTargetSyntax(relPath, target); err != nil {
		return err
	}

	linkDir := "."
	if sourceType == "dir" {
		linkDir = path.Dir(relPath)
	}
	curDir := splitRelSegments(linkDir)
	pending := splitRelSegments(filepath.ToSlash(target))

	expansions := 0
	for len(pending) > 0 {
		seg := pending[0]
		pending = pending[1:]
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(curDir) == 0 {
				return fmt.Errorf("escaping symlink target %q rejected for %q", target, relPath)
			}
			curDir = curDir[:len(curDir)-1]
			continue
		}

		curDir = append(curDir, seg)
		cand := strings.Join(curDir, "/")

		if nextTarget, isManifestSym := manifestSyms[cand]; isManifestSym {
			expansions++
			if expansions > maxSymlinkDepth {
				return fmt.Errorf("symlink cycle or depth exceeded resolving %q for %q", target, relPath)
			}
			if err := checkSymlinkTargetSyntax(cand, nextTarget); err != nil {
				return err
			}
			curDir = curDir[:len(curDir)-1]
			nextSegs := splitRelSegments(filepath.ToSlash(nextTarget))
			pending = append(nextSegs, pending...)
			continue
		}

		if diskRoot != "" {
			if _, overwritten := manifestNonSyms[cand]; !overwritten {
				diskPath := filepath.Join(diskRoot, filepath.FromSlash(cand))
				info, err := os.Lstat(diskPath)
				if err != nil {
					if !os.IsNotExist(err) {
						return err
					}
					continue
				}
				if info.Mode()&os.ModeSymlink != 0 {
					diskTarget, err := os.Readlink(diskPath)
					if err != nil {
						return err
					}
					if err := checkSymlinkTargetSyntax(cand, diskTarget); err != nil {
						return fmt.Errorf("symlink target %q for %q traverses unsafe pre-existing symlink: %w", target, relPath, err)
					}
					expansions++
					if expansions > maxSymlinkDepth {
						return fmt.Errorf("symlink cycle or depth exceeded resolving %q for %q", target, relPath)
					}
					curDir = curDir[:len(curDir)-1]
					nextSegs := splitRelSegments(filepath.ToSlash(diskTarget))
					pending = append(nextSegs, pending...)
				}
			}
		}
	}
	return nil
}

func ensureNoParentSymlinks(rootDir, relPath string) error {
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return nil
	}
	cur := rootDir
	for _, seg := range strings.Split(dir, "/") {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to traverse pre-existing symlink %q", cur)
		}
		if !info.IsDir() {
			return fmt.Errorf("non-directory component %q blocks %q", cur, relPath)
		}
	}
	return nil
}

func collectMirrorDeletions(absDest string, manifestSet map[string]cas.Entry, gitManaged bool) ([]string, error) {
	protectedDirs := make(map[string]struct{})
	for relPath := range manifestSet {
		for dir := path.Dir(relPath); dir != "." && dir != ""; dir = path.Dir(dir) {
			protectedDirs[dir] = struct{}{}
		}
	}

	var fileDeletions []string
	var allDirs []string
	err := filepath.WalkDir(absDest, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == absDest {
			return nil
		}
		rel, err := filepath.Rel(absDest, p)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)

		if d.Name() == ".git" && !gitManaged {
			for anc := path.Dir(slashRel); anc != "." && anc != ""; anc = path.Dir(anc) {
				protectedDirs[anc] = struct{}{}
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			allDirs = append(allDirs, slashRel)
			return nil
		}
		if _, ok := manifestSet[slashRel]; !ok {
			fileDeletions = append(fileDeletions, slashRel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	var dirDeletions []string
	for _, dirRel := range allDirs {
		if _, kept := protectedDirs[dirRel]; !kept {
			dirDeletions = append(dirDeletions, dirRel)
		}
	}

	slices.Sort(fileDeletions)
	slices.SortFunc(dirDeletions, func(a, b string) int {
		da := strings.Count(a, "/")
		db := strings.Count(b, "/")
		if da != db {
			return db - da
		}
		return strings.Compare(a, b)
	})

	deletions := make([]string, 0, len(fileDeletions)+len(dirDeletions))
	deletions = append(deletions, fileDeletions...)
	deletions = append(deletions, dirDeletions...)
	return deletions, nil
}
