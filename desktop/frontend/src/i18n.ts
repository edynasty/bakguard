import type { Locale } from './types';

const zhCN = {
  appName: 'BakGuard',
  appSubtitle: '工程化备份保险库',

  // Navigation
  navOverview: '总览',
  navSnapshots: '快照',
  navScan: '扫描收编',
  navConnectors: '连接器',
  navSettings: '设置',
  sidebarConnectorsTitle: '已连接存储',
  sidebarNoConnectors: '尚未添加连接器',
  sidebarAddConnector: '添加连接器',

  // Toolbar
  searchPlaceholder: '搜索快照、路径、原因或标签…',
  newBackup: '新建备份',
  refresh: '刷新',

  // Theme & Language
  themeSystem: '跟随系统',
  themeLight: '浅色',
  themeDark: '深色',
  language: '语言',
  appearance: '外观',

  // Init Vault Onboarding
  initTitle: '欢迎使用 BakGuard',
  initSubtitle: '面向工程化工作流与 AI Agent 的去重加密备份保险库。告别散落的 .bak 文件，统一管理本机、私有 AIO 与主流云盘。',
  initVaultPathLabel: '本地保险库目录',
  initEncryptLabel: '启用本地 AES-256-GCM 流式加密',
  initEncryptHint: '自动在凭证目录生成 0600 权限独立密钥文件，安全适配无人值守同步与 AI Agent。',
  initButton: '初始化本地保险库',
  initCreating: '正在初始化…',
  chooseFolder: '选择目录…',
  chooseFile: '选择文件…',

  // Overview
  vaultHealthy: '保险库就绪',
  encrypted: '已加密',
  unencrypted: '明文',
  statSnapshots: '总快照',
  statDedupSize: '去重占用',
  statSavedSpace: '节省 {pct}%',
  statConnectors: '连接器',
  statSensitive: '敏感快照',
  quickActions: '快捷操作',
  quickBackupFile: '备份文件',
  quickBackupFileDesc: '先经过工程决策门禁评估，再安全写入去重保险库',
  quickBackupFolder: '备份目录',
  quickBackupFolderDesc: '完整记录目录树结构与 Git 上下文',
  quickAddConnector: '添加连接器',
  quickAddConnectorDesc: '接入私有 AIO / NAS、iCloud、Google Drive、OneDrive',
  quickScanLegacy: '清理历史 .bak',
  quickScanLegacyDesc: '扫描散落备份并无损收编到保险库',
  connectorsOverview: '连接器状态',
  manageAll: '全部管理',
  syncAllPush: '全部推送',
  syncing: '同步中…',
  recentSnapshots: '最近快照',
  viewAllSnapshots: '查看全部',
  emptySnapshotsTitle: '还没有任何快照',
  emptySnapshotsDesc: '点击右上角“新建备份”或通过 AI Agent 创建第一个快照。',

  // Snapshots
  filterAll: '全部',
  filterMilestone: '里程碑',
  filterWorking: '日常工作',
  filterEphemeral: '临时',
  filterArchive: '归档',
  filterSensitive: '敏感',
  filterRemoteOnly: '仅远端',
  snapshotsCount: '{count} 个快照',
  selectSnapshotHint: '选择左侧快照查看详情、差异对比或执行安全恢复',
  tabDetails: '详情',
  tabDiff: '磁盘对比',
  tabFiles: '文件列表',
  copyID: '复制 ID',
  copied: '已复制',
  revealFinder: '在访达中显示',
  restore: '安全恢复',
  delete: '删除',
  deleteConfirmTitle: '删除本地快照？',
  deleteConfirmBody: '仅删除本机索引与清单，不会删除已推送到私有 Server 或云盘的远端副本。',
  cancel: '取消',
  confirmDelete: '确认删除',
  fieldSourcePath: '原始路径',
  fieldReason: '备份原因',
  fieldCreatedAt: '创建时间',
  fieldRetention: '保留级别',
  fieldActor: '操作者',
  fieldHost: '来源主机',
  fieldGit: 'Git 上下文',
  fieldStorage: '存储与同步',
  fieldTags: '标签',
  localStored: '本机已存',
  remoteOnlyBadge: '仅远端索引',
  sensitiveBadge: '敏感内容',
  diffCleanTitle: '与当前磁盘完全一致',
  diffCleanDesc: '自本次快照创建以来，目标路径内容未发生变化。',
  diffLoading: '正在计算差异…',
  diffStatusModified: '已修改',
  diffStatusMissing: '磁盘缺失',
  diffStatusExtra: '新增文件',
  diffStatusUnchanged: '无变化',
  diffStatusTypeChanged: '类型变化',
  diffBinaryNote: '二进制文件（已通过 SHA-256 校验差异）',
  filesCountLabel: '共 {count} 个文件，总计 {size}',

  // Restore Sheet
  restoreTitle: '安全恢复快照',
  restoreSubtitle: '恢复前会自动对现有目标创建一次安全保护快照，确保随时可回滚。',
  restoreTargetLabel: '恢复到路径',
  restoreTargetHint: '留空则恢复至原始路径',
  restoreOverlayMode: '安全覆盖模式（推荐）',
  restoreOverlayDesc: '仅写入快照中的文件，保留目录中后续新建的其他文件。',
  restoreMirrorMode: '镜像同步模式（删除多余文件）',
  restoreMirrorDesc: '使目标目录与快照完全一致，会删除快照中不存在的额外文件。',
  restoreSafetyToggle: '恢复前自动创建保护快照',
  restorePreviewBtn: '预演变更 (Dry-Run)',
  restoreApplyBtn: '确认恢复',
  restorePreviewResult: '预演结果',
  restoreWillWrite: '将恢复 {count} 个文件',
  restoreWillDelete: '将移除 {count} 个额外文件',
  restoreSuccess: '恢复完成！安全保护快照：{id}',
  restoreSuccessNoSafety: '恢复完成！',

  // New Backup Sheet
  newBackupTitle: '新建工程快照',
  newBackupSubtitle: '选择文件或目录后，BakGuard 会先运行工程决策门禁检查 Git 状态与敏感信息。',
  targetPathLabel: '目标路径',
  targetPathPlaceholder: '/path/to/nginx.conf 或 ~/.config/app.yaml',
  pickFileBtn: '选文件',
  pickDirBtn: '选目录',
  checkingPolicy: '正在运行工程决策门禁…',
  verdictBackup: '建议备份',
  verdictSkip: '无需备份（已在 Git 安全追踪或已有相同快照）',
  verdictAdopt: '检测到历史备份文件，建议收编',
  verdictSensitive: '含敏感信息（云端同步时将强制加密）',
  gitClean: 'Git 工作区干净',
  gitDirty: 'Git 有未提交改动',
  gitUntracked: '未受 Git 管理',
  reasonLabel: '备份原因',
  reasonPlaceholder: '例如：升级 TLS 配置前备份、调整数据库参数前留档…',
  retentionLabel: '保留级别',
  tagsLabel: '标签（逗号分隔）',
  tagsPlaceholder: 'nginx, prod, migration',
  autoSyncLabel: '保存后自动推送到已启用的自动同步连接器',
  saveSnapshotBtn: '创建快照',
  saving: '正在写入保险库…',
  snapshotCreated: '快照已创建',

  // Retention tiers
  retEphemeral: '临时 (7天)',
  retWorking: '日常 (30天)',
  retMilestone: '里程碑 (180天)',
  retArchive: '归档 (永久)',

  // Connectors Hub
  connectorsTitle: '连接器转换层',
  connectorsSubtitle: 'BakGuard 作为统一存储转换层，将加密去重快照直接协议转换到云盘 API 或私有 AIO / NAS，无需依赖本地同步文件夹。',
  addConnector: '添加连接器',
  noConnectorsTitle: '还没有配置任何连接器',
  noConnectorsDesc: '将 Google Drive、OneDrive、iCloud 或私有 AIO 服务器（SFTP / WebDAV / S3 / BakGuard Server）接入转换层，实现 3-2-1 异地加密备份。',
  catPrivateServer: '私有 Server / AIO 协议',
  catCloud: '云盘 API 转换层',
  catLocal: 'NAS 挂载盘与外接存储',
  testConnection: '测试连接',
  testing: '测试中…',
  push: '推送',
  pullIndex: '拉取索引',
  pullFull: '拉取完整',
  edit: '编辑',
  oauthLogin: 'OAuth 登录',
  oauthLogout: '退出登录',
  oauthConnected: '已授权',
  oauthExpired: '令牌已过期',
  oauthPending: '未授权',
  autoSyncBadge: '自动同步',
  syncDirGuardBadge: '同步盘防 GC 保护',
  encryptedBadge: '端到端加密',
  trustPrivateBadge: '受信私网',
  testSuccessInit: '连接正常 · 仓库已就绪 ({ms} ms)',
  testSuccessUninit: '连接可达 · 首次同步时自动初始化 ({ms} ms)',
  testFailed: '连接失败：{err}',
  syncDone: '同步完成：同步 {synced} 个清单，传输 {blobs} 个块（去重跳过 {dedup} 个）',
  deleteConnectorTitle: '移除连接器 “{name}”？',
  deleteConnectorBody: '仅从本机配置移除连接器，不会删除远端服务器或云盘里的任何备份数据。',

  // Connector Wizard Sheet
  connWizardSelectTitle: '选择存储转换器',
  connWizardSelectSubtitle: 'BakGuard 直接通过云端 API 或标准存储协议读写加密快照，按需选择目标存储服务。',
  connWizardConfigTitle: '配置连接器',
  connWizardEditTitle: '编辑连接器',
  backToGallery: '更换类型',
  adapterModeDirect: '直连云端 API（OAuth2）',
  adapterModeRclone: '通过 rclone 桥接（免建 OAuth 应用）',
  adapterPipelineLabel: '转换层链路',
  cloudFolderName: '云端保险库文件夹',
  cloudFolderHint: '将在云盘内自动创建并托管此隔离目录，不碰你的其他个人文件',
  icloudAutoReady: '已检测到 macOS iCloud Drive 服务 · BakGuard 将通过 Apple CloudDocs 转换层自动同步加密块，无需指定本机目录。',
  icloudNotReady: '当前未检测到已登录的 macOS iCloud Drive，请先在系统设置中开启 iCloud 云盘。',
  rcloneDetectedRemotes: '已探测到本机 rclone 配置（点击直接选用）：',
  rcloneNotInstalled: '未检测到 rclone CLI（可通过 brew install rclone && rclone config 一步授权 70+ 网盘）',
  oauthSetupGuideGoogle: '在 Google Cloud Console 创建“桌面应用” OAuth 凭证（仅申请非敏感 drive.file 权限）',
  oauthSetupGuideOneDrive: '在 Microsoft Entra 创建“公开客户端”应用注册（启用设备码流，支持个人版与 M365）',
  openConsole: '打开控制台',
  saveAndSignInBtn: '保存并授权登录',
  fieldConnName: '连接器名称',
  fieldConnNameHint: '唯一标识（不含空格），例如 aio-server、icloud-vault、gdrive-main',
  fieldServerURL: 'Server 地址',
  fieldInlineToken: 'API Token（安全存入本机 0600 文件）',
  fieldTokenHintExisting: '已保存本机密钥文件，留空保持不变',
  fieldEndpoint: '服务端点 URL',
  fieldBucket: 'Bucket 名称',
  fieldRegion: '区域 (Region)',
  fieldPrefix: '仓库路径前缀',
  fieldSSHHost: '主机地址 / IP',
  fieldPort: 'SSH 端口',
  fieldSSHUser: 'SSH 用户名',
  fieldSSHKeyPath: 'SSH 私钥路径',
  fieldRemotePath: '远端目录路径',
  fieldLocalPath: '本地 / 同步盘目录路径',
  fieldLocalPathAuto: '留空将自动探测系统默认同步目录',
  fieldUsername: '用户名 / Access Key',
  fieldInlinePassword: '密码 / Secret Key（安全存入本机 0600 文件）',
  fieldPasswordHintExisting: '已保存本机凭证文件，留空保持不变',
  fieldClientID: 'OAuth Client ID',
  fieldClientSecret: 'OAuth Client Secret（Google 桌面应用必填）',
  fieldScope: '权限范围 (Scope)',
  fieldAccountType: '账户类型',
  fieldTenantID: 'Tenant ID（企业版可选）',
  fieldRcloneRemote: 'rclone Remote 名称',
  sectionSecurity: '安全与同步策略',
  optEncrypt: '启用端到端 AES-256-GCM 加密（推荐）',
  optEncryptDesc: '云端与远端仅保存密文块，自动在凭证目录管理独立密钥。',
  optAutoSync: '加入默认自动同步目标',
  optAutoSyncDesc: '在新建快照时自动推送到该连接器。',
  optInitRepo: '保存时立即校验 / 初始化远端 CAS 仓库',
  optTrustPrivate: '标记为受信私网（仅建议用于 Tailscale / 内网 HTTPS）',
  saveConnectorBtn: '保存连接器',
  savingConnector: '正在保存…',

  // OAuth Device Code Sheet
  oauthModalTitle: '正在进行 OAuth 授权',
  oauthModalDesc: '请在打开的浏览器中完成授权；如果是 OneDrive 设备码登录，请复制下方验证码并前往验证页面输入。',
  oauthUserCode: '设备验证码',
  oauthOpenBrowser: '打开授权页面',
  oauthWaiting: '等待浏览器授权完成…',

  // Connector catalog descriptions
  connDesc_server: '连接你的 AIO / NAS 自托管 BakGuard HTTP Server，支持跨机秒级检索与集中同步。',
  connDesc_sftp: '通过 SSH / SFTP 零部署直连 PVE、fnOS、群晖或任意 Linux 主机。',
  connDesc_webdav: '对接群晖、fnOS、Nextcloud、坚果云、OpenList / AList。',
  connDesc_s3: '对接 MinIO、Garage、RustFS、阿里云 OSS、Cloudflare R2、AWS S3。',
  connDesc_icloud: '通过 macOS CloudDocs 桥接直连 iCloud Drive，自动管理云端文件夹与占位文件按需拉回。',
  connDesc_gdrive: '使用非敏感 drive.file 权限原生 OAuth2 直连 Google Drive，免装 rclone。',
  connDesc_gdrive_sync: '直连本机 Google Drive 桌面端同步文件夹，零鉴权配置。',
  connDesc_onedrive: '通过微软 Graph AppFolder + 设备码登录直连 OneDrive，支持个人与 M365。',
  connDesc_onedrive_sync: '直连本机 OneDrive 桌面端同步文件夹，离线可写。',
  connDesc_rclone: '通过 rclone 适配器扩展 Dropbox、Mega、阿里云盘等 70+ 网盘。',
  connDesc_local: '本机另一磁盘、移动硬盘或备份目录。',
  connDesc_mount: '已在 macOS 访达挂载的 SMB / NFS / AFP 局域网共享盘。',

  // Scan & Adopt
  scanTitle: '扫描与收编历史备份',
  scanSubtitle: '发现工作区里散落的 *.bak / *.orig / *.backup 文件，校验哈希后安全收入保险库，并可选择清理原散落文件。',
  scanDirLabel: '扫描目录',
  scanBtn: '开始扫描',
  scanning: '正在扫描…',
  scanEmptyTitle: '目录很干净',
  scanEmptyDesc: '未发现散落的旧式 .bak / .orig 备份文件。',
  scanFoundCount: '发现 {count} 个历史备份文件',
  selectAll: '全选',
  clearSelection: '清空选择',
  adoptKeepBtn: '仅收编保留原文件',
  adoptPruneBtn: '收编并清理原文件 ({count})',
  adoptConfirmTitle: '确认收编并清理原文件？',
  adoptConfirmBody: 'BakGuard 会先将选中的 {count} 个文件完整写入并校验 SHA-256 存入保险库，验证通过后再删除原散落文件。',
  adoptDone: '成功收编 {count} 个历史备份文件',

  // Settings
  settingsTitle: '偏好设置',
  settingsGeneral: '通用',
  settingsVault: '本地保险库',
  settingsDefaults: '默认策略',
  settingsAgents: 'AI Agent 集成（Rules / Skills / Hook）',
  vaultPathLabel: '保险库路径',
  configPathLabel: '配置文件路径',
  hostIDLabel: '本机 Host ID',
  defaultRetentionLabel: '默认保留级别',
  maxFileSizeLabel: '单文件体积软上限 (MB)',
  saveDefaultsBtn: '保存默认策略',
  defaultsSaved: '默认策略已保存',
  agentRule: '规则',
  agentSkill: '技能',
  agentHook: '拦截 Hook',
  agentInstalled: '已安装',
  agentNotInstalled: '未安装',
  agentInstallBtn: '安装 / 更新',
  agentInstallWithHookBtn: '含 Hook 安装',
  agentUpdatedMsg: '已更新 {harness} 的 Rules 与 Skill',
};

