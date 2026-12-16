package snapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/policy"
)

// AdoptOptions configures ingesting legacy backup files into the CAS vault.
type AdoptOptions struct {
	Path               string
	Paths              []string
	SourcePathOverride string
	Reason             string
	RetentionClass     cas.RetentionClass
	TTL                time.Duration
	Tags               []string
	Actor              string
	SessionID          string
	PruneSource        bool
	DryRun             bool
}

// AdoptedItem describes one adopted legacy backup file.
type AdoptedItem struct {
	LegacyPath         string `json:"legacy_path"`
	InferredSourcePath string `json:"inferred_source_path"`
	SnapshotID         string `json:"snapshot_id,omitempty"`
	SHA256             string `json:"sha256,omitempty"`
	Size               int64  `json:"size"`
	Verified           bool   `json:"verified"`
	Pruned             bool   `json:"pruned"`
	Sensitive          bool   `json:"sensitive"`
}

// AdoptResult summarizes all files processed by Adopt.
type AdoptResult struct {
	DryRun  bool          `json:"dry_run"`
	Items   []AdoptedItem `json:"items"`
	Skipped []string      `json:"skipped,omitempty"`
}

// Adopt ingests legacy backup file(s) (or scans a directory for them) into the CAS
// repository with Origin="adopted". When PruneSource is true, each stored blob is read
// back via Repo.GetBlob and its SHA-256 verified against the source file before os.Remove.
func (e *Engine) Adopt(ctx context.Context, opts AdoptOptions) (*AdoptResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil || e.Repo == nil {
		return nil, errors.New("snapshot adopt: nil repository")
	}

	targets, skipped, err := e.collectAdoptTargets(ctx, opts)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return &AdoptResult{DryRun: opts.DryRun, Skipped: skipped}, nil
	}
	if opts.SourcePathOverride != "" && len(targets) > 1 {
		return nil, errors.New("snapshot adopt: SourcePathOverride cannot be used with multiple legacy files")
	}

	res := &AdoptResult{DryRun: opts.DryRun, Skipped: skipped}
	for _, t := range targets {
		inferred := t.inferredSource
		if opts.SourcePathOverride != "" {
			absOverride, err := filepath.Abs(opts.SourcePathOverride)
			if err != nil {
				return nil, fmt.Errorf("snapshot adopt: resolve SourcePathOverride: %w", err)
			}
			inferred = absOverride
		}

		info, err := os.Lstat(t.legacyPath)
		if err != nil {
			return nil, fmt.Errorf("snapshot adopt: stat %q: %w", t.legacyPath, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("snapshot adopt: %q is not a regular file", t.legacyPath)
		}

		srcSHA, err := hashFileSHA256(t.legacyPath)
		if err != nil {
			return nil, fmt.Errorf("snapshot adopt: hash %q: %w", t.legacyPath, err)
		}
		sens, _, err := policy.ClassifySensitivity(t.legacyPath)
		if err != nil {
			return nil, fmt.Errorf("snapshot adopt: classify %q: %w", t.legacyPath, err)
		}

		item := AdoptedItem{
			LegacyPath:         t.legacyPath,
			InferredSourcePath: inferred,
			SHA256:             srcSHA,
			Size:               info.Size(),
			Sensitive:          sens,
		}
		if opts.DryRun {
			res.Items = append(res.Items, item)
			continue
		}

		reason := strings.TrimSpace(opts.Reason)
		if reason == "" {
			reason = fmt.Sprintf("adopted legacy backup %s (original: %s)", t.legacyPath, inferred)
		} else {
			reason = fmt.Sprintf("%s (adopted from %s; original: %s)", reason, t.legacyPath, inferred)
		}

		tags := append([]string(nil), opts.Tags...)
		tags = append(tags, "adopted", "legacy:"+filepath.Base(t.legacyPath))

		m, err := e.Save(ctx, SaveOptions{
			Path:               t.legacyPath,
			SourcePathOverride: inferred,
			Reason:             reason,
			RetentionClass:     opts.RetentionClass,
			TTL:                opts.TTL,
			Tags:               tags,
			Actor:              opts.Actor,
			SessionID:          opts.SessionID,
			Origin:             "adopted",
		})
		if err != nil {
			return nil, fmt.Errorf("snapshot adopt %q: %w", t.legacyPath, err)
		}
		item.SnapshotID = m.SnapshotID
		item.Sensitive = m.Sensitive

		// Read back every blob via Repo.GetBlob and verify SHA-256 against the source file.
		for _, entry := range m.Entries {
			if entry.IsSymlink {
				continue
			}
			h := sha256.New()
			if err := e.Repo.GetBlob(ctx, entry.SHA256, h); err != nil {
				return nil, fmt.Errorf("snapshot adopt verify read-back %q: %w", t.legacyPath, err)
			}
			got := hex.EncodeToString(h.Sum(nil))
			if got != srcSHA || got != entry.SHA256 {
				return nil, fmt.Errorf("%w: adopt read-back %s != source %s", cas.ErrBlobChecksumMismatch, got, srcSHA)
			}
		}
		if _, err := e.Repo.GetManifest(ctx, m.HostID, m.SnapshotID); err != nil {
			return nil, fmt.Errorf("snapshot adopt verify manifest %q: %w", m.SnapshotID, err)
		}
		item.Verified = true

		if opts.PruneSource {
			if err := os.Remove(t.legacyPath); err != nil {
				return nil, fmt.Errorf("snapshot adopt: remove verified source %q: %w", t.legacyPath, err)
			}
			item.Pruned = true
		}

		res.Items = append(res.Items, item)
	}
	return res, nil
}

