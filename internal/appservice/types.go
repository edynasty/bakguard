package appservice

import (
	"github.com/edynasty/bakguard/internal/agentkit"
	"github.com/edynasty/bakguard/internal/cas"
	"github.com/edynasty/bakguard/internal/catalog"
	"github.com/edynasty/bakguard/internal/config"
	"github.com/edynasty/bakguard/internal/policy"
	"github.com/edynasty/bakguard/internal/snapshot"
	"github.com/edynasty/bakguard/internal/syncer"
)

// OverviewResponse summarizes the local BakGuard vault, settings, routing rules, recent snapshots, and agent status.
type OverviewResponse struct {
	Initialized           bool                      `json:"initialized"`
	Version               string                    `json:"version"`
	HostID                string                    `json:"host_id"`
	VaultPath             string                    `json:"vault_path"`
	ConfigPath            string                    `json:"config_path"`
	Encrypted             bool                      `json:"encrypted"`
	DefaultRetentionClass string                    `json:"default_retention_class"`
	MaxFileSize           int64                     `json:"max_file_size"`
	PrimaryTarget         string                    `json:"primary_target"`
	KeepLocalCopy         bool                      `json:"keep_local_copy"`
	RoutingRules          []config.RoutingRule      `json:"routing_rules"`
	AutoSyncRemotes       []string                  `json:"auto_sync_remotes"`
	RemotesCount          int                       `json:"remotes_count"`
	DefaultScanDir        string                    `json:"default_scan_dir"`
	Stats                 catalog.Stats             `json:"stats"`
	RecentSnapshots       []catalog.SnapshotSummary `json:"recent_snapshots"`
	Connectors            []ConnectorView           `json:"connectors"`
	AgentHarnesses        []agentkit.HarnessResult  `json:"agent_harnesses"`
}

// InitVaultRequest configures first-run vault initialization from the desktop app.
type InitVaultRequest struct {
	Path    string `json:"path"`
	Encrypt bool   `json:"encrypt"`
}

// UpdateDefaultsRequest updates default retention, file size cap, and auto-sync connectors.
type UpdateDefaultsRequest struct {
	RetentionClass  string   `json:"retention_class"`
	MaxFileSizeMB   int64    `json:"max_file_size_mb"`
	AutoSyncRemotes []string `json:"auto_sync_remotes"`
}

// CheckPathResponse enriches policy.CheckResult with filesystem stats for the New Backup sheet.
type CheckPathResponse struct {
	Path         string             `json:"path"`
	Exists       bool               `json:"exists"`
	IsDir        bool               `json:"is_dir"`
	Size         int64              `json:"size"`
	Policy       policy.CheckResult `json:"policy"`
	SuggestedTag string             `json:"suggested_tag,omitempty"`
}

// SaveSnapshotRequest creates a new backup snapshot via the desktop app.
type SaveSnapshotRequest struct {
	Path           string   `json:"path"`
	Reason         string   `json:"reason"`
	RetentionClass string   `json:"retention_class"`
	Tags           []string `json:"tags"`
	AutoSync       bool     `json:"auto_sync"`
}

// SaveSnapshotResponse returns the newly saved manifest plus optional auto-sync reports.
type SaveSnapshotResponse struct {
	Manifest    *cas.ManifestV1      `json:"manifest"`
	SyncReports []*syncer.SyncReport `json:"sync_reports,omitempty"`
	SyncWarning string               `json:"sync_warning,omitempty"`
}

// ListSnapshotsRequest filters snapshots from the local FTS5 catalog.
type ListSnapshotsRequest struct {
	Query   string `json:"q"`
	Path    string `json:"path"`
	Project string `json:"project"`
	Host    string `json:"host"`
	Actor   string `json:"actor"`
	Tag     string `json:"tag"`
	Remote  string `json:"remote"`
	Class   string `json:"class"`
	Limit   int    `json:"limit"`
}

// ListSnapshotsResponse wraps snapshot search results.
type ListSnapshotsResponse struct {
	Snapshots []catalog.SnapshotSummary `json:"snapshots"`
	Count     int                       `json:"count"`
}

