package snapshot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/policy"
	"github.com/edynasty/bakguard/internal/store"
)

// ErrFileTooLarge indicates a file exceeds the configured MaxFileSize limit.
var ErrFileTooLarge = errors.New("snapshot: file exceeds max_file_size")

// Engine executes snapshot lifecycle operations over a CAS repository and SQLite catalog.
type Engine struct {
	Repo        *cas.Repo
	Catalog     *catalog.Catalog
	HostID      string
	MaxFileSize int64
	Now         func() time.Time
	BlobFetcher func(ctx context.Context, snapshotID, sha256Hex string, dst io.Writer) error
}

// SaveOptions configures snapshot capture for a file, symlink, or directory.
type SaveOptions struct {
	Path                    string
	Reason                  string
	RetentionClass          cas.RetentionClass
	TTL                     time.Duration
	Tags                    []string
	Actor                   string
	SessionID               string
	Origin                  string
	Excludes                []string
	NoDefaultExcludes       bool
	MaxFileSize             int64
	SourcePathOverride      string
	ExtraSensitivityReasons []string
}

// Save captures opts.Path into the CAS repository and indexes the manifest in Catalog.
func (e *Engine) Save(ctx context.Context, opts SaveOptions) (*cas.ManifestV1, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e == nil || e.Repo == nil {
		return nil, errors.New("snapshot save: nil repository")
	}
	if strings.TrimSpace(opts.Path) == "" {
		return nil, errors.New("snapshot save: path is required")
	}

	absPath, err := filepath.Abs(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("snapshot save: resolve path %q: %w", opts.Path, err)
	}
	info, err := os.Lstat(absPath)
	if err != nil {
		return nil, fmt.Errorf("snapshot save: stat %q: %w", absPath, err)
	}

	retClass := opts.RetentionClass
	if retClass == "" {
		retClass = cas.RetentionWorking
	}
	retClass, err = cas.ParseRetentionClass(string(retClass))
	if err != nil {
		return nil, fmt.Errorf("snapshot save: %w", err)
	}

	createdAt := e.now()
	var expiresAt *time.Time
	if opts.TTL > 0 {
		exp := createdAt.Add(opts.TTL)
		expiresAt = &exp
	} else if ttl, ok := cas.DefaultTTL(retClass); ok {
		exp := createdAt.Add(ttl)
		expiresAt = &exp
	}

	origin := strings.TrimSpace(opts.Origin)
	if origin == "" {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(opts.Actor)), "agent:") {
			origin = "agent"
		} else {
			origin = "human"
		}
	}

	gitMeta, projectRoot, err := policy.InspectGit(absPath)
	if err != nil {
		return nil, fmt.Errorf("snapshot save: inspect git %q: %w", absPath, err)
	}
	projectName := ""
	if projectRoot != "" {
		projectName = filepath.Base(projectRoot)
	}

	maxSize := e.effectiveMaxFileSize(opts.MaxFileSize)

	var (
		sourceType  string
		entries     []cas.Entry
		contentHash string
		totalSize   int64
		allReasons  = append([]string(nil), opts.ExtraSensitivityReasons...)
		anySens     = len(opts.ExtraSensitivityReasons) > 0
	)

	switch {
	case info.Mode()&os.ModeSymlink != 0:
		sourceType = "symlink"
		target, err := os.Readlink(absPath)
		if err != nil {
			return nil, fmt.Errorf("snapshot save: readlink %q: %w", absPath, err)
		}
		sens, reasons, err := policy.ClassifySensitivity(absPath)
		if err != nil {
			return nil, fmt.Errorf("snapshot save: classify %q: %w", absPath, err)
		}
		if sens {
			anySens = true
			allReasons = append(allReasons, reasons...)
		}
		relName := filepath.Base(absPath)
		if opts.SourcePathOverride != "" {
			relName = filepath.Base(opts.SourcePathOverride)
		}
		entry := cas.Entry{
			RelPath:       relName,
			Mode:          uint32(info.Mode().Perm()),
			ModTime:       info.ModTime().UTC(),
			Size:          0,
			IsSymlink:     true,
			SymlinkTarget: target,
			Sensitive:     sens,
		}
		entries = []cas.Entry{entry}
		contentHash = policy.HashEntries(entries)

	case info.Mode().IsRegular():
		sourceType = "file"
		if info.Size() > maxSize {
			return nil, fmt.Errorf("%w: %s (%d > %d)", ErrFileTooLarge, absPath, info.Size(), maxSize)
		}
		sens, reasons, err := policy.ClassifySensitivity(absPath)
		if err != nil {
			return nil, fmt.Errorf("snapshot save: classify %q: %w", absPath, err)
		}
		if sens {
			anySens = true
			allReasons = append(allReasons, reasons...)
		}
		shaHex, err := e.putFileBlob(ctx, absPath, info.Size())
		if err != nil {
			return nil, fmt.Errorf("snapshot save: %w", err)
		}
		relName := filepath.Base(absPath)
		if opts.SourcePathOverride != "" {
			relName = filepath.Base(opts.SourcePathOverride)
		}
		entry := cas.Entry{
			RelPath:   relName,
			Mode:      uint32(info.Mode().Perm()),
			ModTime:   info.ModTime().UTC(),
			Size:      info.Size(),
			SHA256:    shaHex,
			Sensitive: sens,
		}
		entries = []cas.Entry{entry}
		totalSize = info.Size()
		contentHash = "sha256:" + shaHex

	case info.IsDir():
		sourceType = "dir"
		excludeSet := buildExcludeSet(opts.NoDefaultExcludes, opts.Excludes)
		err = filepath.WalkDir(absPath, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if p == absPath {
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

			rel, err := filepath.Rel(absPath, p)
			if err != nil {
				return err
			}
			slashRel := filepath.ToSlash(rel)

			fInfo, err := os.Lstat(p)
			if err != nil {
				return err
			}

			if fInfo.Mode()&os.ModeSymlink != 0 {
				target, err := os.Readlink(p)
				if err != nil {
					return err
				}
				sens, reasons, err := policy.ClassifySensitivity(p)
				if err != nil {
					return err
				}
				if sens {
					anySens = true
					allReasons = append(allReasons, reasons...)
				}
				entries = append(entries, cas.Entry{
					RelPath:       slashRel,
					Mode:          uint32(fInfo.Mode().Perm()),
					ModTime:       fInfo.ModTime().UTC(),
					Size:          0,
					IsSymlink:     true,
					SymlinkTarget: target,
					Sensitive:     sens,
				})
				return nil
			}

			if !fInfo.Mode().IsRegular() {
				return nil
			}
			if fInfo.Size() > maxSize {
				return fmt.Errorf("%w: %s (%d > %d)", ErrFileTooLarge, p, fInfo.Size(), maxSize)
			}

			sens, reasons, err := policy.ClassifySensitivity(p)
			if err != nil {
				return err
			}
			if sens {
				anySens = true
				allReasons = append(allReasons, reasons...)
			}

			shaHex, err := e.putFileBlob(ctx, p, fInfo.Size())
			if err != nil {
				return err
			}
			entries = append(entries, cas.Entry{
				RelPath:   slashRel,
				Mode:      uint32(fInfo.Mode().Perm()),
				ModTime:   fInfo.ModTime().UTC(),
				Size:      fInfo.Size(),
				SHA256:    shaHex,
				Sensitive: sens,
			})
			totalSize += fInfo.Size()
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("snapshot save: walk %q: %w", absPath, err)
		}
		slices.SortFunc(entries, func(a, b cas.Entry) int {
			return strings.Compare(a.RelPath, b.RelPath)
		})
		contentHash = policy.HashEntries(entries)

	default:
		return nil, fmt.Errorf("snapshot save: unsupported file mode %v for %q", info.Mode(), absPath)
	}

	sourcePath := absPath
	if opts.SourcePathOverride != "" {
		sourcePath = opts.SourcePathOverride
	}

	hostname, _ := os.Hostname()
	manifest := &cas.ManifestV1{
		SchemaVersion:      cas.SchemaVersion,
		SnapshotID:         cas.NewULID(),
		CreatedAt:          createdAt,
		HostID:             e.hostID(),
		Hostname:           hostname,
		OS:                 runtime.GOOS,
		SourcePath:         sourcePath,
		SourceType:         sourceType,
		ProjectRoot:        projectRoot,
		ProjectName:        projectName,
		Git:                gitMeta,
		Reason:             opts.Reason,
		Actor:              opts.Actor,
		SessionID:          opts.SessionID,
		Origin:             origin,
		RetentionClass:     retClass,
		ExpiresAt:          expiresAt,
		Tags:               dedupeStrings(opts.Tags),
		Sensitive:          anySens,
		SensitivityReasons: dedupeStrings(allReasons),
		ContentHash:        contentHash,
		TotalSize:          totalSize,
		FileCount:          len(entries),
		Entries:            entries,
	}

	if err := e.Repo.PutManifest(ctx, manifest); err != nil {
		return nil, fmt.Errorf("snapshot save: store manifest: %w", err)
	}
	if e.Catalog != nil {
		if err := e.Catalog.UpsertSnapshot(manifest, true); err != nil {
			return nil, fmt.Errorf("snapshot save: index manifest: %w", err)
		}
	}
	return manifest, nil
}

