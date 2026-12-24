export type Locale = 'zh-CN' | 'en';
export type ThemeMode = 'system' | 'light' | 'dark';
export type RetentionClass = 'ephemeral' | 'working' | 'milestone' | 'archive';
export type NavTab = 'overview' | 'locations' | 'agents' | 'migrate' | 'records' | 'settings';

export interface PlatformInfo {
  os: string;
  arch: string;
  wails_runtime: boolean;
}

export interface CatalogStats {
  snapshot_count: number;
  local_snapshot_count: number;
  remote_only_count: number;
  local_only_count?: number;
  total_file_count: number;
  total_logical_size: number;
  unique_blob_count: number;
  unique_blob_size: number;
  sensitive_count: number;
  by_class?: Record<string, number>;
}

export interface SnapshotSummary {
  snapshot_id: string;
  created_at: string;
  host_id: string;
  hostname?: string;
  os?: string;
  source_path: string;
  source_type: string;
  project_root?: string;
  project_name?: string;
  reason?: string;
  actor?: string;
  session_id?: string;
  origin?: string;
  retention_class: RetentionClass;
  expires_at?: string;
  tags?: string[];
  sensitive: boolean;
  content_hash: string;
  total_size: number;
  file_count: number;
  has_local_blobs: boolean;
  remotes?: string[];
}

export interface GitMeta {
  is_repo: boolean;
  branch?: string;
  commit?: string;
  dirty: boolean;
  file_tracked: boolean;
  file_ignored: boolean;
}

export interface ManifestEntry {
  rel_path: string;
  mode: number;
  mod_time: string;
  size: number;
  sha256?: string;
  is_symlink: boolean;
  symlink_target?: string;
  sensitive: boolean;
}

export interface ManifestV1 {
  schema_version: number;
  snapshot_id: string;
  created_at: string;
  host_id: string;
  hostname: string;
  os: string;
  source_path: string;
  source_type: string;
  project_root?: string;
  project_name?: string;
  git: GitMeta;
  reason?: string;
  actor?: string;
  session_id?: string;
  origin?: string;
  retention_class: RetentionClass;
  expires_at?: string;
  tags?: string[];
  sensitive: boolean;
  sensitivity_reasons?: string[];
  content_hash: string;
  total_size: number;
  file_count: number;
  entries: ManifestEntry[];
}

export interface ConnectorAuthStatus {
  supported: boolean;
  authenticated: boolean;
  valid: boolean;
  expired: boolean;
  has_refresh_token: boolean;
  scope?: string;
  expiry?: string;
  token_file?: string;
  error?: string;
}

export interface ConnectorView {
  name: string;
  type: string;
  category: 'private_server' | 'cloud' | 'local';
  target: string;
  path?: string;
  endpoint?: string;
  bucket?: string;
  region?: string;
  prefix?: string;
  host?: string;
  port?: number;
  user?: string;
  key_path?: string;
  server_url?: string;
  token_env?: string;
  token_file?: string;
  username?: string;
  password_env?: string;
  password_file?: string;
  account_type?: string;
  tenant_id?: string;
  scope?: string;
  client_id?: string;
  has_client_secret: boolean;
  has_token_file: boolean;
  has_password_file: boolean;
  rclone_remote?: string;
  encrypt: boolean;
  key_file?: string;
  passphrase_env?: string;
  trust_private: boolean;
  force_single_host: boolean;
  is_sync_dir: boolean;
  auto_sync: boolean;
  auth: ConnectorAuthStatus;
}

export interface ConnectorTypeSpec {
  type: string;
  category: 'private_server' | 'cloud' | 'local';
  supports_oauth: boolean;
  is_sync_dir: boolean;
  supports_encryption: boolean;
  default_port?: number;
  default_scope?: string;
}

export interface ConnectorSaveRequest {
  original_name?: string;
  name: string;
  type: string;
  path?: string;
  endpoint?: string;
  bucket?: string;
  region?: string;
  prefix?: string;
  host?: string;
  port?: number;
  user?: string;
  key_path?: string;
  server_url?: string;
  token_env?: string;
  token_file?: string;
  inline_token?: string;
  username?: string;
  password_env?: string;
  password_file?: string;
  inline_password?: string;
  account_type?: string;
  tenant_id?: string;
  scope?: string;
  client_id?: string;
  client_secret?: string;
  rclone_remote?: string;
  encrypt: boolean;
  key_file?: string;
  passphrase_env?: string;
  trust_private: boolean;
  force_single_host: boolean;
  auto_sync: boolean;
  init_repo: boolean;
}

export interface ConnectorSaveResponse {
  connector: ConnectorView;
  initialized: boolean;
  key_id?: string;
}

export interface ConnectorTestResponse {
  ok: boolean;
  reachable: boolean;
  repo_initialized: boolean;
  encrypted: boolean;
  key_id?: string;
  latency_ms: number;
  message?: string;
  error?: string;
}