// SnapshotDetailResponse returns full manifest metadata and sync locations.
type SnapshotDetailResponse struct {
	Manifest      *cas.ManifestV1 `json:"manifest"`
	HasLocalBlobs bool          `json:"has_local_blobs"`
	Remotes       []string      `json:"remotes"`
}

// RestoreSnapshotRequest configures dry-run preview or execution of a restore.
type RestoreSnapshotRequest struct {
	SnapshotID     string `json:"snapshot_id"`
	To             string `json:"to"`
	DryRun         bool   `json:"dry_run"`
	Mirror         bool   `json:"mirror"`
	NoSafetyBackup bool   `json:"no_safety_backup"`
}

// DeleteSnapshotRequest removes a snapshot everywhere ("delete"), frees local blobs while keeping
// cloud backup & index ("free_local"), or removes local index only ("local_only").
type DeleteSnapshotRequest struct {
	SnapshotID   string `json:"snapshot_id"`
	Mode         string `json:"mode,omitempty"`
	DeleteRemote bool   `json:"delete_remote,omitempty"`
}

// DeleteSnapshotResponse summarizes single-snapshot delete or local-space offload results.
type DeleteSnapshotResponse struct {
	SnapshotID     string   `json:"snapshot_id"`
	Mode           string   `json:"mode"`
	LocalDeleted   bool     `json:"local_deleted"`
	Offloaded      bool     `json:"offloaded,omitempty"`
	RemotesDeleted []string `json:"remotes_deleted,omitempty"`
	ReclaimedBytes int64    `json:"reclaimed_bytes,omitempty"`
}

// DeleteSnapshotsBatchRequest deletes or offloads multiple snapshots in one session.
type DeleteSnapshotsBatchRequest struct {
	SnapshotIDs  []string `json:"snapshot_ids"`
	Mode         string   `json:"mode,omitempty"`
	DeleteRemote bool     `json:"delete_remote,omitempty"`
}

// DeleteSnapshotsBatchResponse summarizes batch deletion or local-space offload results.
type DeleteSnapshotsBatchResponse struct {
	Mode           string            `json:"mode"`
	DeletedIDs     []string          `json:"deleted_ids"`
	OffloadedIDs   []string          `json:"offloaded_ids,omitempty"`
	RemotesDeleted []string          `json:"remotes_deleted,omitempty"`
	ReclaimedBytes int64             `json:"reclaimed_bytes,omitempty"`
	Failed         map[string]string `json:"failed,omitempty"`
}

// ConnectorTypeSpec describes one supported connector backend in the Connectors Gallery.
type ConnectorTypeSpec struct {
	Type               string `json:"type"`
	Category           string `json:"category"` // "private_server" | "cloud" | "local"
	SupportsOAuth      bool   `json:"supports_oauth"`
	IsSyncDir          bool   `json:"is_sync_dir"`
	SupportsEncryption bool   `json:"supports_encryption"`
	DefaultPort        int    `json:"default_port,omitempty"`
	DefaultScope       string `json:"default_scope,omitempty"`
}

// ConnectorAuthStatus reports OAuth2 credential status for gdrive/onedrive connectors.
type ConnectorAuthStatus struct {
	Supported     bool   `json:"supported"`
	Authenticated bool   `json:"authenticated"`
	Valid         bool   `json:"valid"`
	Expired       bool   `json:"expired"`
	HasRefresh    bool   `json:"has_refresh_token"`
	Scope         string `json:"scope,omitempty"`
	Expiry        string `json:"expiry,omitempty"`
	TokenFile     string `json:"token_file,omitempty"`
	Error         string `json:"error,omitempty"`
}

