package policy

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/edynasty/bakguard/internal/cas"
)

// InspectGit inspects the Git repository state for path and returns the
// populated cas.GitMeta along with the canonical repository root path.
// If git is unavailable or path is outside any Git working tree, it returns
// GitMeta{IsRepo: false}, "", nil.
func InspectGit(path string) (cas.GitMeta, string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return cas.GitMeta{}, "", fmt.Errorf("inspect git %q: %w", path, err)
	}
	info, err := os.Lstat(absPath)
	if err != nil {
		return cas.GitMeta{}, "", fmt.Errorf("inspect git %q: %w", path, err)
	}

	if _, err := exec.LookPath("git"); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return cas.GitMeta{IsRepo: false}, "", nil
		}
		return cas.GitMeta{}, "", fmt.Errorf("inspect git lookup: %w", err)
	}

	inspectDir := absPath
	if !info.IsDir() {
		inspectDir = filepath.Dir(absPath)
	}

	inside, ok := gitOutput(inspectDir, "rev-parse", "--is-inside-work-tree")
	if !ok || inside != "true" {
		return cas.GitMeta{IsRepo: false}, "", nil
	}

	rawRoot, ok := gitOutput(inspectDir, "rev-parse", "--show-toplevel")
	if !ok || rawRoot == "" {
		return cas.GitMeta{IsRepo: false}, "", nil
	}
	projectRoot := filepath.Clean(rawRoot)
	if evalRoot, err := filepath.EvalSymlinks(projectRoot); err == nil {
		projectRoot = evalRoot
	}

	resolvedPath, err := resolvePathForGit(absPath, info.IsDir())
	if err != nil {
		resolvedPath = absPath
	}

	relPath, err := filepath.Rel(projectRoot, resolvedPath)
	if err != nil || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return cas.GitMeta{IsRepo: false}, "", nil
	}

	meta := cas.GitMeta{IsRepo: true}

	if branch, ok := gitOutput(projectRoot, "rev-parse", "--abbrev-ref", "HEAD"); ok && branch != "" && branch != "HEAD" {
		meta.Branch = branch
	} else if branch, ok := gitOutput(projectRoot, "symbolic-ref", "--short", "HEAD"); ok && branch != "" {
		meta.Branch = branch
	}
	if commit, ok := gitOutput(projectRoot, "rev-parse", "HEAD"); ok {
		meta.Commit = commit
	}

	gitTarget := filepath.ToSlash(relPath)
	if info.IsDir() {
		if gitTarget == "" {
			gitTarget = "."
		}
		if statusOut, ok := gitOutput(projectRoot, "status", "--porcelain", "--", gitTarget); ok && statusOut != "" {
			meta.Dirty = true
		}
		if trackedOut, ok := gitOutput(projectRoot, "ls-files", "--", gitTarget); ok && trackedOut != "" {
			meta.FileTracked = true
		}
		meta.FileIgnored = gitSuccess(projectRoot, "check-ignore", "-q", "--", gitTarget)
	} else {
		meta.FileTracked = gitSuccess(projectRoot, "ls-files", "--error-unmatch", "--", gitTarget)
		meta.FileIgnored = gitSuccess(projectRoot, "check-ignore", "-q", "--", gitTarget)
		if statusOut, ok := gitOutput(projectRoot, "status", "--porcelain", "--", gitTarget); ok && statusOut != "" {
			meta.Dirty = true
		}
	}

	return meta, projectRoot, nil
}

func resolvePathForGit(absPath string, isDir bool) (string, error) {
	if isDir {
		return filepath.EvalSymlinks(absPath)
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(absPath))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(absPath)), nil
}

func gitOutput(dir string, args ...string) (string, bool) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return "", false
	}
	return strings.TrimSpace(stdout.String()), true
}

func gitSuccess(dir string, args ...string) bool {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	return cmd.Run() == nil
}
