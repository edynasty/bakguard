package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/cas"
)

// Verdict represents the deterministic engineering decision gate outcome.
type Verdict string

const (
	VerdictSkip              Verdict = "SKIP"
	VerdictAlreadyBackedUp   Verdict = "ALREADY_BACKED_UP"
	VerdictOptionalEphemeral Verdict = "OPTIONAL_EPHEMERAL"
	VerdictBackupRecommended Verdict = "BACKUP_RECOMMENDED"
	VerdictBackupRequired    Verdict = "BACKUP_REQUIRED"
	VerdictAdoptRecommended  Verdict = "ADOPT_RECOMMENDED"
)

// ExitCode returns the CLI exit code mapped to v according to spec §5.2.
func (v Verdict) ExitCode() int {
	switch v {
	case VerdictSkip, VerdictAlreadyBackedUp, VerdictOptionalEphemeral:
		return 0
	case VerdictBackupRecommended, VerdictBackupRequired:
		return 10
	case VerdictAdoptRecommended:
		return 11
	default:
		return 10
	}
}

func verdictPrecedence(v Verdict) int {
	switch v {
	case VerdictSkip:
		return 1
	case VerdictAlreadyBackedUp:
		return 2
	case VerdictOptionalEphemeral:
		return 3
	case VerdictAdoptRecommended:
		return 4
	case VerdictBackupRecommended:
		return 5
	case VerdictBackupRequired:
		return 6
	default:
		return 6
	}
}

// DefaultExcludes are directory/file names skipped by directory inspection and hashing.
var DefaultExcludes = []string{".git", "node_modules", "vendor", ".venv", "target", "dist"}

// UnexpiredLookup checks whether an identical unexpired local snapshot already exists.
type UnexpiredLookup interface {
	FindUnexpiredSnapshotID(sourcePath, contentHash string, now time.Time) (string, bool, error)
}

// FileVerdict captures the per-file decision breakdown inside a checked directory.
type FileVerdict struct {
	Path               string      `json:"path"`
	RelPath            string      `json:"rel_path"`
	Verdict            Verdict     `json:"verdict"`
	ExitCode           int         `json:"exit_code"`
	Reason             string      `json:"reason"`
	ExistingSnapshotID string      `json:"existing_snapshot_id,omitempty"`
	Git                cas.GitMeta `json:"git"`
	Sensitive          bool        `json:"sensitive"`
	SensitivityReasons []string    `json:"sensitivity_reasons,omitempty"`
	LegacyOriginal     string      `json:"legacy_original,omitempty"`
}

// CheckResult is the full output of the engineering decision gate for a file or directory.
type CheckResult struct {
	Path               string        `json:"path"`
	Verdict            Verdict       `json:"verdict"`
	ExitCode           int           `json:"exit_code"`
	Reason             string        `json:"reason"`
	SuggestedCommand   string        `json:"suggested_command,omitempty"`
	ExistingSnapshotID string        `json:"existing_snapshot_id,omitempty"`
	Git                cas.GitMeta   `json:"git"`
	Sensitive          bool          `json:"sensitive"`
	SensitivityReasons []string      `json:"sensitivity_reasons,omitempty"`
	Files              []FileVerdict `json:"files,omitempty"`
}

// Check evaluates path against Git state, unexpired local snapshots, legacy backup
// naming rules, and secret sensitivity classification.
func Check(path string, lookup UnexpiredLookup, now time.Time) (*CheckResult, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("policy check %q: %w", path, err)
	}
	info, err := os.Lstat(absPath)
	if err != nil {
		return nil, fmt.Errorf("policy check %q: %w", absPath, err)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	if !info.IsDir() {
		return checkSinglePath(absPath, info, lookup, now)
	}
	return checkDirectory(absPath, lookup, now)
}