// ConnectorView represents a sanitized configured remote connector for the UI.
type ConnectorView struct {
	Name            string              `json:"name"`
	Type            string              `json:"type"`
	Category        string              `json:"category"`
	Target          string              `json:"target"`
	Path            string              `json:"path,omitempty"`
	Endpoint        string              `json:"endpoint,omitempty"`
	Bucket          string              `json:"bucket,omitempty"`
	Region          string              `json:"region,omitempty"`
	Prefix          string              `json:"prefix,omitempty"`
	Host            string              `json:"host,omitempty"`
	Port            int                 `json:"port,omitempty"`
	User            string              `json:"user,omitempty"`
	KeyPath         string              `json:"key_path,omitempty"`
	ServerURL       string              `json:"server_url,omitempty"`
	TokenEnv        string              `json:"token_env,omitempty"`
	TokenFile       string              `json:"token_file,omitempty"`
	Username        string              `json:"username,omitempty"`
	PasswordEnv     string              `json:"password_env,omitempty"`
	PasswordFile    string              `json:"password_file,omitempty"`
	AccountType     string              `json:"account_type,omitempty"`
	TenantID        string              `json:"tenant_id,omitempty"`
	Scope           string              `json:"scope,omitempty"`
	ClientID        string              `json:"client_id,omitempty"`
	HasClientSecret bool                `json:"has_client_secret"`
	HasTokenFile    bool                `json:"has_token_file"`
	HasPasswordFile bool                `json:"has_password_file"`
	RcloneRemote    string              `json:"rclone_remote,omitempty"`
	Encrypt         bool                `json:"encrypt"`
	KeyFile         string              `json:"key_file,omitempty"`
	PassphraseEnv   string              `json:"passphrase_env,omitempty"`
	TrustPrivate    bool                `json:"trust_private"`
	ForceSingleHost bool                `json:"force_single_host"`
	IsSyncDir       bool                `json:"is_sync_dir"`
	AutoSync        bool                `json:"auto_sync"`
	Auth            ConnectorAuthStatus `json:"auth"`
}

// ConnectorSaveRequest creates or updates a connector and optionally stores inline secrets to 0600 files.
type ConnectorSaveRequest struct {
	OriginalName    string `json:"original_name,omitempty"`
	Name            string `json:"name"`
	Type            string `json:"type"`
	Path            string `json:"path,omitempty"`
	Endpoint        string `json:"endpoint,omitempty"`
	Bucket          string `json:"bucket,omitempty"`
	Region          string `json:"region,omitempty"`
	Prefix          string `json:"prefix,omitempty"`
	Host            string `json:"host,omitempty"`
	Port            int    `json:"port,omitempty"`
	User            string `json:"user,omitempty"`
	KeyPath         string `json:"key_path,omitempty"`
	ServerURL       string `json:"server_url,omitempty"`
	TokenEnv        string `json:"token_env,omitempty"`
	TokenFile       string `json:"token_file,omitempty"`
	InlineToken     string `json:"inline_token,omitempty"`
	Username        string `json:"username,omitempty"`
	PasswordEnv     string `json:"password_env,omitempty"`
	PasswordFile    string `json:"password_file,omitempty"`
	InlinePassword  string `json:"inline_password,omitempty"`
	AccountType     string `json:"account_type,omitempty"`
	TenantID        string `json:"tenant_id,omitempty"`
	Scope           string `json:"scope,omitempty"`
	ClientID        string `json:"client_id,omitempty"`
	ClientSecret    string `json:"client_secret,omitempty"`
	RcloneRemote    string `json:"rclone_remote,omitempty"`
	Encrypt         bool   `json:"encrypt"`
	KeyFile         string `json:"key_file,omitempty"`
	PassphraseEnv   string `json:"passphrase_env,omitempty"`
	TrustPrivate    bool   `json:"trust_private"`
	ForceSingleHost bool   `json:"force_single_host"`
	AutoSync        bool   `json:"auto_sync"`
	InitRepo        bool   `json:"init_repo"`
}

// ConnectorSaveResponse returns the saved sanitized connector view and initialization metadata.
type ConnectorSaveResponse struct {
	Connector   ConnectorView `json:"connector"`
	Initialized bool          `json:"initialized"`
	KeyID       string        `json:"key_id,omitempty"`
}

