package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const (
	// ScopeRead permits read-only GET/HEAD operations.
	ScopeRead = "read"
	// ScopeWrite permits blob/snapshot/manifest/repo writes and deletions (and implies read).
	ScopeWrite = "write"
	// ScopeAdmin permits server maintenance endpoints (/gc, /admin/reindex) and implies read+write.
	ScopeAdmin = "admin"
)

type authContextKey struct{}

type compiledTokenRule struct {
	rule     TokenRule
	digest   [sha256.Size]byte
	hasRead  bool
	hasWrite bool
	hasAdmin bool
}

func compileTokenRules(rules []TokenRule) ([]compiledTokenRule, error) {
	compiled := make([]compiledTokenRule, 0, len(rules))
	for i, r := range rules {
		normHash := strings.ToLower(strings.TrimSpace(r.TokenHash))
		if len(normHash) != sha256.Size*2 {
			return nil, fmt.Errorf("token rule %d (%q): token_hash must be 64 hex characters", i, r.Name)
		}
		decoded, err := hex.DecodeString(normHash)
		if err != nil || len(decoded) != sha256.Size {
			return nil, fmt.Errorf("token rule %d (%q): invalid token_hash hex", i, r.Name)
		}

		cr := compiledTokenRule{rule: r}
		copy(cr.digest[:], decoded)

		for _, s := range r.Scopes {
			switch strings.ToLower(strings.TrimSpace(s)) {
			case ScopeRead:
				cr.hasRead = true
			case ScopeWrite:
				cr.hasRead = true
				cr.hasWrite = true
			case ScopeAdmin:
				cr.hasRead = true
				cr.hasWrite = true
				cr.hasAdmin = true
			default:
				return nil, fmt.Errorf("token rule %d (%q): unsupported scope %q", i, r.Name, s)
			}
		}
		if !cr.hasRead && !cr.hasWrite && !cr.hasAdmin {
			return nil, fmt.Errorf("token rule %d (%q): at least one scope is required", i, r.Name)
		}
		compiled = append(compiled, cr)
	}
	return compiled, nil
}

func (c *compiledTokenRule) allowsScope(scope string) bool {
	if c == nil {
		return false
	}
	switch scope {
	case ScopeRead:
		return c.hasRead
	case ScopeWrite:
		return c.hasWrite
	case ScopeAdmin:
		return c.hasAdmin
	default:
		return false
	}
}

func (c *compiledTokenRule) allowsHost(hostID string) bool {
	if c == nil {
		return false
	}
	if c.rule.HostPrefix == "" {
		return true
	}
	return strings.HasPrefix(hostID, c.rule.HostPrefix)
}

func (s *Server) authenticateRequest(r *http.Request) (*compiledTokenRule, bool) {
	rawTok, ok := extractBearerToken(r.Header.Get("Authorization"))
	if !ok {
		return nil, false
	}
	sum := sha256.Sum256([]byte(rawTok))

	// Evaluate all rules in constant time per rule without short-circuiting.
	matchedIdx := -1
	for i := range s.tokens {
		if subtle.ConstantTimeCompare(sum[:], s.tokens[i].digest[:]) == 1 && matchedIdx == -1 {
			matchedIdx = i
		}
	}
	if matchedIdx < 0 {
		return nil, false
	}
	rule := s.tokens[matchedIdx]
	return &rule, true
}

func extractBearerToken(header string) (string, bool) {
	if len(header) <= len("Bearer ") {
		return "", false
	}
	if !strings.EqualFold(header[:len("Bearer ")], "Bearer ") {
		return "", false
	}
	tok := strings.TrimSpace(header[len("Bearer "):])
	if tok == "" {
		return "", false
	}
	return tok, true
}

func withAuthRule(ctx context.Context, rule *compiledTokenRule) context.Context {
	return context.WithValue(ctx, authContextKey{}, rule)
}

func authRuleFromContext(ctx context.Context) (*compiledTokenRule, error) {
	rule, ok := ctx.Value(authContextKey{}).(*compiledTokenRule)
	if !ok || rule == nil {
		return nil, errors.New("missing authenticated token context")
	}
	return rule, nil
}
