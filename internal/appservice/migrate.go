package appservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/daemon"
	"github.com/edynasty/bakguard/internal/store/local"
	"github.com/edynasty/bakguard/internal/syncer"
)

// SetConnectorAutoSync toggles whether a connector is part of the Agent default auto-sync route.
func (s *Service) SetConnectorAutoSync(_ context.Context, name string, enabled bool) ([]string, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("connector name is required")
	}
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}
	if _, ok := cfg.GetRemote(name); !ok {
		return nil, fmt.Errorf("connector %q is not registered", name)
	}
	if enabled {
		if !slices.Contains(cfg.Defaults.AutoSyncRemotes, name) {
			cfg.Defaults.AutoSyncRemotes = append(cfg.Defaults.AutoSyncRemotes, name)
		}
	} else {
		cfg.Defaults.AutoSyncRemotes = removeString(cfg.Defaults.AutoSyncRemotes, name)
	}
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		return nil, err
	}
	if enabled {
		daemon.NotifySyncAsync(paths, name)
	}
	return nonNilStrings(cfg.Defaults.AutoSyncRemotes), nil
}

// RelocateLocalVault copies the local Agent backup vault to a new directory, verifies CAS
// integrity at the destination, updates config.yaml atomically, and optionally removes the old copy.
func (s *Service) RelocateLocalVault(ctx context.Context, req RelocateVaultRequest) (*RelocateVaultResponse, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	rawNew := strings.TrimSpace(req.NewPath)
	if rawNew == "" {
		return nil, errors.New("new vault path is required")
	}
	cfg, paths, err := s.loadConfigAndPaths()
	if err != nil {
		return nil, err
	}
	oldPath := strings.TrimSpace(cfg.Local.Path)
	if oldPath == "" {
		oldPath = paths.VaultDir
	}
	oldAbs, err := filepath.Abs(expandTilde(oldPath))
	if err != nil {
		return nil, fmt.Errorf("resolve current vault path: %w", err)
	}
	newAbs, err := filepath.Abs(expandTilde(rawNew))
	if err != nil {
		return nil, fmt.Errorf("resolve destination vault path: %w", err)
	}
	if oldAbs == newAbs {
		return nil, errors.New("destination path is identical to current vault path")
	}
	// Prevent copying a directory into itself or its parent replacing itself.
	if isSubPath(oldAbs, newAbs) {
		return nil, errors.New("destination path cannot be inside current vault directory")
	}
	if isSubPath(newAbs, oldAbs) {
		return nil, errors.New("destination path cannot be an ancestor of current vault directory")
	}

	// Ensure old vault is readable and valid before copying.
	oldStore, err := local.New("local", "local", oldAbs)
	if err != nil {
		return nil, err
	}
	if _, err := openCASRepo(ctx, oldStore, cfg.Local.KeyFile, cfg.Local.PassphraseEnv); err != nil {
		return nil, fmt.Errorf("verify current vault: %w", err)
	}

	// Ensure destination is either absent or an empty directory.
	if st, err := os.Stat(newAbs); err == nil {
		if !st.IsDir() {
			return nil, fmt.Errorf("destination %q exists and is not a directory", newAbs)
		}
		entries, err := os.ReadDir(newAbs)
		if err != nil {
			return nil, err
		}
		if len(entries) > 0 {
			return nil, fmt.Errorf("destination directory %q must be empty", newAbs)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	filesMoved, bytesMoved, err := copyDirTree(oldAbs, newAbs)
	if err != nil {
		_ = os.RemoveAll(newAbs)
		return nil, fmt.Errorf("copy vault to new location: %w", err)
	}

	// Verify copied CAS repository opens cleanly before switching config.
	newStore, err := local.New("local", "local", newAbs)
	if err != nil {
		_ = os.RemoveAll(newAbs)
		return nil, err
	}
	if _, err := openCASRepo(ctx, newStore, cfg.Local.KeyFile, cfg.Local.PassphraseEnv); err != nil {
		_ = os.RemoveAll(newAbs)
		return nil, fmt.Errorf("verify relocated vault: %w", err)
	}

	cfg.Local.Path = newAbs
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		return nil, fmt.Errorf("update config with new vault path: %w", err)
	}

	oldRemoved := false
	if req.RemoveOld {
		if rmErr := os.RemoveAll(oldAbs); rmErr == nil {
			oldRemoved = true
		}
	}

	return &RelocateVaultResponse{
		OldPath:    oldAbs,
		NewPath:    newAbs,
		FilesMoved: filesMoved,
		BytesMoved: bytesMoved,
		OldRemoved: oldRemoved,
	}, nil
}

// MigrateLocation transfers Agent snapshots and CAS blobs between any two managed locations
// ("local" or any configured connector) and optionally updates Agent auto-sync routing.
func (s *Service) MigrateLocation(ctx context.Context, req MigrateLocationRequest) (*MigrateLocationResponse, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	src := strings.TrimSpace(req.Source)
	dst := strings.TrimSpace(req.Destination)
	if src == "" || dst == "" {
		return nil, errors.New("source and destination locations are required")
	}
	if src == dst {
		return nil, errors.New("source and destination locations must be different")
	}

	cfg, paths, localRepo, cat, _, cleanup, err := s.openLocalSession(ctx, false)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	var (
		snapsSynced  int
		snapsSkipped int
		blobsXfer    int
		blobsDedup   int
		bytesXfer    int64
	)

	addReport := func(rep *syncer.SyncReport) {
		if rep == nil {
			return
		}
		snapsSynced += len(rep.ManifestsSynced)
		snapsSkipped += len(rep.ManifestsSkipped)
		blobsXfer += rep.BlobsTransferred
		blobsDedup += rep.BlobsDeduped
		bytesXfer += rep.BytesTransferred
	}

	switch {
	case src == "local" && dst != "local":
		dstCfg, ok := cfg.GetRemote(dst)
		if !ok {
			return nil, fmt.Errorf("destination connector %q is not registered", dst)
		}
		dstRepo, closeDst, err := s.openRemoteRepo(ctx, dstCfg, paths, true)
		if err != nil {
			return nil, fmt.Errorf("open destination %q: %w", dst, err)
		}
		rep, err := syncer.Push(ctx, localRepo, cat, dstRepo, dstCfg, syncer.PushOptions{
			SnapshotIDs:             req.SnapshotIDs,
			AllowPlaintextSensitive: false,
		})
		closeDst()
		if err != nil {
			return nil, err
		}
		addReport(rep)

	case src != "local" && dst == "local":
		srcCfg, ok := cfg.GetRemote(src)
		if !ok {
			return nil, fmt.Errorf("source connector %q is not registered", src)
		}
		srcRepo, closeSrc, err := s.openRemoteRepo(ctx, srcCfg, paths, false)
		if err != nil {
			return nil, fmt.Errorf("open source %q: %w", src, err)
		}
		rep, err := syncer.Pull(ctx, localRepo, cat, srcRepo, srcCfg, syncer.PullOptions{
			SnapshotIDs: req.SnapshotIDs,
			IndexOnly:   false,
		})
		closeSrc()
		if err != nil {
			return nil, err
		}
		addReport(rep)

	default:
		// Remote-to-remote migration via verified local CAS relay (re-encrypts with destination repo key).
		srcCfg, ok := cfg.GetRemote(src)
		if !ok {
			return nil, fmt.Errorf("source connector %q is not registered", src)
		}
		dstCfg, ok := cfg.GetRemote(dst)
		if !ok {
			return nil, fmt.Errorf("destination connector %q is not registered", dst)
		}
		srcRepo, closeSrc, err := s.openRemoteRepo(ctx, srcCfg, paths, false)
		if err != nil {
			return nil, fmt.Errorf("open source %q: %w", src, err)
		}
		pullRep, pullErr := syncer.Pull(ctx, localRepo, cat, srcRepo, srcCfg, syncer.PullOptions{
			SnapshotIDs: req.SnapshotIDs,
			IndexOnly:   false,
		})
		closeSrc()
		if pullErr != nil {
			return nil, fmt.Errorf("pull from %q: %w", src, pullErr)
		}

		dstRepo, closeDst, err := s.openRemoteRepo(ctx, dstCfg, paths, true)
		if err != nil {
			return nil, fmt.Errorf("open destination %q: %w", dst, err)
		}
		pushIDs := req.SnapshotIDs
		if len(pushIDs) == 0 && pullRep != nil {
			pushIDs = append(append([]string{}, pullRep.ManifestsSynced...), pullRep.ManifestsSkipped...)
		}
		pushRep, pushErr := syncer.Push(ctx, localRepo, cat, dstRepo, dstCfg, syncer.PushOptions{
			SnapshotIDs:             pushIDs,
			AllowPlaintextSensitive: false,
		})
		closeDst()
		if pushErr != nil {
			return nil, fmt.Errorf("push to %q: %w", dst, pushErr)
		}
		addReport(pushRep)
	}

	routeChanged := false
	if req.SwitchAutoSync && dst != "local" {
		if !slices.Contains(cfg.Defaults.AutoSyncRemotes, dst) {
			cfg.Defaults.AutoSyncRemotes = append(cfg.Defaults.AutoSyncRemotes, dst)
			routeChanged = true
		}
	}
	if req.DeactivateSource && src != "local" {
		next := removeString(cfg.Defaults.AutoSyncRemotes, src)
		if len(next) != len(cfg.Defaults.AutoSyncRemotes) {
			cfg.Defaults.AutoSyncRemotes = next
			routeChanged = true
		}
	}
	if routeChanged {
		if err := config.Save(paths.ConfigFile, cfg); err != nil {
			return nil, fmt.Errorf("save updated routing policy: %w", err)
		}
	}

	return &MigrateLocationResponse{
		Source:               src,
		Destination:          dst,
		SnapshotsTransferred: snapsSynced,
		SnapshotsSkipped:     snapsSkipped,
		BlobsTransferred:     blobsXfer,
		BlobsDeduped:         blobsDedup,
		BytesTransferred:     bytesXfer,
		AutoSyncRemotes:      nonNilStrings(cfg.Defaults.AutoSyncRemotes),
	}, nil
}

func isSubPath(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func copyDirTree(srcRoot, dstRoot string) (int, int64, error) {
	var files int
	var totalBytes int64
	if err := os.MkdirAll(dstRoot, 0o700); err != nil {
		return 0, 0, err
	}
	err := filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dstRoot, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		n, err := copySingleFile(path, target, info.Mode().Perm())
		if err != nil {
			return err
		}
		files++
		totalBytes += n
		return nil
	})
	return files, totalBytes, err
}

func copySingleFile(src, dst string, mode fs.FileMode) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	return n, nil
}
