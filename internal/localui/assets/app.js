(() => {
  "use strict";

  const TOKEN_KEY = "bakguard_local_ui_token";

  const state = {
    token: "",
    view: "snapshots",
    overview: null,
    snapshots: [],
    selectedId: "",
    selectedDetail: null,
    activeTab: "overview",
    diffLoadedFor: "",
    remotes: [],
    scanMatches: [],
    selectedScanPaths: new Set(),
    restorePreviewReady: false,
  };

  const els = {
    vaultMeta: document.getElementById("vault-meta"),
    vaultStatsInline: document.getElementById("vault-stats-inline"),
    encBadge: document.getElementById("enc-badge"),
    navButtons: Array.from(document.querySelectorAll(".nav-link")),
    authGate: document.getElementById("auth-gate"),
    authForm: document.getElementById("auth-form"),
    authTokenInput: document.getElementById("auth-token-input"),
    authError: document.getElementById("auth-error"),
    globalNotice: document.getElementById("global-notice"),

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
    return d.toLocaleString(undefined, {
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
    });
  }

  function basename(p) {
    if (!p) return "(unknown)";
    const parts = p.split(/[\\/]/).filter(Boolean);
    return parts.length ? parts[parts.length - 1] : p;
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
      } catch {
        data = { error: text };
      }
    }
    if (!res.ok) {
      if (res.status === 401) {
        sessionStorage.removeItem(TOKEN_KEY);
        state.token = "";
        showAuthGate("Session token expired or rejected. Paste the token printed by bakguard ui.");
      }
      const err = new Error(data.error || `Request failed (${res.status})`);
      err.status = res.status;
      err.code = data.code || "";
      throw err;
    }
    return data;
  }

  function showAuthGate(errorMessage) {
    els.authGate.hidden = false;
    els.viewSnapshots.hidden = true;
    els.viewRemotes.hidden = true;
    els.viewScan.hidden = true;
    showNotice(els.authError, errorMessage || "", errorMessage ? "error" : "");
    els.authTokenInput.focus();
  }

  function hideAuthGate() {
    els.authGate.hidden = true;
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

  async function loadOverview() {
    const ov = await api("/api/local/overview");
    state.overview = ov;
    els.vaultMeta.textContent = ov.host_id || "local";
    const st = ov.stats || {};
    const savedRatio =
      st.total_logical_size > 0
        ? Math.max(0, Math.round((1 - st.unique_blob_size / st.total_logical_size) * 100))
        : 0;
    const snapCount = st.snapshot_count || 0;
    const remCount = ov.remotes_count || 0;
    els.vaultStatsInline.textContent = `${snapCount} ${snapCount === 1 ? "snapshot" : "snapshots"} | ${formatBytes(st.unique_blob_size || 0)} stored (${savedRatio}% dedup) | ${remCount} ${remCount === 1 ? "remote" : "remotes"}`;
    els.encBadge.textContent = ov.encrypted ? "Encrypted vault" : "Local vault";
    els.encBadge.className = ov.encrypted ? "badge badge-ok" : "badge badge-neutral";
    if (!els.scanDirInput.value && ov.default_scan_dir) {
      els.scanDirInput.value = ov.default_scan_dir;
    }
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
    }
  }

  function makeClassBadge(cls) {
    const map = {
      ephemeral: "badge-neutral",
      working: "badge-accent",
      milestone: "badge-ok",
      archive: "badge-warn",
    };
    return el("span", `badge ${map[cls] || "badge-neutral"}`, cls || "working");
  }

  function renderSnapshotsTable() {
    els.snapshotsCount.textContent = `${state.snapshots.length} ${state.snapshots.length === 1 ? "item" : "items"}`;
    els.snapshotsTbody.replaceChildren();
    els.snapshotsEmpty.hidden = state.snapshots.length > 0;

    for (const snap of state.snapshots) {
      const tr = document.createElement("tr");
      tr.className = "snapshot-row";
      tr.tabIndex = 0;
      tr.dataset.id = snap.snapshot_id;
      tr.setAttribute("aria-selected", snap.snapshot_id === state.selectedId ? "true" : "false");

      const tdSource = el("td");
      tdSource.dataset.label = "Source";
      const titleRow = el("div", "row-title", basename(snap.source_path));
      const sub = el("div", "row-sub", snap.reason || snap.source_path);
      tdSource.append(titleRow, sub);
      if (snap.sensitive) {
        const sWrap = el("div", "badge-row");
        sWrap.style.marginTop = "4px";
        sWrap.append(el("span", "badge badge-warn", "Sensitive"));
        tdSource.append(sWrap);
      }

      const tdCreated = el("td", "tabular", formatTime(snap.created_at));
      tdCreated.dataset.label = "Created";

      const tdClass = el("td");
      tdClass.dataset.label = "Class";
      tdClass.append(makeClassBadge(snap.retention_class));

      const tdActor = el("td", "mono", snap.actor || snap.origin || "human");
      tdActor.dataset.label = "Actor";

      const tdSize = el("td", "tabular", formatBytes(snap.total_size));
      tdSize.dataset.label = "Size";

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
    els.inspectorContent.hidden = true;
    els.inspectorEmpty.hidden = false;
  }

  async function selectSnapshot(id) {
    state.selectedId = id;
    state.diffLoadedFor = "";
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

    els.inspBadges.replaceChildren();
    els.inspBadges.append(makeClassBadge(m.retention_class));
    els.inspBadges.append(el("span", "badge badge-neutral", m.source_type || "file"));
    els.inspBadges.append(el("span", "badge badge-neutral", m.origin || "human"));
    if (m.sensitive) {
      els.inspBadges.append(el("span", "badge badge-warn", "Sensitive"));
    }
    if (!detail.has_local_blobs) {
      els.inspBadges.append(el("span", "badge badge-accent", "Remote-only"));
    }

    const rows = [
      ["Snapshot ID", m.snapshot_id, true],
      ["Created", formatTime(m.created_at), false],
      ["Expires", m.expires_at ? formatTime(m.expires_at) : "Never (archive)", false],
      ["Reason", m.reason || "-", false],
      ["Actor", m.actor || "-", true],
      ["Host", m.host_id || "-", true],
      ["Project", m.project_name || m.project_root || "-", false],
      ["Git context", formatGit(m.git), true],
      ["Size", `${formatBytes(m.total_size)} (${m.file_count || 0} ${(m.file_count || 0) === 1 ? "entry" : "entries"})`, false],
      ["Content hash", m.content_hash || "-", true],
      ["Tags", (m.tags && m.tags.length) ? m.tags.join(", ") : "-", false],
      ["Synced remotes", (detail.remotes && detail.remotes.length) ? detail.remotes.join(", ") : "Local only", false],
    ];

    els.inspMeta.replaceChildren();
    for (const [label, value, isMono] of rows) {
      const dt = el("dt", "", label);
      const dd = el("dd", isMono ? "mono" : "", value);
      els.inspMeta.append(dt, dd);
    }

    renderFilesList(m.entries || []);
    els.diffSummary.textContent = "Compare snapshot against current disk contents.";
    els.diffContainer.replaceChildren();
  }

  function formatGit(git) {
    if (!git || !git.is_repo) return "Outside Git";
    const shortSha = git.commit ? git.commit.slice(0, 8) : "unborn";
    const dirty = git.dirty ? "dirty" : "clean";
    return `${git.branch || "HEAD"} @ ${shortSha} (${dirty})`;
  }

  function renderFilesList(entries) {
    els.filesList.replaceChildren();
    if (!entries.length) {
      els.filesList.append(el("p", "muted", "No file entries recorded."));
      return;
    }
    for (const entry of entries) {
      const row = el("div", "file-item");
      const name = el("span", "mono", entry.is_symlink ? `${entry.rel_path} -> ${entry.symlink_target}` : entry.rel_path);
      const right = el("span", "muted tabular", entry.is_symlink ? "symlink" : formatBytes(entry.size));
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

  async function loadDiffForSelected() {
    if (!state.selectedId) return;
    els.diffSummary.textContent = "Computing diff against disk...";
    els.diffContainer.replaceChildren();
    const res = await api(`/api/local/snapshots/${encodeURIComponent(state.selectedId)}/diff`);
    state.diffLoadedFor = state.selectedId;

    if (!res.has_changes) {
      els.diffSummary.textContent = `No differences from ${res.target_path}`;
      els.diffContainer.append(el("div", "notice notice-ok", "Disk contents match this snapshot exactly."));
      return;
    }

    const changed = (res.entries || []).filter((e) => e.status !== "unchanged");
    els.diffSummary.textContent = `${changed.length} changed ${changed.length === 1 ? "entry" : "entries"} against ${res.target_path}`;

    for (const entry of changed) {
      const card = el("div", "diff-file");
      const head = el("div", "diff-file-head");
      head.append(el("span", "mono", entry.rel_path));
      const statusTone =
        entry.status === "missing" || entry.status === "extra" ? "badge-warn" : "badge-accent";
      head.append(el("span", `badge ${statusTone}`, entry.status));
      card.append(head);

      if (entry.unified_diff) {
        const pre = el("pre", "diff-code");
        const lines = entry.unified_diff.replace(/\n$/, "").split("\n");
        for (const line of lines) {
          let cls = "diff-line";
          if (line.startsWith("@@")) cls += " diff-line-hunk";
          else if (line.startsWith("+") && !line.startsWith("+++")) cls += " diff-line-add";
          else if (line.startsWith("-") && !line.startsWith("---")) cls += " diff-line-del";
          pre.append(el("span", cls, line));
        }
        card.append(pre);
      } else {
        const note = el("div", "notice", entry.summary || `Status: ${entry.status}`);
        card.append(note);
      }
      els.diffContainer.append(card);
    }
  }

  // Restore modal flow (two-step: preview then confirm)
  function openRestoreModal() {
    if (!state.selectedDetail || !state.selectedDetail.manifest) return;
    const m = state.selectedDetail.manifest;
    state.restorePreviewReady = false;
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
        renderRestorePreview(res);
        state.restorePreviewReady = true;
        els.restoreConfirmBtn.disabled = false;
      } else {
        els.restoreDialog.close("restored");
        const safetyNote = res.safety_snapshot_id
          ? ` Pre-restore safety snapshot: ${res.safety_snapshot_id}.`
          : "";
        showNotice(
          els.globalNotice,
          `Restored ${res.snapshot_id} to ${res.target_path}.${safetyNote}`,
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
    els.restorePreviewBox.append(el("strong", "", `Target: ${res.target_path}`));
    const files = res.restored_files || [];
    const symlinks = res.restored_symlinks || [];
    const deleted = res.deleted_files || [];
    els.restorePreviewBox.append(
      el(
        "p",
        "muted",
        `Will write ${files.length} file(s), ${symlinks.length} symlink(s), and delete ${deleted.length} extra path(s).`
      )
    );
    if (files.length) {
      const ul = el("ul", "preview-list");
      for (const f of files.slice(0, 30)) ul.append(el("li", "", `+ ${f}`));
      if (files.length > 30) ul.append(el("li", "", `... and ${files.length - 30} more`));
      els.restorePreviewBox.append(ul);
    }
    if (deleted.length) {
      els.restorePreviewBox.append(el("strong", "", "Will delete (mirror mode):"));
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
      tdName.dataset.label = "Remote";

      const tdType = el("td");
      tdType.dataset.label = "Type";
      tdType.append(el("span", "badge badge-neutral", r.type));

      const tdTarget = el("td", "mono", r.target || "-");
      tdTarget.dataset.label = "Target";

      const tdSec = el("td");
      tdSec.dataset.label = "Security";
      const badges = el("div", "badge-row");
      badges.append(
        el(
          "span",
          `badge ${r.encrypt ? "badge-ok" : "badge-warn"}`,
          r.encrypt ? "E2E encrypted" : "Unencrypted"
        )
      );
      if (r.trust_private) {
        badges.append(el("span", "badge badge-accent", "Private trusted"));
      }
      tdSec.append(badges);

      const tdActions = el("td");
      tdActions.dataset.label = "Actions";
      const rowActions = el("div", "row-actions");

      const pushBtn = el("button", "btn btn-primary btn-sm", "Push");
      pushBtn.type = "button";
      pushBtn.addEventListener("click", () => runSync(r.name, "push", false));

      const pullIdxBtn = el("button", "btn btn-ghost btn-sm", "Pull index");
      pullIdxBtn.type = "button";
      pullIdxBtn.addEventListener("click", () => runSync(r.name, "pull", true));

      const pullBtn = el("button", "btn btn-ghost btn-sm", "Pull");
      pullBtn.type = "button";
      pullBtn.addEventListener("click", () => runSync(r.name, "pull", false));

      rowActions.append(pushBtn, pullIdxBtn, pullBtn);
      tdActions.append(rowActions);

      tr.append(tdName, tdType, tdTarget, tdSec, tdActions);
      els.remotesTbody.append(tr);
    }
  }

  async function runSync(remoteName, direction, pullIndex) {
    showNotice(
      els.syncReportBanner,
      `Running sync ${direction}${pullIndex ? " (index only)" : ""} for ${remoteName || "all remotes"}...`,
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
        .map(
          (rep) =>
            `${rep.remote_name}: ${(rep.manifests_synced || []).length} synced, ${(rep.manifests_skipped || []).length} skipped, ${rep.blobs_transferred || 0} blobs (${formatBytes(rep.bytes_transferred || 0)})`
        )
        .join(" | ");
      showNotice(els.syncReportBanner, summary || "Sync completed with no changes.", "ok");
      await loadOverview();
      if (direction === "pull") {
        await loadSnapshots();
      }
    } catch (err) {
      const kind = err.code === "ERR_SENSITIVE_PLAINTEXT_BLOCKED" ? "warn" : "error";
      showNotice(els.syncReportBanner, err.message, kind);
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
      state.scanMatches = res.matches || [];
      state.selectedScanPaths.clear();
      els.scanDirInput.value = res.dir || dir;
      renderScanResults(res.dir || dir);
    } catch (err) {
      showNotice(els.globalNotice, err.message, "error");
    } finally {
      els.scanRunBtn.disabled = false;
    }
  }

  function renderScanResults(dir) {
    els.scanTbody.replaceChildren();
    els.scanSelectAll.checked = false;
    updateAdoptButtonState();

    if (state.scanMatches.length === 0) {
      els.scanResultsWrap.hidden = true;
      els.scanEmptyDetail.textContent = `No legacy backup files matched under ${dir}.`;
      els.scanEmpty.hidden = false;
      return;
    }

    els.scanEmpty.hidden = true;
    els.scanResultsWrap.hidden = false;
    els.scanCount.textContent = `${state.scanMatches.length} legacy ${state.scanMatches.length === 1 ? "file" : "files"}`;

    for (const m of state.scanMatches) {
      const tr = document.createElement("tr");

      const tdCheck = el("td");
      const cb = document.createElement("input");
      cb.type = "checkbox";
      cb.disabled = Boolean(m.is_symlink);
      cb.setAttribute("aria-label", `Select ${m.rel_path || m.path}`);
      cb.addEventListener("change", () => {
        if (cb.checked) state.selectedScanPaths.add(m.path);
        else state.selectedScanPaths.delete(m.path);
        updateAdoptButtonState();
      });
      tdCheck.append(cb);

      const tdPath = el("td", "mono", m.rel_path || m.path);
      tdPath.dataset.label = "Legacy file";

      const tdInferred = el("td", "mono muted", basename(m.inferred_source_path));
      tdInferred.dataset.label = "Inferred source";

      const tdSize = el("td", "tabular", formatBytes(m.size));
      tdSize.dataset.label = "Size";

      const tdFlags = el("td");
      tdFlags.dataset.label = "Flags";
      const flags = el("div", "badge-row");
      if (m.sensitive) flags.append(el("span", "badge badge-warn", "Sensitive"));
      if (m.is_symlink) flags.append(el("span", "badge badge-neutral", "Symlink (skipped)"));
      if (!m.sensitive && !m.is_symlink) flags.append(el("span", "badge badge-neutral", "Regular"));
      tdFlags.append(flags);

      tr.append(tdCheck, tdPath, tdInferred, tdSize, tdFlags);
      els.scanTbody.append(tr);
    }
  }

  function updateAdoptButtonState() {
    const n = state.selectedScanPaths.size;
    els.adoptPreviewBtn.disabled = n === 0;
    els.adoptPreviewBtn.textContent = n > 0 ? `Preview adopt (${n})` : "Preview adopt";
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
          reason: els.adoptReasonInput.value.trim() || "Adopt legacy backups",
          retention_class: els.adoptClassSelect.value,
          prune_source: els.adoptPruneCheckbox.checked,
          dry_run: true,
        },
      });
      els.adoptPreviewBox.replaceChildren();
      els.adoptPreviewBox.append(
        el("strong", "", `Ready to adopt ${(res.items || []).length} legacy file(s) into CAS vault:`)
      );
      const ul = el("ul", "preview-list");
      for (const item of res.items || []) {
        ul.append(el("li", "", `${item.legacy_path} (${formatBytes(item.size)})`));
      }
      els.adoptPreviewBox.append(ul);
      els.adoptPruneWarning.hidden = !els.adoptPruneCheckbox.checked;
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
          reason: els.adoptReasonInput.value.trim() || "Adopt legacy backups",
          retention_class: els.adoptClassSelect.value,
          prune_source: els.adoptPruneCheckbox.checked,
          dry_run: false,
        },
      });
      els.adoptDialog.close("adopted");
      const prunedCount = (res.items || []).filter((i) => i.pruned).length;
      showNotice(
        els.globalNotice,
        `Adopted ${(res.items || []).length} legacy file(s) (${prunedCount} original file(s) pruned after verification).`,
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

  function wireEvents() {
    for (const btn of els.navButtons) {
      btn.addEventListener("click", () => switchView(btn.dataset.view));
    }

    els.authForm.addEventListener("submit", async (e) => {
      e.preventDefault();
      const tok = els.authTokenInput.value.trim();
      if (!tok) return;
      state.token = tok;
      try {
        await bootstrapData();
        sessionStorage.setItem(TOKEN_KEY, tok);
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

    // Accessible tab interactions (click + Left/Right/Home/End)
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
      boxes.forEach((box, idx) => {
        box.checked = els.scanSelectAll.checked;
        if (els.scanSelectAll.checked) {
          const match = state.scanMatches.filter((m) => !m.is_symlink)[idx];
          if (match) state.selectedScanPaths.add(match.path);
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
    wireEvents();
    const fromHash = extractTokenFromHash();
    const stored = sessionStorage.getItem(TOKEN_KEY) || "";
    state.token = fromHash || stored;
    if (fromHash) {
      sessionStorage.setItem(TOKEN_KEY, fromHash);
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