const en: typeof zhCN = {
  appName: 'BakGuard',
  appSubtitle: 'Engineering Backup Vault',

  navOverview: 'Overview',
  navSnapshots: 'Snapshots',
  navScan: 'Scan & Adopt',
  navConnectors: 'Connectors',
  navSettings: 'Settings',
  sidebarConnectorsTitle: 'Connected Storage',
  sidebarNoConnectors: 'No connectors yet',
  sidebarAddConnector: 'Add Connector',

  searchPlaceholder: 'Search snapshots, paths, reasons, or tags…',
  newBackup: 'New Backup',
  refresh: 'Refresh',

  themeSystem: 'System',
  themeLight: 'Light',
  themeDark: 'Dark',
  language: 'Language',
  appearance: 'Appearance',

  initTitle: 'Welcome to BakGuard',
  initSubtitle: 'Deduplicated, encrypted engineering backup vault built for developers and AI agents. Replace scattered .bak files with unified local, private AIO, and cloud storage.',
  initVaultPathLabel: 'Local Vault Directory',
  initEncryptLabel: 'Enable Local AES-256-GCM Streaming Encryption',
  initEncryptHint: 'Automatically creates a 0600 key file in your credentials directory for unattended sync & AI agents.',
  initButton: 'Initialize Local Vault',
  initCreating: 'Initializing…',
  chooseFolder: 'Choose Folder…',
  chooseFile: 'Choose File…',

  vaultHealthy: 'Vault Ready',
  encrypted: 'Encrypted',
  unencrypted: 'Plaintext',
  statSnapshots: 'Snapshots',
  statDedupSize: 'Dedup Stored',
  statSavedSpace: '{pct}% saved',
  statConnectors: 'Connectors',
  statSensitive: 'Sensitive',
  quickActions: 'Quick Actions',
  quickBackupFile: 'Backup File',
  quickBackupFileDesc: 'Run the deterministic policy gate before saving to CAS',
  quickBackupFolder: 'Backup Folder',
  quickBackupFolderDesc: 'Capture full directory tree and Git metadata',
  quickAddConnector: 'Add Connector',
  quickAddConnectorDesc: 'Connect AIO / NAS, iCloud, Google Drive, or OneDrive',
  quickScanLegacy: 'Clean Legacy .bak',
  quickScanLegacyDesc: 'Scan scattered ad-hoc backups and adopt safely',
  connectorsOverview: 'Connectors Health',
  manageAll: 'Manage All',
  syncAllPush: 'Push All',
  syncing: 'Syncing…',
  recentSnapshots: 'Recent Snapshots',
  viewAllSnapshots: 'View All',
  emptySnapshotsTitle: 'No snapshots yet',
  emptySnapshotsDesc: 'Click "New Backup" in the toolbar or let your AI agent create the first snapshot.',

  filterAll: 'All',
  filterMilestone: 'Milestone',
  filterWorking: 'Working',
  filterEphemeral: 'Ephemeral',
  filterArchive: 'Archive',
  filterSensitive: 'Sensitive',
  filterRemoteOnly: 'Remote Only',
  snapshotsCount: '{count} snapshots',
  selectSnapshotHint: 'Select a snapshot to inspect metadata, diff against disk, or safely restore',
  tabDetails: 'Details',
  tabDiff: 'Diff vs Disk',
  tabFiles: 'Files',
  copyID: 'Copy ID',
  copied: 'Copied',
  revealFinder: 'Reveal in Finder',
  restore: 'Safe Restore',
  delete: 'Delete',
  deleteConfirmTitle: 'Delete local snapshot?',
  deleteConfirmBody: 'Only removes the local catalog entry and manifest. Remote copies on your private server or cloud drives remain untouched.',
  cancel: 'Cancel',
  confirmDelete: 'Delete Snapshot',
  fieldSourcePath: 'Source Path',
  fieldReason: 'Reason',
  fieldCreatedAt: 'Created',
  fieldRetention: 'Retention',
  fieldActor: 'Actor',
  fieldHost: 'Host',
  fieldGit: 'Git Context',
  fieldStorage: 'Storage & Sync',
  fieldTags: 'Tags',
  localStored: 'Stored Locally',
  remoteOnlyBadge: 'Remote Index Only',
  sensitiveBadge: 'Sensitive',
  diffCleanTitle: 'Matches Disk Exactly',
  diffCleanDesc: 'Target path has no modifications compared to this snapshot.',
  diffLoading: 'Computing diff…',
  diffStatusModified: 'Modified',
  diffStatusMissing: 'Missing on Disk',
  diffStatusExtra: 'Extra on Disk',
  diffStatusUnchanged: 'Unchanged',
  diffStatusTypeChanged: 'Type Changed',
  diffBinaryNote: 'Binary file (verified via SHA-256 digest)',
  filesCountLabel: '{count} files, {size} total',

  restoreTitle: 'Safe Restore Snapshot',
  restoreSubtitle: 'BakGuard automatically saves a pre-restore safety snapshot before overwriting existing files.',
  restoreTargetLabel: 'Restore Destination',
  restoreTargetHint: 'Leave empty to restore to original source path',
  restoreOverlayMode: 'Safe Overlay (Recommended)',
  restoreOverlayDesc: 'Writes files from the snapshot without deleting newer files added afterward.',
  restoreMirrorMode: 'Mirror Mode (Remove Extra Files)',
  restoreMirrorDesc: 'Makes target directory match the snapshot exactly, deleting files not present in the snapshot.',
  restoreSafetyToggle: 'Create pre-restore safety snapshot',
  restorePreviewBtn: 'Dry-Run Preview',
  restoreApplyBtn: 'Restore Now',
  restorePreviewResult: 'Dry-Run Preview',
  restoreWillWrite: 'Will restore {count} file(s)',
  restoreWillDelete: 'Will delete {count} extra file(s)',
  restoreSuccess: 'Restored! Safety snapshot: {id}',
  restoreSuccessNoSafety: 'Restored successfully!',

  newBackupTitle: 'New Engineering Snapshot',
  newBackupSubtitle: 'Pick a file or folder. BakGuard evaluates Git status and sensitivity via the deterministic policy gate first.',
  targetPathLabel: 'Target Path',
  targetPathPlaceholder: '/path/to/nginx.conf or ~/.config/app.yaml',
  pickFileBtn: 'File…',
  pickDirBtn: 'Folder…',
  checkingPolicy: 'Evaluating policy gate…',
  verdictBackup: 'Backup Recommended',
  verdictSkip: 'No Backup Needed (clean in Git or identical snapshot exists)',
  verdictAdopt: 'Legacy Backup Detected — Consider Adopting',
  verdictSensitive: 'Sensitive Data Detected (encrypted sync enforced)',
  gitClean: 'Git Clean',
  gitDirty: 'Git Uncommitted Changes',
  gitUntracked: 'Outside Git',
  reasonLabel: 'Reason',
  reasonPlaceholder: 'e.g. Before TLS cert rotation, pre-migration snapshot…',
  retentionLabel: 'Retention Tier',
  tagsLabel: 'Tags (comma-separated)',
  tagsPlaceholder: 'nginx, prod, migration',
  autoSyncLabel: 'Auto-push to enabled auto-sync connectors after saving',
  saveSnapshotBtn: 'Create Snapshot',
  saving: 'Saving to Vault…',
  snapshotCreated: 'Snapshot saved',

  retEphemeral: 'Ephemeral (7d)',
  retWorking: 'Working (30d)',
  retMilestone: 'Milestone (180d)',
  retArchive: 'Archive (Forever)',

  connectorsTitle: 'Storage Adapters & Connectors',
  connectorsSubtitle: 'BakGuard acts as a unified storage translation layer—pushing encrypted CAS snapshots directly to cloud APIs and private AIO protocols without relying on local sync folders.',
  addConnector: 'Add Connector',
  noConnectorsTitle: 'No Connectors Configured',
  noConnectorsDesc: 'Connect Google Drive, OneDrive, iCloud, or your private AIO server (SFTP, WebDAV, S3, BakGuard Server) for encrypted 3-2-1 replication.',
  catPrivateServer: 'Private Server / AIO Protocols',
  catCloud: 'Cloud API Adapters',
  catLocal: 'Mounted NAS & External Storage',
  testConnection: 'Test Connection',
  testing: 'Testing…',
  push: 'Push',
  pullIndex: 'Pull Index',
  pullFull: 'Pull Full',
  edit: 'Edit',
  oauthLogin: 'OAuth Sign In',
  oauthLogout: 'Sign Out',
  oauthConnected: 'Authorized',
  oauthExpired: 'Token Expired',
  oauthPending: 'Not Signed In',
  autoSyncBadge: 'Auto-Sync',
  syncDirGuardBadge: 'Sync-Dir GC Guard',
  encryptedBadge: 'E2E Encrypted',
  trustPrivateBadge: 'Trusted Private',
  testSuccessInit: 'Connected · Repository verified ({ms} ms)',
  testSuccessUninit: 'Reachable · Will initialize on first sync ({ms} ms)',
  testFailed: 'Failed: {err}',
  syncDone: 'Synced {synced} manifest(s), {blobs} blob(s) transferred ({dedup} deduped)',
  deleteConnectorTitle: 'Remove connector “{name}”?',
  deleteConnectorBody: 'Only removes the connector from your local config. Remote backups on your server or cloud drive are never deleted.',

  connWizardSelectTitle: 'Choose Storage Adapter',
  connWizardSelectSubtitle: 'BakGuard translates encrypted CAS snapshots directly to cloud APIs or standard server protocols.',
  connWizardConfigTitle: 'Configure Connector',
  connWizardEditTitle: 'Edit Connector',
  backToGallery: 'Change Type',
  adapterModeDirect: 'Direct Cloud API (OAuth2)',
  adapterModeRclone: 'Bridge via rclone (No OAuth App Needed)',
  adapterPipelineLabel: 'Translation Pipeline',
  cloudFolderName: 'Remote Cloud Folder',
  cloudFolderHint: 'Isolated folder automatically managed inside your cloud drive—never touches other personal files',
  icloudAutoReady: 'macOS iCloud Drive detected · BakGuard translates encrypted blocks via Apple CloudDocs automatically without specifying a local path.',
  icloudNotReady: 'macOS iCloud Drive is not enabled on this Mac. Enable iCloud Drive in System Settings first.',
  rcloneDetectedRemotes: 'Detected local rclone remotes (click to select):',
  rcloneNotInstalled: 'rclone CLI not found (run brew install rclone && rclone config for 70+ cloud providers)',
  oauthSetupGuideGoogle: 'Create a Desktop OAuth Client in Google Cloud Console (uses non-sensitive drive.file scope)',
  oauthSetupGuideOneDrive: 'Create a Public Client App in Microsoft Entra (enable Device Code flow for Personal & M365)',
  openConsole: 'Open Console',
  saveAndSignInBtn: 'Save & Sign In',
  fieldConnName: 'Connector Name',
  fieldConnNameHint: 'Unique ID without spaces, e.g. aio-server, icloud-vault, gdrive-main',
  fieldServerURL: 'Server URL',
  fieldInlineToken: 'API Token (stored in 0600 local file)',
  fieldTokenHintExisting: 'Token file saved — leave blank to keep existing',
  fieldEndpoint: 'Endpoint URL',
  fieldBucket: 'Bucket Name',
  fieldRegion: 'Region',
  fieldPrefix: 'Repository Prefix',
  fieldSSHHost: 'Hostname / IP',
  fieldPort: 'SSH Port',
  fieldSSHUser: 'SSH Username',
  fieldSSHKeyPath: 'SSH Private Key Path',
  fieldRemotePath: 'Remote Path',
  fieldLocalPath: 'Local / Sync Folder Path',
  fieldLocalPathAuto: 'Leave blank to auto-detect default desktop sync folder',
  fieldUsername: 'Username / Access Key',
  fieldInlinePassword: 'Password / Secret Key (stored in 0600 local file)',
  fieldPasswordHintExisting: 'Secret file saved — leave blank to keep existing',
  fieldClientID: 'OAuth Client ID',
  fieldClientSecret: 'OAuth Client Secret (required by Google Desktop OAuth)',
  fieldScope: 'OAuth Scope',
  fieldAccountType: 'Account Type',
  fieldTenantID: 'Tenant ID (optional for M365)',
  fieldRcloneRemote: 'rclone Remote Name',
  sectionSecurity: 'Security & Sync Policy',
  optEncrypt: 'Enable End-to-End AES-256-GCM Encryption (Recommended)',
  optEncryptDesc: 'Only ciphertext blobs leave your Mac; independent 0600 keyfile managed automatically.',
  optAutoSync: 'Enable Auto-Sync on New Backups',
  optAutoSyncDesc: 'Automatically push new snapshots to this connector.',
  optInitRepo: 'Verify / Initialize CAS Repository on Save',
  optTrustPrivate: 'Mark as Trusted Private Network (Tailscale / HTTPS LAN only)',
  saveConnectorBtn: 'Save Connector',
  savingConnector: 'Saving…',

  oauthModalTitle: 'OAuth Authorization',
  oauthModalDesc: 'Complete sign-in in your browser. For OneDrive Device Code flow, copy the code below and enter it at the verification URL.',
  oauthUserCode: 'Device Code',
  oauthOpenBrowser: 'Open Verification Page',
  oauthWaiting: 'Waiting for browser authorization…',

  connDesc_server: 'Self-hosted BakGuard HTTP Server on your AIO / NAS for fast cross-host search & sync.',
  connDesc_sftp: 'Zero-deploy SSH / SFTP straight to PVE, fnOS, Synology, or any Linux server.',
  connDesc_webdav: 'Connect Synology, fnOS, Nextcloud, Nutstore, or OpenList / AList.',
  connDesc_s3: 'Connect MinIO, Garage, RustFS, Aliyun OSS, Cloudflare R2, or AWS S3.',
  connDesc_icloud: 'Connects to iCloud Drive via macOS CloudDocs bridge with automatic folder management and placeholder hydration.',
  connDesc_gdrive: 'Native Google Drive OAuth2 (non-sensitive drive.file scope), no rclone required.',
  connDesc_gdrive_sync: 'Direct access to local Google Drive Desktop sync folder with zero auth setup.',
  connDesc_onedrive: 'Native Microsoft Graph AppFolder + Device Code flow for Personal & M365 accounts.',
  connDesc_onedrive_sync: 'Direct access to local OneDrive Desktop sync folder, works offline.',
  connDesc_rclone: 'Extend to Dropbox, Mega, and 70+ cloud providers via rclone adapter.',
  connDesc_local: 'Another local disk, external SSD, or backup directory.',
  connDesc_mount: 'SMB / NFS / AFP network share mounted in macOS Finder.',

  scanTitle: 'Scan & Adopt Legacy Backups',
  scanSubtitle: 'Discover scattered *.bak / *.orig / *.backup files, verify hashes into the CAS vault, and optionally clean up the old clutter.',
  scanDirLabel: 'Directory to Scan',
  scanBtn: 'Scan Directory',
  scanning: 'Scanning…',
  scanEmptyTitle: 'Workspace is Clean',
  scanEmptyDesc: 'No scattered legacy .bak or .orig backup files were found.',
  scanFoundCount: 'Found {count} legacy backup file(s)',
  selectAll: 'Select All',
  clearSelection: 'Clear',
  adoptKeepBtn: 'Adopt & Keep Files',
  adoptPruneBtn: 'Adopt & Clean ({count})',
  adoptConfirmTitle: 'Adopt and remove original files?',
  adoptConfirmBody: 'BakGuard writes and SHA-256 verifies all {count} selected file(s) inside the vault before deleting the original scattered files.',
  adoptDone: 'Successfully adopted {count} legacy backup(s)',

  settingsTitle: 'Settings',
  settingsGeneral: 'General',
  settingsVault: 'Local Vault',
  settingsDefaults: 'Backup Defaults',
  settingsAgents: 'AI Agent Integration (Rules / Skills / Hook)',
  vaultPathLabel: 'Vault Path',
  configPathLabel: 'Config File',
  hostIDLabel: 'Host ID',
  defaultRetentionLabel: 'Default Retention Tier',
  maxFileSizeLabel: 'Soft Max File Size (MB)',
  saveDefaultsBtn: 'Save Defaults',
  defaultsSaved: 'Defaults saved',
  agentRule: 'Rule',
  agentSkill: 'Skill',
  agentHook: 'PreToolUse Hook',
  agentInstalled: 'Installed',
  agentNotInstalled: 'Not Installed',
  agentInstallBtn: 'Install / Update',
  agentInstallWithHookBtn: 'Install + Hook',
  agentUpdatedMsg: 'Updated rules & skill for {harness}',
};