type adoptTarget struct {
	legacyPath     string
	inferredSource string
}

func (e *Engine) collectAdoptTargets(ctx context.Context, opts AdoptOptions) ([]adoptTarget, []string, error) {
	var inputs []string
	if strings.TrimSpace(opts.Path) != "" {
		inputs = append(inputs, opts.Path)
	}
	for _, p := range opts.Paths {
		if strings.TrimSpace(p) != "" {
			inputs = append(inputs, p)
		}
	}
	if len(inputs) == 0 {
		return nil, nil, errors.New("snapshot adopt: at least one path is required")
	}

	seen := make(map[string]struct{})
	seenSkipped := make(map[string]struct{})
	var targets []adoptTarget
	var skipped []string

	for _, in := range inputs {
		absPath, err := filepath.Abs(in)
		if err != nil {
			return nil, nil, fmt.Errorf("snapshot adopt: resolve %q: %w", in, err)
		}
		info, err := os.Lstat(absPath)
		if err != nil {
			return nil, nil, fmt.Errorf("snapshot adopt: stat %q: %w", absPath, err)
		}
		if info.IsDir() {
			matches, err := e.Scan(ctx, absPath)
			if err != nil {
				return nil, nil, err
			}
			for _, m := range matches {
				if m.IsSymlink {
					if _, ok := seenSkipped[m.Path]; !ok {
						seenSkipped[m.Path] = struct{}{}
						skipped = append(skipped, m.Path)
					}
					continue
				}
				if _, ok := seen[m.Path]; ok {
					continue
				}
				seen[m.Path] = struct{}{}
				targets = append(targets, adoptTarget{
					legacyPath:     m.Path,
					inferredSource: m.InferredSourcePath,
				})
			}
			continue
		}

		if _, ok := seen[absPath]; ok {
			continue
		}
		seen[absPath] = struct{}{}
		inferred := absPath
		if ok, origName := policy.IsLegacyBackupName(filepath.Base(absPath)); ok && origName != "" {
			inferred = filepath.Join(filepath.Dir(absPath), origName)
		}
		targets = append(targets, adoptTarget{
			legacyPath:     absPath,
			inferredSource: inferred,
		})
	}
	return targets, skipped, nil
}
