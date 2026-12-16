package policy

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	beforeDateLegacyRe = regexp.MustCompile(`(?i)^(.+?)[-_]before[-_]\d{8}(?:[-_]\d{4,6})?(.*)$`)
	bakSuffixLegacyRe  = regexp.MustCompile(`(?i)^(.+?)\.(?:bak|backup)(?:$|[._-].*|\d.*)$`)
	origOldLegacyRe    = regexp.MustCompile(`(?i)^(.+?)\.(?:orig|old)$`)
)

// IsLegacyBackupName reports whether name matches a legacy ad-hoc backup
// naming pattern and infers the original base filename when possible.
func IsLegacyBackupName(name string) (bool, string) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false, ""
	}
	base := filepath.Base(trimmed)
	if base == "" || base == "." || base == ".." {
		return false, ""
	}

	if m := beforeDateLegacyRe.FindStringSubmatch(base); len(m) == 3 {
		orig := m[1] + m[2]
		if orig != "" {
			return true, orig
		}
	}
	if m := bakSuffixLegacyRe.FindStringSubmatch(base); len(m) == 2 && m[1] != "" {
		return true, m[1]
	}
	if m := origOldLegacyRe.FindStringSubmatch(base); len(m) == 2 && m[1] != "" {
		return true, m[1]
	}
	return false, ""
}