export type DictKey = keyof typeof zhCN;

const dicts: Record<Locale, typeof zhCN> = {
  'zh-CN': zhCN,
  en,
};

export function detectInitialLocale(): Locale {
  const saved = localStorage.getItem('bakguard.locale');
  if (saved === 'zh-CN' || saved === 'en') {
    return saved;
  }
  const nav = navigator.language || '';
  return nav.toLowerCase().startsWith('zh') ? 'zh-CN' : 'en';
}

export function t(locale: Locale, key: DictKey, vars?: Record<string, string | number>): string {
  let text = dicts[locale][key] ?? dicts['en'][key] ?? key;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      text = text.replaceAll(`{${k}}`, String(v));
    }
  }
  return text;
}

export function connectorTypeLabel(type: string, locale: Locale): string {
  const labels: Record<string, { zh: string; en: string }> = {
    server: { zh: 'BakGuard Server', en: 'BakGuard Server' },
    sftp: { zh: 'SFTP / SSH', en: 'SFTP / SSH' },
    webdav: { zh: 'WebDAV', en: 'WebDAV' },
    s3: { zh: 'S3 对象存储', en: 'S3 Object Storage' },
    icloud: { zh: 'iCloud Drive', en: 'iCloud Drive' },
    gdrive: { zh: 'Google Drive', en: 'Google Drive' },
    'gdrive-sync': { zh: 'Google Drive (本地桥接)', en: 'Google Drive (Local Bridge)' },
    onedrive: { zh: 'OneDrive', en: 'OneDrive' },
    'onedrive-sync': { zh: 'OneDrive (本地桥接)', en: 'OneDrive (Local Bridge)' },
    rclone: { zh: 'rclone (70+ 网盘)', en: 'rclone (70+ Clouds)' },
    local: { zh: '本地目录 / 移动硬盘', en: 'Local Directory / SSD' },
    mount: { zh: 'NAS 挂载盘 (SMB/NFS)', en: 'Mounted NAS (SMB/NFS)' },
  };
  const found = labels[type];
  if (!found) return type.toUpperCase();
  return locale === 'zh-CN' ? found.zh : found.en;
}

