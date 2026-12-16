package cas

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"github.com/edynasty/bakguard/internal/crypto"
	"github.com/edynasty/bakguard/internal/store"
	"github.com/oklog/ulid/v2"
)

const (
	// SchemaVersion is the supported repository and manifest schema version.
	SchemaVersion = 1

	// RepoConfigKey is the store object key for the repository metadata file.
	RepoConfigKey = "repo.json"

	// EncryptionModeNone indicates an unencrypted CAS repository.
	EncryptionModeNone = "none"
	// EncryptionModeAES256GCM indicates streaming BKG1 AES-256-GCM encryption.
	EncryptionModeAES256GCM = "aes-256-gcm-stream"
)

// RetentionClass classifies how long a snapshot is retained before expiry.
type RetentionClass string

const (
	RetentionEphemeral RetentionClass = "ephemeral"
	RetentionWorking   RetentionClass = "working"
	RetentionMilestone RetentionClass = "milestone"
	RetentionArchive   RetentionClass = "archive"
)

// ParseRetentionClass parses and validates a retention class string.
func ParseRetentionClass(s string) (RetentionClass, error) {
	normalized := RetentionClass(strings.ToLower(strings.TrimSpace(s)))
	switch normalized {
	case RetentionEphemeral, RetentionWorking, RetentionMilestone, RetentionArchive:
		return normalized, nil
	default:
		return "", fmt.Errorf("invalid retention class %q (expected ephemeral, working, milestone, or archive)", s)
	}
}

// DefaultTTL returns the default retention duration for class, or (_, false) if
// the class has no automatic expiration (archive) or is unrecognized.
func DefaultTTL(class RetentionClass) (time.Duration, bool) {
	switch class {
	case RetentionEphemeral:
		return 7 * 24 * time.Hour, true
	case RetentionWorking:
		return 30 * 24 * time.Hour, true
	case RetentionMilestone:
		return 180 * 24 * time.Hour, true
	case RetentionArchive:
		return 0, false
	default:
		return 0, false
	}
}

// EncryptionMeta describes repository encryption parameters stored in repo.json.
type EncryptionMeta struct {
	Mode          string `json:"mode"`
	KeyID         string `json:"key_id,omitempty"`
	KDF           string `json:"kdf,omitempty"`
	SaltB64       string `json:"salt,omitempty"`
	WrappedDEKB64 string `json:"wrapped_dek,omitempty"`
	Time          uint32 `json:"time,omitempty"`
	MemoryKB      uint32 `json:"memory_kb,omitempty"`
	Threads       uint8  `json:"threads,omitempty"`
}

// KeyWrapParams converts EncryptionMeta into crypto.KeyWrapParams when a
// passphrase-wrapped DEK is stored, or returns nil if no wrapped DEK exists.
func (e EncryptionMeta) KeyWrapParams() *crypto.KeyWrapParams {
	if e.WrappedDEKB64 == "" || e.SaltB64 == "" || e.KDF == "" {
		return nil
	}
	return &crypto.KeyWrapParams{
		Mode:          "passphrase",
		KeyID:         e.KeyID,
		KDF:           e.KDF,
		SaltB64:       e.SaltB64,
		WrappedDEKB64: e.WrappedDEKB64,
		Time:          e.Time,
		MemoryKB:      e.MemoryKB,
		Threads:       e.Threads,
	}
}

// RepoConfig represents the persisted repo.json metadata at the repository root.
type RepoConfig struct {
	SchemaVersion int            `json:"schema_version"`
	RepoID        string         `json:"repo_id"`
	CreatedAt     time.Time      `json:"created_at"`
	Encryption    EncryptionMeta `json:"encryption"`
}

// GitMeta records Git repository state for the snapshot source at capture time.
type GitMeta struct {
	IsRepo      bool   `json:"is_repo"`
	Branch      string `json:"branch,omitempty"`
	Commit      string `json:"commit,omitempty"`
	Dirty       bool   `json:"dirty"`
	FileTracked bool   `json:"file_tracked"`
	FileIgnored bool   `json:"file_ignored"`
}

// Entry records a single file or symlink inside a snapshot manifest.
type Entry struct {
	RelPath       string    `json:"rel_path"`
	Mode          uint32    `json:"mode"`
	ModTime       time.Time `json:"mod_time"`
	Size          int64     `json:"size"`
	SHA256        string    `json:"sha256,omitempty"`
	IsSymlink     bool      `json:"is_symlink"`
	SymlinkTarget string    `json:"symlink_target,omitempty"`
	Sensitive     bool      `json:"sensitive"`
}

