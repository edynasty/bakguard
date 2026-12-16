package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/bakguard/internal/config"
)

const (
	ExitOK               = 0
	ExitCodeError        = 1
	ExitBackupNeeded     = 10
	ExitAdoptRecommended = 11
	ExitSensitiveBlocked = 20
)

// ExitError carries an explicit process exit code while keeping command execution
// testable in-process without calling os.Exit inside subcommands.
type ExitError struct {
	Code    int
	Err     error
	Printed bool
}

func (e *ExitError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

func (e *ExitError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type secretRegistry struct {
	mu      sync.Mutex
	secrets []string
	seen    map[string]struct{}
}

func newSecretRegistry() *secretRegistry {
	return &secretRegistry{
		seen: make(map[string]struct{}),
	}
}

func (r *secretRegistry) add(vals ...string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range vals {
		if v == "" {
			continue
		}
		if _, ok := r.seen[v]; ok {
			continue
		}
		r.seen[v] = struct{}{}
		r.secrets = append(r.secrets, v)
	}
}

func (r *secretRegistry) addFromEnv(varName string) {
	name := strings.TrimSpace(varName)
	if name == "" {
		return
	}
	if val := os.Getenv(name); val != "" {
		r.add(val)
	}
}

func (r *secretRegistry) addURLPassword(raw string) {
	if raw == "" || !strings.Contains(raw, "://") || !strings.Contains(raw, "@") {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return
	}
	if pass, ok := u.User.Password(); ok && pass != "" {
		r.add(pass)
	}
}

func (r *secretRegistry) registerConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}
	r.addFromEnv(cfg.Local.PassphraseEnv)
	r.addFromEnv("BAKGUARD_PASSPHRASE")
	r.addFromEnv("BAKGUARD_SERVER_TOKEN")
	r.addFromEnv("AWS_SECRET_ACCESS_KEY")
	r.addFromEnv("AWS_SESSION_TOKEN")
	r.addFromEnv("BAKGUARD_SSH_PASSPHRASE")

	for _, rem := range cfg.Remotes {
		r.add(rem.ClientSecret)
		r.addURLPassword(rem.ServerURL)
		r.addURLPassword(rem.Endpoint)
		r.addURLPassword(rem.Path)
		r.addFromEnv(rem.PassphraseEnv)
		r.addFromEnv(rem.TokenEnv)
		r.addFromEnv(rem.PasswordEnv)
		if rem.TokenFile != "" {
			if raw, err := os.ReadFile(expandTilde(rem.TokenFile)); err == nil {
				if trimmed := strings.TrimSpace(string(raw)); trimmed != "" {
					r.add(trimmed)
				}
			}
		}
	}
}

func (r *secretRegistry) redact(text string) string {
	if r == nil || text == "" {
		return text
	}
	r.mu.Lock()
	copied := append([]string(nil), r.secrets...)
	r.mu.Unlock()
	return config.Redact(text, copied...)
}

func writeJSON(w io.Writer, v any, sec *secretRegistry) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode json output: %w", err)
	}
	out := string(raw)
	if sec != nil {
		out = sec.redact(out)
	}
	_, err = fmt.Fprintln(w, out)
	return err
}

func writeLine(w io.Writer, sec *secretRegistry, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if sec != nil {
		msg = sec.redact(msg)
	}
	_, _ = fmt.Fprintln(w, msg)
}

func parseDurationFlexible(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if s == "0" {
		return 0, nil
	}
	if strings.HasSuffix(s, "d") || strings.HasSuffix(s, "D") {
		numStr := strings.TrimSpace(s[:len(s)-1])
		days, err := strconv.ParseFloat(numStr, 64)
		if err != nil || days < 0 {
			return 0, fmt.Errorf("invalid day duration %q", raw)
		}
		return time.Duration(days * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	return d, nil
}

func parseTimeFlexible(raw string, now time.Time) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	if d, err := parseDurationFlexible(s); err == nil && d >= 0 {
		return now.UTC().Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("unrecognized time %q (expected RFC3339, YYYY-MM-DD, or duration like 7d/24h)", raw)
}
