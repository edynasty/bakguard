package policy

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const maxSensitivityScanBytes = 64 * 1024

var (
	pemPrivateKeyRe = regexp.MustCompile(`(?m)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	tokenPatternRe  = regexp.MustCompile(`(?:ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{16,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|xox[baprs]-[A-Za-z0-9-]{10,})`)
	secretAssignRe  = regexp.MustCompile(`(?i)(?:^|[\s,{'"` + "`" + `])(?:[a-z0-9_]*_)?(password|passwd|secret|api_key|apikey|access_token|private_key)["'` + "`" + `]?\s*(:|=)\s*([^\s=,#;][^\r\n]*)`)
)

// ClassifySensitivity inspects a file's name and first 64 KiB of non-binary
// text to determine whether it likely contains credentials or secrets.
// Returned reason tags never include raw secret values.
func ClassifySensitivity(path string) (bool, []string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, nil, fmt.Errorf("classify sensitivity %q: %w", path, err)
	}
	if info.IsDir() {
		return false, nil, fmt.Errorf("classify sensitivity %q: path is a directory", path)
	}

	var reasons []string
	if pattern, matched := matchSensitiveFilename(filepath.Base(path)); matched {
		reasons = append(reasons, "filename_pattern:"+pattern)
	}

	if info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
		sample, err := readSensitivitySample(path)
		if err != nil {
			return false, nil, fmt.Errorf("classify sensitivity %q: %w", path, err)
		}
		if len(sample) > 0 && bytes.IndexByte(sample, 0) < 0 {
			reasons = append(reasons, scanSensitiveText(string(sample))...)
		}
	}

	reasons = dedupeStrings(reasons)
	return len(reasons) > 0, reasons, nil
}

func matchSensitiveFilename(base string) (string, bool) {
	lower := strings.ToLower(base)
	switch {
	case lower == ".env":
		return ".env", true
	case strings.HasPrefix(lower, ".env."):
		return ".env.*", true
	case lower == ".netrc":
		return ".netrc", true
	case lower == ".npmrc":
		return ".npmrc", true
	case strings.HasSuffix(lower, ".pem"):
		return "*.pem", true
	case strings.HasSuffix(lower, ".key"):
		return "*.key", true
	case strings.HasSuffix(lower, ".p12"):
		return "*.p12", true
	case strings.HasSuffix(lower, ".pfx"):
		return "*.pfx", true
	case strings.HasSuffix(lower, ".kubeconfig"):
		return "*.kubeconfig", true
	case strings.HasPrefix(lower, "id_rsa"):
		return "id_rsa*", true
	case strings.HasPrefix(lower, "id_ed25519"):
		return "id_ed25519*", true
	case strings.Contains(lower, "secret"):
		return "*secret*", true
	case strings.Contains(lower, "credential"):
		return "*credential*", true
	case strings.Contains(lower, "token"):
		return "*token*", true
	default:
		return "", false
	}
}

func readSensitivitySample(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	return io.ReadAll(io.LimitReader(f, maxSensitivityScanBytes))
}

func scanSensitiveText(text string) []string {
	var reasons []string
	if pemPrivateKeyRe.MatchString(text) {
		reasons = append(reasons, "pem_private_key")
	}
	if tokenPatternRe.MatchString(text) {
		reasons = append(reasons, "secret_token_pattern")
	}
	if hasSecretAssignment(text) {
		reasons = append(reasons, "secret_assignment")
	}
	return reasons
}

func hasSecretAssignment(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" ||
			strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "//") ||
			strings.HasPrefix(trimmed, "/*") ||
			strings.HasPrefix(trimmed, "*") {
			continue
		}
		matches := secretAssignRe.FindAllStringSubmatch(trimmed, -1)
		for _, m := range matches {
			if len(m) < 4 {
				continue
			}
			if !isPlaceholderValue(m[3]) {
				return true
			}
		}
	}
	return false
}

func isPlaceholderValue(raw string) bool {
	v := strings.TrimSpace(raw)
	if len(v) > 0 && (v[0] == '"' || v[0] == '\'' || v[0] == '`') {
		quote := v[0]
		if end := strings.IndexByte(v[1:], quote); end >= 0 {
			v = v[1 : 1+end]
		} else {
			v = strings.Trim(v, `"'`+"`")
		}
	} else {
		if idx := strings.Index(v, " #"); idx >= 0 {
			v = strings.TrimSpace(v[:idx])
		}
		v = strings.TrimRight(v, ",;}")
	}
	v = strings.TrimSpace(v)

	if len(v) < 3 {
		return true
	}
	if strings.HasPrefix(v, "$") || (strings.HasPrefix(v, "<") && strings.HasSuffix(v, ">")) {
		return true
	}
	if strings.Trim(v, "*") == "" || strings.Trim(v, "xX") == "" {
		return true
	}

	switch strings.ToLower(v) {
	case "null", "nil", "none", "true", "false", "changeme", "placeholder", "example", "redacted", "todo", "your_api_key", "your-api-key":
		return true
	}
	return false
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