func (e *Engine) putFileBlob(ctx context.Context, path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	shaHex, _, err := e.Repo.PutBlob(ctx, f, size)
	if err != nil {
		return "", fmt.Errorf("store blob for %q: %w", path, err)
	}
	return shaHex, nil
}

func (e *Engine) now() time.Time {
	if e != nil && e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

func (e *Engine) effectiveMaxFileSize(override int64) int64 {
	if override > 0 {
		return override
	}
	if e != nil && e.MaxFileSize > 0 {
		return e.MaxFileSize
	}
	return config.DefaultMaxFileSize
}

func (e *Engine) hostID() string {
	if e != nil && strings.TrimSpace(e.HostID) != "" {
		return strings.TrimSpace(e.HostID)
	}
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return strings.TrimSpace(h)
	}
	return "localhost"
}

func (e *Engine) resolveManifest(ctx context.Context, snapshotID string) (*cas.ManifestV1, bool, error) {
	if strings.TrimSpace(snapshotID) == "" {
		return nil, false, errors.New("snapshot_id is required")
	}

	if e.Catalog != nil {
		m, hasLocal, _, err := e.Catalog.GetSnapshot(snapshotID)
		if err == nil {
			return m, hasLocal, nil
		}
		if !errors.Is(err, catalog.ErrNotFound) {
			return nil, false, err
		}
	}

	if e.Repo == nil {
		return nil, false, fmt.Errorf("snapshot %q not found", snapshotID)
	}

	if host := e.hostID(); host != "" {
		if m, err := e.Repo.GetManifest(ctx, host, snapshotID); err == nil {
			return m, true, nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, false, err
		}
	}

	keys, err := e.Repo.ListManifestKeys(ctx)
	if err != nil {
		return nil, false, err
	}
	suffix := "/" + snapshotID + ".json"
	for _, k := range keys {
		if strings.HasSuffix(k.Key, suffix) {
			m, err := e.Repo.GetManifestByKey(ctx, k.Key)
			if err != nil {
				return nil, false, err
			}
			return m, true, nil
		}
	}
	return nil, false, fmt.Errorf("snapshot %q: %w", snapshotID, store.ErrNotFound)
}

func buildExcludeSet(noDefault bool, extra []string) map[string]struct{} {
	set := make(map[string]struct{})
	if !noDefault {
		for _, name := range policy.DefaultExcludes {
			if name != "" {
				set[name] = struct{}{}
			}
		}
	}
	for _, name := range extra {
		trimmed := strings.TrimSpace(name)
		if trimmed != "" {
			set[trimmed] = struct{}{}
		}
	}
	return set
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