func checkSinglePath(absPath string, info os.FileInfo, lookup UnexpiredLookup, now time.Time) (*CheckResult, error) {
	gitMeta, _, err := InspectGit(absPath)
	if err != nil {
		return nil, err
	}

	var sensitive bool
	var sensReasons []string
	if info.Mode()&os.ModeSymlink != 0 {
		if pat, ok := matchSensitiveFilename(filepath.Base(absPath)); ok {
			sensitive = true
			sensReasons = []string{"filename_pattern:" + pat}
		}
	} else {
		sensitive, sensReasons, err = ClassifySensitivity(absPath)
		if err != nil {
			return nil, err
		}
	}

	if info.Mode()&os.ModeSymlink == 0 && !info.Mode().IsRegular() {
		return &CheckResult{
			Path:               absPath,
			Verdict:            VerdictSkip,
			ExitCode:           VerdictSkip.ExitCode(),
			Reason:             fmt.Sprintf("Skipping non-regular filesystem entry (%s)", info.Mode().Type()),
			Git:                gitMeta,
			Sensitive:          sensitive,
			SensitivityReasons: sensReasons,
		}, nil
	}

	contentHash, err := ComputeContentHash(absPath, nil)
	if err != nil {
		return nil, err
	}

	var existingID string
	var found bool
	if lookup != nil {
		existingID, found, err = lookup.FindUnexpiredSnapshotID(absPath, contentHash, now)
		if err != nil {
			return nil, fmt.Errorf("policy check lookup %q: %w", absPath, err)
		}
	}

	isLegacy, legacyOrig := IsLegacyBackupName(filepath.Base(absPath))
	verdict, reason, suggested := decideSingleVerdict(absPath, gitMeta, found, existingID, isLegacy, legacyOrig)

	return &CheckResult{
		Path:               absPath,
		Verdict:            verdict,
		ExitCode:           verdict.ExitCode(),
		Reason:             reason,
		SuggestedCommand:   suggested,
		ExistingSnapshotID: existingID,
		Git:                gitMeta,
		Sensitive:          sensitive,
		SensitivityReasons: sensReasons,
	}, nil
}

