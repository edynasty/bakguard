package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/store"
)

const (
	maxTextDiffBytes = 2 << 20 // 2 MiB ceiling for in-memory unified line diffs
	maxDiffLines     = 10000
	maxMyersDistance = 2000
	diffContextLines = 3
)

// DiffStatus classifies how a manifest entry differs from the target on disk.
type DiffStatus string

const (
	DiffUnchanged   DiffStatus = "unchanged"
	DiffModified    DiffStatus = "modified"
	DiffMissing     DiffStatus = "missing"
	DiffExtra       DiffStatus = "extra"
	DiffTypeChanged DiffStatus = "type_changed"
)

// DiffEntry describes the comparison result for a single path.
type DiffEntry struct {
	RelPath         string     `json:"rel_path"`
	Status          DiffStatus `json:"status"`
	SnapshotSize    int64      `json:"snapshot_size,omitempty"`
	DiskSize        int64      `json:"disk_size,omitempty"`
	SnapshotSHA256  string     `json:"snapshot_sha256,omitempty"`
	DiskSHA256      string     `json:"disk_sha256,omitempty"`
	SnapshotSymlink string     `json:"snapshot_symlink,omitempty"`
	DiskSymlink     string     `json:"disk_symlink,omitempty"`
	Binary          bool       `json:"binary,omitempty"`
	UnifiedDiff     string     `json:"unified_diff,omitempty"`
	Summary         string     `json:"summary,omitempty"`
}

// DiffResult summarizes differences between a snapshot and a path on disk.
type DiffResult struct {
	SnapshotID string      `json:"snapshot_id"`
	TargetPath string      `json:"target_path"`
	SourceType string      `json:"source_type"`
	HasChanges bool        `json:"has_changes"`
	Entries    []DiffEntry `json:"entries"`
}

