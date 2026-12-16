'use strict';

(function () {
  const TOKEN_KEY = 'bakguard_token';
  const LANG_KEY = 'bakguard_server_ui_lang';
  const THEME_KEY = 'bakguard_server_ui_theme';

  const I18N = {
    en: {
      'app.title': 'BakGuard Vault Console',
      'brand.subtitle': 'Self-Hosted Vault Console',
      'controls.lang_aria': 'Display language',
      'controls.theme_to_dark': 'Switch to dark theme',
      'controls.theme_to_light': 'Switch to light theme',
      'actions.sign_out': 'Sign Out',
      'actions.search': 'Search',
      'actions.reset': 'Reset',
      'actions.refresh': 'Refresh',
      'actions.close': 'Close',
      'actions.copy_id': 'Copy ID',
      'actions.copied': 'Copied',

      'health.checking': 'Checking server...',
      'health.ok': 'Healthy ({mode})',
      'health.unreachable': 'Server unreachable',
      'mode.indexed': 'indexed',
      'mode.opaque-relay': 'opaque-relay',

      'auth.title': 'Sign in to BakGuard Server',
      'auth.desc': 'Enter a Bearer token generated via bakguard server token create. Your token is stored only in sessionStorage for this browser tab.',
      'auth.token_label': 'Bearer Token',
      'auth.sign_in': 'Sign In',
      'auth.required': 'Bearer token is required.',
      'auth.invalid': 'Invalid Bearer token.',
      'auth.expired': 'Session token expired or unauthorized.',
      'auth.connect_failed': 'Failed to connect: {msg}',

      'opaque.banner': 'Server is running in opaque-relay mode without a repository decryption key. Encrypted blobs and manifests are relayed safely, while full-text search and manifest inspection are disabled.',

      'stats.aria': 'Storage and deduplication statistics',
      'stats.mode': 'Mode',
      'stats.snapshots': 'Snapshots',
      'stats.total_files': 'Total files',
      'stats.logical_size': 'Logical size',
      'stats.unique_blobs': 'Unique blobs',
      'stats.blob_disk': 'Blob disk',
      'stats.dedup_ratio': 'Dedup ratio',

      'filter.search_label': 'Search',
      'filter.search_placeholder': 'Search path, project, reason, actor, or tag ( / )',
      'filter.host_label': 'Host',
      'filter.host_placeholder': 'host_id',
      'filter.project_label': 'Project',
      'filter.project_placeholder': 'project',
      'filter.class_label': 'Class',
      'filter.all_classes': 'All classes',

      'class.ephemeral': 'Ephemeral',
      'class.working': 'Working',
      'class.milestone': 'Milestone',
      'class.archive': 'Archive',

      'source_type.file': 'File',
      'source_type.dir': 'Directory',
      'source_type.symlink': 'Symlink',

      'origin.human': 'Human',
      'origin.agent': 'Agent',
      'origin.adopted': 'Adopted',

      'snapshots.heading': 'Snapshots',
      'snapshots.count_one': '{n} snapshot',
      'snapshots.count_other': '{n} snapshots',
      'snapshots.empty_title': 'No matching snapshots found',
      'snapshots.empty_desc': 'Adjust your search criteria or push snapshots from a client with bakguard sync.',
      'snapshots.files_one': '{n} file',
      'snapshots.files_other': '{n} files',

      'table.created': 'Created',
      'table.source_reason': 'Source & Reason',
      'table.host_project': 'Host / Project',
      'table.class': 'Class',
      'table.size': 'Size',

      'badge.sensitive': 'Sensitive',

      'detail.aria': 'Snapshot details',
      'detail.heading': 'Snapshot Inspector',
      'detail.sensitive_banner': 'Sensitive snapshot',
      'detail.sensitive_reasons': 'Reasons: {reasons}',
      'detail.created': 'Created',
      'detail.host_id': 'Host ID',
      'detail.hostname_os': 'Hostname / OS',
      'detail.source_path': 'Source path',
      'detail.source_type': 'Source type',
      'detail.project': 'Project',
      'detail.retention_class': 'Retention class',
      'detail.expires_at': 'Expires at',
      'detail.never': 'Never',
      'detail.actor_origin': 'Actor / Origin',
      'detail.reason': 'Reason',
      'detail.total_size': 'Total size',
      'detail.size_files': '{size} ({files})',
      'detail.content_hash': 'Content hash',
      'detail.git_context': 'Git context',
      'detail.git_branch': 'Branch',
      'detail.git_commit': 'Commit',
      'detail.git_dirty': 'Dirty',
      'detail.git_yes': 'Yes',
      'detail.git_no': 'No',
      'detail.git_tracked_ignored': 'Tracked / Ignored',
      'detail.git_tracked': 'tracked',
      'detail.git_untracked': 'untracked',
      'detail.git_ignored': 'ignored',
      'detail.git_not_ignored': 'not ignored',
      'detail.tags': 'Tags',
      'detail.entries': 'Entries',
      'detail.col_path': 'Path',
      'detail.col_size': 'Size',
      'detail.col_mode': 'Mode',
      'detail.col_digest': 'Digest / Target',

      'error.auth_required': 'Authentication required',
      'error.load_detail': 'Failed to load snapshot details: {msg}',
      'error.search_failed': 'Search failed: {msg}',
      'error.reset_failed': 'Failed to reset filters: {msg}',
      'error.refresh_failed': 'Refresh failed: {msg}',
    },
    'zh-CN': {
      'app.title': 'BakGuard 私有备份控制台',
      'brand.subtitle': '自托管备份仓库控制台',
      'controls.lang_aria': '界面语言',
      'controls.theme_to_dark': '切换到深色主题',
      'controls.theme_to_light': '切换到浅色主题',
      'actions.sign_out': '退出登录',
      'actions.search': '搜索',
      'actions.reset': '重置',
      'actions.refresh': '刷新',
      'actions.close': '关闭',
      'actions.copy_id': '复制 ID',
      'actions.copied': '已复制',

      'health.checking': '正在检查服务状态...',
      'health.ok': '服务正常（{mode}）',
      'health.unreachable': '无法连接服务端',
      'mode.indexed': '索引模式',
      'mode.opaque-relay': '密文中继模式',

      'auth.title': '登录 BakGuard 服务端',
      'auth.desc': '输入由 bakguard server token create 生成的 Bearer 令牌。令牌仅暂存在当前标签页的 sessionStorage 中。',
      'auth.token_label': 'Bearer 访问令牌',
      'auth.sign_in': '登录控制台',
      'auth.required': '请输入 Bearer 访问令牌。',
      'auth.invalid': 'Bearer 令牌无效。',
      'auth.expired': '会话令牌已失效或无权限访问。',
      'auth.connect_failed': '连接服务端失败：{msg}',

      'opaque.banner': '服务端当前运行在密文中继（opaque-relay）模式，未配置仓库解密密钥。加密数据块和清单可安全中继存储，但全文检索与清单详情浏览已禁用。',

      'stats.aria': '存储与去重统计',
      'stats.mode': '运行模式',
      'stats.snapshots': '快照总数',
      'stats.total_files': '文件条目',
      'stats.logical_size': '逻辑总量',
      'stats.unique_blobs': '唯一数据块',
      'stats.blob_disk': '磁盘占用',
      'stats.dedup_ratio': '去重倍率',

      'filter.search_label': '搜索',
      'filter.search_placeholder': '搜索路径、项目、原因、操作者或标签（按 / 聚焦）',
      'filter.host_label': '主机标识',
      'filter.host_placeholder': 'host_id',
      'filter.project_label': '项目名称',
      'filter.project_placeholder': 'project',
      'filter.class_label': '保留级别',
      'filter.all_classes': '全部级别',

      'class.ephemeral': '临时',
      'class.working': '工作',
      'class.milestone': '里程碑',
      'class.archive': '归档',

      'source_type.file': '文件',
      'source_type.dir': '目录',
      'source_type.symlink': '符号链接',

      'origin.human': '人工',
      'origin.agent': 'AI 代理',
      'origin.adopted': '收编',

      'snapshots.heading': '跨机快照列表',
      'snapshots.count_one': '共 {n} 条快照',
      'snapshots.count_other': '共 {n} 条快照',
      'snapshots.empty_title': '未找到匹配的快照',
      'snapshots.empty_desc': '请调整筛选条件，或在客户端运行 bakguard sync 推送快照。',
      'snapshots.files_one': '{n} 个文件',
      'snapshots.files_other': '{n} 个文件',

      'table.created': '创建时间',
      'table.source_reason': '来源路径与原因',
      'table.host_project': '主机 / 项目',
      'table.class': '级别',
      'table.size': '大小',

      'badge.sensitive': '含敏感内容',

      'detail.aria': '快照详情',
      'detail.heading': '快照详情检查器',
      'detail.sensitive_banner': '含敏感内容快照',
      'detail.sensitive_reasons': '命中原因：{reasons}',
      'detail.created': '创建时间',
      'detail.host_id': '主机标识',
      'detail.hostname_os': '主机名 / 系统',
      'detail.source_path': '原始路径',
      'detail.source_type': '来源类型',
      'detail.project': '所属项目',
      'detail.retention_class': '保留级别',
      'detail.expires_at': '过期时间',
      'detail.never': '永不过期',
      'detail.actor_origin': '操作者 / 来源',
      'detail.reason': '备份原因',
      'detail.total_size': '总大小',
      'detail.size_files': '{size}（{files}）',
      'detail.content_hash': '内容摘要',
      'detail.git_context': 'Git 上下文',
      'detail.git_branch': '分支',
      'detail.git_commit': '提交',
      'detail.git_dirty': '未提交修改',
      'detail.git_yes': '有',
      'detail.git_no': '无',
      'detail.git_tracked_ignored': '跟踪 / 忽略状态',
      'detail.git_tracked': '已跟踪',
      'detail.git_untracked': '未跟踪',
      'detail.git_ignored': '已忽略',
      'detail.git_not_ignored': '未忽略',
      'detail.tags': '标签',
      'detail.entries': '文件条目',
      'detail.col_path': '路径',
      'detail.col_size': '大小',
      'detail.col_mode': '权限',
      'detail.col_digest': '摘要 / 链接目标',

      'error.auth_required': '需要先完成身份验证',
      'error.load_detail': '加载快照详情失败：{msg}',
      'error.search_failed': '检索失败：{msg}',
      'error.reset_failed': '重置筛选条件失败：{msg}',
      'error.refresh_failed': '刷新失败：{msg}',
    },
  };

  const authSection = document.getElementById('auth-section');
  const dashboardSection = document.getElementById('dashboard-section');
  const loginForm = document.getElementById('login-form');
  const tokenInput = document.getElementById('token-input');
  const authError = document.getElementById('auth-error');
  const signOutBtn = document.getElementById('sign-out-btn');
  const healthPill = document.getElementById('health-pill');
  const langButtons = Array.from(document.querySelectorAll('.seg-btn[data-lang]'));
  const themeToggleBtn = document.getElementById('theme-toggle-btn');
  const themeIconSun = document.getElementById('theme-icon-sun');
  const themeIconMoon = document.getElementById('theme-icon-moon');
  const opaqueBanner = document.getElementById('opaque-banner');
  const apiError = document.getElementById('api-error');
  const statsGrid = document.getElementById('stats-grid');
  const classPills = document.getElementById('class-pills');
  const searchPanel = document.getElementById('search-panel');
  const searchForm = document.getElementById('search-form');
  const filterQ = document.getElementById('filter-q');
  const filterHost = document.getElementById('filter-host');
  const filterProject = document.getElementById('filter-project');
  const filterClass = document.getElementById('filter-class');
  const clearFiltersBtn = document.getElementById('clear-filters-btn');
  const refreshBtn = document.getElementById('refresh-btn');
  const workspaceGrid = document.getElementById('workspace-grid');
  const listStatus = document.getElementById('list-status');
  const snapshotsTable = document.getElementById('snapshots-table');
  const snapshotsTbody = document.getElementById('snapshots-tbody');
  const emptyState = document.getElementById('empty-state');
  const detailPanel = document.getElementById('detail-panel');
  const closeDetailBtn = document.getElementById('close-detail-btn');
  const copyDetailIdBtn = document.getElementById('copy-detail-id-btn');
  const copyDetailIdLabel = document.getElementById('copy-detail-id-label');
  const detailId = document.getElementById('detail-id');
  const detailSensitivity = document.getElementById('detail-sensitivity');
  const detailMeta = document.getElementById('detail-meta');
  const detailGitWrap = document.getElementById('detail-git-wrap');
  const detailGit = document.getElementById('detail-git');
  const detailTagsWrap = document.getElementById('detail-tags-wrap');
  const detailTags = document.getElementById('detail-tags');
  const detailEntries = document.getElementById('detail-entries');

  let currentLang = 'en';
  let selectedSnapshotId = '';
  let lastHealth = null;
  let lastHealthError = false;
  let lastStats = null;
  let lastSnapshots = [];
  let lastDetail = null;
  let copyTimer = null;

  function sessionGet(key) {
    try {
      return window.sessionStorage.getItem(key) || '';
    } catch (_) {
      return '';
    }
  }

  function sessionSet(key, value) {
    try {
      if (value) {
        window.sessionStorage.setItem(key, value);
      } else {
        window.sessionStorage.removeItem(key);
      }
    } catch (_) {
      // Ignore storage errors in restricted browser contexts.
    }
  }

  function getToken() {
    return sessionGet(TOKEN_KEY);
  }

  function setToken(token) {
    sessionSet(TOKEN_KEY, token);
  }

  function detectInitialLang() {
    const saved = sessionGet(LANG_KEY);
    if (saved === 'zh-CN' || saved === 'en') {
      return saved;
    }
    const nav = (navigator.language || 'en').toLowerCase();
    return nav.startsWith('zh') ? 'zh-CN' : 'en';
  }

  function t(key, vars) {
    const dict = I18N[currentLang] || I18N.en;
    let out = dict[key] !== undefined ? dict[key] : (I18N.en[key] !== undefined ? I18N.en[key] : key);
    if (vars) {
      const keys = Object.keys(vars);
      for (let i = 0; i < keys.length; i += 1) {
        const k = keys[i];
        out = out.split('{' + k + '}').join(String(vars[k]));
      }
    }
    return out;
  }

  function formatNumber(n) {
    const num = Number(n || 0);
    try {
      return new Intl.NumberFormat(currentLang).format(num);
    } catch (_) {
      return String(num);
    }
  }

  function tCount(baseKey, n, vars) {
    const key = n === 1 ? baseKey + '_one' : baseKey + '_other';
    const merged = Object.assign({ n: formatNumber(n) }, vars || {});
    return t(key, merged);
  }

  function translateMode(mode, indexed) {
    const raw = mode || (indexed ? 'indexed' : 'opaque-relay');
    const key = 'mode.' + raw;
    const translated = t(key);
    return translated === key ? raw : translated;
  }

  function translateClass(cls) {
    const raw = cls || 'working';
    const key = 'class.' + raw;
    const translated = t(key);
    return translated === key ? raw : translated;
  }

  function translateSourceType(st) {
    const raw = st || 'file';
    const key = 'source_type.' + raw;
    const translated = t(key);
    return translated === key ? raw : translated;
  }

  function translateOrigin(origin) {
    if (!origin) return '';
    const key = 'origin.' + origin;
    const translated = t(key);
    return translated === key ? origin : translated;
  }

  // Theme control (two-state toggle with system-default revert)
  const darkMql = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;
  const colorSchemeMeta = document.querySelector('meta[name="color-scheme"]');

  function getStoredTheme() {
    const val = sessionGet(THEME_KEY);
    return val === 'dark' || val === 'light' ? val : '';
  }

  function getEffectiveTheme() {
    const stored = getStoredTheme();
    if (stored) return stored;
    return darkMql && darkMql.matches ? 'dark' : 'light';
  }

  function updateThemeButtonUI() {
    const isDark = getEffectiveTheme() === 'dark';
    themeIconSun.toggleAttribute('hidden', !isDark);
    themeIconMoon.toggleAttribute('hidden', isDark);
    const label = isDark ? t('controls.theme_to_light') : t('controls.theme_to_dark');
    themeToggleBtn.setAttribute('aria-label', label);
    themeToggleBtn.title = label;
  }

  function applyTheme(stored) {
    if (stored === 'dark' || stored === 'light') {
      document.documentElement.dataset.theme = stored;
      if (colorSchemeMeta) colorSchemeMeta.content = stored;
    } else {
      delete document.documentElement.dataset.theme;
      if (colorSchemeMeta) colorSchemeMeta.content = 'light dark';
    }
    updateThemeButtonUI();
  }

  function toggleTheme() {
    const next = getEffectiveTheme() === 'dark' ? 'light' : 'dark';
    const sysDark = darkMql && darkMql.matches;
    const matchesSystem = (next === 'dark') === Boolean(sysDark);
    if (matchesSystem) {
      sessionSet(THEME_KEY, '');
      applyTheme('');
    } else {
      sessionSet(THEME_KEY, next);
      applyTheme(next);
    }
  }

  function applyStaticI18n() {
    document.documentElement.lang = currentLang;
    document.title = t('app.title');

    const textNodes = document.querySelectorAll('[data-i18n]');
    for (let i = 0; i < textNodes.length; i += 1) {
      textNodes[i].textContent = t(textNodes[i].dataset.i18n);
    }
    const phNodes = document.querySelectorAll('[data-i18n-placeholder]');
    for (let i = 0; i < phNodes.length; i += 1) {
      phNodes[i].placeholder = t(phNodes[i].dataset.i18nPlaceholder);
    }
    const ariaNodes = document.querySelectorAll('[data-i18n-aria-label]');
    for (let i = 0; i < ariaNodes.length; i += 1) {
      ariaNodes[i].setAttribute('aria-label', t(ariaNodes[i].dataset.i18nAriaLabel));
    }
    const titleNodes = document.querySelectorAll('[data-i18n-title]');
    for (let i = 0; i < titleNodes.length; i += 1) {
      titleNodes[i].title = t(titleNodes[i].dataset.i18nTitle);
    }
    for (let i = 0; i < langButtons.length; i += 1) {
      langButtons[i].setAttribute('aria-pressed', langButtons[i].dataset.lang === currentLang ? 'true' : 'false');
    }
    updateThemeButtonUI();
  }

  function setLang(lang, persist) {
    currentLang = lang === 'zh-CN' ? 'zh-CN' : 'en';
    if (persist) {
      sessionSet(LANG_KEY, currentLang);
    }
    applyStaticI18n();
    renderHealthState();
    if (lastStats) {
      renderStats(lastStats);
    }
    if (!dashboardSection.hidden) {
      renderSnapshotRows(lastSnapshots);
    }
    if (lastDetail && !detailPanel.hidden) {
      renderSnapshotDetail(lastDetail);
    }
  }

  function clearEl(node) {
    while (node.firstChild) {
      node.removeChild(node.firstChild);
    }
  }

  function makeEl(tag, className, text) {
    const node = document.createElement(tag);
    if (className) {
      node.className = className;
    }
    if (text !== undefined && text !== null) {
      node.textContent = String(text);
    }
    return node;
  }

  function showError(node, message) {
    if (!message) {
      node.textContent = '';
      node.hidden = true;
      return;
    }
    node.textContent = message;
    node.hidden = false;
  }

  function formatBytes(n) {
    const num = Number(n || 0);
    if (!Number.isFinite(num) || num <= 0) {
      return '0 B';
    }
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
    let idx = 0;
    let val = num;
    while (val >= 1024 && idx < units.length - 1) {
      val /= 1024;
      idx += 1;
    }
    return idx === 0 ? val + ' B' : (val >= 100 ? val.toFixed(0) : val.toFixed(1)) + ' ' + units[idx];
  }

  function formatTimestamp(iso) {
    if (!iso) {
      return '-';
    }
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) {
      return String(iso);
    }
    try {
      return new Intl.DateTimeFormat(currentLang, {
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      }).format(d);
    } catch (_) {
      return d.toISOString().replace('T', ' ').replace(/\.\d+Z$/, ' UTC');
    }
  }

  function formatMode(mode) {
    if (typeof mode !== 'number') {
      return '-';
    }
    return '0' + (mode & 0o7777).toString(8).padStart(3, '0');
  }

  function makeClassPill(cls) {
    const map = {
      ephemeral: 'pill-neutral',
      working: 'pill-accent',
      milestone: 'pill-ok',
      archive: 'pill-warn',
    };
    return makeEl('span', 'pill ' + (map[cls] || 'pill-neutral'), translateClass(cls));
  }

  async function apiFetch(path, requireAuth) {
    const headers = { Accept: 'application/json' };
    const token = getToken();
    if (requireAuth) {
      if (!token) {
        throw new Error(t('error.auth_required'));
      }
      headers.Authorization = 'Bearer ' + token;
    }
    const resp = await fetch(path, { method: 'GET', headers: headers });
    const text = await resp.text();
    let data = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch (_) {
        data = null;
      }
    }
    if (!resp.ok) {
      const msg = (data && data.error) ? data.error : ('HTTP ' + resp.status);
      const err = new Error(msg);
      err.status = resp.status;
      throw err;
    }
    return data;
  }

  function renderHealthState() {
    if (lastHealthError) {
      healthPill.textContent = t('health.unreachable');
      healthPill.className = 'pill pill-danger';
      return;
    }
    if (!lastHealth) {
      healthPill.textContent = t('health.checking');
      healthPill.className = 'pill pill-neutral';
      return;
    }
    const modeLabel = translateMode(lastHealth.mode, lastHealth.indexed);
    healthPill.textContent = t('health.ok', { mode: modeLabel });
    healthPill.className = lastHealth.indexed ? 'pill pill-ok' : 'pill pill-warn';
  }

  async function refreshHealth() {
    try {
      lastHealth = await apiFetch('/api/v1/health', false);
      lastHealthError = false;
    } catch (_) {
      lastHealth = null;
      lastHealthError = true;
    }
    renderHealthState();
  }

  function renderStats(stats) {
    lastStats = stats;
    clearEl(statsGrid);
    clearEl(classPills);

    const items = [
      [t('stats.mode'), translateMode(stats.mode, stats.indexed)],
      [t('stats.snapshots'), formatNumber(stats.snapshot_count || 0)],
      [t('stats.total_files'), formatNumber(stats.total_file_count || 0)],
      [t('stats.logical_size'), formatBytes(stats.total_logical_size)],
      [t('stats.unique_blobs'), formatNumber(stats.unique_blob_count || 0)],
      [t('stats.blob_disk'), formatBytes(stats.blob_disk_size)],
      [t('stats.dedup_ratio'), stats.dedup_ratio ? Number(stats.dedup_ratio).toFixed(2) + 'x' : '-'],
    ];

    for (let i = 0; i < items.length; i += 1) {
      const row = makeEl('div', 'stat-item');
      row.appendChild(makeEl('span', 'stat-label', items[i][0]));
      row.appendChild(makeEl('span', 'stat-value', items[i][1]));
      statsGrid.appendChild(row);
    }

    if (stats.by_class && Object.keys(stats.by_class).length > 0) {
      const keys = Object.keys(stats.by_class).sort();
      for (let i = 0; i < keys.length; i += 1) {
        const cls = keys[i];
        const count = stats.by_class[cls];
        classPills.appendChild(
          makeEl('span', 'pill pill-neutral tabular', translateClass(cls) + ': ' + formatNumber(count))
        );
      }
      classPills.hidden = false;
    } else {
      classPills.hidden = true;
    }

    opaqueBanner.hidden = Boolean(stats.indexed);
    searchPanel.hidden = !stats.indexed;
    workspaceGrid.hidden = !stats.indexed;
  }

  function renderSnapshotRows(snapshots) {
    const items = Array.isArray(snapshots) ? snapshots : [];
    lastSnapshots = items;
    clearEl(snapshotsTbody);
    listStatus.textContent = tCount('snapshots.count', items.length);

    if (items.length === 0) {
      snapshotsTable.hidden = true;
      emptyState.hidden = false;
      return;
    }

    snapshotsTable.hidden = false;
    emptyState.hidden = true;

    for (let i = 0; i < items.length; i += 1) {
      const s = items[i];
      const tr = makeEl('tr', 'snapshot-row');
      if (s.snapshot_id === selectedSnapshotId) {
        tr.classList.add('is-selected');
      }
      tr.dataset.snapshotId = s.snapshot_id;

      const tdTime = makeEl('td');
      tdTime.dataset.label = t('table.created');
      tdTime.appendChild(makeEl('div', 'cell-primary tabular', formatTimestamp(s.created_at)));
      const shortID = s.snapshot_id && s.snapshot_id.length > 14 ? s.snapshot_id.slice(0, 14) + '…' : (s.snapshot_id || '-');
      const idEl = makeEl('div', 'cell-secondary mono tabular', shortID);
      if (s.snapshot_id) idEl.title = s.snapshot_id;
      tdTime.appendChild(idEl);
      tr.appendChild(tdTime);

      const tdSource = makeEl('td');
      tdSource.dataset.label = t('table.source_reason');
      tdSource.appendChild(makeEl('div', 'cell-primary mono', s.source_path || '-'));
      if (s.reason) {
        tdSource.appendChild(makeEl('div', 'cell-secondary', s.reason));
      }
      if (Array.isArray(s.tags) && s.tags.length > 0) {
        const badges = makeEl('div', 'badge-row');
        for (let j = 0; j < s.tags.length; j += 1) {
          badges.appendChild(makeEl('span', 'pill pill-neutral', '#' + s.tags[j]));
        }
        tdSource.appendChild(badges);
      }
      tr.appendChild(tdSource);

      const tdHost = makeEl('td');
      tdHost.dataset.label = t('table.host_project');
      tdHost.appendChild(makeEl('div', 'cell-primary mono', s.host_id || '-'));
      if (s.project_name) {
        tdHost.appendChild(makeEl('div', 'cell-secondary', s.project_name));
      }
      tr.appendChild(tdHost);

      const tdClass = makeEl('td');
      tdClass.dataset.label = t('table.class');
      const badges = makeEl('div', 'badge-row');
      badges.appendChild(makeClassPill(s.retention_class));
      if (s.sensitive) {
        badges.appendChild(makeEl('span', 'pill pill-danger', t('badge.sensitive')));
      }
      tdClass.appendChild(badges);
      tr.appendChild(tdClass);

      const tdSize = makeEl('td', 'col-num');
      tdSize.dataset.label = t('table.size');
      tdSize.appendChild(makeEl('div', 'cell-primary tabular', formatBytes(s.total_size)));
      tdSize.appendChild(makeEl('div', 'cell-secondary tabular', tCount('snapshots.files', s.file_count || 0)));
      tr.appendChild(tdSize);

      tr.tabIndex = 0;
      tr.addEventListener('click', function () {
        loadSnapshotDetail(s.snapshot_id);
      });
      tr.addEventListener('keydown', function (ev) {
        if (ev.key === 'Enter' || ev.key === ' ') {
          ev.preventDefault();
          loadSnapshotDetail(s.snapshot_id);
        }
      });
      snapshotsTbody.appendChild(tr);
    }
  }

  function addMetaItem(container, label, value, mono) {
    const item = makeEl('div', 'meta-item');
    item.appendChild(makeEl('dt', '', label));
    item.appendChild(makeEl('dd', mono ? 'mono' : '', value || '-'));
    container.appendChild(item);
  }

  function renderSnapshotDetail(m) {
    lastDetail = m;
    selectedSnapshotId = m.snapshot_id || '';
    detailId.textContent = m.snapshot_id || '';
    copyDetailIdLabel.textContent = t('actions.copy_id');

    clearEl(detailSensitivity);
    if (m.sensitive) {
      detailSensitivity.hidden = false;
      detailSensitivity.appendChild(makeEl('span', 'pill pill-danger', t('detail.sensitive_banner')));
      if (Array.isArray(m.sensitivity_reasons) && m.sensitivity_reasons.length > 0) {
        detailSensitivity.appendChild(
          makeEl('p', 'cell-secondary', t('detail.sensitive_reasons', { reasons: m.sensitivity_reasons.join(', ') }))
        );
      }
    } else {
      detailSensitivity.hidden = true;
    }

    clearEl(detailMeta);
    addMetaItem(detailMeta, t('detail.created'), formatTimestamp(m.created_at), false);
    addMetaItem(detailMeta, t('detail.host_id'), m.host_id, true);
    addMetaItem(detailMeta, t('detail.hostname_os'), [m.hostname, m.os].filter(Boolean).join(' / '), false);
    addMetaItem(detailMeta, t('detail.source_path'), m.source_path, true);
    addMetaItem(detailMeta, t('detail.source_type'), translateSourceType(m.source_type), false);
    addMetaItem(detailMeta, t('detail.project'), m.project_name || m.project_root, false);
    addMetaItem(detailMeta, t('detail.retention_class'), translateClass(m.retention_class), false);
    addMetaItem(detailMeta, t('detail.expires_at'), m.expires_at ? formatTimestamp(m.expires_at) : t('detail.never'), false);
    const actorParts = [m.actor, translateOrigin(m.origin)].filter(Boolean);
    addMetaItem(detailMeta, t('detail.actor_origin'), actorParts.join(' / '), false);
    addMetaItem(detailMeta, t('detail.reason'), m.reason, false);
    addMetaItem(
      detailMeta,
      t('detail.total_size'),
      t('detail.size_files', {
        size: formatBytes(m.total_size),
        files: tCount('snapshots.files', m.file_count || 0),
      }),
      false
    );
    addMetaItem(detailMeta, t('detail.content_hash'), m.content_hash, true);

    clearEl(detailGit);
    if (m.git && m.git.is_repo) {
      detailGitWrap.hidden = false;
      addMetaItem(detailGit, t('detail.git_branch'), m.git.branch, true);
      addMetaItem(detailGit, t('detail.git_commit'), m.git.commit, true);
      addMetaItem(detailGit, t('detail.git_dirty'), m.git.dirty ? t('detail.git_yes') : t('detail.git_no'), false);
      addMetaItem(
        detailGit,
        t('detail.git_tracked_ignored'),
        (m.git.file_tracked ? t('detail.git_tracked') : t('detail.git_untracked')) +
          ' / ' +
          (m.git.file_ignored ? t('detail.git_ignored') : t('detail.git_not_ignored')),
        false
      );
    } else {
      detailGitWrap.hidden = true;
    }

    clearEl(detailTags);
    if (Array.isArray(m.tags) && m.tags.length > 0) {
      detailTagsWrap.hidden = false;
      for (let i = 0; i < m.tags.length; i += 1) {
        detailTags.appendChild(makeEl('span', 'pill pill-neutral', m.tags[i]));
      }
    } else {
      detailTagsWrap.hidden = true;
    }

    clearEl(detailEntries);
    const entries = Array.isArray(m.entries) ? m.entries : [];
    for (let i = 0; i < entries.length; i += 1) {
      const e = entries[i];
      const tr = makeEl('tr');

      const tdPath = makeEl('td', 'mono');
      tdPath.appendChild(makeEl('div', '', e.rel_path || '-'));
      if (e.sensitive) {
        tdPath.appendChild(makeEl('span', 'pill pill-danger', t('badge.sensitive')));
      }
      tr.appendChild(tdPath);

      tr.appendChild(makeEl('td', 'col-num tabular', formatBytes(e.size)));
      tr.appendChild(makeEl('td', 'mono tabular', formatMode(e.mode)));

      const digestText = e.is_symlink
        ? '-> ' + (e.symlink_target || '')
        : (e.sha256 ? e.sha256.slice(0, 16) + '...' : '-');
      const tdDigest = makeEl('td', 'mono', digestText);
      if (e.sha256) {
        tdDigest.title = e.sha256;
      }
      tr.appendChild(tdDigest);
      detailEntries.appendChild(tr);
    }

    detailPanel.hidden = false;
    workspaceGrid.classList.add('has-detail');
    const rows = snapshotsTbody.querySelectorAll('.snapshot-row');
    for (let i = 0; i < rows.length; i += 1) {
      rows[i].classList.toggle('is-selected', rows[i].dataset.snapshotId === selectedSnapshotId);
    }
  }

  function closeDetail() {
    selectedSnapshotId = '';
    lastDetail = null;
    detailPanel.hidden = true;
    workspaceGrid.classList.remove('has-detail');
    const rows = snapshotsTbody.querySelectorAll('.snapshot-row');
    for (let i = 0; i < rows.length; i += 1) {
      rows[i].classList.remove('is-selected');
    }
  }

  async function loadSnapshotDetail(id) {
    if (!id) {
      return;
    }
    showError(apiError, '');
    try {
      const m = await apiFetch('/api/v1/snapshots/' + encodeURIComponent(id), true);
      renderSnapshotDetail(m);
    } catch (err) {
      if (err.status === 401) {
        handleUnauthorized(t('auth.expired'));
        return;
      }
      showError(apiError, t('error.load_detail', { msg: err.message }));
    }
  }

  async function loadSnapshots() {
    const params = new URLSearchParams();
    if (filterQ.value.trim()) {
      params.set('q', filterQ.value.trim());
    }
    if (filterHost.value.trim()) {
      params.set('host', filterHost.value.trim());
    }
    if (filterProject.value.trim()) {
      params.set('project', filterProject.value.trim());
    }
    if (filterClass.value) {
      params.set('class', filterClass.value);
    }
    params.set('limit', '100');

    const queryStr = params.toString();
    const url = '/api/v1/snapshots' + (queryStr ? '?' + queryStr : '');
    const data = await apiFetch(url, true);
    renderSnapshotRows(data ? data.snapshots : []);
  }

  async function loadDashboard() {
    showError(apiError, '');
    const stats = await apiFetch('/api/v1/stats', true);
    renderStats(stats);
    if (stats.indexed) {
      await loadSnapshots();
    } else {
      closeDetail();
      renderSnapshotRows([]);
    }
  }

  function showSignedOut(message) {
    authSection.hidden = false;
    dashboardSection.hidden = true;
    signOutBtn.hidden = true;
    lastStats = null;
    lastSnapshots = [];
    closeDetail();
    clearEl(statsGrid);
    clearEl(classPills);
    clearEl(snapshotsTbody);
    showError(apiError, '');
    showError(authError, message || '');
  }

  function handleUnauthorized(message) {
    setToken('');
    tokenInput.value = '';
    showSignedOut(message || t('auth.invalid'));
  }

  async function signInWithToken(rawToken) {
    const tok = rawToken.trim();
    if (!tok) {
      showError(authError, t('auth.required'));
      return;
    }
    setToken(tok);
    showError(authError, '');
    try {
      await loadDashboard();
      tokenInput.value = '';
      authSection.hidden = true;
      dashboardSection.hidden = false;
      signOutBtn.hidden = false;
    } catch (err) {
      if (err.status === 401) {
        handleUnauthorized(t('auth.invalid'));
        return;
      }
      setToken('');
      showError(authError, t('auth.connect_failed', { msg: err.message }));
    }
  }

  async function copySelectedDetailID() {
    if (!selectedSnapshotId) return;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(selectedSnapshotId);
      }
      copyDetailIdLabel.textContent = t('actions.copied');
      if (copyTimer) window.clearTimeout(copyTimer);
      copyTimer = window.setTimeout(function () {
        copyDetailIdLabel.textContent = t('actions.copy_id');
      }, 1500);
    } catch (_) {
      // Ignore clipboard permission errors on restricted origins.
    }
  }

  for (let i = 0; i < langButtons.length; i += 1) {
    langButtons[i].addEventListener('click', function () {
      setLang(this.dataset.lang, true);
    });
  }

  themeToggleBtn.addEventListener('click', toggleTheme);

  if (darkMql && darkMql.addEventListener) {
    darkMql.addEventListener('change', function () {
      if (!getStoredTheme()) {
        applyTheme('');
      }
    });
  }

  document.addEventListener('keydown', function (ev) {
    if (ev.key !== '/' || ev.metaKey || ev.ctrlKey || ev.altKey || dashboardSection.hidden || searchPanel.hidden) {
      return;
    }
    const tag = ((document.activeElement && document.activeElement.tagName) || '').toLowerCase();
    if (tag === 'input' || tag === 'textarea' || tag === 'select') {
      return;
    }
    ev.preventDefault();
    filterQ.focus();
    filterQ.select();
  });

  copyDetailIdBtn.addEventListener('click', copySelectedDetailID);

  loginForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    signInWithToken(tokenInput.value);
  });

  signOutBtn.addEventListener('click', function () {
    setToken('');
    tokenInput.value = '';
    showSignedOut('');
  });

  searchForm.addEventListener('submit', async function (ev) {
    ev.preventDefault();
    showError(apiError, '');
    try {
      await loadSnapshots();
    } catch (err) {
      if (err.status === 401) {
        handleUnauthorized(t('auth.expired'));
        return;
      }
      showError(apiError, t('error.search_failed', { msg: err.message }));
    }
  });

  clearFiltersBtn.addEventListener('click', async function () {
    filterQ.value = '';
    filterHost.value = '';
    filterProject.value = '';
    filterClass.value = '';
    showError(apiError, '');
    try {
      await loadSnapshots();
    } catch (err) {
      if (err.status === 401) {
        handleUnauthorized(t('auth.expired'));
        return;
      }
      showError(apiError, t('error.reset_failed', { msg: err.message }));
    }
  });

  refreshBtn.addEventListener('click', async function () {
    await refreshHealth();
    try {
      await loadDashboard();
    } catch (err) {
      if (err.status === 401) {
        handleUnauthorized(t('auth.expired'));
        return;
      }
      showError(apiError, t('error.refresh_failed', { msg: err.message }));
    }
  });

  closeDetailBtn.addEventListener('click', closeDetail);

  applyTheme(getStoredTheme());
  currentLang = detectInitialLang();
  applyStaticI18n();
  refreshHealth();
  const existingToken = getToken();
  if (existingToken) {
    signInWithToken(existingToken);
  }
})();