// ConnectorTestRequest tests either an existing connector (by Name) or a draft config (Draft != nil).
type ConnectorTestRequest struct {
	Name  string                `json:"name,omitempty"`
	Draft *ConnectorSaveRequest `json:"draft,omitempty"`
}

// ConnectorTestResponse reports live connectivity, latency, and repository initialization state.
type ConnectorTestResponse struct {
	OK              bool   `json:"ok"`
	Reachable       bool   `json:"reachable"`
	RepoInitialized bool   `json:"repo_initialized"`
	Encrypted       bool   `json:"encrypted"`
	KeyID           string `json:"key_id,omitempty"`
	LatencyMS       int64  `json:"latency_ms"`
	Message         string `json:"message,omitempty"`
	Error           string `json:"error,omitempty"`
}

// SyncRequest triggers additive push or pull against one or all connectors.
type SyncRequest struct {
	Remote      string   `json:"remote"`
	Direction   string   `json:"direction"`
	PullIndex   bool     `json:"pull_index"`
	SnapshotIDs []string `json:"snapshot_ids,omitempty"`
}

// SyncResponse wraps structured syncer reports.
type SyncResponse struct {
	Direction    string                `json:"direction"`
	Reports      []*syncer.SyncReport  `json:"reports"`
	OffloadedIDs []string              `json:"offloaded_ids,omitempty"`
	Stats        *syncer.TransferStats `json:"stats,omitempty"`
}

// AuthPromptEvent is emitted during interactive OAuth2 login so the desktop UI can show browser URL or device code.
type AuthPromptEvent struct {
	Remote      string `json:"remote"`
	Type        string `json:"type"`
	AuthURL     string `json:"auth_url,omitempty"`
	UserCode    string `json:"user_code,omitempty"`
	VerifyURI   string `json:"verify_uri,omitempty"`
	Message     string `json:"message,omitempty"`
}

// ScanResponse wraps legacy backup file scan results.
type ScanResponse struct {
	Dir     string               `json:"dir"`
	Matches []snapshot.ScanMatch `json:"matches"`
	Count   int                  `json:"count"`
}

// AdoptRequest ingests selected legacy backup files into the CAS vault.
type AdoptRequest struct {
	Paths          []string `json:"paths"`
	Reason         string   `json:"reason"`
	RetentionClass string   `json:"retention_class"`
	Tags           []string `json:"tags"`
	PruneSource    bool     `json:"prune_source"`
	DryRun         bool     `json:"dry_run"`
}

// CloudAdapterEnv reports locally available native cloud bridges (macOS iCloud CloudDocs, rclone remotes, built-in OAuth, brew).
type CloudAdapterEnv struct {
	ICloudAvailable      bool     `json:"icloud_available"`
	ICloudContainer      string   `json:"icloud_container,omitempty"`
	RcloneInstalled      bool     `json:"rclone_installed"`
	RclonePath           string   `json:"rclone_path,omitempty"`
	RcloneRemotes        []string `json:"rclone_remotes"`
	BrewAvailable        bool     `json:"brew_available"`
	GDriveBuiltinOAuth   bool     `json:"gdrive_builtin_oauth"`
	OneDriveBuiltinOAuth bool     `json:"onedrive_builtin_oauth"`
}

// InstallAgentRequest installs or updates AI agent rules/skills/hooks for a harness.
type InstallAgentRequest struct {
	Harness  string `json:"harness"`
	WithHook bool   `json:"with_hook"`
}

// UninstallAgentRequest removes AI agent rules, skill, and/or hook for a harness.
type UninstallAgentRequest struct {
	Harness  string `json:"harness"`
	SkipHook bool   `json:"skip_hook"`
}

// ToggleAgentComponentRequest installs or uninstalls a single component ("rule", "skill", "hook") for one harness.
type ToggleAgentComponentRequest struct {
	Harness   string `json:"harness"`
	Component string `json:"component"`
	Install   bool   `json:"install"`
}

