package snapshot

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/policy"
)

// ScanMatch represents a discovered legacy ad-hoc backup file.
type ScanMatch struct {
	Path               string    `json:"path"`
	RelPath            string    `json:"rel_path"`
	InferredSourcePath string    `json:"inferred_source_path"`
	Size               int64     `json:"size"`
	ModTime            time.Time `json:"mod_time"`
	Sensitive          bool      `json:"sensitive"`
	SensitivityReasons []string  `json:"sensitivity_reasons,omitempty"`
	IsSymlink          bool      `json:"is_symlink,omitempty"`
}

// Scan recursively walks dir (skipping policy.DefaultExcludes) and returns all files
// matching policy.IsLegacyBackupName.
func (e *Engine) Scan(ctx context.Context, dir string) ([]ScanMatch, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("snapshot scan: resolve dir %q: %w", dir, err)
	}
	info, err := os.Lstat(absDir)
	if err != nil {
		return nil, fmt.Errorf("snapshot scan: stat %q: %w", absDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("snapshot scan: %q is not a directory", absDir)
	}

	excludeSet := buildExcludeSet(false, nil)
	var matches []ScanMatch

	err = filepath.WalkDir(absDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == absDir {
			return nil
		}
		if _, excluded := excludeSet[d.Name()]; excluded {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}

		isLegacy, inferredName := policy.IsLegacyBackupName(d.Name())
		if !isLegacy {
			return nil
		}

		fInfo, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(absDir, p)
		if err != nil {
			return err
		}
		sens, reasons, err := policy.ClassifySensitivity(p)
		if err != nil {
			return err
		}

		inferredPath := p
		if inferredName != "" {
			inferredPath = filepath.Join(filepath.Dir(p), inferredName)
		}

		matches = append(matches, ScanMatch{
			Path:               p,
			RelPath:            filepath.ToSlash(rel),
			InferredSourcePath: inferredPath,
			Size:               fInfo.Size(),
			ModTime:            fInfo.ModTime().UTC(),
			Sensitive:          sens,
			SensitivityReasons: reasons,
			IsSymlink:          fInfo.Mode()&os.ModeSymlink != 0,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("snapshot scan: walk %q: %w", absDir, err)
	}

	slices.SortFunc(matches, func(a, b ScanMatch) int {
		return strings.Compare(a.Path, b.Path)
	})
	return matches, nil
}
