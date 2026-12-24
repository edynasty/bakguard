package version

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
)

const (
	// DefaultVersion is the fallback semantic version when ldflags are omitted.
	DefaultVersion = "0.2.0"
	// RepoURL is the canonical GitHub repository URL.
	RepoURL = "https://github.com/edynasty/bakguard"
	// LatestReleaseAPI is the GitHub Releases API endpoint for update checks.
	LatestReleaseAPI = "https://api.github.com/repos/edynasty/bakguard/releases/latest"
)

// Build-time variables overridden via -ldflags during release or Makefile builds.
var (
	Version   = DefaultVersion
	Commit    = "dev"
	BuildTime = ""
)

// Info describes the running BakGuard binary or desktop app version.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time,omitempty"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	GoVersion string `json:"go_version"`
	RepoURL   string `json:"repo_url"`
}

// Current returns structured version metadata for the current build.
func Current() Info {
	v := strings.TrimSpace(Version)
	if v == "" {
		v = DefaultVersion
	}
	c := strings.TrimSpace(Commit)
	if c == "" {
		c = "dev"
	}
	return Info{
		Version:   v,
		Commit:    c,
		BuildTime: strings.TrimSpace(BuildTime),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		GoVersion: runtime.Version(),
		RepoURL:   RepoURL,
	}
}

// String returns a compact human-readable version string.
func String() string {
	info := Current()
	if info.Commit != "" && info.Commit != "dev" {
		return fmt.Sprintf("%s (%s)", info.Version, info.Commit)
	}
	return info.Version
}

// CompareSemver compares two semantic version strings (optional leading "v").
// Returns -1 if a < b, 0 if equal, and +1 if a > b.
func CompareSemver(a, b string) int {
	aNums, aPre := parseSemver(a)
	bNums, bPre := parseSemver(b)
	for i := range 3 {
		if aNums[i] < bNums[i] {
			return -1
		}
		if aNums[i] > bNums[i] {
			return 1
		}
	}
	// Release version ranks higher than prerelease of the same core numbers.
	switch {
	case aPre == "" && bPre == "":
		return 0
	case aPre == "" && bPre != "":
		return 1
	case aPre != "" && bPre == "":
		return -1
	default:
		return strings.Compare(aPre, bPre)
	}
}

func parseSemver(raw string) ([3]int, string) {
	var nums [3]int
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	pre := ""
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		if n, err := strconv.Atoi(strings.TrimSpace(parts[i])); err == nil && n >= 0 {
			nums[i] = n
		}
	}
	return nums, pre
}