// DefaultRoutingRequest sets the user's global landing target and whether to keep local blobs.
type DefaultRoutingRequest struct {
	PrimaryTarget   string   `json:"primary_target"`
	KeepLocalCopy   bool     `json:"keep_local_copy"`
	AutoSyncRemotes []string `json:"auto_sync_remotes,omitempty"`
}

// EvaluateRouteRequest previews which rule and storage target a candidate path will route to.
type EvaluateRouteRequest struct {
	Path           string `json:"path"`
	ProjectName    string `json:"project_name,omitempty"`
	RetentionClass string `json:"retention_class,omitempty"`
	Sensitive      bool   `json:"sensitive,omitempty"`
}

// LocationQuota reports storage capacity and BakGuard usage for a local or third-party storage location.
type LocationQuota struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Supported     bool   `json:"supported"`
	TotalBytes    int64  `json:"total_bytes"`
	UsedBytes     int64  `json:"used_bytes"`
	FreeBytes     int64  `json:"free_bytes"`
	BakguardBytes int64  `json:"bakguard_bytes"`
	Source        string `json:"source,omitempty"`
	Error         string `json:"error,omitempty"`
}

// QuickCloudConnectRequest performs one-click web browser OAuth setup for Google Drive, OneDrive, or Dropbox.
type QuickCloudConnectRequest struct {
	Provider           string `json:"provider"`
	Name               string `json:"name"`
	Folder             string `json:"folder"`
	Encrypt            bool   `json:"encrypt"`
	AutoSync           bool   `json:"auto_sync"`
	SetAsPrimary       bool   `json:"set_as_primary"`
	KeepLocalCopy      bool   `json:"keep_local_copy"`
	CustomClientID     string `json:"custom_client_id,omitempty"`
	CustomClientSecret string `json:"custom_client_secret,omitempty"`
	AccountType        string `json:"account_type,omitempty"`
	TenantID           string `json:"tenant_id,omitempty"`
	Scope              string `json:"scope,omitempty"`
	AutoInstallEngine  bool   `json:"auto_install_engine"`
}

// QuickCloudConnectResponse summarizes a completed one-click browser cloud connection.
type QuickCloudConnectResponse struct {
	Connector     ConnectorView `json:"connector"`
	Method        string        `json:"method"`
	Initialized   bool          `json:"initialized"`
	PrimaryTarget string        `json:"primary_target"`
}

// RelocateVaultRequest moves the local Agent backup vault to a new directory path.
type RelocateVaultRequest struct {
	NewPath   string `json:"new_path"`
	RemoveOld bool   `json:"remove_old"`
}

// RelocateVaultResponse summarizes a completed local vault relocation.
type RelocateVaultResponse struct {
	OldPath    string `json:"old_path"`
	NewPath    string `json:"new_path"`
	FilesMoved int    `json:"files_moved"`
	BytesMoved int64  `json:"bytes_moved"`
	OldRemoved bool   `json:"old_removed"`
}

// MigrateLocationRequest transfers Agent backup snapshots between any two storage locations.
// Source and Destination may be "local" or any configured connector name.
type MigrateLocationRequest struct {
	Source           string   `json:"source"`
	Destination      string   `json:"destination"`
	SnapshotIDs      []string `json:"snapshot_ids,omitempty"`
	SwitchAutoSync   bool     `json:"switch_auto_sync"`
	DeactivateSource bool     `json:"deactivate_source"`
}

// MigrateLocationResponse reports transferred snapshots/blobs and routing updates.
type MigrateLocationResponse struct {
	Source               string   `json:"source"`
	Destination          string   `json:"destination"`
	SnapshotsTransferred int      `json:"snapshots_transferred"`
	SnapshotsSkipped     int      `json:"snapshots_skipped"`
	BlobsTransferred     int      `json:"blobs_transferred"`
	BlobsDeduped         int      `json:"blobs_deduped"`
	BytesTransferred     int64    `json:"bytes_transferred"`
	AutoSyncRemotes      []string `json:"auto_sync_remotes"`
}