// ManifestV1 is the full snapshot metadata schema stored in manifests/<host_id>/<snapshot_id>.json.
type ManifestV1 struct {
	SchemaVersion      int            `json:"schema_version"`
	SnapshotID         string         `json:"snapshot_id"`
	CreatedAt          time.Time      `json:"created_at"`
	HostID             string         `json:"host_id"`
	Hostname           string         `json:"hostname"`
	OS                 string         `json:"os"`
	SourcePath         string         `json:"source_path"`
	SourceType         string         `json:"source_type"`
	ProjectRoot        string         `json:"project_root,omitempty"`
	ProjectName        string         `json:"project_name,omitempty"`
	Git                GitMeta        `json:"git"`
	Reason             string         `json:"reason,omitempty"`
	Actor              string         `json:"actor,omitempty"`
	SessionID          string         `json:"session_id,omitempty"`
	Origin             string         `json:"origin,omitempty"`
	RetentionClass     RetentionClass `json:"retention_class"`
	ExpiresAt          *time.Time     `json:"expires_at,omitempty"`
	Tags               []string       `json:"tags,omitempty"`
	Sensitive          bool           `json:"sensitive"`
	SensitivityReasons []string       `json:"sensitivity_reasons,omitempty"`
	ContentHash        string         `json:"content_hash"`
	TotalSize          int64          `json:"total_size"`
	FileCount          int            `json:"file_count"`
	Entries            []Entry        `json:"entries"`
}

// LockInfo describes an advisory or atomic GC lock object stored under locks/.
type LockInfo struct {
	LockID    string    `json:"lock_id"`
	HostID    string    `json:"host_id"`
	PID       int       `json:"pid"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// InitOptions configures initialization of a new CAS repository.
type InitOptions struct {
	Encrypt    bool
	DEK        []byte
	Passphrase string
	WrapParams *crypto.KeyWrapParams
	RepoID     string
	CreatedAt  time.Time
}

// NewULID generates a new cryptographically random ULID string.
func NewULID() string {
	return ulid.MustNew(ulid.Timestamp(time.Now().UTC()), rand.Reader).String()
}

// IsValidSHA256Hex reports whether s is a strict 64-character lowercase hex SHA-256 digest.
func IsValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// BlobKey returns the canonical CAS blob object key for a 64-char lowercase hex SHA-256 digest.
func BlobKey(sha256Hex string) (string, error) {
	if !IsValidSHA256Hex(sha256Hex) {
		return "", fmt.Errorf("%w: invalid sha256 hex %q", store.ErrInvalidKey, sha256Hex)
	}
	return fmt.Sprintf("blobs/sha256/%s/%s/%s", sha256Hex[0:2], sha256Hex[2:4], sha256Hex), nil
}

// ManifestKey returns the canonical manifest object key for hostID and snapshotID.
func ManifestKey(hostID, snapshotID string) (string, error) {
	if err := validateKeySegment("host_id", hostID); err != nil {
		return "", err
	}
	if err := validateKeySegment("snapshot_id", snapshotID); err != nil {
		return "", err
	}
	key := fmt.Sprintf("manifests/%s/%s.json", hostID, snapshotID)
	if err := store.ValidateKey(key); err != nil {
		return "", err
	}
	return key, nil
}

// LockKey returns the canonical GC lock object key for lockID.
func LockKey(lockID string) (string, error) {
	if err := validateKeySegment("lock_id", lockID); err != nil {
		return "", err
	}
	key := fmt.Sprintf("locks/gc-%s.json", lockID)
	if err := store.ValidateKey(key); err != nil {
		return "", err
	}
	return key, nil
}

func validateKeySegment(name, val string) error {
	if val == "" {
		return fmt.Errorf("%w: empty %s", store.ErrInvalidKey, name)
	}
	if val == "." || val == ".." {
		return fmt.Errorf("%w: invalid %s %q", store.ErrInvalidKey, name, val)
	}
	if strings.ContainsAny(val, "/\\\x00") {
		return fmt.Errorf("%w: invalid character in %s %q", store.ErrInvalidKey, name, val)
	}
	return nil
}