func checkDirectory(absPath string, lookup UnexpiredLookup, now time.Time) (*CheckResult, error) {
	dirGitMeta, _, err := InspectGit(absPath)
	if err != nil {
		return nil, err
	}

	excludeSet := toExcludeSet(DefaultExcludes)
	var fileVerdicts []FileVerdict
	var allSensReasons []string
	anySensitive := false

	err = filepath.WalkDir(absPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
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

		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink == 0 && !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(absPath, p)
		if err != nil {
			return err
		}
		singleRes, err := checkSinglePath(p, info, lookup, now)
		if err != nil {
			return err
		}

		_, legacyOrig := IsLegacyBackupName(d.Name())
		fv := FileVerdict{
			Path:               p,
			RelPath:            filepath.ToSlash(rel),
			Verdict:            singleRes.Verdict,
			ExitCode:           singleRes.ExitCode,
			Reason:             singleRes.Reason,
			ExistingSnapshotID: singleRes.ExistingSnapshotID,
			Git:                singleRes.Git,
			Sensitive:          singleRes.Sensitive,
			SensitivityReasons: singleRes.SensitivityReasons,
			LegacyOriginal:     legacyOrig,
		}
		fileVerdicts = append(fileVerdicts, fv)
		if singleRes.Sensitive {
			anySensitive = true
			allSensReasons = append(allSensReasons, singleRes.SensitivityReasons...)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("policy check walk %q: %w", absPath, err)
	}

	allSensReasons = dedupeStrings(allSensReasons)

	dirContentHash, err := ComputeContentHash(absPath, DefaultExcludes)
	if err != nil {
		return nil, err
	}
	if lookup != nil {
		existingID, found, err := lookup.FindUnexpiredSnapshotID(absPath, dirContentHash, now)
		if err != nil {
			return nil, fmt.Errorf("policy check dir lookup %q: %w", absPath, err)
		}
		if found {
			return &CheckResult{
				Path:               absPath,
				Verdict:            VerdictAlreadyBackedUp,
				ExitCode:           VerdictAlreadyBackedUp.ExitCode(),
				Reason:             fmt.Sprintf("Identical unexpired snapshot %s already exists in local vault", existingID),
				ExistingSnapshotID: existingID,
				Git:                dirGitMeta,
				Sensitive:          anySensitive,
				SensitivityReasons: allSensReasons,
				Files:              fileVerdicts,
			}, nil
		}
	}

	aggVerdict, aggReason, suggested := aggregateDirectoryVerdict(absPath, dirGitMeta, fileVerdicts)

	return &CheckResult{
		Path:               absPath,
		Verdict:            aggVerdict,
		ExitCode:           aggVerdict.ExitCode(),
		Reason:             aggReason,
		SuggestedCommand:   suggested,
		Git:                dirGitMeta,
		Sensitive:          anySensitive,
		SensitivityReasons: allSensReasons,
		Files:              fileVerdicts,
	}, nil
}

func decideSingleVerdict(
	absPath string,
	gitMeta cas.GitMeta,
	alreadyBackedUp bool,
	existingID string,
	isLegacy bool,
	legacyOrig string,
) (Verdict, string, string) {
	if alreadyBackedUp {
		return VerdictAlreadyBackedUp,
			fmt.Sprintf("Identical unexpired snapshot %s already exists in local vault", existingID),
			""
	}
	if isLegacy {
		reason := "Matches legacy backup naming pattern"
		if legacyOrig != "" {
			reason = fmt.Sprintf("Matches legacy backup naming pattern (inferred original: %s)", legacyOrig)
		}
		return VerdictAdoptRecommended, reason, fmt.Sprintf("bakguard adopt %q", absPath)
	}
	if !gitMeta.IsRepo {
		return VerdictBackupRequired,
			"Path is outside any Git repository",
			fmt.Sprintf("bakguard save %q --reason \"<reason>\" --class working", absPath)
	}
	if !gitMeta.FileTracked || gitMeta.FileIgnored {
		reason := "Inside Git repository and untracked"
		if gitMeta.FileIgnored {
			reason = "Inside Git repository but ignored by Git"
		}
		return VerdictBackupRecommended,
			reason,
			fmt.Sprintf("bakguard save %q --reason \"<reason>\" --class working", absPath)
	}
	if gitMeta.Dirty {
		return VerdictOptionalEphemeral,
			"Inside Git repository, tracked, with uncommitted local modifications",
			fmt.Sprintf("bakguard save %q --reason \"<reason>\" --class ephemeral", absPath)
	}
	sha := shortSHA(gitMeta.Commit)
	reason := "Inside Git repository, tracked, and clean"
	if sha != "" {
		reason = fmt.Sprintf("Do not back up; Git commit %s already preserves this file", sha)
	}
	return VerdictSkip, reason, ""
}

func aggregateDirectoryVerdict(absPath string, dirGit cas.GitMeta, files []FileVerdict) (Verdict, string, string) {
	if len(files) == 0 {
		if !dirGit.IsRepo {
			return VerdictBackupRequired,
				"Empty directory outside any Git repository",
				fmt.Sprintf("bakguard save %q --reason \"<reason>\" --class working", absPath)
		}
		return VerdictSkip, "Directory contains no files requiring backup", ""
	}

	worst := VerdictSkip
	counts := make(map[Verdict]int)
	for _, f := range files {
		counts[f.Verdict]++
		if verdictPrecedence(f.Verdict) > verdictPrecedence(worst) {
			worst = f.Verdict
		}
	}

	switch worst {
	case VerdictBackupRequired:
		return worst,
			fmt.Sprintf("%d file(s) outside any Git repository require backup", counts[VerdictBackupRequired]),
			fmt.Sprintf("bakguard save %q --reason \"<reason>\" --class working", absPath)
	case VerdictBackupRecommended:
		return worst,
			fmt.Sprintf("%d untracked or gitignored file(s) in directory recommended for backup", counts[VerdictBackupRecommended]),
			fmt.Sprintf("bakguard save %q --reason \"<reason>\" --class working", absPath)
	case VerdictAdoptRecommended:
		return worst,
			fmt.Sprintf("%d legacy backup file(s) recommended for adoption", counts[VerdictAdoptRecommended]),
			fmt.Sprintf("bakguard adopt %q", absPath)
	case VerdictOptionalEphemeral:
		return worst,
			fmt.Sprintf("%d tracked file(s) have uncommitted local modifications", counts[VerdictOptionalEphemeral]),
			fmt.Sprintf("bakguard save %q --reason \"<reason>\" --class ephemeral", absPath)
	case VerdictAlreadyBackedUp:
		return worst,
			"All files requiring backup already have unexpired snapshots",
			""
	default:
		return VerdictSkip,
			fmt.Sprintf("All %d inspected file(s) are tracked and clean in Git", len(files)),
			""
	}
}

func shortSHA(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

// ComputeFileContentHash computes the canonical "sha256:<hex>" digest for a regular file,
// or a deterministic mode/type digest for non-regular entries without opening them.
func ComputeFileContentHash(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		sum := sha256.Sum256([]byte("nonregular:" + info.Mode().Type().String()))
		return "sha256:" + hex.EncodeToString(sum[:]), nil
	}
	hexDigest, err := hashFileSHA256Hex(path)
	if err != nil {
		return "", err
	}
	return "sha256:" + hexDigest, nil
}

// ComputeContentHash computes a deterministic "sha256:<hex>" content hash for
// either a file/symlink or a directory tree (skipping excludes by base name).
// When excludes is nil, DefaultExcludes is applied.
func ComputeContentHash(path string, excludes []string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("compute content hash %q: %w", path, err)
	}

	if !info.IsDir() {
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return "", fmt.Errorf("read symlink %q: %w", path, err)
			}
			return HashEntries([]cas.Entry{{
				RelPath:       filepath.Base(path),
				IsSymlink:     true,
				SymlinkTarget: target,
			}}), nil
		}
		return ComputeFileContentHash(path)
	}

	if excludes == nil {
		excludes = DefaultExcludes
	}
	excludeSet := toExcludeSet(excludes)
	var entries []cas.Entry

	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == path {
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

		rel, err := filepath.Rel(path, p)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		fInfo, err := d.Info()
		if err != nil {
			return err
		}
		if fInfo.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			entries = append(entries, cas.Entry{
				RelPath:       slashRel,
				IsSymlink:     true,
				SymlinkTarget: target,
			})
			return nil
		}
		if !fInfo.Mode().IsRegular() {
			return nil
		}
		hexDigest, err := hashFileSHA256Hex(p)
		if err != nil {
			return err
		}
		entries = append(entries, cas.Entry{
			RelPath: slashRel,
			SHA256:  hexDigest,
		})
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("compute dir content hash %q: %w", path, err)
	}
	return HashEntries(entries), nil
}

// HashEntries computes a deterministic canonical "sha256:<hex>" digest over
// manifest entries sorted lexicographically by RelPath.
func HashEntries(entries []cas.Entry) string {
	sorted := make([]cas.Entry, len(entries))
	copy(sorted, entries)
	slices.SortFunc(sorted, func(a, b cas.Entry) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})

	h := sha256.New()
	for _, e := range sorted {
		if e.IsSymlink {
			_, _ = fmt.Fprintf(h, "L\t%s\t%s\n", e.RelPath, e.SymlinkTarget)
		} else {
			_, _ = fmt.Fprintf(h, "F\t%s\t%s\n", e.RelPath, e.SHA256)
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func hashFileSHA256Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %q: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func toExcludeSet(excludes []string) map[string]struct{} {
	set := make(map[string]struct{}, len(excludes))
	for _, name := range excludes {
		if name != "" {
			set[name] = struct{}{}
		}
	}
	return set
}
