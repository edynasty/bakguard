(() => {
  "use strict";

  const TOKEN_KEY = "bakguard_local_ui_token";
  const LANG_KEY = "bakguard_ui_lang";
  const THEME_KEY = "bakguard_ui_theme";

  const I18N = {
    en: {
      "app.title": "BakGuard Workbench",
      "brand.local_vault": "Local vault",
      "nav.aria": "Primary views",
      "nav.snapshots": "Snapshots",
      "nav.remotes": "Remotes",
      "nav.scan": "Scan & Adopt",
      "controls.lang_aria": "Display language",
      "controls.theme_to_dark": "Switch to dark theme",
      "controls.theme_to_light": "Switch to light theme",
      "status.local_vault": "Local vault",
      "status.encrypted_vault": "Encrypted vault",

      "auth.title": "Connect to local BakGuard session",
      "auth.desc": "Paste the one-time session token printed by bakguard ui. The token stays in this browser tab only and is never written to disk.",
      "auth.token_label": "Session token",
      "auth.connect": "Connect",
      "auth.expired": "Session token expired or rejected. Paste the token printed by bakguard ui.",

      "telemetry.aria": "Vault overview",
      "telemetry.snapshots": "Snapshots",
      "telemetry.stored": "Stored",
      "telemetry.dedup": "Dedup saved",
      "telemetry.remotes": "Remotes",
      "telemetry.vault_path": "Vault",

      "filter.search_label": "Search snapshots",
      "filter.search_placeholder": "Search path, project, reason, actor, or tag ( / )",
      "filter.class_label": "Retention class",
      "filter.all_classes": "All classes",
      "filter.actor_label": "Actor",
      "filter.actor_placeholder": "Actor (e.g. agent)",
      "filter.remote_label": "Remote",
      "filter.remote_placeholder": "Remote",

      "class.ephemeral": "Ephemeral",
      "class.working": "Working",
      "class.milestone": "Milestone",
      "class.archive": "Archive",
      "class.ephemeral_ttl": "Ephemeral (7d)",
      "class.working_ttl": "Working (30d)",
      "class.milestone_ttl": "Milestone (180d)",

      "source_type.file": "File",
      "source_type.dir": "Directory",
      "source_type.symlink": "Symlink",

      "origin.human": "Human",
      "origin.agent": "Agent",
      "origin.adopted": "Adopted",

      "actions.search": "Search",
      "actions.reset": "Reset",
      "actions.refresh": "Refresh",
      "actions.copy_id": "Copy ID",
      "actions.copied": "Copied",
      "actions.preview_restore": "Preview restore",
      "actions.reload_diff": "Reload diff",
      "actions.push_all": "Push all",
      "actions.pull_indexes": "Pull indexes",
      "actions.push": "Push",
      "actions.pull_index": "Pull index",
      "actions.pull": "Pull",
      "actions.scan_dir": "Scan directory",
      "actions.preview_adopt": "Preview adopt",
      "actions.preview_adopt_n": "Preview adopt ({n})",
      "actions.run_preview": "Run preview",
      "actions.cancel": "Cancel",
      "actions.restore_files": "Restore files",
      "actions.adopt_files": "Adopt files",

      "snapshots.heading": "Snapshots",
      "snapshots.count_one": "{n} item",
      "snapshots.count_other": "{n} items",
      "snapshots.empty_title": "No matching snapshots",
      "snapshots.empty_desc": "Capture a file with bakguard save <path> or clear the active filters.",

      "table.source_reason": "Source & reason",
      "table.source": "Source",
      "table.created": "Created",
      "table.class": "Class",
      "table.actor": "Actor",
      "table.size": "Size",

      "badge.sensitive": "Sensitive",
      "badge.remote_only": "Remote-only",
      "badge.encrypted": "E2E encrypted",
      "badge.unencrypted": "Unencrypted",
      "badge.private_trusted": "Private trusted",
      "badge.symlink_skipped": "Symlink (skipped)",
      "badge.regular": "Regular",

      "inspector.aria": "Snapshot inspector",
      "inspector.tabs_aria": "Snapshot inspector sections",
      "inspector.empty_title": "Select a snapshot",
      "inspector.empty_desc": "Choose any row on the left to inspect metadata, compare against disk, or preview a safe restore.",
      "tabs.overview": "Overview",
      "tabs.diff": "Diff vs disk",
      "tabs.files": "Files",

      "meta.snapshot_id": "Snapshot ID",
      "meta.created": "Created",
      "meta.expires": "Expires",
      "meta.never_archive": "Never (archive)",
      "meta.reason": "Reason",
      "meta.actor": "Actor",
      "meta.host": "Host",
      "meta.project": "Project",
      "meta.git": "Git context",
      "meta.size": "Size",
      "meta.size_entries_one": "{size} ({n} entry)",
      "meta.size_entries_other": "{size} ({n} entries)",
      "meta.content_hash": "Content hash",
      "meta.tags": "Tags",
      "meta.remotes": "Synced remotes",
      "meta.local_only": "Local only",
      "git.outside": "Outside Git",
      "git.unborn": "unborn",
      "git.dirty": "dirty",
      "git.clean": "clean",
      "files.empty": "No file entries recorded.",

      "diff.prompt": "Compare snapshot against current disk contents.",
      "diff.computing": "Computing diff against disk...",
      "diff.no_changes": "No differences from {path}",
      "diff.exact_match": "Disk contents match this snapshot exactly.",
      "diff.changed_one": "{n} changed entry against {path}",
      "diff.changed_other": "{n} changed entries against {path}",
      "diff.status_modified": "Modified",
      "diff.status_missing": "Missing on disk",
      "diff.status_extra": "Extra on disk",
      "diff.status_type_changed": "Type changed",
      "diff.status_unchanged": "Unchanged",
      "diff.status_fallback": "Status: {status}",

      "remotes.aria": "Remotes and sync",
      "remotes.table_aria": "Configured remotes list",
      "remotes.heading": "Configured remotes",
      "remotes.desc": "Additive 3-2-1 synchronization to pre-registered AIO servers, generic protocols, and cloud drives.",
      "remotes.col_remote": "Remote",
      "remotes.col_type": "Type",
      "remotes.col_target": "Target",
      "remotes.col_security": "Security",
      "remotes.col_actions": "Actions",
      "remotes.empty_title": "No remotes registered",
      "remotes.empty_desc": "Add an AIO server or cloud target from the terminal with bakguard remote add <name> --type ...",
      "remotes.all": "all remotes",
      "sync.running": "Running {dir}{mode} sync for {target}...",
      "sync.mode_index": " (index only)",
      "sync.dir_push": "push",
      "sync.dir_pull": "pull",
      "sync.report_item": "{remote}: {synced} synced, {skipped} skipped, {blobs} blobs ({bytes})",
      "sync.no_changes": "Sync completed with no changes.",
      "sync.sensitive_blocked": "Blocked: sensitive files cannot be pushed to an unencrypted remote. Enable encryption or use a trusted private target.",

      "scan.aria": "Scan and adopt legacy backups",
      "scan.heading": "Scan & adopt legacy backups",
      "scan.desc": "Find scattered *.bak*, *.orig, and *-before-YYYYMMDD* files and ingest them into the CAS vault.",
      "scan.dir_label": "Directory to scan (read-only)",
      "scan.dir_placeholder": "/path/to/directory",
      "scan.results_heading": "Discovered legacy files",
      "scan.select_all": "Select all legacy files",
      "scan.select_row": "Select {path}",
      "scan.col_legacy": "Legacy file",
      "scan.col_inferred": "Inferred source",
      "scan.col_flags": "Flags",
      "scan.count_one": "{n} legacy file",
      "scan.count_other": "{n} legacy files",
      "scan.empty_title": "No legacy backup files found",
      "scan.empty_clean": "This directory is clean.",
      "scan.empty_under": "No legacy backup files matched under {dir}.",

      "adopt.reason_label": "Reason",
      "adopt.reason_placeholder": "Adopt legacy backups into CAS vault",
      "adopt.default_reason": "Adopt legacy backups",
      "adopt.retention_label": "Retention",
      "adopt.prune_label": "Delete legacy originals after SHA-256 read-back verification",
      "adopt.dialog_title": "Adopt legacy backups",
      "adopt.preview_heading": "Ready to adopt {n} legacy file(s) into the CAS vault:",
      "adopt.prune_warning": "Original legacy files will be removed after each stored blob is read back and SHA-256 verified.",
      "adopt.done": "Adopted {total} legacy file(s) ({pruned} original file(s) pruned after verification).",

      "restore.title": "Restore snapshot",
      "restore.dest_label": "Destination path (leave empty to restore to original location)",
      "restore.dest_placeholder": "Original source path",
      "restore.safety_label": "Create automatic pre-restore safety snapshot before overwriting",
      "restore.mirror_label": "Mirror directory (delete extra files not present in snapshot; .git is preserved)",
      "restore.preview_target": "Target: {path}",
      "restore.preview_counts": "Will write {files} file(s), {symlinks} symlink(s), and delete {deleted} extra path(s).",
      "restore.preview_more": "... and {n} more",
      "restore.preview_delete_heading": "Will delete (mirror mode):",
      "restore.done": "Restored {id} to {path}.{safety}",
      "restore.safety_note": " Pre-restore safety snapshot: {id}.",

      "error.request_failed": "Request failed ({status})",
      "unknown": "(unknown)",
    },
    "zh-CN": {
      "app.title": "BakGuard 本地工作台",
      "brand.local_vault": "本地备份库",
      "nav.aria": "主导航",
      "nav.snapshots": "快照检索",
      "nav.remotes": "远端同步",
      "nav.scan": "扫描收编",
      "controls.lang_aria": "界面语言",
      "controls.theme_to_dark": "切换到深色主题",
      "controls.theme_to_light": "切换到浅色主题",
      "status.local_vault": "本地仓库",
      "status.encrypted_vault": "已加密仓库",

      "auth.title": "连接本地 BakGuard 会话",
      "auth.desc": "粘贴 bakguard ui 输出的一次性会话令牌。令牌仅保存在当前浏览器标签页内存中，不会写入磁盘。",
      "auth.token_label": "会话令牌",
      "auth.connect": "连接工作台",
      "auth.expired": "会话令牌已失效或被拒绝，请重新粘贴 bakguard ui 输出的令牌。",

      "telemetry.aria": "本地仓库概览",
      "telemetry.snapshots": "快照总数",
      "telemetry.stored": "实际占用",
      "telemetry.dedup": "去重节省",
      "telemetry.remotes": "已配远端",
      "telemetry.vault_path": "仓库路径",

      "filter.search_label": "搜索快照",
      "filter.search_placeholder": "搜索路径、项目、原因、操作者或标签（按 / 聚焦）",
      "filter.class_label": "保留级别",
      "filter.all_classes": "全部级别",
      "filter.actor_label": "操作者",
      "filter.actor_placeholder": "操作者（如 agent）",
      "filter.remote_label": "远端名称",
      "filter.remote_placeholder": "远端名称",

      "class.ephemeral": "临时",
      "class.working": "工作",
      "class.milestone": "里程碑",
      "class.archive": "归档",
      "class.ephemeral_ttl": "临时（7 天）",
      "class.working_ttl": "工作（30 天）",
      "class.milestone_ttl": "里程碑（180 天）",

      "source_type.file": "文件",
      "source_type.dir": "目录",
      "source_type.symlink": "符号链接",

      "origin.human": "人工",
      "origin.agent": "AI 代理",
      "origin.adopted": "收编",

      "actions.search": "搜索",
      "actions.reset": "重置",
      "actions.refresh": "刷新",
      "actions.copy_id": "复制 ID",
      "actions.copied": "已复制",
      "actions.preview_restore": "预览恢复",
      "actions.reload_diff": "重新比对",
      "actions.push_all": "全部推送",
      "actions.pull_indexes": "拉取索引",
      "actions.push": "推送",
      "actions.pull_index": "仅拉索引",
      "actions.pull": "完整拉取",
      "actions.scan_dir": "开始扫描",
      "actions.preview_adopt": "预览收编",
      "actions.preview_adopt_n": "预览收编 ({n})",
      "actions.run_preview": "运行预览",
      "actions.cancel": "取消",
      "actions.restore_files": "确认恢复",
      "actions.adopt_files": "确认收编",

      "snapshots.heading": "快照列表",
      "snapshots.count_one": "共 {n} 条",
      "snapshots.count_other": "共 {n} 条",
      "snapshots.empty_title": "没有匹配的快照",
      "snapshots.empty_desc": "可在终端运行 bakguard save <路径> 创建快照，或清空当前筛选条件。",

      "table.source_reason": "来源与备份原因",
      "table.source": "来源",
      "table.created": "创建时间",
      "table.class": "级别",
      "table.actor": "操作者",
      "table.size": "大小",

      "badge.sensitive": "含敏感内容",
      "badge.remote_only": "仅在远端",
      "badge.encrypted": "端到端加密",
      "badge.unencrypted": "未加密",
      "badge.private_trusted": "受信任私有库",
      "badge.symlink_skipped": "符号链接（跳过）",
      "badge.regular": "普通文件",

      "inspector.aria": "快照详情检查器",
      "inspector.tabs_aria": "快照详情标签页",
      "inspector.empty_title": "请选择一条快照",
      "inspector.empty_desc": "点击左侧任意快照行，查看完整元数据、与当前磁盘文件可视化对比，或预览安全恢复。",
      "tabs.overview": "元数据",
      "tabs.diff": "与磁盘对比",
      "tabs.files": "文件清单",

      "meta.snapshot_id": "快照 ID",
      "meta.created": "创建时间",
      "meta.expires": "过期时间",
      "meta.never_archive": "永不过期（归档）",
      "meta.reason": "备份原因",
      "meta.actor": "操作者",
      "meta.host": "主机标识",
      "meta.project": "所属项目",
      "meta.git": "Git 上下文",
      "meta.size": "大小",
      "meta.size_entries_one": "{size}（{n} 个条目）",
      "meta.size_entries_other": "{size}（{n} 个条目）",
      "meta.content_hash": "内容摘要",
      "meta.tags": "标签",
      "meta.remotes": "已同步远端",
      "meta.local_only": "仅保存在本机",
      "git.outside": "非 Git 仓库",
      "git.unborn": "初始提交前",
      "git.dirty": "有未提交修改",
      "git.clean": "工作区干净",
      "files.empty": "未记录文件条目。",

      "diff.prompt": "将所选快照与当前磁盘文件内容进行对比。",
      "diff.computing": "正在计算与当前磁盘文件的差异...",
      "diff.no_changes": "与 {path} 完全一致，无差异",
      "diff.exact_match": "当前磁盘文件与该快照内容完全一致。",
      "diff.changed_one": "相对 {path} 有 {n} 处变更",
      "diff.changed_other": "相对 {path} 有 {n} 处变更",
      "diff.status_modified": "已修改",
      "diff.status_missing": "磁盘已删除",
      "diff.status_extra": "磁盘新增",
      "diff.status_type_changed": "类型变更",
      "diff.status_unchanged": "无变化",
      "diff.status_fallback": "状态：{status}",

      "remotes.aria": "远端同步管理",
      "remotes.table_aria": "已配置远端列表",
      "remotes.heading": "已配置的远端目标",
      "remotes.desc": "采用只增不删的 3-2-1 策略，将数据安全同步至私有 AIO 服务器、通用协议存储或主流云盘。",
      "remotes.col_remote": "远端名称",
      "remotes.col_type": "协议类型",
      "remotes.col_target": "目标地址",
      "remotes.col_security": "安全策略",
      "remotes.col_actions": "同步操作",
      "remotes.empty_title": "尚未配置远端",
      "remotes.empty_desc": "请在终端运行 bakguard remote add <名称> --type ... 注册私有服务器或云盘目标。",
      "remotes.all": "全部远端",
      "sync.running": "正在向 {target} 执行{dir}{mode}同步...",
      "sync.mode_index": "（仅索引）",
      "sync.dir_push": "推送",
      "sync.dir_pull": "拉取",
      "sync.report_item": "{remote}：同步 {synced} 个快照，跳过 {skipped} 个，传输 {blobs} 个数据块（{bytes}）",
      "sync.no_changes": "同步完成，所有快照均已是最新。",
      "sync.sensitive_blocked": "已拦截：含敏感内容的快照禁止明文推送至未加密远端。请开启加密或改用受信任的私有目标。",

      "scan.aria": "扫描并收编散落备份",
      "scan.heading": "扫描与收编历史散落备份",
      "scan.desc": "只读扫描目录下散落的 *.bak*、*.orig、*-before-YYYYMMDD* 文件，并按需收编入 CAS 备份库。",
      "scan.dir_label": "待扫描目录（只读扫描）",
      "scan.dir_placeholder": "/待扫描/目录路径",
      "scan.results_heading": "发现的历史备份文件",
      "scan.select_all": "全选历史备份文件",
      "scan.select_row": "选择 {path}",
      "scan.col_legacy": "历史备份文件",
      "scan.col_inferred": "推断原文件",
      "scan.col_flags": "标记",
      "scan.count_one": "发现 {n} 个历史备份",
      "scan.count_other": "发现 {n} 个历史备份",
      "scan.empty_title": "未发现散落的历史备份",
      "scan.empty_clean": "当前目录非常整洁。",
      "scan.empty_under": "在 {dir} 下未发现任何历史备份文件。",

      "adopt.reason_label": "收编原因",
      "adopt.reason_placeholder": "将历史散落备份统一收编入 CAS 库",
      "adopt.default_reason": "收编历史散落备份",
      "adopt.retention_label": "保留级别",
      "adopt.prune_label": "经 SHA-256 读回校验一致后，删除原始散落备份文件",
      "adopt.dialog_title": "收编历史备份",
      "adopt.preview_heading": "准备将 {n} 个历史备份文件收编入 CAS 备份库：",
      "adopt.prune_warning": "已勾选清理源文件：每个文件写入并经 SHA-256 读回校验无误后，将删除原始散落文件。",
      "adopt.done": "已收编 {total} 个历史备份文件（其中 {pruned} 个原始文件已校验并清理）。",

      "restore.title": "恢复快照",
      "restore.dest_label": "恢复目标路径（留空则恢复至原始位置）",
      "restore.dest_placeholder": "默认恢复到原始文件路径",
      "restore.safety_label": "覆盖前自动为当前文件创建一份安全快照",
      "restore.mirror_label": "镜像恢复目录（删除快照中不存在的多余文件，保留 .git）",
      "restore.preview_target": "恢复目标：{path}",
      "restore.preview_counts": "预计写入 {files} 个文件、{symlinks} 个符号链接，删除 {deleted} 个多余路径。",
      "restore.preview_more": "……其余还有 {n} 项",
      "restore.preview_delete_heading": "镜像模式将删除以下路径：",
      "restore.done": "已将快照 {id} 恢复至 {path}。{safety}",
      "restore.safety_note": "已自动创建恢复前安全快照：{id}。",

      "error.request_failed": "请求失败（HTTP {status}）",
      "unknown": "（未知）",
    },
  };

  const state = {
    lang: "en",
    token: "",
    view: "snapshots",
    overview: null,
    snapshots: [],
    selectedId: "",
    selectedDetail: null,
    activeTab: "overview",
    diffLoadedFor: "",
    lastDiff: null,
    remotes: [],
    scanDir: "",
    scanHasRun: false,
    scanMatches: [],
    selectedScanPaths: new Set(),
    restorePreviewReady: false,
    lastRestorePreview: null,
    lastAdoptPreview: null,
    copyTimer: null,
  };

  const els = {
    vaultMeta: document.getElementById("vault-meta"),
    encBadge: document.getElementById("enc-badge"),
    navButtons: Array.from(document.querySelectorAll(".nav-link")),
    langButtons: Array.from(document.querySelectorAll(".seg-btn[data-lang]")),
    themeToggleBtn: document.getElementById("theme-toggle-btn"),
    themeIconSun: document.getElementById("theme-icon-sun"),
    themeIconMoon: document.getElementById("theme-icon-moon"),

    authGate: document.getElementById("auth-gate"),
    authForm: document.getElementById("auth-form"),
    authTokenInput: document.getElementById("auth-token-input"),
    authError: document.getElementById("auth-error"),
    globalNotice: document.getElementById("global-notice"),

    telemetryStrip: document.getElementById("telemetry-strip"),
    statSnapshots: document.getElementById("stat-snapshots"),
    statStored: document.getElementById("stat-stored"),
    statDedup: document.getElementById("stat-dedup"),
    statRemotes: document.getElementById("stat-remotes"),
    statVaultPath: document.getElementById("stat-vault-path"),

    viewSnapshots: document.getElementById("view-snapshots"),
    viewRemotes: document.getElementById("view-remotes"),
    viewScan: document.getElementById("view-scan"),

    filterForm: document.getElementById("snapshot-filter-form"),
    filterQ: document.getElementById("filter-q"),
    filterClass: document.getElementById("filter-class"),
    filterActor: document.getElementById("filter-actor"),
    filterRemote: document.getElementById("filter-remote"),
    filterResetBtn: document.getElementById("filter-reset-btn"),
    snapshotsRefreshBtn: document.getElementById("snapshots-refresh-btn"),
    snapshotsCount: document.getElementById("snapshots-count"),
    snapshotsTbody: document.getElementById("snapshots-tbody"),
    snapshotsEmpty: document.getElementById("snapshots-empty"),

    inspectorEmpty: document.getElementById("inspector-empty"),
    inspectorContent: document.getElementById("inspector-content"),
    inspTitle: document.getElementById("insp-title"),
    copyIdBtn: document.getElementById("copy-id-btn"),
    copyIdLabel: document.getElementById("copy-id-label"),
    inspPath: document.getElementById("insp-path"),
    inspBadges: document.getElementById("insp-badges"),
    inspMeta: document.getElementById("insp-meta"),
    openRestoreBtn: document.getElementById("open-restore-btn"),

    tabs: Array.from(document.querySelectorAll(".tab-btn")),
    panelOverview: document.getElementById("panel-overview"),
    panelDiff: document.getElementById("panel-diff"),
    panelFiles: document.getElementById("panel-files"),
    diffSummary: document.getElementById("diff-summary"),
    reloadDiffBtn: document.getElementById("reload-diff-btn"),
    diffContainer: document.getElementById("diff-container"),
    filesList: document.getElementById("files-list"),

    syncPushAllBtn: document.getElementById("sync-push-all-btn"),
    syncPullIndexAllBtn: document.getElementById("sync-pull-index-all-btn"),
    remotesRefreshBtn: document.getElementById("remotes-refresh-btn"),
    syncReportBanner: document.getElementById("sync-report-banner"),
    remotesTbody: document.getElementById("remotes-tbody"),
    remotesEmpty: document.getElementById("remotes-empty"),

    scanForm: document.getElementById("scan-form"),
    scanDirInput: document.getElementById("scan-dir-input"),
    scanRunBtn: document.getElementById("scan-run-btn"),
    scanResultsWrap: document.getElementById("scan-results-wrap"),
    scanCount: document.getElementById("scan-count"),
    scanSelectAll: document.getElementById("scan-select-all"),
    scanTbody: document.getElementById("scan-tbody"),
    scanEmpty: document.getElementById("scan-empty"),
    scanEmptyDetail: document.getElementById("scan-empty-detail"),
    adoptReasonInput: document.getElementById("adopt-reason-input"),
    adoptClassSelect: document.getElementById("adopt-class-select"),
    adoptPruneCheckbox: document.getElementById("adopt-prune-checkbox"),
    adoptPreviewBtn: document.getElementById("adopt-preview-btn"),

    restoreDialog: document.getElementById("restore-dialog"),
    restoreDialogSubtitle: document.getElementById("restore-dialog-subtitle"),
    restoreToInput: document.getElementById("restore-to-input"),
    restoreSafetyCheckbox: document.getElementById("restore-safety-checkbox"),
    restoreMirrorCheckbox: document.getElementById("restore-mirror-checkbox"),
    restorePreviewBox: document.getElementById("restore-preview-box"),
    restoreError: document.getElementById("restore-error"),
    restorePreviewBtn: document.getElementById("restore-preview-btn"),
    restoreCancelBtn: document.getElementById("restore-cancel-btn"),
    restoreConfirmBtn: document.getElementById("restore-confirm-btn"),

    adoptDialog: document.getElementById("adopt-dialog"),
    adoptPreviewBox: document.getElementById("adopt-preview-box"),
    adoptPruneWarning: document.getElementById("adopt-prune-warning"),
    adoptError: document.getElementById("adopt-error"),
    adoptCancelBtn: document.getElementById("adopt-cancel-btn"),
    adoptConfirmBtn: document.getElementById("adopt-confirm-btn"),
  };

  function safeStorageGet(storage, key) {
    try {
      return storage.getItem(key) || "";
    } catch (_) {
      return "";
    }
  }

  function safeStorageSet(storage, key, value) {
    try {
      if (value) storage.setItem(key, value);
      else storage.removeItem(key);
    } catch (_) {
      // Ignore storage errors in restricted contexts.
    }
  }

  function detectInitialLang() {
    const saved = safeStorageGet(window.localStorage, LANG_KEY);
    if (saved === "zh-CN" || saved === "en") return saved;
    const nav = (navigator.language || "en").toLowerCase();
    return nav.startsWith("zh") ? "zh-CN" : "en";
  }

  function t(key, vars) {
    const dict = I18N[state.lang] || I18N.en;
    let out = dict[key] !== undefined ? dict[key] : (I18N.en[key] !== undefined ? I18N.en[key] : key);
    if (vars) {
      for (const [k, v] of Object.entries(vars)) {
        out = out.replaceAll(`{${k}}`, String(v));
      }
    }
    return out;
  }

  function tCount(baseKey, n, vars) {
    const key = n === 1 ? `${baseKey}_one` : `${baseKey}_other`;
    return t(key, Object.assign({ n: formatNumber(n) }, vars || {}));
  }

  function formatNumber(n) {
    const num = Number(n) || 0;
    try {
      return new Intl.NumberFormat(state.lang).format(num);
    } catch (_) {
      return String(num);
    }
  }

  function applyStaticI18n() {
    document.documentElement.lang = state.lang;
    document.title = t("app.title");

    for (const node of document.querySelectorAll("[data-i18n]")) {
      node.textContent = t(node.dataset.i18n);
    }
    for (const node of document.querySelectorAll("[data-i18n-placeholder]")) {
      node.placeholder = t(node.dataset.i18nPlaceholder);
    }
    for (const node of document.querySelectorAll("[data-i18n-aria-label]")) {
      node.setAttribute("aria-label", t(node.dataset.i18nAriaLabel));
    }
    for (const node of document.querySelectorAll("[data-i18n-title]")) {
      node.title = t(node.dataset.i18nTitle);
    }
    for (const btn of els.langButtons) {
      btn.setAttribute("aria-pressed", btn.dataset.lang === state.lang ? "true" : "false");
    }
    updateThemeButtonUI();
  }

  function setLang(lang, persist) {
    const next = lang === "zh-CN" ? "zh-CN" : "en";
    state.lang = next;
    if (persist) {
      safeStorageSet(window.localStorage, LANG_KEY, next);
    }
    applyStaticI18n();
    rerenderDynamicViews();
  }

  function rerenderDynamicViews() {
    if (state.overview) renderOverview(state.overview);
    renderSnapshotsTable();
    if (state.selectedDetail) {
      renderInspector(state.selectedDetail);
      if (state.lastDiff && state.diffLoadedFor === state.selectedId) {
        renderDiffResult(state.lastDiff);
      }
    }
    renderRemotesTable();
    if (state.scanHasRun) {
      renderScanResults(state.scanDir);
    } else {
      updateAdoptButtonState();
    }
    if (state.lastRestorePreview && els.restoreDialog.open) {
      renderRestorePreview(state.lastRestorePreview);
    }
    if (state.lastAdoptPreview && els.adoptDialog.open) {
      renderAdoptPreview(state.lastAdoptPreview);
    }
  }

  // Theme control (two-state toggle with system-default revert)
  const darkMql = window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null;
  const colorSchemeMeta = document.querySelector('meta[name="color-scheme"]');

  function getStoredTheme() {
    const val = safeStorageGet(window.localStorage, THEME_KEY);
    return val === "dark" || val === "light" ? val : "";
  }

  function getEffectiveTheme() {
    const stored = getStoredTheme();
    if (stored) return stored;
    return darkMql && darkMql.matches ? "dark" : "light";
  }

  function applyTheme(stored) {
    if (stored === "dark" || stored === "light") {
      document.documentElement.dataset.theme = stored;
      if (colorSchemeMeta) colorSchemeMeta.content = stored;
    } else {
      delete document.documentElement.dataset.theme;
      if (colorSchemeMeta) colorSchemeMeta.content = "light dark";
    }
    updateThemeButtonUI();
  }

  function updateThemeButtonUI() {
    const eff = getEffectiveTheme();
    const isDark = eff === "dark";
    els.themeIconSun.toggleAttribute("hidden", !isDark);
    els.themeIconMoon.toggleAttribute("hidden", isDark);
    const label = isDark ? t("controls.theme_to_light") : t("controls.theme_to_dark");
    els.themeToggleBtn.setAttribute("aria-label", label);
    els.themeToggleBtn.title = label;
  }

  function toggleTheme() {
    const current = getEffectiveTheme();
    const next = current === "dark" ? "light" : "dark";
    const sysDark = darkMql && darkMql.matches;
    const matchesSystem = (next === "dark") === Boolean(sysDark);
    if (matchesSystem) {
      safeStorageSet(window.localStorage, THEME_KEY, "");
      applyTheme("");
    } else {
      safeStorageSet(window.localStorage, THEME_KEY, next);
      applyTheme(next);
    }
  }

  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function formatBytes(n) {
    const num = Number(n) || 0;
    if (num < 1024) return `${num} B`;
    const units = ["KiB", "MiB", "GiB", "TiB"];
    let val = num;
    let idx = -1;
    while (val >= 1024 && idx < units.length - 1) {
      val /= 1024;
      idx += 1;
    }
    return `${val >= 100 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
  }

  function formatTime(iso) {
    if (!iso) return "-";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    try {
      return new Intl.DateTimeFormat(state.lang, {
        year: "numeric",
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
      }).format(d);
    } catch (_) {
      return d.toISOString();
    }
  }

  function basename(p) {
    if (!p) return t("unknown");
    const parts = p.split(/[\\/]/).filter(Boolean);
    return parts.length ? parts[parts.length - 1] : p;
  }

  function translateClass(cls) {
    const key = `class.${cls || "working"}`;
    const val = t(key);
    return val === key ? (cls || "working") : val;
  }

  function translateSourceType(st) {
    const key = `source_type.${st || "file"}`;
    const val = t(key);
    return val === key ? (st || "file") : val;
  }

  function translateOrigin(origin) {
    const key = `origin.${origin || "human"}`;
    const val = t(key);
    return val === key ? (origin || "human") : val;
  }

  function translateDiffStatus(status) {
    const key = `diff.status_${status}`;
    const val = t(key);
    return val === key ? status : val;
  }

  function showNotice(target, message, kind) {
    if (!message) {
      target.hidden = true;
      target.textContent = "";
      target.className = "notice";
      return;
    }
    target.textContent = message;
    target.className = `notice ${kind ? `notice-${kind}` : ""}`.trim();
    target.hidden = false;
  }

  function extractTokenFromHash() {
    const hash = window.location.hash || "";
    if (!hash.startsWith("#")) return "";
    const params = new URLSearchParams(hash.slice(1));
    const tok = (params.get("token") || "").trim();
    if (tok) {
      window.history.replaceState(null, "", window.location.pathname + window.location.search);
    }
    return tok;
  }

  async function api(path, options = {}) {
    const headers = new Headers(options.headers || {});
    if (state.token) {
      headers.set("Authorization", `Bearer ${state.token}`);
    }
    if (options.body !== undefined) {
      headers.set("Content-Type", "application/json");
    }
    const res = await fetch(path, {
      method: options.method || "GET",
      headers,
      body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
      credentials: "same-origin",
    });
    const text = await res.text();
    let data = {};
    if (text) {
      try {
        data = JSON.parse(text);
      } catch (_) {
        data = { error: text };
      }
    }
    if (!res.ok) {
      if (res.status === 401) {
        safeStorageSet(window.sessionStorage, TOKEN_KEY, "");
        state.token = "";
        showAuthGate(t("auth.expired"));
      }
      const err = new Error(data.error || t("error.request_failed", { status: res.status }));
      err.status = res.status;
      err.code = data.code || "";
      throw err;
    }
    return data;
  }

  function showAuthGate(errorMessage) {
    els.authGate.hidden = false;
    els.telemetryStrip.hidden = true;
    els.viewSnapshots.hidden = true;
    els.viewRemotes.hidden = true;
    els.viewScan.hidden = true;
    showNotice(els.authError, errorMessage || "", errorMessage ? "error" : "");
    els.authTokenInput.focus();
  }

  function hideAuthGate() {
    els.authGate.hidden = true;
    els.telemetryStrip.hidden = false;
    showNotice(els.authError, "", "");
    switchView(state.view);
  }

  function switchView(name) {
    state.view = name;
    for (const btn of els.navButtons) {
      if (btn.dataset.view === name) {
        btn.setAttribute("aria-current", "page");
      } else {
        btn.removeAttribute("aria-current");
      }
    }
    if (!state.token) return;
    els.viewSnapshots.hidden = name !== "snapshots";
    els.viewRemotes.hidden = name !== "remotes";
    els.viewScan.hidden = name !== "scan";
    if (name === "remotes") {
      loadRemotes().catch((err) => showNotice(els.globalNotice, err.message, "error"));
    }
  }

  function renderOverview(ov) {
    els.vaultMeta.textContent = ov.host_id || t("brand.local_vault");
    const st = ov.stats || {};
    const savedRatio =
      st.total_logical_size > 0
        ? Math.max(0, Math.round((1 - st.unique_blob_size / st.total_logical_size) * 100))
        : 0;
    els.statSnapshots.textContent = formatNumber(st.snapshot_count || 0);
    els.statStored.textContent = formatBytes(st.unique_blob_size || 0);
    els.statDedup.textContent = `${savedRatio}%`;
    els.statRemotes.textContent = formatNumber(ov.remotes_count || 0);
    els.statVaultPath.textContent = ov.vault_path || "-";
    els.statVaultPath.title = ov.vault_path || "";

    els.encBadge.textContent = ov.encrypted ? t("status.encrypted_vault") : t("status.local_vault");
    els.encBadge.className = ov.encrypted ? "badge badge-ok" : "badge badge-neutral";

    if (!els.scanDirInput.value && ov.default_scan_dir) {
      els.scanDirInput.value = ov.default_scan_dir;
    }
  }

  async function loadOverview() {
    const ov = await api("/api/local/overview");
    state.overview = ov;
    renderOverview(ov);
  }

  async function loadSnapshots() {
    const params = new URLSearchParams();
    if (els.filterQ.value.trim()) params.set("q", els.filterQ.value.trim());
    if (els.filterClass.value) params.set("class", els.filterClass.value);
    if (els.filterActor.value.trim()) params.set("actor", els.filterActor.value.trim());
    if (els.filterRemote.value.trim()) params.set("remote", els.filterRemote.value.trim());
    params.set("limit", "150");

    const data = await api(`/api/local/snapshots?${params.toString()}`);
    state.snapshots = data.snapshots || [];
    renderSnapshotsTable();

    if (state.selectedId) {
      const stillPresent = state.snapshots.some((s) => s.snapshot_id === state.selectedId);
      if (stillPresent) {
        await selectSnapshot(state.selectedId);
      } else {
        clearInspector();
      }
    } else if (state.snapshots.length > 0) {
      await selectSnapshot(state.snapshots[0].snapshot_id);
    } else {
      clearInspector();
    }
  }

  function makeClassBadge(cls) {
    const map = {
      ephemeral: "badge-neutral",
      working: "badge-accent",
      milestone: "badge-ok",
      archive: "badge-warn",
    };
    return el("span", `badge ${map[cls] || "badge-neutral"}`, translateClass(cls));
  }

  function renderSnapshotsTable() {
    els.snapshotsCount.textContent = tCount("snapshots.count", state.snapshots.length);
    els.snapshotsTbody.replaceChildren();
    els.snapshotsEmpty.hidden = state.snapshots.length > 0;

    for (const snap of state.snapshots) {
      const tr = document.createElement("tr");
      tr.className = "snapshot-row";
      tr.tabIndex = 0;
      tr.dataset.id = snap.snapshot_id;
      tr.setAttribute("aria-selected", snap.snapshot_id === state.selectedId ? "true" : "false");

      const tdSource = el("td", "cell-primary-block");
      const titleRow = el("div", "row-title", basename(snap.source_path));
      const sub = el("div", "row-sub", snap.reason || snap.source_path);
      tdSource.append(titleRow, sub);
      if (snap.sensitive) {
        const sWrap = el("div", "badge-row badge-row-spaced");
        sWrap.append(el("span", "badge badge-warn", t("badge.sensitive")));
        tdSource.append(sWrap);
      }

      const tdCreated = el("td", "tabular", formatTime(snap.created_at));
      tdCreated.dataset.label = t("table.created");

      const tdClass = el("td");
      tdClass.dataset.label = t("table.class");
      tdClass.append(makeClassBadge(snap.retention_class));

      const tdActor = el("td", "mono", snap.actor || translateOrigin(snap.origin));
      tdActor.dataset.label = t("table.actor");

      const tdSize = el("td", "tabular col-num", formatBytes(snap.total_size));
      tdSize.dataset.label = t("table.size");

      tr.append(tdSource, tdCreated, tdClass, tdActor, tdSize);
      tr.addEventListener("click", () => {
        selectSnapshot(snap.snapshot_id).catch((err) => showNotice(els.globalNotice, err.message, "error"));
      });
      tr.addEventListener("keydown", (e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          selectSnapshot(snap.snapshot_id).catch((err) => showNotice(els.globalNotice, err.message, "error"));
        }
      });
      els.snapshotsTbody.append(tr);
    }
  }

  function clearInspector() {
    state.selectedId = "";
    state.selectedDetail = null;
    state.diffLoadedFor = "";
    state.lastDiff = null;
    els.inspectorContent.hidden = true;
    els.inspectorEmpty.hidden = false;
  }

  async function selectSnapshot(id) {
    state.selectedId = id;
    state.diffLoadedFor = "";
    state.lastDiff = null;
    for (const row of els.snapshotsTbody.querySelectorAll("tr")) {
      row.setAttribute("aria-selected", row.dataset.id === id ? "true" : "false");
    }

    const detail = await api(`/api/local/snapshots/${encodeURIComponent(id)}`);
    state.selectedDetail = detail;
    renderInspector(detail);
    if (state.activeTab === "diff") {
      await loadDiffForSelected();
    }
  }

  function renderInspector(detail) {
    const m = detail.manifest || {};
    els.inspectorEmpty.hidden = true;
    els.inspectorContent.hidden = false;

    els.inspTitle.textContent = basename(m.source_path);
    els.inspPath.textContent = m.source_path || "";
    els.copyIdLabel.textContent = t("actions.copy_id");

    els.inspBadges.replaceChildren();
    els.inspBadges.append(makeClassBadge(m.retention_class));
    els.inspBadges.append(el("span", "badge badge-neutral", translateSourceType(m.source_type)));
    els.inspBadges.append(el("span", "badge badge-neutral", translateOrigin(m.origin)));
    if (m.sensitive) {
      els.inspBadges.append(el("span", "badge badge-warn", t("badge.sensitive")));
    }
    if (!detail.has_local_blobs) {
      els.inspBadges.append(el("span", "badge badge-accent", t("badge.remote_only")));
    }

    const fileCount = m.file_count || 0;
    const rows = [
      [t("meta.snapshot_id"), m.snapshot_id || "-", true],
      [t("meta.created"), formatTime(m.created_at), false],
      [t("meta.expires"), m.expires_at ? formatTime(m.expires_at) : t("meta.never_archive"), false],
      [t("meta.reason"), m.reason || "-", false],
      [t("meta.actor"), m.actor || "-", true],
      [t("meta.host"), m.host_id || "-", true],
      [t("meta.project"), m.project_name || m.project_root || "-", false],
      [t("meta.git"), formatGit(m.git), true],
      [t("meta.size"), tCount("meta.size_entries", fileCount, { size: formatBytes(m.total_size) }), false],
      [t("meta.content_hash"), m.content_hash || "-", true],
      [t("meta.tags"), m.tags && m.tags.length ? m.tags.join(", ") : "-", false],
      [t("meta.remotes"), detail.remotes && detail.remotes.length ? detail.remotes.join(", ") : t("meta.local_only"), false],
    ];

    els.inspMeta.replaceChildren();
    for (const [label, value, isMono] of rows) {
      const dt = el("dt", "", label);
      const dd = el("dd", isMono ? "mono" : "", value);
      els.inspMeta.append(dt, dd);
    }

    renderFilesList(m.entries || []);
    if (state.diffLoadedFor !== state.selectedId) {
      els.diffSummary.textContent = t("diff.prompt");
      els.diffContainer.replaceChildren();
    }
  }

  function formatGit(git) {
    if (!git || !git.is_repo) return t("git.outside");
    const shortSha = git.commit ? git.commit.slice(0, 8) : t("git.unborn");
    const dirty = git.dirty ? t("git.dirty") : t("git.clean");
    return `${git.branch || "HEAD"} @ ${shortSha} (${dirty})`;
  }

  function renderFilesList(entries) {
    els.filesList.replaceChildren();
    if (!entries.length) {
      els.filesList.append(el("p", "muted", t("files.empty")));
      return;
    }
    for (const entry of entries) {
      const row = el("div", "file-item");
      const name = el(
        "span",
        "mono file-item-name",
        entry.is_symlink ? `${entry.rel_path} -> ${entry.symlink_target}` : entry.rel_path
      );
      const right = el(
        "span",
        "muted tabular",
        entry.is_symlink ? translateSourceType("symlink") : formatBytes(entry.size)
      );
      row.append(name, right);
      els.filesList.append(row);
    }
  }

  function selectTab(tabName) {
    state.activeTab = tabName;
    const map = {
      overview: { tab: "tab-overview", panel: els.panelOverview },
      diff: { tab: "tab-diff", panel: els.panelDiff },
      files: { tab: "tab-files", panel: els.panelFiles },
    };
    for (const [key, item] of Object.entries(map)) {
      const btn = document.getElementById(item.tab);
      const active = key === tabName;
      btn.setAttribute("aria-selected", active ? "true" : "false");
      btn.tabIndex = active ? 0 : -1;
      item.panel.hidden = !active;
    }
    if (tabName === "diff" && state.selectedId && state.diffLoadedFor !== state.selectedId) {
      loadDiffForSelected().catch((err) => {
        els.diffSummary.textContent = err.message;
      });
    }
  }

  function countUnifiedDiffStats(unifiedDiff) {
    let adds = 0;
    let dels = 0;
    const lines = unifiedDiff.replace(/\n$/, "").split("\n");
    for (const line of lines) {
      if (line.startsWith("+") && !line.startsWith("+++")) adds += 1;
      else if (line.startsWith("-") && !line.startsWith("---")) dels += 1;
    }
    return { adds, dels, lines };
  }

  function renderDiffResult(res) {
    els.diffContainer.replaceChildren();
    if (!res.has_changes) {
      els.diffSummary.textContent = t("diff.no_changes", { path: res.target_path });
      els.diffContainer.append(el("div", "notice notice-ok", t("diff.exact_match")));
      return;
    }

    const changed = (res.entries || []).filter((e) => e.status !== "unchanged");
    els.diffSummary.textContent = tCount("diff.changed", changed.length, { path: res.target_path });

    for (const entry of changed) {
      const card = el("div", "diff-file");
      const head = el("div", "diff-file-head");
      head.append(el("span", "mono", entry.rel_path));

      const meta = el("div", "diff-file-meta");
      let parsed = null;
      if (entry.unified_diff) {
        parsed = countUnifiedDiffStats(entry.unified_diff);
        if (parsed.adds > 0) meta.append(el("span", "diff-stat-add tabular", `+${parsed.adds}`));
        if (parsed.dels > 0) meta.append(el("span", "diff-stat-del tabular", `-${parsed.dels}`));
      }
      const statusTone =
        entry.status === "missing" || entry.status === "extra" ? "badge-warn" : "badge-accent";
      meta.append(el("span", `badge ${statusTone}`, translateDiffStatus(entry.status)));
      head.append(meta);
      card.append(head);

      if (parsed) {
        const pre = el("pre", "diff-code");
        for (const line of parsed.lines) {
          let cls = "diff-line";
          if (line.startsWith("@@")) cls += " diff-line-hunk";
          else if (line.startsWith("+") && !line.startsWith("+++")) cls += " diff-line-add";
          else if (line.startsWith("-") && !line.startsWith("---")) cls += " diff-line-del";
          pre.append(el("span", cls, line));
        }
        card.append(pre);
      } else {
        const note = el("div", "notice", entry.summary || t("diff.status_fallback", { status: translateDiffStatus(entry.status) }));
        card.append(note);
      }
      els.diffContainer.append(card);
    }
  }

  async function loadDiffForSelected() {
    if (!state.selectedId) return;
    els.diffSummary.textContent = t("diff.computing");
    els.diffContainer.replaceChildren();
    const res = await api(`/api/local/snapshots/${encodeURIComponent(state.selectedId)}/diff`);
    state.diffLoadedFor = state.selectedId;
    state.lastDiff = res;
    renderDiffResult(res);
  }

  // Restore modal flow (two-step: preview then confirm)
  function openRestoreModal() {
    if (!state.selectedDetail || !state.selectedDetail.manifest) return;
    const m = state.selectedDetail.manifest;
    state.restorePreviewReady = false;
    state.lastRestorePreview = null;
    els.restoreDialogSubtitle.textContent = `${m.snapshot_id} (${m.source_path})`;
    els.restoreToInput.value = "";
    els.restoreSafetyCheckbox.checked = true;
    els.restoreMirrorCheckbox.checked = false;
    els.restoreMirrorCheckbox.disabled = m.source_type !== "dir";
    els.restorePreviewBox.hidden = true;
    els.restorePreviewBox.replaceChildren();
    showNotice(els.restoreError, "", "");
    els.restoreConfirmBtn.disabled = true;
    els.restoreDialog.showModal();
  }

  function invalidateRestorePreview() {
    state.restorePreviewReady = false;
    state.lastRestorePreview = null;
    els.restoreConfirmBtn.disabled = true;
  }

  async function runRestore(dryRun) {
    if (!state.selectedId) return;
    showNotice(els.restoreError, "", "");
    els.restorePreviewBtn.disabled = true;
    els.restoreConfirmBtn.disabled = true;

    try {
      const res = await api(`/api/local/snapshots/${encodeURIComponent(state.selectedId)}/restore`, {
        method: "POST",
        body: {
          to: els.restoreToInput.value.trim(),
          dry_run: dryRun,
          mirror: els.restoreMirrorCheckbox.checked,
          no_safety_backup: !els.restoreSafetyCheckbox.checked,
        },
      });

      if (dryRun) {
        state.lastRestorePreview = res;
        renderRestorePreview(res);
        state.restorePreviewReady = true;
        els.restoreConfirmBtn.disabled = false;
      } else {
        els.restoreDialog.close("restored");
        const safety = res.safety_snapshot_id
          ? t("restore.safety_note", { id: res.safety_snapshot_id })
          : "";
        showNotice(
          els.globalNotice,
          t("restore.done", { id: res.snapshot_id, path: res.target_path, safety }),
          "ok"
        );
        await loadOverview();
        await loadSnapshots();
        if (state.activeTab === "diff") {
          await loadDiffForSelected();
        }
      }
    } catch (err) {
      showNotice(els.restoreError, err.message, "error");
    } finally {
      els.restorePreviewBtn.disabled = false;
      if (dryRun && !state.restorePreviewReady) {
        els.restoreConfirmBtn.disabled = true;
      }
    }
  }

  function renderRestorePreview(res) {
    els.restorePreviewBox.replaceChildren();
    els.restorePreviewBox.append(el("strong", "", t("restore.preview_target", { path: res.target_path })));
    const files = res.restored_files || [];
    const symlinks = res.restored_symlinks || [];
    const deleted = res.deleted_files || [];
    els.restorePreviewBox.append(
      el(
        "p",
        "muted",
        t("restore.preview_counts", {
          files: formatNumber(files.length),
          symlinks: formatNumber(symlinks.length),
          deleted: formatNumber(deleted.length),
        })
      )
    );
    if (files.length) {
      const ul = el("ul", "preview-list");
      for (const f of files.slice(0, 30)) ul.append(el("li", "", `+ ${f}`));
      if (files.length > 30) ul.append(el("li", "", t("restore.preview_more", { n: formatNumber(files.length - 30) })));
      els.restorePreviewBox.append(ul);
    }
    if (deleted.length) {
      els.restorePreviewBox.append(el("strong", "", t("restore.preview_delete_heading")));
      const ul = el("ul", "preview-list");
      for (const d of deleted.slice(0, 30)) ul.append(el("li", "", `- ${d}`));
      els.restorePreviewBox.append(ul);
    }
    els.restorePreviewBox.hidden = false;
  }

  // Remotes & Sync
  async function loadRemotes() {
    const data = await api("/api/local/remotes");
    state.remotes = data.remotes || [];
    renderRemotesTable();
  }

  function renderRemotesTable() {
    els.remotesTbody.replaceChildren();
    els.remotesEmpty.hidden = state.remotes.length > 0;
    els.syncPushAllBtn.disabled = state.remotes.length === 0;
    els.syncPullIndexAllBtn.disabled = state.remotes.length === 0;

    for (const r of state.remotes) {
      const tr = document.createElement("tr");

      const tdName = el("td", "row-title", r.name);
      tdName.dataset.label = t("remotes.col_remote");

      const tdType = el("td");
      tdType.dataset.label = t("remotes.col_type");
      tdType.append(el("span", "badge badge-neutral", r.type));

      const tdTarget = el("td", "mono", r.target || "-");
      tdTarget.dataset.label = t("remotes.col_target");

      const tdSec = el("td");
      tdSec.dataset.label = t("remotes.col_security");
      const badges = el("div", "badge-row");
      badges.append(
        el(
          "span",
          `badge ${r.encrypt ? "badge-ok" : "badge-warn"}`,
          r.encrypt ? t("badge.encrypted") : t("badge.unencrypted")
        )
      );
      if (r.trust_private) {
        badges.append(el("span", "badge badge-accent", t("badge.private_trusted")));
      }
      tdSec.append(badges);

      const tdActions = el("td");
      tdActions.dataset.label = t("remotes.col_actions");
      const rowActions = el("div", "row-actions");

      const pushBtn = el("button", "btn btn-primary btn-sm", t("actions.push"));
      pushBtn.type = "button";
      pushBtn.addEventListener("click", () => runSync(r.name, "push", false));

      const pullIdxBtn = el("button", "btn btn-ghost btn-sm", t("actions.pull_index"));
      pullIdxBtn.type = "button";
      pullIdxBtn.addEventListener("click", () => runSync(r.name, "pull", true));

      const pullBtn = el("button", "btn btn-ghost btn-sm", t("actions.pull"));
      pullBtn.type = "button";
      pullBtn.addEventListener("click", () => runSync(r.name, "pull", false));

      rowActions.append(pushBtn, pullIdxBtn, pullBtn);
      tdActions.append(rowActions);

      tr.append(tdName, tdType, tdTarget, tdSec, tdActions);
      els.remotesTbody.append(tr);
    }
  }

  async function runSync(remoteName, direction, pullIndex) {
    const dirLabel = direction === "pull" ? t("sync.dir_pull") : t("sync.dir_push");
    const modeLabel = pullIndex ? t("sync.mode_index") : "";
    showNotice(
      els.syncReportBanner,
      t("sync.running", {
        dir: dirLabel,
        mode: modeLabel,
        target: remoteName || t("remotes.all"),
      }),
      ""
    );
    try {
      const data = await api("/api/local/sync", {
        method: "POST",
        body: {
          remote: remoteName || "",
          direction,
          pull_index: Boolean(pullIndex),
        },
      });
      const reports = data.reports || [];
      const summary = reports
        .map((rep) =>
          t("sync.report_item", {
            remote: rep.remote_name,
            synced: formatNumber((rep.manifests_synced || []).length),
            skipped: formatNumber((rep.manifests_skipped || []).length),
            blobs: formatNumber(rep.blobs_transferred || 0),
            bytes: formatBytes(rep.bytes_transferred || 0),
          })
        )
        .join(" | ");
      showNotice(els.syncReportBanner, summary || t("sync.no_changes"), "ok");
      await loadOverview();
      if (direction === "pull") {
        await loadSnapshots();
      }
    } catch (err) {
      if (err.code === "ERR_SENSITIVE_PLAINTEXT_BLOCKED") {
        showNotice(els.syncReportBanner, t("sync.sensitive_blocked"), "warn");
      } else {
        showNotice(els.syncReportBanner, err.message, "error");
      }
    }
  }

  // Scan & Adopt
  async function runScan() {
    const dir = els.scanDirInput.value.trim();
    if (!dir) return;
    els.scanRunBtn.disabled = true;
    showNotice(els.globalNotice, "", "");

    try {
      const res = await api("/api/local/scan", {
        method: "POST",
        body: { dir },
      });
      state.scanHasRun = true;
      state.scanDir = res.dir || dir;
      state.scanMatches = res.matches || [];
      state.selectedScanPaths.clear();
      els.scanDirInput.value = state.scanDir;
      renderScanResults(state.scanDir);
    } catch (err) {
      showNotice(els.globalNotice, err.message, "error");
    } finally {
      els.scanRunBtn.disabled = false;
    }
  }

  function renderScanResults(dir) {
    els.scanTbody.replaceChildren();
    const selectable = state.scanMatches.filter((m) => !m.is_symlink);
    els.scanSelectAll.checked =
      selectable.length > 0 && selectable.every((m) => state.selectedScanPaths.has(m.path));
    updateAdoptButtonState();

    if (state.scanMatches.length === 0) {
      els.scanResultsWrap.hidden = true;
      els.scanEmptyDetail.textContent = t("scan.empty_under", { dir });
      els.scanEmpty.hidden = false;
      return;
    }

    els.scanEmpty.hidden = true;
    els.scanResultsWrap.hidden = false;
    els.scanCount.textContent = tCount("scan.count", state.scanMatches.length);

    for (const m of state.scanMatches) {
      const tr = document.createElement("tr");

      const tdCheck = el("td", "col-check");
      const cb = document.createElement("input");
      cb.type = "checkbox";
      cb.disabled = Boolean(m.is_symlink);
      cb.checked = state.selectedScanPaths.has(m.path);
      cb.setAttribute("aria-label", t("scan.select_row", { path: m.rel_path || m.path }));
      cb.addEventListener("change", () => {
        if (cb.checked) state.selectedScanPaths.add(m.path);
        else state.selectedScanPaths.delete(m.path);
        updateAdoptButtonState();
      });
      tdCheck.append(cb);

      const tdPath = el("td", "mono", m.rel_path || m.path);
      tdPath.dataset.label = t("scan.col_legacy");

      const tdInferred = el("td", "mono muted", basename(m.inferred_source_path));
      tdInferred.dataset.label = t("scan.col_inferred");

      const tdSize = el("td", "tabular col-num", formatBytes(m.size));
      tdSize.dataset.label = t("table.size");

      const tdFlags = el("td");
      tdFlags.dataset.label = t("scan.col_flags");
      const flags = el("div", "badge-row");
      if (m.sensitive) flags.append(el("span", "badge badge-warn", t("badge.sensitive")));
      if (m.is_symlink) flags.append(el("span", "badge badge-neutral", t("badge.symlink_skipped")));
      if (!m.sensitive && !m.is_symlink) flags.append(el("span", "badge badge-neutral", t("badge.regular")));
      tdFlags.append(flags);

      tr.append(tdCheck, tdPath, tdInferred, tdSize, tdFlags);
      els.scanTbody.append(tr);
    }
  }

  function updateAdoptButtonState() {
    const n = state.selectedScanPaths.size;
    els.adoptPreviewBtn.disabled = n === 0;
    els.adoptPreviewBtn.textContent = n > 0 ? t("actions.preview_adopt_n", { n: formatNumber(n) }) : t("actions.preview_adopt");
  }

  function renderAdoptPreview(res) {
    const items = res.items || [];
    els.adoptPreviewBox.replaceChildren();
    els.adoptPreviewBox.append(
      el("strong", "", t("adopt.preview_heading", { n: formatNumber(items.length) }))
    );
    const ul = el("ul", "preview-list");
    for (const item of items) {
      ul.append(el("li", "", `${item.legacy_path} (${formatBytes(item.size)})`));
    }
    els.adoptPreviewBox.append(ul);
    els.adoptPruneWarning.hidden = !els.adoptPruneCheckbox.checked;
  }

  async function openAdoptPreview() {
    const paths = Array.from(state.selectedScanPaths);
    if (!paths.length) return;
    showNotice(els.adoptError, "", "");
    try {
      const res = await api("/api/local/adopt", {
        method: "POST",
        body: {
          paths,
          reason: els.adoptReasonInput.value.trim() || t("adopt.default_reason"),
          retention_class: els.adoptClassSelect.value,
          prune_source: els.adoptPruneCheckbox.checked,
          dry_run: true,
        },
      });
      state.lastAdoptPreview = res;
      renderAdoptPreview(res);
      els.adoptDialog.showModal();
    } catch (err) {
      showNotice(els.globalNotice, err.message, "error");
    }
  }

  async function confirmAdopt() {
    const paths = Array.from(state.selectedScanPaths);
    if (!paths.length) return;
    els.adoptConfirmBtn.disabled = true;
    showNotice(els.adoptError, "", "");
    try {
      const res = await api("/api/local/adopt", {
        method: "POST",
        body: {
          paths,
          reason: els.adoptReasonInput.value.trim() || t("adopt.default_reason"),
          retention_class: els.adoptClassSelect.value,
          prune_source: els.adoptPruneCheckbox.checked,
          dry_run: false,
        },
      });
      els.adoptDialog.close("adopted");
      const items = res.items || [];
      const prunedCount = items.filter((i) => i.pruned).length;
      showNotice(
        els.globalNotice,
        t("adopt.done", { total: formatNumber(items.length), pruned: formatNumber(prunedCount) }),
        "ok"
      );
      await loadOverview();
      await loadSnapshots();
      await runScan();
    } catch (err) {
      showNotice(els.adoptError, err.message, "error");
    } finally {
      els.adoptConfirmBtn.disabled = false;
    }
  }

  async function copySelectedSnapshotID() {
    if (!state.selectedId) return;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(state.selectedId);
      }
      els.copyIdLabel.textContent = t("actions.copied");
      if (state.copyTimer) window.clearTimeout(state.copyTimer);
      state.copyTimer = window.setTimeout(() => {
        els.copyIdLabel.textContent = t("actions.copy_id");
      }, 1500);
    } catch (_) {
      // Ignore clipboard permission errors on restricted origins.
    }
  }

  function wireEvents() {
    for (const btn of els.navButtons) {
      btn.addEventListener("click", () => switchView(btn.dataset.view));
    }

    for (const btn of els.langButtons) {
      btn.addEventListener("click", () => setLang(btn.dataset.lang, true));
    }

    els.themeToggleBtn.addEventListener("click", toggleTheme);

    if (darkMql && darkMql.addEventListener) {
      darkMql.addEventListener("change", () => {
        if (!getStoredTheme()) {
          applyTheme("");
        }
      });
    }

    window.addEventListener("storage", (e) => {
      if (e.key === THEME_KEY) {
        applyTheme(getStoredTheme());
      } else if (e.key === LANG_KEY) {
        setLang(detectInitialLang(), false);
      }
    });

    // Quick keyboard shortcut: '/' focuses snapshot search when in Snapshots view
    document.addEventListener("keydown", (e) => {
      if (
        e.key !== "/" ||
        e.metaKey ||
        e.ctrlKey ||
        e.altKey ||
        state.view !== "snapshots" ||
        !state.token ||
        els.restoreDialog.open ||
        els.adoptDialog.open
      ) {
        return;
      }
      const tag = (document.activeElement && document.activeElement.tagName || "").toLowerCase();
      if (tag === "input" || tag === "textarea" || tag === "select") return;
      e.preventDefault();
      els.filterQ.focus();
      els.filterQ.select();
    });

    els.copyIdBtn.addEventListener("click", copySelectedSnapshotID);

    els.authForm.addEventListener("submit", async (e) => {
      e.preventDefault();
      const tok = els.authTokenInput.value.trim();
      if (!tok) return;
      state.token = tok;
      try {
        await bootstrapData();
        safeStorageSet(window.sessionStorage, TOKEN_KEY, tok);
        els.authTokenInput.value = "";
        hideAuthGate();
      } catch (err) {
        showNotice(els.authError, err.message, "error");
      }
    });

    els.filterForm.addEventListener("submit", (e) => {
      e.preventDefault();
      loadSnapshots().catch((err) => showNotice(els.globalNotice, err.message, "error"));
    });

    els.filterResetBtn.addEventListener("click", () => {
      els.filterQ.value = "";
      els.filterClass.value = "";
      els.filterActor.value = "";
      els.filterRemote.value = "";
      loadSnapshots().catch((err) => showNotice(els.globalNotice, err.message, "error"));
    });

    els.snapshotsRefreshBtn.addEventListener("click", () => {
      Promise.all([loadOverview(), loadSnapshots()]).catch((err) =>
        showNotice(els.globalNotice, err.message, "error")
      );
    });

    const tabOrder = ["overview", "diff", "files"];
    els.tabs.forEach((btn, idx) => {
      btn.addEventListener("click", () => selectTab(tabOrder[idx]));
      btn.addEventListener("keydown", (e) => {
        let next = -1;
        if (e.key === "ArrowRight") next = (idx + 1) % tabOrder.length;
        else if (e.key === "ArrowLeft") next = (idx - 1 + tabOrder.length) % tabOrder.length;
        else if (e.key === "Home") next = 0;
        else if (e.key === "End") next = tabOrder.length - 1;
        if (next >= 0) {
          e.preventDefault();
          els.tabs[next].focus();
          selectTab(tabOrder[next]);
        }
      });
    });

    els.reloadDiffBtn.addEventListener("click", () => {
      state.diffLoadedFor = "";
      loadDiffForSelected().catch((err) => {
        els.diffSummary.textContent = err.message;
      });
    });

    els.openRestoreBtn.addEventListener("click", openRestoreModal);
    els.restoreToInput.addEventListener("input", invalidateRestorePreview);
    els.restoreMirrorCheckbox.addEventListener("change", invalidateRestorePreview);
    els.restoreSafetyCheckbox.addEventListener("change", invalidateRestorePreview);
    els.restorePreviewBtn.addEventListener("click", () => runRestore(true));
    els.restoreConfirmBtn.addEventListener("click", () => runRestore(false));
    els.restoreCancelBtn.addEventListener("click", () => els.restoreDialog.close("cancel"));
    els.restoreDialog.addEventListener("close", () => {
      els.restoreDialog.returnValue = "";
    });

    els.syncPushAllBtn.addEventListener("click", () => runSync("", "push", false));
    els.syncPullIndexAllBtn.addEventListener("click", () => runSync("", "pull", true));
    els.remotesRefreshBtn.addEventListener("click", () => {
      loadRemotes().catch((err) => showNotice(els.globalNotice, err.message, "error"));
    });

    els.scanForm.addEventListener("submit", (e) => {
      e.preventDefault();
      runScan();
    });

    els.scanSelectAll.addEventListener("change", () => {
      state.selectedScanPaths.clear();
      const boxes = els.scanTbody.querySelectorAll('input[type="checkbox"]:not(:disabled)');
      const selectable = state.scanMatches.filter((m) => !m.is_symlink);
      boxes.forEach((box, idx) => {
        box.checked = els.scanSelectAll.checked;
        if (els.scanSelectAll.checked && selectable[idx]) {
          state.selectedScanPaths.add(selectable[idx].path);
        }
      });
      updateAdoptButtonState();
    });

    els.adoptPreviewBtn.addEventListener("click", openAdoptPreview);
    els.adoptCancelBtn.addEventListener("click", () => els.adoptDialog.close("cancel"));
    els.adoptConfirmBtn.addEventListener("click", confirmAdopt);
    els.adoptDialog.addEventListener("close", () => {
      els.adoptDialog.returnValue = "";
    });
  }

  async function bootstrapData() {
    await loadOverview();
    await loadSnapshots();
  }

  async function init() {
    applyTheme(getStoredTheme());
    state.lang = detectInitialLang();
    applyStaticI18n();
    wireEvents();

    const fromHash = extractTokenFromHash();
    const stored = safeStorageGet(window.sessionStorage, TOKEN_KEY);
    state.token = fromHash || stored;
    if (fromHash) {
      safeStorageSet(window.sessionStorage, TOKEN_KEY, fromHash);
    }

    if (!state.token) {
      showAuthGate("");
      return;
    }

    try {
      await bootstrapData();
      hideAuthGate();
    } catch (err) {
      showAuthGate(err.message);
    }
  }

  init();
})();