export interface SyncReport {
  remote_name: string;
  direction: string;
  index_only?: boolean;
  manifests_synced?: string[];
  manifests_skipped?: string[];
  blobs_transferred: number;
  blobs_deduped: number;
  bytes_transferred: number;
}

export interface SyncResponse {
  direction: string;
  reports: SyncReport[];
  offloaded_ids?: string[];
  stats?: TransferStats;
}

export interface HarnessResult {
  harness: string;
  display_name?: string;
  detect_dir?: string;
  detected: boolean;
  supports_hook: boolean;
  rule_path: string;
  skill_path: string;
  hook_path?: string;
  rule_installed: boolean;
  skill_installed: boolean;
  hook_installed: boolean;
  updated_files?: string[];
  removed_files?: string[];
}

export interface RoutingRule {
  id: string;
  name: string;
  enabled: boolean;
  path_glob?: string;
  project?: string;
  retention_class?: string;
  sensitive_only?: boolean;
  target: string;
  keep_local_copy: boolean;
  replicate_to?: string[];
}

export interface RouteDecision {
  rule_id?: string;
  rule_name?: string;
  primary_target: string;
  keep_local_copy: boolean;
  replicate_to: string[];
}

export interface LocationQuota {
  name: string;
  type: string;
  supported: boolean;
  total_bytes: number;
  used_bytes: number;
  free_bytes: number;
  bakguard_bytes: number;
  source?: string;
  error?: string;
}

export interface QuickCloudConnectRequest {
  provider: 'gdrive' | 'onedrive' | 'dropbox';
  name?: string;
  folder?: string;
  auto_sync?: boolean;
  set_as_primary?: boolean;
  keep_local_copy?: boolean;
  custom_client_id?: string;
  custom_client_secret?: string;
  account_type?: string;
  tenant_id?: string;
  scope?: string;
  auto_install_engine?: boolean;
}

export interface QuickCloudConnectResponse {
  connector: ConnectorView;
  method: string;
  initialized: boolean;
  primary_target: string;
}

export interface OverviewResponse {
  initialized: boolean;
  version: string;
  host_id: string;
  vault_path: string;
  config_path: string;
  encrypted: boolean;
  default_retention_class: RetentionClass;
  max_file_size: number;
  primary_target: string;
  keep_local_copy: boolean;
  auto_sync_remotes: string[];
  routing_rules: RoutingRule[];
  remotes_count: number;
  default_scan_dir: string;
  stats: CatalogStats;
  recent_snapshots: SnapshotSummary[];
  connectors: ConnectorView[];
  agent_harnesses: HarnessResult[];
}

export interface PolicyCheckResult {
  path: string;
  verdict: string;
  exit_code: number;
  reason: string;
  suggested_command?: string;
  existing_snapshot_id?: string;
  git: GitMeta;
  sensitive: boolean;
  sensitivity_reasons?: string[];
}

export interface CheckPathResponse {
  path: string;
  exists: boolean;
  is_dir: boolean;
  size: number;
  policy: PolicyCheckResult;
}

export interface SaveSnapshotResponse {
  manifest: ManifestV1;
  sync_reports?: SyncReport[];
  sync_warning?: string;
}

export interface ListSnapshotsResponse {
  snapshots: SnapshotSummary[];
  count: number;
}

export interface SnapshotDetailResponse {
  manifest: ManifestV1;
  has_local_blobs: boolean;
  remotes: string[];
}

export interface DiffEntry {
  rel_path: string;
  status: 'unchanged' | 'modified' | 'missing' | 'extra' | 'type_changed';
  snapshot_size?: number;
  disk_size?: number;
  binary?: boolean;
  unified_diff?: string;
  summary?: string;
}

export interface DiffResult {
  snapshot_id: string;
  target_path: string;
  source_type: string;
  has_changes: boolean;
  entries: DiffEntry[];
}

export interface RestoreResult {
  snapshot_id: string;
  target_path: string;
  source_type: string;
  dry_run: boolean;
  mirror: boolean;
  safety_snapshot_id?: string;
  restored_files?: string[];
  restored_symlinks?: string[];
  deleted_files?: string[];
}

export interface ScanMatch {
  path: string;
  rel_path: string;
  inferred_source_path: string;
  size: number;
  mod_time: string;
  sensitive: boolean;
  sensitivity_reasons?: string[];
  is_symlink?: boolean;
}

export interface ScanResponse {
  dir: string;
  matches: ScanMatch[];
  count: number;
}

export interface AdoptedItem {
  legacy_path: string;
  inferred_source_path: string;
  snapshot_id?: string;
  size: number;
  verified: boolean;
  pruned: boolean;
  sensitive: boolean;
}