export function connectorTypeDesc(type: string, locale: Locale): string {
  const key = `connDesc_${type.replace('-', '_')}` as DictKey;
  return t(locale, key);
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  const fixed = idx === 0 ? 0 : val >= 100 ? 0 : val >= 10 ? 1 : 2;
  return `${val.toFixed(fixed)} ${units[idx]}`;
}

export function formatRelativeTime(iso: string, locale: Locale): string {
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return iso;
  const diffSec = Math.floor((Date.now() - dt.getTime()) / 1000);
  if (diffSec < 60) return locale === 'zh-CN' ? '刚刚' : 'Just now';
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return locale === 'zh-CN' ? `${mins} 分钟前` : `${mins}m ago`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return locale === 'zh-CN' ? `${hrs} 小时前` : `${hrs}h ago`;
  const days = Math.floor(hrs / 24);
  if (days < 7) return locale === 'zh-CN' ? `${days} 天前` : `${days}d ago`;
  return new Intl.DateTimeFormat(locale, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  }).format(dt);
}

export function formatDateTime(iso: string, locale: Locale): string {
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return iso;
  return new Intl.DateTimeFormat(locale, {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  }).format(dt);
}

export function basename(p: string): string {
  if (!p) return '';
  const cleaned = p.replace(/\/+$/, '');
  const idx = cleaned.lastIndexOf('/');
  return idx >= 0 ? cleaned.slice(idx + 1) : cleaned;
}

export function retentionLabel(cls: string, locale: Locale): string {
  switch (cls) {
    case 'ephemeral':
      return t(locale, 'retEphemeral');
    case 'working':
      return t(locale, 'retWorking');
    case 'milestone':
      return t(locale, 'retMilestone');
    case 'archive':
      return t(locale, 'retArchive');
    default:
      return cls;
  }
}
