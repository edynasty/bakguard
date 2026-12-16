'use strict';

(function () {
  const TOKEN_KEY = 'bakguard_token';

  const authSection = document.getElementById('auth-section');
  const dashboardSection = document.getElementById('dashboard-section');
  const loginForm = document.getElementById('login-form');
  const tokenInput = document.getElementById('token-input');
  const authError = document.getElementById('auth-error');
  const signOutBtn = document.getElementById('sign-out-btn');
  const healthPill = document.getElementById('health-pill');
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
  const detailId = document.getElementById('detail-id');
  const detailSensitivity = document.getElementById('detail-sensitivity');
  const detailMeta = document.getElementById('detail-meta');
  const detailGitWrap = document.getElementById('detail-git-wrap');
  const detailGit = document.getElementById('detail-git');
  const detailTagsWrap = document.getElementById('detail-tags-wrap');
  const detailTags = document.getElementById('detail-tags');
  const detailEntries = document.getElementById('detail-entries');

  let selectedSnapshotId = '';

  function getToken() {
    try {
      return window.sessionStorage.getItem(TOKEN_KEY) || '';
    } catch (_) {
      return '';
    }
  }

  function setToken(token) {
    try {
      if (token) {
        window.sessionStorage.setItem(TOKEN_KEY, token);
      } else {
        window.sessionStorage.removeItem(TOKEN_KEY);
      }
    } catch (_) {
      // Ignore storage errors in restricted browser contexts.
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
    return idx === 0 ? val + ' B' : val.toFixed(2) + ' ' + units[idx];
  }

  function formatTimestamp(iso) {
    if (!iso) {
      return '-';
    }
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) {
      return String(iso);
    }
    return d.toISOString().replace('T', ' ').replace(/\.\d+Z$/, ' UTC');
  }

  function formatMode(mode) {
    if (typeof mode !== 'number') {
      return '-';
    }
    return '0' + (mode & 0o7777).toString(8).padStart(3, '0');
  }

  async function apiFetch(path, requireAuth) {
    const headers = { Accept: 'application/json' };
    const token = getToken();
    if (requireAuth) {
      if (!token) {
        throw new Error('Authentication required');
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

  async function refreshHealth() {
    try {
      const health = await apiFetch('/api/v1/health', false);
      const modeLabel = health.mode || (health.indexed ? 'indexed' : 'opaque-relay');
      healthPill.textContent = 'Health: ' + (health.status || 'ok') + ' (' + modeLabel + ')';
      healthPill.className = health.indexed ? 'pill pill-ok' : 'pill pill-warn';
    } catch (err) {
      healthPill.textContent = 'Server unreachable';
      healthPill.className = 'pill pill-danger';
    }
  }

  function renderStats(stats) {
    clearEl(statsGrid);
    clearEl(classPills);

    const cards = [
      ['Mode', stats.mode || (stats.indexed ? 'indexed' : 'opaque-relay')],
      ['Snapshots', String(stats.snapshot_count || 0)],
      ['Total Files', String(stats.total_file_count || 0)],
      ['Logical Size', formatBytes(stats.total_logical_size)],
      ['Unique Blobs', String(stats.unique_blob_count || 0)],
      ['Blob Disk Size', formatBytes(stats.blob_disk_size)],
      ['Dedup Ratio', stats.dedup_ratio ? Number(stats.dedup_ratio).toFixed(2) + 'x' : '-']
    ];

    for (let i = 0; i < cards.length; i += 1) {
      const card = makeEl('div', 'stat-card');
      card.appendChild(makeEl('p', 'stat-label', cards[i][0]));
      card.appendChild(makeEl('p', 'stat-value', cards[i][1]));
      statsGrid.appendChild(card);
    }

    if (stats.by_class) {
      const keys = Object.keys(stats.by_class).sort();
      for (let i = 0; i < keys.length; i += 1) {
        const cls = keys[i];
        const count = stats.by_class[cls];
        classPills.appendChild(makeEl('span', 'pill pill-neutral', cls + ': ' + count));
      }
    }

    opaqueBanner.hidden = Boolean(stats.indexed);
    searchPanel.hidden = !stats.indexed;
    workspaceGrid.hidden = !stats.indexed;
  }

  function renderSnapshotRows(snapshots) {
    clearEl(snapshotsTbody);
    const items = Array.isArray(snapshots) ? snapshots : [];
    listStatus.textContent = items.length + (items.length === 1 ? ' snapshot' : ' snapshots');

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
      tdTime.appendChild(makeEl('div', 'cell-primary', formatTimestamp(s.created_at)));
      tdTime.appendChild(makeEl('div', 'cell-secondary mono', s.snapshot_id));
      tr.appendChild(tdTime);

      const tdSource = makeEl('td');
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
      tdHost.appendChild(makeEl('div', 'cell-primary mono', s.host_id || '-'));
      if (s.project_name) {
        tdHost.appendChild(makeEl('div', 'cell-secondary', s.project_name));
      }
      tr.appendChild(tdHost);

      const tdClass = makeEl('td');
      const badges = makeEl('div', 'badge-row');
      badges.appendChild(makeEl('span', 'pill pill-accent', s.retention_class || 'working'));
      if (s.sensitive) {
        badges.appendChild(makeEl('span', 'pill pill-danger', 'sensitive'));
      }
      tdClass.appendChild(badges);
      tr.appendChild(tdClass);

      const tdSize = makeEl('td');
      tdSize.appendChild(makeEl('div', 'cell-primary', formatBytes(s.total_size)));
      tdSize.appendChild(makeEl('div', 'cell-secondary', (s.file_count || 0) + ' files'));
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
    selectedSnapshotId = m.snapshot_id || '';
    detailId.textContent = m.snapshot_id || '';

    clearEl(detailSensitivity);
    if (m.sensitive) {
      detailSensitivity.hidden = false;
      detailSensitivity.appendChild(makeEl('span', 'pill pill-danger', 'Sensitive Snapshot'));
      if (Array.isArray(m.sensitivity_reasons) && m.sensitivity_reasons.length > 0) {
        detailSensitivity.appendChild(
          makeEl('p', 'cell-secondary', 'Reasons: ' + m.sensitivity_reasons.join(', '))
        );
      }
    } else {
      detailSensitivity.hidden = true;
    }

    clearEl(detailMeta);
    addMetaItem(detailMeta, 'Created', formatTimestamp(m.created_at), false);
    addMetaItem(detailMeta, 'Host ID', m.host_id, true);
    addMetaItem(detailMeta, 'Hostname / OS', [m.hostname, m.os].filter(Boolean).join(' / '), false);
    addMetaItem(detailMeta, 'Source Path', m.source_path, true);
    addMetaItem(detailMeta, 'Source Type', m.source_type, false);
    addMetaItem(detailMeta, 'Project', m.project_name || m.project_root, false);
    addMetaItem(detailMeta, 'Retention Class', m.retention_class, false);
    addMetaItem(detailMeta, 'Expires At', m.expires_at ? formatTimestamp(m.expires_at) : 'never', false);
    addMetaItem(detailMeta, 'Actor / Origin', [m.actor, m.origin].filter(Boolean).join(' / '), false);
    addMetaItem(detailMeta, 'Reason', m.reason, false);
    addMetaItem(detailMeta, 'Total Size', formatBytes(m.total_size) + ' (' + (m.file_count || 0) + ' files)', false);
    addMetaItem(detailMeta, 'Content Hash', m.content_hash, true);

    clearEl(detailGit);
    if (m.git && m.git.is_repo) {
      detailGitWrap.hidden = false;
      addMetaItem(detailGit, 'Branch', m.git.branch, true);
      addMetaItem(detailGit, 'Commit', m.git.commit, true);
      addMetaItem(detailGit, 'Dirty', m.git.dirty ? 'yes' : 'no', false);
      addMetaItem(detailGit, 'Tracked / Ignored', (m.git.file_tracked ? 'tracked' : 'untracked') + ' / ' + (m.git.file_ignored ? 'ignored' : 'not ignored'), false);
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
        tdPath.appendChild(makeEl('span', 'pill pill-danger', 'sensitive'));
      }
      tr.appendChild(tdPath);

      tr.appendChild(makeEl('td', '', formatBytes(e.size)));
      tr.appendChild(makeEl('td', 'mono', formatMode(e.mode)));

      const digestText = e.is_symlink ? ('-> ' + (e.symlink_target || '')) : (e.sha256 ? e.sha256.slice(0, 16) + '...' : '-');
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
        handleUnauthorized('Session token expired or unauthorized.');
        return;
      }
      showError(apiError, 'Failed to load snapshot details: ' + err.message);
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
    showSignedOut(message || 'Invalid or unauthorized Bearer token.');
  }

  async function signInWithToken(rawToken) {
    const tok = rawToken.trim();
    if (!tok) {
      showError(authError, 'Bearer token is required.');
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
        handleUnauthorized('Invalid Bearer token.');
        return;
      }
      setToken('');
      showError(authError, 'Failed to connect: ' + err.message);
    }
  }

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
        handleUnauthorized('Session token expired or unauthorized.');
        return;
      }
      showError(apiError, 'Search failed: ' + err.message);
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
        handleUnauthorized('Session token expired or unauthorized.');
        return;
      }
      showError(apiError, 'Failed to reset filters: ' + err.message);
    }
  });

  refreshBtn.addEventListener('click', async function () {
    await refreshHealth();
    try {
      await loadDashboard();
    } catch (err) {
      if (err.status === 401) {
        handleUnauthorized('Session token expired or unauthorized.');
        return;
      }
      showError(apiError, 'Refresh failed: ' + err.message);
    }
  });

  closeDetailBtn.addEventListener('click', closeDetail);

  refreshHealth();
  const existingToken = getToken();
  if (existingToken) {
    signInWithToken(existingToken);
  }
})();