export interface AdoptResult {
  dry_run: boolean;
  items: AdoptedItem[];
}

export interface CloudAdapterEnv {
  icloud_available: boolean;
  icloud_container?: string;
  rclone_installed: boolean;
  rclone_path?: string;
  rclone_remotes: string[];
  brew_available: boolean;
  gdrive_builtin_oauth: boolean;
  onedrive_builtin_oauth: boolean;
}

export interface AuthPromptEvent {
  remote: string;
  type: string;
  auth_url?: string;
  user_code?: string;
  verify_uri?: string;
  message?: string;
}

export interface RelocateVaultRequest {
  new_path: string;
  remove_old: boolean;
}

export interface RelocateVaultResponse {
  old_path: string;
  new_path: string;
  files_moved: number;
  bytes_moved: number;
  old_removed: boolean;
}

export interface MigrateLocationRequest {
  source: string;
  destination: string;
  snapshot_ids?: string[];
  switch_auto_sync: boolean;
  deactivate_source: boolean;
}

export interface MigrateLocationResponse {
  source: string;
  destination: string;
  snapshots_transferred: number;
  snapshots_skipped: number;
  blobs_transferred: number;
  blobs_deduped: number;
  bytes_transferred: number;
  auto_sync_remotes: string[];
}

export interface TransferStats {
  remote?: string;
  started_at: string;
  finished_at: string;
  duration_ms: number;
  snapshots_synced: number;
  snapshots_skipped: number;
  offloaded_count?: number;
  blobs_transferred: number;
  blobs_deduped: number;
  bytes_transferred: number;
  avg_speed_bps: number;
  peak_speed_bps: number;
}

export interface SyncItemProgress {
  snapshot_id: string;
  name: string;
  source_path: string;
  status: 'queued' | 'uploading' | 'done' | 'error';
  progress: number;
  bytes_sent?: number;
  bytes_total?: number;
  blobs_total?: number;
  blobs_done?: number;
  speed_bytes_per_sec?: number;
  started_at?: string;
  error?: string;
}

export interface SyncProgressSnapshot {
  remote: string;
  direction: string;
  concurrency: number;
  total: number;
  completed: number;
  failed: number;
  bytes_sent: number;
  bytes_total: number;
  blobs_total?: number;
  blobs_done?: number;
  blobs_transferred?: number;
  blobs_deduped?: number;
  active_workers?: number;
  queued_count?: number;
  speed_bytes_per_sec?: number;
  peak_speed_bytes_per_sec?: number;
  eta_seconds?: number;
  started_at?: string;
  items?: Record<string, SyncItemProgress>;
  updated_at?: string;
}

export interface DaemonStatus {
  installed: boolean;
  running: boolean;
  pid?: number;
  binary_path?: string;
  service_path?: string;
  socket_path: string;
  log_path: string;
  interval_seconds: number;
  concurrency?: number;
  pull_index: boolean;
  syncing: boolean;
  active_task?: string;
  progress?: SyncProgressSnapshot;
  last_stats?: TransferStats;
  started_at?: string;
  last_sync_at?: string;
  last_sync_ok: boolean;
  last_sync_summary?: string;
  last_error?: string;
  next_sync_at?: string;
}

export interface ProxyConfig {
  mode: 'system' | 'manual' | 'direct';
  url?: string;
  no_proxy?: string;
}

export interface ProxyStatusInfo {
  proxy: ProxyConfig;
  detected_http?: string;
  detected_https?: string;
  detected_socks?: string;
  detected_no_proxy?: string;
  effective_summary: string;
}

export interface ProxyTestResult {
  ok: boolean;
  latency_ms: number;
  effective_proxy: string;
  status_code?: number;
  target_url: string;
  error?: string;
}

export interface VersionInfo {
  version: string;
  commit: string;
  build_time?: string;
  os: string;
  arch: string;
  go_version: string;
  repo_url: string;
}

export interface UpdateCheckResponse {
  current_version: string;
  latest_version?: string;
  update_available: boolean;
  status: 'up_to_date' | 'update_available' | 'no_releases' | 'error';
  release_url?: string;
  published_at?: string;
  release_notes?: string;
  error?: string;
}

export interface DaemonLogsResponse {
  log_path: string;
  content: string;
}

export type SnapshotDeleteMode = 'delete' | 'free_local';

export interface DeleteSnapshotResponse {
  snapshot_id: string;
  mode: SnapshotDeleteMode;
  local_deleted: boolean;
  offloaded?: boolean;
  remotes_deleted?: string[];
  reclaimed_bytes?: number;
}

export interface DeleteSnapshotsBatchResponse {
  mode: SnapshotDeleteMode;
  deleted_ids: string[];
  offloaded_ids?: string[];
  remotes_deleted?: string[];
  reclaimed_bytes?: number;
  failed?: Record<string, string>;
}