// Diff compares snapshotID against targetPath (or manifest.SourcePath if targetPath is empty).
func (e *Engine) Diff(ctx context.Context, snapshotID string, targetPath string) (*DiffResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil {
		return nil, errors.New("snapshot diff: nil engine")
	}

	m, hasLocal, err := e.resolveManifest(ctx, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("snapshot diff: %w", err)
	}
	if err := validateManifestEntries(m); err != nil {
		return nil, fmt.Errorf("snapshot diff: %w", err)
	}

	dest := strings.TrimSpace(targetPath)
	if dest == "" {
		dest = m.SourcePath
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return nil, fmt.Errorf("snapshot diff: resolve target %q: %w", dest, err)
	}

	res := &DiffResult{
		SnapshotID: m.SnapshotID,
		TargetPath: absDest,
		SourceType: m.SourceType,
	}

	if m.SourceType != "dir" {
		entry := m.Entries[0]
		de, err := e.diffEntry(ctx, m.SnapshotID, hasLocal, entry, absDest)
		if err != nil {
			return nil, fmt.Errorf("snapshot diff: %w", err)
		}
		res.Entries = []DiffEntry{de}
		res.HasChanges = de.Status != DiffUnchanged
		return res, nil
	}

	diskInfo, statErr := os.Lstat(absDest)
	if statErr != nil {
		if !os.IsNotExist(statErr) {
			return nil, fmt.Errorf("snapshot diff: stat %q: %w", absDest, statErr)
		}
		for _, entry := range m.Entries {
			res.Entries = append(res.Entries, missingDiffEntry(entry))
		}
		res.HasChanges = len(res.Entries) > 0
		return res, nil
	}
	if !diskInfo.IsDir() {
		res.Entries = []DiffEntry{{
			RelPath:    ".",
			Status:     DiffTypeChanged,
			DiskSize:   diskInfo.Size(),
			Summary:    "snapshot is directory, disk target is not a directory",
		}}
		res.HasChanges = true
		return res, nil
	}

	manifestMap := make(map[string]cas.Entry, len(m.Entries))
	topLevelInManifest := make(map[string]struct{})
	for _, entry := range m.Entries {
		manifestMap[entry.RelPath] = entry
		topSeg := entry.RelPath
		if idx := strings.IndexByte(topSeg, '/'); idx >= 0 {
			topSeg = topSeg[:idx]
		}
		topLevelInManifest[topSeg] = struct{}{}

		entryPath := filepath.Join(absDest, filepath.FromSlash(entry.RelPath))
		if err := ensureNoParentSymlinks(absDest, entry.RelPath); err != nil {
			res.Entries = append(res.Entries, DiffEntry{
				RelPath: entry.RelPath,
				Status:  DiffTypeChanged,
				Summary: err.Error(),
			})
			continue
		}
		de, err := e.diffEntry(ctx, m.SnapshotID, hasLocal, entry, entryPath)
		if err != nil {
			return nil, fmt.Errorf("snapshot diff %q: %w", entry.RelPath, err)
		}
		res.Entries = append(res.Entries, de)
	}

	excludeSet := buildExcludeSet(false, nil)
	err = filepath.WalkDir(absDest, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == absDest {
			return nil
		}
		if _, excluded := excludeSet[d.Name()]; excluded {
			if _, managed := topLevelInManifest[d.Name()]; !managed {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if d.IsDir() {
			return nil
		}

		rel, err := filepath.Rel(absDest, p)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if _, ok := manifestMap[slashRel]; ok {
			return nil
		}

		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			res.Entries = append(res.Entries, DiffEntry{
				RelPath:     slashRel,
				Status:      DiffExtra,
				DiskSymlink: target,
				Summary:     fmt.Sprintf("extra symlink -> %s", target),
			})
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		diskSHA, err := hashFileSHA256(p)
		if err != nil {
			return err
		}
		res.Entries = append(res.Entries, DiffEntry{
			RelPath:    slashRel,
			Status:     DiffExtra,
			DiskSize:   info.Size(),
			DiskSHA256: diskSHA,
			Summary:    fmt.Sprintf("extra file on disk (%d bytes)", info.Size()),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("snapshot diff: walk %q: %w", absDest, err)
	}

	slices.SortFunc(res.Entries, func(a, b DiffEntry) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	for _, de := range res.Entries {
		if de.Status != DiffUnchanged {
			res.HasChanges = true
			break
		}
	}
	return res, nil
}

// DiffSnapshots compares two saved snapshots (baseID -> targetID), fetching remote-only
// blobs on demand via BlobFetcher when needed.
func (e *Engine) DiffSnapshots(ctx context.Context, baseID, targetID string) (*DiffResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil {
		return nil, errors.New("snapshot diff versions: nil engine")
	}
	baseM, baseLocal, err := e.resolveManifest(ctx, baseID)
	if err != nil {
		return nil, fmt.Errorf("snapshot diff versions (base): %w", err)
	}
	targetM, targetLocal, err := e.resolveManifest(ctx, targetID)
	if err != nil {
		return nil, fmt.Errorf("snapshot diff versions (target): %w", err)
	}
	if err := validateManifestEntries(baseM); err != nil {
		return nil, fmt.Errorf("snapshot diff versions (base): %w", err)
	}
	if err := validateManifestEntries(targetM); err != nil {
		return nil, fmt.Errorf("snapshot diff versions (target): %w", err)
	}

	res := &DiffResult{
		SnapshotID: targetM.SnapshotID,
		TargetPath: targetM.SourcePath,
		SourceType: targetM.SourceType,
	}

	baseMap := make(map[string]cas.Entry, len(baseM.Entries))
	for _, ent := range baseM.Entries {
		baseMap[ent.RelPath] = ent
	}
	targetMap := make(map[string]cas.Entry, len(targetM.Entries))
	for _, ent := range targetM.Entries {
		targetMap[ent.RelPath] = ent
	}

	allPaths := make(map[string]struct{}, len(baseMap)+len(targetMap))
	for p := range baseMap {
		allPaths[p] = struct{}{}
	}
	for p := range targetMap {
		allPaths[p] = struct{}{}
	}
	sortedPaths := make([]string, 0, len(allPaths))
	for p := range allPaths {
		sortedPaths = append(sortedPaths, p)
	}
	slices.Sort(sortedPaths)

	for _, rel := range sortedPaths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		be, inBase := baseMap[rel]
		te, inTarget := targetMap[rel]
		switch {
		case !inBase && inTarget:
			res.Entries = append(res.Entries, DiffEntry{
				RelPath:        rel,
				Status:         DiffExtra,
				DiskSize:       te.Size,
				DiskSHA256:     te.SHA256,
				DiskSymlink:    te.SymlinkTarget,
				Summary:        fmt.Sprintf("added in newer version (%d bytes)", te.Size),
			})
		case inBase && !inTarget:
			res.Entries = append(res.Entries, DiffEntry{
				RelPath:         rel,
				Status:          DiffMissing,
				SnapshotSize:    be.Size,
				SnapshotSHA256:  be.SHA256,
				SnapshotSymlink: be.SymlinkTarget,
				Summary:         fmt.Sprintf("removed in newer version (%d bytes)", be.Size),
			})
		case be.IsSymlink != te.IsSymlink:
			res.Entries = append(res.Entries, DiffEntry{
				RelPath:         rel,
				Status:          DiffTypeChanged,
				SnapshotSize:    be.Size,
				DiskSize:        te.Size,
				SnapshotSymlink: be.SymlinkTarget,
				DiskSymlink:     te.SymlinkTarget,
				Summary:         "entry type changed between versions",
			})
		case be.IsSymlink && te.IsSymlink:
			status := DiffUnchanged
			summary := ""
			if be.SymlinkTarget != te.SymlinkTarget {
				status = DiffModified
				summary = fmt.Sprintf("symlink target changed: %q -> %q", be.SymlinkTarget, te.SymlinkTarget)
			}
			res.Entries = append(res.Entries, DiffEntry{
				RelPath:         rel,
				Status:          status,
				SnapshotSymlink: be.SymlinkTarget,
				DiskSymlink:     te.SymlinkTarget,
				Summary:         summary,
			})
		case be.SHA256 == te.SHA256:
			res.Entries = append(res.Entries, DiffEntry{
				RelPath:        rel,
				Status:         DiffUnchanged,
				SnapshotSize:   be.Size,
				DiskSize:       te.Size,
				SnapshotSHA256: be.SHA256,
				DiskSHA256:     te.SHA256,
			})
		default:
			de := DiffEntry{
				RelPath:        rel,
				Status:         DiffModified,
				SnapshotSize:   be.Size,
				DiskSize:       te.Size,
				SnapshotSHA256: be.SHA256,
				DiskSHA256:     te.SHA256,
			}
			if be.Size > maxTextDiffBytes || te.Size > maxTextDiffBytes {
				de.Binary = true
				de.Summary = fmt.Sprintf("large file modified (%d bytes sha256:%s -> %d bytes sha256:%s)", be.Size, shortDigest(be.SHA256), te.Size, shortDigest(te.SHA256))
				res.Entries = append(res.Entries, de)
				continue
			}
			var baseBuf, targetBuf bytes.Buffer
			if err := e.fetchBlob(ctx, baseM.SnapshotID, baseLocal, be.SHA256, &baseBuf); err != nil {
				return nil, fmt.Errorf("snapshot diff versions fetch base %q: %w", rel, err)
			}
			if err := e.fetchBlob(ctx, targetM.SnapshotID, targetLocal, te.SHA256, &targetBuf); err != nil {
				return nil, fmt.Errorf("snapshot diff versions fetch target %q: %w", rel, err)
			}
			baseData := baseBuf.Bytes()
			targetData := targetBuf.Bytes()
			if isBinarySample(baseData) || isBinarySample(targetData) {
				de.Binary = true
				de.Summary = fmt.Sprintf("binary file modified (%d bytes sha256:%s -> %d bytes sha256:%s)", len(baseData), shortDigest(be.SHA256), len(targetData), shortDigest(te.SHA256))
			} else {
				de.UnifiedDiff = formatUnifiedDiff(rel, baseM.SnapshotID, baseData, targetData)
				de.Summary = "text file modified"
			}
			res.Entries = append(res.Entries, de)
		}
	}

	for _, de := range res.Entries {
		if de.Status != DiffUnchanged {
			res.HasChanges = true
			break
		}
	}
	return res, nil
}

func (e *Engine) diffEntry(ctx context.Context, snapshotID string, hasLocal bool, entry cas.Entry, diskPath string) (DiffEntry, error) {
	info, err := os.Lstat(diskPath)
	if err != nil {
		if os.IsNotExist(err) {
			return missingDiffEntry(entry), nil
		}
		return DiffEntry{}, err
	}

	if entry.IsSymlink {
		if info.Mode()&os.ModeSymlink == 0 {
			return DiffEntry{
				RelPath:         entry.RelPath,
				Status:          DiffTypeChanged,
				SnapshotSymlink: entry.SymlinkTarget,
				DiskSize:        info.Size(),
				Summary:         "snapshot is symlink, disk entry is not a symlink",
			}, nil
		}
		target, err := os.Readlink(diskPath)
		if err != nil {
			return DiffEntry{}, err
		}
		if target == entry.SymlinkTarget {
			return DiffEntry{
				RelPath:         entry.RelPath,
				Status:          DiffUnchanged,
				SnapshotSymlink: entry.SymlinkTarget,
				DiskSymlink:     target,
			}, nil
		}
		return DiffEntry{
			RelPath:         entry.RelPath,
			Status:          DiffModified,
			SnapshotSymlink: entry.SymlinkTarget,
			DiskSymlink:     target,
			Summary:         fmt.Sprintf("symlink target changed: %q -> %q", entry.SymlinkTarget, target),
		}, nil
	}

	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return DiffEntry{
			RelPath:        entry.RelPath,
			Status:         DiffTypeChanged,
			SnapshotSize:   entry.Size,
			SnapshotSHA256: entry.SHA256,
			Summary:        "snapshot is regular file, disk entry has different type",
		}, nil
	}

	diskSHA, err := hashFileSHA256(diskPath)
	if err != nil {
		return DiffEntry{}, err
	}
	if diskSHA == entry.SHA256 {
		return DiffEntry{
			RelPath:        entry.RelPath,
			Status:         DiffUnchanged,
			SnapshotSize:   entry.Size,
			DiskSize:       info.Size(),
			SnapshotSHA256: entry.SHA256,
			DiskSHA256:     diskSHA,
		}, nil
	}

	de := DiffEntry{
		RelPath:        entry.RelPath,
		Status:         DiffModified,
		SnapshotSize:   entry.Size,
		DiskSize:       info.Size(),
		SnapshotSHA256: entry.SHA256,
		DiskSHA256:     diskSHA,
	}

	// Fetch snapshot blob on demand to inspect binary vs text and build unified diff.
	if entry.Size > maxTextDiffBytes || info.Size() > maxTextDiffBytes {
		// Still verify/fetch remote-only blob if small? No, skip line diff for huge files;
		// fetch to discard if validating or report binary/large summary.
		de.Binary = true
		de.Summary = fmt.Sprintf("large file modified (%d bytes sha256:%s -> %d bytes sha256:%s)", entry.Size, shortDigest(entry.SHA256), info.Size(), shortDigest(diskSHA))
		return de, nil
	}

	var snapBuf bytes.Buffer
	if err := e.fetchBlob(ctx, snapshotID, hasLocal, entry.SHA256, &snapBuf); err != nil {
		return DiffEntry{}, err
	}
	diskData, err := os.ReadFile(diskPath)
	if err != nil {
		return DiffEntry{}, err
	}
	snapData := snapBuf.Bytes()
	if isBinarySample(snapData) || isBinarySample(diskData) {
		de.Binary = true
		de.Summary = fmt.Sprintf("binary file modified (%d bytes sha256:%s -> %d bytes sha256:%s)", len(snapData), shortDigest(entry.SHA256), len(diskData), shortDigest(diskSHA))
		return de, nil
	}

	de.UnifiedDiff = formatUnifiedDiff(entry.RelPath, snapshotID, snapData, diskData)
	de.Summary = "text file modified"
	return de, nil
}

func missingDiffEntry(entry cas.Entry) DiffEntry {
	de := DiffEntry{
		RelPath:         entry.RelPath,
		Status:          DiffMissing,
		SnapshotSize:    entry.Size,
		SnapshotSHA256:  entry.SHA256,
		SnapshotSymlink: entry.SymlinkTarget,
	}
	if entry.IsSymlink {
		de.Summary = fmt.Sprintf("missing symlink (-> %s)", entry.SymlinkTarget)
	} else {
		de.Summary = fmt.Sprintf("missing on disk (%d bytes)", entry.Size)
	}
	return de
}

func (e *Engine) fetchBlob(ctx context.Context, snapshotID string, hasLocal bool, sha256Hex string, dst io.Writer) error {
	if !cas.IsValidSHA256Hex(sha256Hex) {
		return fmt.Errorf("invalid sha256 hex %q", sha256Hex)
	}
	if dst == nil {
		return errors.New("fetch blob: nil destination writer")
	}

	if e.Repo != nil {
		if hasLocal {
			err := e.Repo.GetBlob(ctx, sha256Hex, dst)
			if err == nil {
				return nil
			}
			if !errors.Is(err, store.ErrNotFound) || e.BlobFetcher == nil {
				return err
			}
		} else {
			has, err := e.Repo.HasBlob(ctx, sha256Hex)
			if err == nil && has {
				return e.Repo.GetBlob(ctx, sha256Hex, dst)
			}
		}
	}

	if e.BlobFetcher == nil {
		return fmt.Errorf("blob %s not present locally and no BlobFetcher configured", sha256Hex)
	}

	// Spool remote fetch into a temp file and verify SHA-256 before copying to dst.
	tmp, err := os.CreateTemp("", "bakguard-fetch-*")
	if err != nil {
		return fmt.Errorf("create temp fetch file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	h := sha256.New()
	if err := e.BlobFetcher(ctx, snapshotID, sha256Hex, io.MultiWriter(tmp, h)); err != nil {
		return fmt.Errorf("fetch remote blob %s: %w", sha256Hex, err)
	}
	gotHex := hex.EncodeToString(h.Sum(nil))
	if gotHex != sha256Hex {
		return fmt.Errorf("%w: remote blob %s returned sha256 %s", cas.ErrBlobChecksumMismatch, sha256Hex, gotHex)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind temp fetch file: %w", err)
	}
	if _, err := io.Copy(dst, tmp); err != nil {
		return fmt.Errorf("copy verified blob %s: %w", sha256Hex, err)
	}
	return nil
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isBinarySample(data []byte) bool {
	sample := data
	if len(sample) > 64*1024 {
		sample = sample[:64*1024]
	}
	return bytes.IndexByte(sample, 0) >= 0
}

func shortDigest(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

type diffOpKind uint8

const (
	opEqual diffOpKind = iota
	opDelete
	opInsert
)

type diffOp struct {
	kind   diffOpKind
	text   string
	oldIdx int
	newIdx int
}

func splitDiffLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	lines := strings.SplitAfter(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func formatUnifiedDiff(relPath, snapshotID string, oldData, newData []byte) string {
	oldLines := splitDiffLines(oldData)
	newLines := splitDiffLines(newData)

	ops := computeLineDiff(oldLines, newLines)
	if len(ops) == 0 {
		return ""
	}

	type hunkRange struct {
		start int
		end   int
	}
	var ranges []hunkRange
	for i, op := range ops {
		if op.kind == opEqual {
			continue
		}
		s := max(0, i-diffContextLines)
		e := min(len(ops), i+diffContextLines+1)
		if len(ranges) > 0 && s <= ranges[len(ranges)-1].end {
			ranges[len(ranges)-1].end = e
		} else {
			ranges = append(ranges, hunkRange{start: s, end: e})
		}
	}
	if len(ranges) == 0 {
		return ""
	}

	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s (snapshot %s)\n", relPath, snapshotID)
	fmt.Fprintf(&b, "+++ b/%s (disk)\n", relPath)

	for _, r := range ranges {
		oldStart, oldCount := 0, 0
		newStart, newCount := 0, 0
		setOld, setNew := false, false
		for i := r.start; i < r.end; i++ {
			op := ops[i]
			switch op.kind {
			case opEqual:
				if !setOld {
					oldStart = op.oldIdx + 1
					setOld = true
				}
				if !setNew {
					newStart = op.newIdx + 1
					setNew = true
				}
				oldCount++
				newCount++
			case opDelete:
				if !setOld {
					oldStart = op.oldIdx + 1
					setOld = true
				}
				if !setNew {
					newStart = op.newIdx + 1
					setNew = true
				}
				oldCount++
			case opInsert:
				if !setOld {
					oldStart = op.oldIdx + 1
					setOld = true
				}
				if !setNew {
					newStart = op.newIdx + 1
					setNew = true
				}
				newCount++
			}
		}
		if oldCount == 0 && oldStart > 0 {
			oldStart--
		}
		if newCount == 0 && newStart > 0 {
			newStart--
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for i := r.start; i < r.end; i++ {
			op := ops[i]
			var prefix byte
			switch op.kind {
			case opEqual:
				prefix = ' '
			case opDelete:
				prefix = '-'
			case opInsert:
				prefix = '+'
			}
			b.WriteByte(prefix)
			b.WriteString(op.text)
			if !strings.HasSuffix(op.text, "\n") {
				b.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	return b.String()
}

func computeLineDiff(a, b []string) []diffOp {
	n, m := len(a), len(b)
	if n+m > maxDiffLines {
		return fallbackAllChangedOps(a, b)
	}
	maxD := min(n+m, maxMyersDistance)
	v := make([]int, 2*(n+m)+1)
	offset := n + m
	trace := make([][]int, 0, min(maxD+1, 64))

	found := false
	for d := 0; d <= maxD; d++ {
		snap := make([]int, len(v))
		copy(snap, v)
		trace = append(trace, snap)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return fallbackAllChangedOps(a, b)
	}

	ops := make([]diffOp, 0, n+m)
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		snap := trace[d]
		k := x - y
		var prevK int
		if k == -d || (k != d && snap[offset+k-1] < snap[offset+k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := snap[offset+prevK]
		prevY := prevX - prevK

		for x > prevX && y > prevY {
			x--
			y--
			ops = append(ops, diffOp{kind: opEqual, text: a[x], oldIdx: x, newIdx: y})
		}
		if x == prevX {
			y--
			ops = append(ops, diffOp{kind: opInsert, text: b[y], oldIdx: x, newIdx: y})
		} else {
			x--
			ops = append(ops, diffOp{kind: opDelete, text: a[x], oldIdx: x, newIdx: y})
		}
	}
	for x > 0 && y > 0 {
		x--
		y--
		ops = append(ops, diffOp{kind: opEqual, text: a[x], oldIdx: x, newIdx: y})
	}
	slices.Reverse(ops)
	return ops
}

func fallbackAllChangedOps(a, b []string) []diffOp {
	ops := make([]diffOp, 0, len(a)+len(b))
	for i, line := range a {
		ops = append(ops, diffOp{kind: opDelete, text: line, oldIdx: i, newIdx: 0})
	}
	for j, line := range b {
		ops = append(ops, diffOp{kind: opInsert, text: line, oldIdx: len(a), newIdx: j})
	}
	return ops
}
