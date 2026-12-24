import { useEffect, useRef, useState } from 'react';
import { api, isWailsRuntime } from '../api';
import {
  basename,
  formatBytes,
  formatDateTime,
  formatETA,
  formatRelativeTime,
  formatSpeed,
  retentionLabel,
  retentionShortLabel,
  shortenHomePath,
  t,
} from '../i18n';
import type {
  DiffResult,
  Locale,
  RestoreResult,
  SnapshotDeleteMode,
  SnapshotDetailResponse,
  SnapshotSummary,
  SyncProgressSnapshot,
} from '../types';
import {
  CheckCircleIcon,
  CloseIcon,
  CopyIcon,
  FolderIcon,
  LockIcon,
  RestoreIcon,
  TrashIcon,
  UploadCloudIcon,
} from './Icons';

interface Props {
  locale: Locale;
  searchQuery: string;
  selectedID: string;
  onSelectID: (id: string) => void;
  refreshToken: number;
  syncProgress?: SyncProgressSnapshot | null;
  defaultUploadRemote?: string;
  autoCloudTargets?: string[];
  pendingLocalOnlyCount?: number;
  daemonRunning?: boolean;
  daemonLastError?: string;
  syncingAll?: boolean;
  onSyncAllPush?: () => void;
  onEnableAutoCloud?: () => void;
  onChanged: () => void;
  onTotalCountSync?: (count: number) => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

type RetentionFilter = 'all' | 'milestone' | 'working' | 'ephemeral' | 'archive';
type DetailTab = 'details' | 'diff' | 'files' | 'versions';

function extractLegacyName(tags?: string[]): string {
  if (!tags) return '';
  const found = tags.find((tag) => tag.startsWith('legacy:'));
  return found ? found.slice('legacy:'.length) : '';
}

function parentDirShort(p: string): string {
  const short = shortenHomePath(p);
  const idx = short.lastIndexOf('/');
  return idx > 0 ? short.slice(0, idx) : short;
}

function formatRowSubtitle(item: SnapshotSummary): string {
  const legacy = extractLegacyName(item.tags);
  if (legacy) {
    return `${legacy} · ${parentDirShort(item.source_path)}`;
  }
  return shortenHomePath(item.source_path);
}

function cleanReasonText(reason?: string): string {
  if (!reason) return '';
  return reason.replace(/\s*\(adopted from [^)]+\)\s*$/i, '').trim() || reason;
}

export function SnapshotsView({
  locale,
  searchQuery,
  selectedID,
  onSelectID,
  refreshToken,
  syncProgress,
  defaultUploadRemote = '',
  autoCloudTargets = [],
  pendingLocalOnlyCount = 0,
  daemonRunning = false,
  daemonLastError = '',
  syncingAll = false,
  onSyncAllPush,
  onEnableAutoCloud,
  onChanged,
  onTotalCountSync,
  onNotify,
}: Props) {
  const [retentionFilter, setRetentionFilter] = useState<RetentionFilter>('all');
  const [onlySensitive, setOnlySensitive] = useState(false);
  const [onlyRemote, setOnlyRemote] = useState(false);
  const [onlyLocalOnly, setOnlyLocalOnly] = useState(false);
  const [uploadingCloud, setUploadingCloud] = useState(false);
  const [items, setItems] = useState<SnapshotSummary[]>([]);
  const [loadingList, setLoadingList] = useState(false);

  const [detail, setDetail] = useState<SnapshotDetailResponse | null>(null);
  const [detailTab, setDetailTab] = useState<DetailTab>('details');
  const [diffData, setDiffData] = useState<DiffResult | null>(null);
  const [loadingDiff, setLoadingDiff] = useState(false);
  const [copied, setCopied] = useState(false);

  // Modals
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false);
  const [deleteTargetMode, setDeleteTargetMode] = useState<'single' | 'batch'>('single');
  const [deleteActionMode, setDeleteActionMode] = useState<SnapshotDeleteMode>('delete');
  const [deleting, setDeleting] = useState(false);
  const [selectMode, setSelectMode] = useState(false);
  const [checkedIDs, setCheckedIDs] = useState<string[]>([]);
  const lastClickedIdxRef = useRef<number | null>(null);

  const [showRestore, setShowRestore] = useState(false);
  const [restoreTargetID, setRestoreTargetID] = useState('');
  const [restoreTo, setRestoreTo] = useState('');
  const [restoreMirror, setRestoreMirror] = useState(false);
  const [restoreSafety, setRestoreSafety] = useState(true);
  const [restoreBusy, setRestoreBusy] = useState(false);
  const [restorePreview, setRestorePreview] = useState<RestoreResult | null>(null);

  // Version history state
  const [fileVersions, setFileVersions] = useState<SnapshotSummary[]>([]);
  const [loadingVersions, setLoadingVersions] = useState(false);
  const [compareVersionID, setCompareVersionID] = useState('');
  const [versionDiffData, setVersionDiffData] = useState<DiffResult | null>(null);
  const [loadingVersionDiff, setLoadingVersionDiff] = useState(false);
  const [recentlyDone, setRecentlyDone] = useState<Record<string, boolean>>({});
  const [syncReloadTick, setSyncReloadTick] = useState(0);
  const prevItemStatusRef = useRef<Record<string, string>>({});
  const prevSyncCompletedRef = useRef(0);
  const prevSyncActiveRef = useRef(false);
  const doneTimersRef = useRef<Record<string, number>>({});
  const selectedIDRef = useRef(selectedID);
  selectedIDRef.current = selectedID;

  useEffect(() => {
    return () => {
      for (const tid of Object.values(doneTimersRef.current)) {
        window.clearTimeout(tid);
      }
      doneTimersRef.current = {};
    };
  }, []);

  // Detect per-file queued/uploading -> done transitions for a brief completion glow,
  // and silently refresh list metadata as uploads complete so cloud badges stay current.
  useEffect(() => {
    const curItems = syncProgress?.items || {};
    const prevStatuses = prevItemStatusRef.current;
    const newlyDone: string[] = [];
    for (const [id, item] of Object.entries(curItems)) {
      const prev = prevStatuses[id];
      if (item.status === 'done' && (prev === 'queued' || prev === 'uploading')) {
        newlyDone.push(id);
      }
    }
    const nextStatuses: Record<string, string> = {};
    for (const [id, item] of Object.entries(curItems)) {
      nextStatuses[id] = item.status;
    }
    prevItemStatusRef.current = nextStatuses;

    if (newlyDone.length > 0) {
      setRecentlyDone((prev) => {
        const updated = { ...prev };
        for (const id of newlyDone) updated[id] = true;
        return updated;
      });
      for (const id of newlyDone) {
        if (doneTimersRef.current[id]) {
          window.clearTimeout(doneTimersRef.current[id]);
        }
        doneTimersRef.current[id] = window.setTimeout(() => {
          delete doneTimersRef.current[id];
          setRecentlyDone((prev) => {
            if (!prev[id]) return prev;
            const updated = { ...prev };
            delete updated[id];
            return updated;
          });
        }, 1200);
      }
    }

    const isActive = Boolean(
      syncProgress && syncProgress.total > 0 && syncProgress.completed + syncProgress.failed < syncProgress.total,
    );
    const completed = syncProgress?.completed || 0;
    if (
      (isActive && completed > prevSyncCompletedRef.current) ||
      (!isActive && prevSyncActiveRef.current)
    ) {
      setSyncReloadTick((n) => n + 1);
    }
    prevSyncCompletedRef.current = completed;
    prevSyncActiveRef.current = isActive;
  }, [syncProgress]);

  useEffect(() => {
    let active = true;
    const load = async () => {
      setLoadingList(true);
      try {
        const cls = retentionFilter === 'all' ? '' : retentionFilter;
        const res = await api.listSnapshots({ q: searchQuery, class: cls, limit: 500 });
        if (!active) return;
        const rawList = res.snapshots || [];
        if (retentionFilter === 'all' && !searchQuery.trim() && onTotalCountSync) {
          onTotalCountSync(res.count ?? rawList.length);
        }
        let list = rawList;
        if (onlySensitive) list = list.filter((s) => s.sensitive);
        if (onlyRemote) list = list.filter((s) => !s.has_local_blobs);
        if (onlyLocalOnly) list = list.filter((s) => s.has_local_blobs && !(s.remotes && s.remotes.length > 0));
        setItems(list);
        const curID = selectedIDRef.current;
        if (list.length > 0 && (!curID || !list.some((s) => s.snapshot_id === curID))) {
          onSelectID(list[0].snapshot_id);
        } else if (list.length === 0) {
          onSelectID('');
        }
      } catch (err) {
        if (active) onNotify(err instanceof Error ? err.message : String(err), true);
      } finally {
        if (active) setLoadingList(false);
      }
    };
    void load();
    return () => {
      active = false;
    };
  }, [searchQuery, retentionFilter, onlySensitive, onlyRemote, onlyLocalOnly, refreshToken, syncReloadTick, onNotify, onSelectID, onTotalCountSync]);

  // Arrow-key navigation inside the backups list (native macOS list behavior)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT')) {
        return;
      }
      if (items.length === 0) return;
      e.preventDefault();
      const idx = items.findIndex((s) => s.snapshot_id === selectedIDRef.current);
      const nextIdx =
        e.key === 'ArrowDown'
          ? Math.min(items.length - 1, idx < 0 ? 0 : idx + 1)
          : Math.max(0, idx < 0 ? 0 : idx - 1);
      if (items[nextIdx] && items[nextIdx].snapshot_id !== selectedIDRef.current) {
        onSelectID(items[nextIdx].snapshot_id);
        setDetailTab('details');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [items, onSelectID]);

  useEffect(() => {
    if (!selectedID) {
      setDetail(null);
      setDiffData(null);
      return;
    }
    let active = true;
    setDiffData(null);
    api
      .getSnapshot(selectedID)
      .then((res) => {
        if (active) setDetail(res);
      })
      .catch((err) => {
        if (active) onNotify(err instanceof Error ? err.message : String(err), true);
      });
    return () => {
      active = false;
    };
  }, [selectedID, refreshToken, syncReloadTick, onNotify]);

  useEffect(() => {
    if (detailTab !== 'diff' || !selectedID || diffData) return;
    let active = true;
    setLoadingDiff(true);
    api
      .diffSnapshot(selectedID)
      .then((res) => {
        if (active) setDiffData(res);
      })
      .catch((err) => {
        if (active) onNotify(err instanceof Error ? err.message : String(err), true);
      })
      .finally(() => {
        if (active) setLoadingDiff(false);
      });
    return () => {
      active = false;
    };
  }, [detailTab, selectedID, diffData, onNotify]);

  // Load exact file version history whenever the selected snapshot's source path changes.
  const activeSourcePath = detail?.manifest.source_path || '';
  useEffect(() => {
    setCompareVersionID('');
    setVersionDiffData(null);
    if (!activeSourcePath) {
      setFileVersions([]);
      return;
    }
    let active = true;
    setLoadingVersions(true);
    api
      .listFileVersions(activeSourcePath)
      .then((res) => {
        if (active) setFileVersions(res.snapshots || []);
      })
      .catch(() => {
        if (active) setFileVersions([]);
      })
      .finally(() => {
        if (active) setLoadingVersions(false);
      });
    return () => {
      active = false;
    };
  }, [activeSourcePath, refreshToken, syncReloadTick]);

  const handleToggleVersionCompare = async (otherID: string) => {
    if (!selectedID || otherID === selectedID) return;
    if (compareVersionID === otherID) {
      setCompareVersionID('');
      setVersionDiffData(null);
      return;
    }
    setCompareVersionID(otherID);
    setVersionDiffData(null);
    setLoadingVersionDiff(true);
    try {
      const res = await api.diffTwoSnapshots(otherID, selectedID);
      setVersionDiffData(res);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
      setCompareVersionID('');
    } finally {
      setLoadingVersionDiff(false);
    }
  };

  const handleCopyID = async () => {
    if (!detail) return;
    try {
      await navigator.clipboard.writeText(detail.manifest.snapshot_id);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // ignore clipboard denial in non-secure contexts
    }
  };

  // Keep checkedIDs strictly scoped to currently visible items so filtered-out items are never deleted silently.
  useEffect(() => {
    setCheckedIDs((prev) => {
      if (prev.length === 0) return prev;
      const visible = new Set(items.map((it) => it.snapshot_id));
      const next = prev.filter((id) => visible.has(id));
      return next.length === prev.length ? prev : next;
    });
  }, [items]);

  // Escape exits multi-select mode cleanly.
  useEffect(() => {
    if (!selectMode) return undefined;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !showDeleteConfirm) {
        setSelectMode(false);
        setCheckedIDs([]);
        lastClickedIdxRef.current = null;
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [selectMode, showDeleteConfirm]);

  const toggleSelectMode = () => {
    if (selectMode) {
      setSelectMode(false);
      setCheckedIDs([]);
      lastClickedIdxRef.current = null;
    } else {
      setSelectMode(true);
    }
  };

  const handleRowClick = (
    item: SnapshotSummary,
    idx: number,
    e: React.MouseEvent<HTMLButtonElement>,
  ) => {
    const isMeta = e.metaKey || e.ctrlKey;
    const isShift = e.shiftKey;

    if (selectMode || isMeta || (isShift && lastClickedIdxRef.current !== null)) {
      if (!selectMode) {
        setSelectMode(true);
      }
      if (isShift && lastClickedIdxRef.current !== null) {
        const start = Math.min(lastClickedIdxRef.current, idx);
        const end = Math.max(lastClickedIdxRef.current, idx);
        const rangeIDs = items.slice(start, end + 1).map((it) => it.snapshot_id);
        setCheckedIDs((prev) => Array.from(new Set([...prev, ...rangeIDs])));
      } else {
        setCheckedIDs((prev) =>
          prev.includes(item.snapshot_id)
            ? prev.filter((id) => id !== item.snapshot_id)
            : [...prev, item.snapshot_id],
        );
      }
      lastClickedIdxRef.current = idx;
      onSelectID(item.snapshot_id);
      return;
    }

    lastClickedIdxRef.current = idx;
    onSelectID(item.snapshot_id);
    setDetailTab('details');
  };

  const handleToggleSelectAll = () => {
    if (items.length === 0) return;
    if (checkedIDs.length === items.length) {
      setCheckedIDs([]);
    } else {
      setCheckedIDs(items.map((it) => it.snapshot_id));
    }
  };

  const handleUploadToCloud = async (ids: string[]) => {
    if (!defaultUploadRemote || ids.length === 0) return;
    setUploadingCloud(true);
    try {
      await api.syncConnector({
        remote: defaultUploadRemote,
        direction: 'push',
        snapshot_ids: ids,
      });
      onNotify(
        ids.length === 1
          ? t(locale, 'uploadToCloudDoneMsg', { remote: defaultUploadRemote })
          : t(locale, 'uploadToCloudBatchDoneMsg', { count: ids.length, remote: defaultUploadRemote }),
      );
      setSyncReloadTick((n) => n + 1);
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setUploadingCloud(false);
    }
  };

  const handleDelete = async () => {
    const effectiveMode: SnapshotDeleteMode = canFreeLocal ? deleteActionMode : 'delete';
    if (deleteTargetMode === 'batch') {
      if (checkedIDs.length === 0) return;
      setDeleting(true);
      try {
        const res = await api.deleteSnapshotsBatch(checkedIDs, effectiveMode);
        const doneIDs = effectiveMode === 'free_local' ? res.offloaded_ids || [] : res.deleted_ids || [];
        const doneSet = new Set(doneIDs);
        const okCount = doneSet.size;
        const failCount = res.failed ? Object.keys(res.failed).length : 0;

        setShowDeleteConfirm(false);
        setDeleteActionMode('delete');
        if (effectiveMode !== 'free_local' && doneSet.has(selectedID)) {
          onSelectID('');
        }
        if (failCount > 0) {
          setCheckedIDs((prev) => prev.filter((id) => !doneSet.has(id)));
          const firstErr = Object.values(res.failed || {})[0] || '';
          onNotify(
            `${t(locale, 'batchDeletePartialMsg', { ok: okCount, fail: failCount })}${firstErr ? `: ${firstErr}` : ''}`,
            true,
          );
        } else {
          setCheckedIDs([]);
          setSelectMode(false);
          if (effectiveMode === 'free_local') {
            onNotify(
              t(locale, 'freeLocalBatchDoneMsg', {
                count: okCount,
                size: formatBytes(res.reclaimed_bytes || 0),
              }),
            );
          } else if (res.remotes_deleted && res.remotes_deleted.length > 0) {
            onNotify(
              t(locale, 'batchDeleteRemoteDoneMsg', {
                count: okCount,
                remotes: res.remotes_deleted.join(', '),
              }),
            );
          } else {
            onNotify(t(locale, 'batchDeleteLocalDoneMsg', { count: okCount }));
          }
        }
        onChanged();
      } catch (err) {
        onNotify(err instanceof Error ? err.message : String(err), true);
      } finally {
        setDeleting(false);
      }
      return;
    }

    if (!detail) return;
    setDeleting(true);
    try {
      const res = await api.deleteSnapshot(detail.manifest.snapshot_id, effectiveMode);
      setShowDeleteConfirm(false);
      setDeleteActionMode('delete');
      if (effectiveMode === 'free_local') {
        onNotify(
          t(locale, 'freeLocalDoneMsg', {
            size: formatBytes(res.reclaimed_bytes || 0),
          }),
        );
      } else {
        onSelectID('');
        if (res?.remotes_deleted && res.remotes_deleted.length > 0) {
          onNotify(t(locale, 'deleteRemoteDoneMsg', { remotes: res.remotes_deleted.join(', ') }));
        } else if (res?.reclaimed_bytes && res.reclaimed_bytes > 0) {
          onNotify(t(locale, 'deleteLocalReclaimedMsg', { size: formatBytes(res.reclaimed_bytes) }));
        } else {
          onNotify(t(locale, 'deleteLocalDoneMsg'));
        }
      }
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setDeleting(false);
    }
  };

  const runRestore = async (dryRun: boolean) => {
    const targetSnapID = restoreTargetID || detail?.manifest.snapshot_id || '';
    if (!targetSnapID) return;
    setRestoreBusy(true);
    try {
      const res = await api.restoreSnapshot({
        snapshot_id: targetSnapID,
        to: restoreTo.trim(),
        dry_run: dryRun,
        mirror: restoreMirror,
        no_safety_backup: !restoreSafety,
      });
      if (dryRun) {
        setRestorePreview(res);
      } else {
        setShowRestore(false);
        setRestorePreview(null);
        setDiffData(null);
        onNotify(
          res.safety_snapshot_id
            ? t(locale, 'restoreSuccess', { id: res.safety_snapshot_id.slice(0, 12) })
            : t(locale, 'restoreSuccessNoSafety'),
        );
        onChanged();
      }
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setRestoreBusy(false);
    }
  };

  const retentionTabs: { id: RetentionFilter; label: string }[] = [
    { id: 'all', label: t(locale, 'filterAll') },
    { id: 'milestone', label: t(locale, 'filterMilestone') },
    { id: 'working', label: t(locale, 'filterWorking') },
    { id: 'ephemeral', label: t(locale, 'filterEphemeral') },
    { id: 'archive', label: t(locale, 'filterArchive') },
  ];

  const m = detail?.manifest;
  const legacyFileName = m ? extractLegacyName(m.tags) : '';
  const visibleTags = (m?.tags || []).filter((tag) => !tag.startsWith('legacy:'));
  const checkedSet = new Set(checkedIDs);
  const checkedItems = items.filter((it) => checkedSet.has(it.snapshot_id));
  const checkedLocalOnlyIDs = checkedItems
    .filter((it) => it.has_local_blobs && !(it.remotes && it.remotes.length > 0))
    .map((it) => it.snapshot_id);
  const isSyncBannerActive = Boolean(
    syncProgress && syncProgress.total > 0 && syncProgress.completed + syncProgress.failed < syncProgress.total,
  );
  const deleteDialogRemotes: string[] =
    deleteTargetMode === 'batch'
      ? Array.from(
          new Set(
            checkedItems.flatMap((it) => (it.remotes && it.remotes.length > 0 ? it.remotes : [])),
          ),
        ).sort()
      : detail?.remotes || [];
  const deleteDialogHasLocal =
    deleteTargetMode === 'batch'
      ? checkedItems.some((it) => it.has_local_blobs)
      : Boolean(detail?.has_local_blobs);
  const deleteDialogAllHaveRemote =
    deleteTargetMode === 'batch'
      ? checkedItems.length > 0 && checkedItems.every((it) => (it.remotes?.length || 0) > 0)
      : (detail?.remotes.length || 0) > 0;
  // "Free local space (keep cloud)" is only offered when EVERY selected item has a cloud copy AND
  // at least one item currently occupies local disk space.
  const canFreeLocal = deleteDialogAllHaveRemote && deleteDialogHasLocal;
  const isPureCloudOnly = deleteDialogRemotes.length > 0 && !deleteDialogHasLocal;
  const allChecked = items.length > 0 && checkedIDs.length === items.length;

  return (
    <div className="content-fill">
      <div className="snapshots-layout">
        {/* Left List */}
        <div className="snapshots-list-pane">
          <div className="filter-bar">
            <div className="filter-bar-primary">
              {retentionTabs.map((f) => (
                <button
                  key={f.id}
                  type="button"
                  className={`filter-chip ${retentionFilter === f.id ? 'active' : ''}`}
                  onClick={() => setRetentionFilter(f.id)}
                >
                  {f.label}
                </button>
              ))}
            </div>
            <div className="filter-bar-secondary">
              <div className="filter-toggles">
                <button
                  type="button"
                  className={`filter-toggle ${onlySensitive ? 'active purple' : ''}`}
                  onClick={() => setOnlySensitive((v) => !v)}
                >
                  <LockIcon size={10} />
                  {t(locale, 'filterSensitive')}
                </button>
                <button
                  type="button"
                  className={`filter-toggle ${onlyLocalOnly ? 'active accent' : ''}`}
                  onClick={() =>
                    setOnlyLocalOnly((v) => {
                      const next = !v;
                      if (next) setOnlyRemote(false);
                      return next;
                    })
                  }
                >
                  {pendingLocalOnlyCount > 0
                    ? `${t(locale, 'filterLocalOnly')} (${pendingLocalOnlyCount})`
                    : t(locale, 'filterLocalOnly')}
                </button>
                <button
                  type="button"
                  className={`filter-toggle ${onlyRemote ? 'active amber' : ''}`}
                  onClick={() =>
                    setOnlyRemote((v) => {
                      const next = !v;
                      if (next) setOnlyLocalOnly(false);
                      return next;
                    })
                  }
                >
                  {t(locale, 'filterRemoteOnly')}
                </button>
              </div>
              <div className="filter-right-meta">
                <span className="filter-count tabular">
                  {t(locale, 'recordsTotalCount', { count: items.length })}
                </span>
                {items.length > 0 && (
                  <button
                    type="button"
                    className={`filter-select-btn ${selectMode ? 'active' : ''}`}
                    onClick={toggleSelectMode}
                  >
                    {selectMode ? t(locale, 'multiSelectDoneBtn') : t(locale, 'multiSelectBtn')}
                  </button>
                )}
              </div>
            </div>
          </div>

          {selectMode && (
            <div className="batch-action-bar">
              <div className="batch-action-left">
                <button type="button" className="batch-link-btn" onClick={handleToggleSelectAll}>
                  {allChecked ? t(locale, 'deselectAllBtn') : t(locale, 'selectAllBtn')}
                </button>
                <span className="batch-count-text">
                  {t(locale, 'selectedCountLabel', { count: checkedIDs.length })}
                </span>
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                {checkedLocalOnlyIDs.length > 0 && defaultUploadRemote && (
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    disabled={uploadingCloud || syncingAll}
                    onClick={() => void handleUploadToCloud(checkedLocalOnlyIDs)}
                  >
                    <UploadCloudIcon size={12} />
                    {uploadingCloud
                      ? t(locale, 'uploadingToCloudBtn')
                      : t(locale, 'batchUploadToCloudBtn', { count: checkedLocalOnlyIDs.length })}
                  </button>
                )}
                <button
                  type="button"
                  className="btn btn-danger btn-sm"
                  disabled={checkedIDs.length === 0}
                  onClick={() => {
                    setDeleteTargetMode('batch');
                    setDeleteActionMode('delete');
                    setShowDeleteConfirm(true);
                  }}
                >
                  <TrashIcon size={12} />
                  {t(locale, 'batchDeleteBtn', { count: checkedIDs.length })}
                </button>
              </div>
            </div>
          )}

          {!isSyncBannerActive && pendingLocalOnlyCount > 0 && defaultUploadRemote && (
            <div className={`pending-cloud-banner ${daemonLastError ? 'has-error' : ''}`} role="status">
              <div className="pending-cloud-info">
                <div className="pending-cloud-title tabular">
                  <UploadCloudIcon size={13} />
                  <span>{t(locale, 'pendingCloudBannerTitle', { count: pendingLocalOnlyCount })}</span>
                </div>
                <div className="pending-cloud-sub">
                  {daemonLastError
                    ? t(locale, 'pendingCloudAutoErr', { error: daemonLastError })
                    : daemonRunning && autoCloudTargets.length > 0
                      ? t(locale, 'pendingCloudAutoOn', { targets: autoCloudTargets.join(', ') })
                      : t(locale, 'pendingCloudAutoOff')}
                </div>
              </div>
              <div className="pending-cloud-actions">
                {onSyncAllPush && (
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    disabled={syncingAll || uploadingCloud}
                    onClick={onSyncAllPush}
                  >
                    {t(locale, 'uploadAllNowBtn')}
                  </button>
                )}
                {!daemonRunning && onEnableAutoCloud && (
                  <button
                    type="button"
                    className="btn btn-sm"
                    disabled={syncingAll || uploadingCloud}
                    onClick={onEnableAutoCloud}
                  >
                    {t(locale, 'enableAutoCloudBtn')}
                  </button>
                )}
              </div>
            </div>
          )}

          {isSyncBannerActive && syncProgress && (() => {
            const doneCount = syncProgress.completed + syncProgress.failed;
            const overallFrac =
              syncProgress.bytes_total > 0
                ? Math.max(0.03, Math.min(1, syncProgress.bytes_sent / syncProgress.bytes_total))
                : Math.max(0.03, Math.min(1, doneCount / syncProgress.total));
            const speedText = formatSpeed(syncProgress.speed_bytes_per_sec);
            const etaText = formatETA(syncProgress.eta_seconds, locale);
            const blobsDone = syncProgress.blobs_done || 0;
            const blobsTotal = syncProgress.blobs_total || 0;
            return (
              <div className="sync-progress-banner" role="status" aria-live="polite">
                <div className="sync-progress-top">
                  <span className="sync-progress-title tabular">
                    <UploadCloudIcon size={13} className="upload-icon-pulse" />
                    {t(locale, 'syncBannerTitle', {
                      remote: syncProgress.remote,
                      done: doneCount,
                      total: syncProgress.total,
                    })}
                  </span>
                  <span className="sync-progress-meta tabular">
                    {speedText !== '—' ? speedText : t(locale, 'syncBannerConcurrency', { n: syncProgress.concurrency || 1 })}
                  </span>
                </div>
                <div className="sync-progress-track">
                  <div
                    className="sync-progress-fill"
                    style={{ transform: `scaleX(${overallFrac})` }}
                  />
                </div>
                <div className="sync-telemetry-grid tabular">
                  <span className="sync-telemetry-cell">
                    {blobsTotal > 0
                      ? t(locale, 'syncTelemetryBlobs', { done: blobsDone, total: blobsTotal })
                      : t(locale, 'syncTelemetrySnapshots', { done: doneCount, total: syncProgress.total })}
                  </span>
                  <span className="sync-telemetry-cell" style={{ textAlign: 'right' }}>
                    {syncProgress.bytes_total > 0
                      ? `${formatBytes(syncProgress.bytes_sent)} / ${formatBytes(syncProgress.bytes_total)}`
                      : '—'}
                  </span>
                  <span className="sync-telemetry-cell">
                    {syncProgress.peak_speed_bytes_per_sec
                      ? t(locale, 'syncTelemetryPeak', { peak: formatSpeed(syncProgress.peak_speed_bytes_per_sec) })
                      : t(locale, 'syncTelemetrySpeed', { speed: speedText })}
                  </span>
                  <span className="sync-telemetry-cell" style={{ textAlign: 'right' }}>
                    {etaText !== '—'
                      ? `${t(locale, 'syncTelemetryETA', { eta: etaText })} · `
                      : ''}
                    {t(locale, 'syncTelemetryQueue', {
                      active: syncProgress.active_workers || 0,
                      conc: syncProgress.concurrency || 1,
                    })}
                    {(syncProgress.blobs_deduped || 0) > 0
                      ? ` · ${t(locale, 'syncTelemetryDedup', { n: syncProgress.blobs_deduped || 0 })}`
                      : ''}
                  </span>
                </div>
              </div>
            );
          })()}

          <div className="snapshots-list-scroll">
            {loadingList && items.length === 0 ? (
              <div className="empty-state" style={{ padding: 32 }}>
                <div className="empty-state-desc">…</div>
              </div>
            ) : items.length === 0 ? (
              <div className="empty-state" style={{ padding: 32 }}>
                <div className="empty-state-title">{t(locale, 'emptySnapshotsTitle')}</div>
                <div className="empty-state-desc">{t(locale, 'emptySnapshotsDesc')}</div>
              </div>
            ) : (
              items.map((item, idx) => {
                const isChecked = checkedSet.has(item.snapshot_id);
                const up = syncProgress?.items?.[item.snapshot_id];
                const isQueued = up?.status === 'queued';
                const isUploading = up?.status === 'uploading';
                const isUploadError = up?.status === 'error';
                const isJustDone = Boolean(recentlyDone[item.snapshot_id]);
                const rawProg = isUploading ? Math.max(0, Math.min(1, up.progress || 0)) : 0;
                const scaleProg = isUploading ? Math.max(0.04, Math.min(0.99, rawProg)) : 0;
                const pct = isUploading ? Math.max(4, Math.min(99, Math.round(rawProg * 100))) : 0;
                const uploadingStyle = isUploading
                  ? {
                      opacity: Number((0.46 + 0.54 * rawProg).toFixed(3)),
                      filter: `saturate(${(0.2 + 0.8 * rawProg).toFixed(2)})`,
                    }
                  : undefined;
                return (
                  <button
                    key={item.snapshot_id}
                    type="button"
                    className={`snap-row ${item.snapshot_id === selectedID && !selectMode ? 'selected' : ''} ${
                      selectMode && isChecked ? 'checked' : ''
                    } ${isQueued ? 'is-queued' : ''} ${isUploading ? 'is-uploading' : ''} ${
                      isJustDone ? 'is-upload-done' : ''
                    } ${isUploadError ? 'is-upload-error' : ''}`}
                    onClick={(e) => handleRowClick(item, idx, e)}
                  >
                    {isUploading && (
                      <>
                        <span
                          className="snap-upload-fill"
                          style={{ transform: `scaleX(${scaleProg})` }}
                          aria-hidden="true"
                        />
                        <span
                          className="snap-upload-bar"
                          style={{ transform: `scaleX(${scaleProg})` }}
                          aria-hidden="true"
                        />
                      </>
                    )}
                    {selectMode && (
                      <span
                        className={`snap-checkbox ${isChecked ? 'checked' : ''}`}
                        aria-hidden="true"
                      >
                        {isChecked && (
                          <svg width="10" height="10" viewBox="0 0 12 12" fill="none">
                            <path
                              d="M2.2 6.3 4.8 8.9 9.8 3.2"
                              stroke="currentColor"
                              strokeWidth="1.9"
                              strokeLinecap="round"
                              strokeLinejoin="round"
                            />
                          </svg>
                        )}
                      </span>
                    )}
                    <div className="snap-row-content" style={uploadingStyle}>
                      <div className="snap-row-top">
                        <span className="snap-row-name">{basename(item.source_path)}</span>
                        <span className="snap-row-time">{formatRelativeTime(item.created_at, locale)}</span>
                      </div>
                      <div className="snap-row-sub" title={item.source_path}>
                        {formatRowSubtitle(item)}
                      </div>
                      <div className="snap-row-footer">
                        <span className="snap-meta-text tabular">
                          {retentionShortLabel(item.retention_class, locale)} · {formatBytes(item.total_size)}
                        </span>
                        <div className="snap-row-badges">
                          {isQueued && (
                            <span className="snap-tag neutral">{t(locale, 'syncItemQueued')}</span>
                          )}
                          {isUploading && (
                            <span className="snap-tag accent tabular">
                              {up?.blobs_total && up.blobs_total > 1
                                ? t(locale, 'syncItemUploadingBlobs', {
                                    pct,
                                    done: up.blobs_done || 0,
                                    total: up.blobs_total,
                                  })
                                : t(locale, 'syncItemUploading', { pct })}
                              {up?.speed_bytes_per_sec && up.speed_bytes_per_sec > 0
                                ? ` · ${formatSpeed(up.speed_bytes_per_sec)}`
                                : ''}
                            </span>
                          )}
                          {isJustDone && (
                            <span className="snap-tag green">{t(locale, 'syncItemDone')}</span>
                          )}
                          {isUploadError && (
                            <span className="snap-tag red" title={up?.error || ''}>
                              {t(locale, 'syncItemError')}
                            </span>
                          )}
                          {item.sensitive && (
                            <span className="snap-tag purple" title={t(locale, 'sensitiveBadge')}>
                              <LockIcon size={9} />
                              {t(locale, 'filterSensitive')}
                            </span>
                          )}
                          {!item.has_local_blobs ? (
                            <span className="snap-tag amber">{t(locale, 'remoteOnlyBadge')}</span>
                          ) : !isQueued && !isUploading && !isUploadError ? (
                            !item.remotes || item.remotes.length === 0 ? (
                              <span className="snap-tag accent">{t(locale, 'localOnlyBadge')}</span>
                            ) : !isJustDone ? (
                              <span className="snap-tag green">{t(locale, 'syncedBothBadge')}</span>
                            ) : null
                          ) : null}
                        </div>
                      </div>
                    </div>
                  </button>
                );
              })
            )}
          </div>
        </div>

        {/* Right Inspector */}
        <div className="snapshots-detail-pane">
          {!m ? (
            <div className="empty-state" style={{ flex: 1 }}>
              <div className="empty-state-desc">{t(locale, 'selectSnapshotHint')}</div>
            </div>
          ) : (
            <>
              <div className="inspector-header">
                <div className="inspector-heading">
                  <div className="inspector-title" style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                    <span>{basename(m.source_path)}</span>
                    {fileVersions.length > 1 && (() => {
                      const pos = fileVersions.findIndex((v) => v.snapshot_id === m.snapshot_id);
                      const verNum = pos >= 0 ? fileVersions.length - pos : fileVersions.length;
                      return (
                        <span className="pill pill-accent tabular">
                          {t(locale, 'versionBadge', { n: `${verNum}/${fileVersions.length}` })}
                        </span>
                      );
                    })()}
                  </div>
                  <div className="inspector-path selectable" title={m.source_path}>
                    {shortenHomePath(m.source_path)}
                  </div>
                </div>
                <div className="inspector-actions">
                  {detail?.has_local_blobs && (detail.remotes?.length || 0) === 0 && defaultUploadRemote && (
                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={uploadingCloud || syncingAll}
                      onClick={() => void handleUploadToCloud([m.snapshot_id])}
                    >
                      <UploadCloudIcon size={13} />
                      {uploadingCloud ? t(locale, 'uploadingToCloudBtn') : t(locale, 'uploadToCloudBtn')}
                    </button>
                  )}
                  {isWailsRuntime() && (
                    <button
                      type="button"
                      className="btn btn-sm"
                      onClick={() => api.revealInFinder(m.source_path)}
                    >
                      <FolderIcon size={13} />
                      {t(locale, 'revealFinder')}
                    </button>
                  )}
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    onClick={() => {
                      setRestoreTargetID(m.snapshot_id);
                      setRestoreTo('');
                      setRestoreMirror(false);
                      setRestoreSafety(true);
                      setRestorePreview(null);
                      setShowRestore(true);
                    }}
                  >
                    <RestoreIcon size={13} />
                    {t(locale, 'restore')}
                  </button>
                  <button
                    type="button"
                    className="btn btn-danger btn-sm"
                    title={t(locale, 'delete')}
                    aria-label={t(locale, 'delete')}
                    onClick={() => {
                      setDeleteTargetMode('single');
                      setDeleteActionMode('delete');
                      setShowDeleteConfirm(true);
                    }}
                  >
                    <TrashIcon size={13} />
                  </button>
                </div>
              </div>

              <div className="inspector-subbar">
                <div className="segmented">
                  <button
                    type="button"
                    className={`seg-btn ${detailTab === 'details' ? 'active' : ''}`}
                    onClick={() => setDetailTab('details')}
                  >
                    {t(locale, 'tabDetails')}
                  </button>
                  <button
                    type="button"
                    className={`seg-btn ${detailTab === 'diff' ? 'active' : ''}`}
                    onClick={() => setDetailTab('diff')}
                  >
                    {t(locale, 'tabDiff')}
                  </button>
                  <button
                    type="button"
                    className={`seg-btn ${detailTab === 'files' ? 'active' : ''}`}
                    onClick={() => setDetailTab('files')}
                  >
                    {t(locale, 'tabFiles')} ({m.file_count})
                  </button>
                  <button
                    type="button"
                    className={`seg-btn ${detailTab === 'versions' ? 'active' : ''}`}
                    onClick={() => setDetailTab('versions')}
                  >
                    {t(locale, 'tabVersions')} ({fileVersions.length || 1})
                  </button>
                </div>

                <button
                  type="button"
                  className="id-chip mono"
                  title={`${t(locale, 'copyID')}: ${m.snapshot_id}`}
                  onClick={handleCopyID}
                >
                  <CopyIcon size={11} />
                  <span>{copied ? t(locale, 'copied') : m.snapshot_id.slice(0, 12) + '…'}</span>
                </button>
              </div>

              <div className="inspector-body">
                {detailTab === 'details' && (
                  <div className="detail-kv-list">
                    <div className="detail-kv-row">
                      <span className="detail-kv-label">{t(locale, 'fieldSourcePath')}</span>
                      <span className="detail-kv-value mono selectable">{m.source_path}</span>
                    </div>
                    {legacyFileName && (
                      <div className="detail-kv-row">
                        <span className="detail-kv-label">{t(locale, 'fieldLegacyFile')}</span>
                        <span className="detail-kv-value mono selectable">{legacyFileName}</span>
                      </div>
                    )}
                    <div className="detail-kv-row">
                      <span className="detail-kv-label">{t(locale, 'fieldReason')}</span>
                      <span className="detail-kv-value selectable">{cleanReasonText(m.reason) || '—'}</span>
                    </div>
                    <div className="detail-kv-row">
                      <span className="detail-kv-label">{t(locale, 'fieldCreatedAt')}</span>
                      <span className="detail-kv-value tabular">{formatDateTime(m.created_at, locale)}</span>
                    </div>
                    <div className="detail-kv-row">
                      <span className="detail-kv-label">{t(locale, 'fieldRetention')}</span>
                      <div className="detail-kv-value">
                        <span className="pill pill-accent">{retentionLabel(m.retention_class, locale)}</span>
                      </div>
                    </div>
                    <div className="detail-kv-row">
                      <span className="detail-kv-label">{t(locale, 'fieldActor')}</span>
                      <span className="detail-kv-value">
                        {m.actor || 'human'}
                        {m.origin && m.origin !== m.actor ? ` · ${m.origin}` : ''}
                      </span>
                    </div>
                    <div className="detail-kv-row">
                      <span className="detail-kv-label">{t(locale, 'fieldHost')}</span>
                      <span className="detail-kv-value mono">
                        {m.hostname || m.host_id} ({m.os})
                      </span>
                    </div>
                    <div className="detail-kv-row">
                      <span className="detail-kv-label">{t(locale, 'fieldGit')}</span>
                      <span className="detail-kv-value mono">
                        {m.git?.is_repo
                          ? `${m.git.branch || 'HEAD'} · ${(m.git.commit || '').slice(0, 8)} ${
                              m.git.dirty ? '(dirty)' : '(clean)'
                            }`
                          : t(locale, 'gitUntracked')}
                      </span>
                    </div>
                    <div className="detail-kv-row">
                      <span className="detail-kv-label">{t(locale, 'fieldStorage')}</span>
                      <div className="detail-kv-badges">
                        <span className={`pill ${detail.has_local_blobs ? 'pill-green' : 'pill-amber'}`}>
                          {detail.has_local_blobs ? t(locale, 'localStored') : t(locale, 'remoteOnlyBadge')}
                        </span>
                        {m.sensitive && (
                          <span className="pill pill-purple">
                            <LockIcon size={10} />
                            {t(locale, 'sensitiveBadge')}
                          </span>
                        )}
                        {(detail.remotes || []).map((r) => (
                          <span key={r} className="pill pill-accent">
                            {r}
                          </span>
                        ))}
                      </div>
                    </div>
                    {visibleTags.length > 0 && (
                      <div className="detail-kv-row">
                        <span className="detail-kv-label">{t(locale, 'fieldTags')}</span>
                        <div className="detail-kv-badges">
                          {visibleTags.map((tag) => (
                            <span key={tag} className="pill">
                              #{tag}
                            </span>
                          ))}
                        </div>
                      </div>
                    )}
                  </div>
                )}

                {detailTab === 'diff' && (
                  <>
                    {loadingDiff ? (
                      <div className="empty-state">
                        <div className="empty-state-desc">{t(locale, 'diffLoading')}</div>
                      </div>
                    ) : !diffData || !diffData.has_changes ? (
                      <div className="card">
                        <div className="empty-state" style={{ padding: 32 }}>
                          <div className="empty-state-icon" style={{ background: 'var(--green-soft)', color: 'var(--green)' }}>
                            <CheckCircleIcon size={22} />
                          </div>
                          <div className="empty-state-title">{t(locale, 'diffCleanTitle')}</div>
                          <div className="empty-state-desc">{t(locale, 'diffCleanDesc')}</div>
                        </div>
                      </div>
                    ) : (
                      diffData.entries
                        .filter((e) => e.status !== 'unchanged')
                        .map((entry) => (
                          <div key={entry.rel_path} className="diff-block">
                            <div className="diff-block-header">
                              <span>{entry.rel_path}</span>
                              <span
                                className={`pill ${
                                  entry.status === 'modified'
                                    ? 'pill-amber'
                                    : entry.status === 'missing'
                                      ? 'pill-red'
                                      : 'pill-green'
                                }`}
                              >
                                {entry.status === 'modified'
                                  ? t(locale, 'diffStatusModified')
                                  : entry.status === 'missing'
                                    ? t(locale, 'diffStatusMissing')
                                    : entry.status === 'extra'
                                      ? t(locale, 'diffStatusExtra')
                                      : t(locale, 'diffStatusTypeChanged')}
                              </span>
                            </div>
                            {entry.unified_diff ? (
                              <pre className="diff-pre selectable">
                                {entry.unified_diff.split('\n').map((line, idx) => {
                                  let cls = 'diff-line';
                                  if (line.startsWith('+') && !line.startsWith('+++')) cls += ' add';
                                  else if (line.startsWith('-') && !line.startsWith('---')) cls += ' del';
                                  else if (line.startsWith('@@')) cls += ' hunk';
                                  return (
                                    <div key={idx} className={cls}>
                                      {line}
                                    </div>
                                  );
                                })}
                              </pre>
                            ) : (
                              <div style={{ padding: '12px 14px', fontSize: 12, color: 'var(--text-secondary)' }}>
                                {entry.binary ? t(locale, 'diffBinaryNote') : entry.summary || entry.status}
                              </div>
                            )}
                          </div>
                        ))
                    )}
                  </>
                )}

                {detailTab === 'files' && (
                  <div className="inset-group">
                    <div className="inset-row" style={{ background: 'var(--bg-surface-secondary)' }}>
                      <span className="inset-row-desc">
                        {t(locale, 'filesCountLabel', {
                          count: m.file_count,
                          size: formatBytes(m.total_size),
                        })}
                      </span>
                    </div>
                    <table className="apple-table">
                      <thead>
                        <tr>
                          <th>{t(locale, 'fieldSourcePath')}</th>
                          <th>Size</th>
                          <th>SHA-256</th>
                        </tr>
                      </thead>
                      <tbody>
                        {(m.entries || []).map((e) => (
                          <tr key={e.rel_path}>
                            <td className="mono selectable">
                              {e.rel_path}
                              {e.sensitive && (
                                <span className="pill pill-purple" style={{ marginLeft: 8 }}>
                                  {t(locale, 'sensitiveBadge')}
                                </span>
                              )}
                            </td>
                            <td className="tabular">{formatBytes(e.size)}</td>
                            <td className="mono" style={{ color: 'var(--text-tertiary)' }}>
                              {e.sha256 ? e.sha256.slice(0, 12) : e.is_symlink ? 'symlink' : '—'}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}

                {detailTab === 'versions' && (
                  <div className="version-timeline">
                    <div className="section-header" style={{ marginBottom: 2 }}>
                      <span className="section-title tabular">
                        {t(locale, 'versionCountPill', { count: fileVersions.length })}
                      </span>
                    </div>
                    {loadingVersions && fileVersions.length === 0 ? (
                      <div className="empty-state">
                        <div className="empty-state-desc">{t(locale, 'versionLoading')}</div>
                      </div>
                    ) : (
                      <>
                        {fileVersions.length <= 1 && (
                          <div className="inset-row-desc" style={{ padding: '2px 2px 6px' }}>
                            {t(locale, 'versionSingleHint')}
                          </div>
                        )}
                        {fileVersions.map((ver, idx) => {
                          const verNum = fileVersions.length - idx;
                          const prevVer = fileVersions[idx + 1];
                          const sizeDelta = prevVer ? ver.total_size - prevVer.total_size : 0;
                          const isCurrent = ver.snapshot_id === m.snapshot_id;
                          const isLatest = idx === 0;
                          const isComparing = compareVersionID === ver.snapshot_id;
                          const hasCloud = Boolean(ver.remotes && ver.remotes.length > 0);
                          return (
                            <div
                              key={ver.snapshot_id}
                              className={`version-card ${isCurrent ? 'is-current' : ''}`}
                            >
                              <div className="version-card-top">
                                <div className="version-card-meta tabular">
                                  <span className="pill pill-accent">
                                    {t(locale, 'versionBadge', { n: verNum })}
                                  </span>
                                  {isLatest && (
                                    <span className="pill pill-green">
                                      {t(locale, 'versionLatestBadge')}
                                    </span>
                                  )}
                                  {isCurrent && (
                                    <span className="pill">
                                      {t(locale, 'versionCurrentBadge')}
                                    </span>
                                  )}
                                  <span style={{ fontSize: 12, fontWeight: 600 }}>
                                    {formatDateTime(ver.created_at, locale)}
                                  </span>
                                  <span className="inset-row-desc">
                                    {formatBytes(ver.total_size)}
                                    {prevVer &&
                                      ` (${sizeDelta === 0 ? t(locale, 'versionDeltaSame') : `${sizeDelta > 0 ? '+' : '-'}${formatBytes(Math.abs(sizeDelta))}`})`}
                                  </span>
                                </div>
                                <div className="version-card-actions">
                                  {!isCurrent && (
                                    <>
                                      <button
                                        type="button"
                                        className="btn btn-sm"
                                        onClick={() => void handleToggleVersionCompare(ver.snapshot_id)}
                                      >
                                        {isComparing
                                          ? t(locale, 'versionHideCompareBtn')
                                          : t(locale, 'versionCompareBtn')}
                                      </button>
                                      <button
                                        type="button"
                                        className="btn btn-sm"
                                        onClick={() => {
                                          onSelectID(ver.snapshot_id);
                                          setDetailTab('details');
                                        }}
                                      >
                                        {t(locale, 'versionSwitchBtn')}
                                      </button>
                                    </>
                                  )}
                                  <button
                                    type="button"
                                    className="btn btn-sm btn-primary"
                                    onClick={() => {
                                      setRestoreTargetID(ver.snapshot_id);
                                      setRestoreTo('');
                                      setRestoreMirror(false);
                                      setRestoreSafety(true);
                                      setRestorePreview(null);
                                      setShowRestore(true);
                                    }}
                                  >
                                    <RestoreIcon size={12} />
                                    {t(locale, 'versionRestoreBtn')}
                                  </button>
                                </div>
                              </div>
                              <div className="detail-kv-badges">
                                <span className="pill">
                                  {retentionShortLabel(ver.retention_class, locale)}
                                </span>
                                <span className={`pill ${!ver.has_local_blobs ? 'pill-amber' : hasCloud ? 'pill-green' : 'pill-accent'}`}>
                                  {!ver.has_local_blobs
                                    ? t(locale, 'remoteOnlyBadge')
                                    : hasCloud
                                      ? t(locale, 'syncedBothBadge')
                                      : t(locale, 'localOnlyBadge')}
                                </span>
                                {ver.actor && (
                                  <span className="inset-row-desc">{ver.actor}</span>
                                )}
                                {ver.reason && (
                                  <span className="inset-row-desc">· {cleanReasonText(ver.reason)}</span>
                                )}
                              </div>
                              {isComparing && (
                                <div className="version-diff-wrap">
                                  {loadingVersionDiff ? (
                                    <div className="inset-row-desc">{t(locale, 'diffLoading')}</div>
                                  ) : versionDiffData && !versionDiffData.has_changes ? (
                                    <div className="inset-row-desc">{t(locale, 'diffCleanTitle')}</div>
                                  ) : versionDiffData ? (
                                    versionDiffData.entries
                                      .filter((e) => e.status !== 'unchanged')
                                      .map((entry) => (
                                        <div key={entry.rel_path} className="diff-block">
                                          <div className="diff-block-header">
                                            <span>{entry.rel_path}</span>
                                            <span
                                              className={`pill ${
                                                entry.status === 'modified'
                                                  ? 'pill-amber'
                                                  : entry.status === 'missing'
                                                    ? 'pill-red'
                                                    : 'pill-green'
                                              }`}
                                            >
                                              {entry.status === 'modified'
                                                ? t(locale, 'diffStatusModified')
                                                : entry.status === 'missing'
                                                  ? t(locale, 'diffStatusMissing')
                                                  : entry.status === 'extra'
                                                    ? t(locale, 'diffStatusExtra')
                                                    : t(locale, 'diffStatusTypeChanged')}
                                            </span>
                                          </div>
                                          {entry.unified_diff ? (
                                            <pre className="diff-pre selectable">
                                              {entry.unified_diff.split('\n').map((line, lIdx) => {
                                                let cls = 'diff-line';
                                                if (line.startsWith('+') && !line.startsWith('+++')) cls += ' add';
                                                else if (line.startsWith('-') && !line.startsWith('---')) cls += ' del';
                                                else if (line.startsWith('@@')) cls += ' hunk';
                                                return (
                                                  <div key={lIdx} className={cls}>
                                                    {line}
                                                  </div>
                                                );
                                              })}
                                            </pre>
                                          ) : (
                                            <div style={{ padding: '10px 12px', fontSize: 12, color: 'var(--text-secondary)' }}>
                                              {entry.binary ? t(locale, 'diffBinaryNote') : entry.summary || entry.status}
                                            </div>
                                          )}
                                        </div>
                                      ))
                                  ) : null}
                                </div>
                              )}
                            </div>
                          );
                        })}
                      </>
                    )}
                  </div>
                )}
              </div>
            </>
          )}
        </div>
      </div>

      {/* Delete / Free Local Space Sheet (Single or Batch) */}
      {showDeleteConfirm && (deleteTargetMode === 'batch' ? checkedIDs.length > 0 : Boolean(m)) && (
        <div
          className="sheet-backdrop"
          onClick={() => {
            if (!deleting) setShowDeleteConfirm(false);
          }}
        >
          <div className="sheet sheet-sm" onClick={(e) => e.stopPropagation()} role="dialog">
            <div className="sheet-header">
              <div className="sheet-title">
                {deleteTargetMode === 'batch'
                  ? canFreeLocal
                    ? t(locale, 'batchDeleteConfirmTitleBoth', { count: checkedIDs.length })
                    : isPureCloudOnly
                      ? t(locale, 'batchDeleteConfirmTitleCloudOnly', { count: checkedIDs.length })
                      : t(locale, 'batchDeleteConfirmTitle', { count: checkedIDs.length })
                  : canFreeLocal
                    ? t(locale, 'deleteConfirmTitleBoth')
                    : isPureCloudOnly
                      ? t(locale, 'deleteConfirmTitleCloudOnly')
                      : t(locale, 'deleteConfirmTitle')}
              </div>
            </div>
            <div className="sheet-body" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <p style={{ margin: 0, color: 'var(--text-secondary)', fontSize: 13 }}>
                {canFreeLocal
                  ? t(locale, 'deleteConfirmBodyChoose', { remotes: deleteDialogRemotes.join(', ') })
                  : isPureCloudOnly
                    ? t(locale, 'deleteConfirmBodyCloudOnly', { remotes: deleteDialogRemotes.join(', ') })
                    : deleteDialogRemotes.length > 0
                      ? t(locale, 'deleteConfirmBodyMixed', { remotes: deleteDialogRemotes.join(', ') })
                      : t(locale, 'deleteConfirmBodyLocalOnly')}
              </p>

              {deleteTargetMode === 'batch' ? (
                <div className="mono" style={{ color: 'var(--text-tertiary)', fontSize: 12, lineHeight: 1.55 }}>
                  {checkedItems.slice(0, 4).map((it) => (
                    <div key={it.snapshot_id} style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                      {basename(it.source_path)} · {it.snapshot_id.slice(0, 12)}
                    </div>
                  ))}
                  {checkedItems.length > 4 && (
                    <div>{t(locale, 'batchDeleteMoreFiles', { count: checkedItems.length - 4 })}</div>
                  )}
                </div>
              ) : (
                m && (
                  <div className="mono" style={{ color: 'var(--text-tertiary)', fontSize: 12 }}>
                    {basename(m.source_path)} · {m.snapshot_id}
                  </div>
                )
              )}

              {canFreeLocal && (
                <div className="delete-mode-list" role="radiogroup">
                  <button
                    type="button"
                    role="radio"
                    aria-checked={deleteActionMode === 'free_local'}
                    disabled={deleting}
                    className={`delete-mode-card ${deleteActionMode === 'free_local' ? 'active' : ''}`}
                    onClick={() => setDeleteActionMode('free_local')}
                  >
                    <span className="delete-radio">
                      {deleteActionMode === 'free_local' && <span className="delete-radio-dot" />}
                    </span>
                    <div className="inset-row-label">
                      <div className="inset-row-title">{t(locale, 'deleteModeFreeLocalTitle')}</div>
                      <div className="inset-row-desc">
                        {t(locale, 'deleteModeFreeLocalDesc', {
                          remotes: deleteDialogRemotes.join(', '),
                        })}
                      </div>
                    </div>
                  </button>

                  <button
                    type="button"
                    role="radio"
                    aria-checked={deleteActionMode === 'delete'}
                    disabled={deleting}
                    className={`delete-mode-card danger ${deleteActionMode === 'delete' ? 'active' : ''}`}
                    onClick={() => setDeleteActionMode('delete')}
                  >
                    <span className="delete-radio">
                      {deleteActionMode === 'delete' && <span className="delete-radio-dot" />}
                    </span>
                    <div className="inset-row-label">
                      <div className="inset-row-title">{t(locale, 'deleteModeDeleteAllTitle')}</div>
                      <div className="inset-row-desc">
                        {t(locale, 'deleteModeDeleteAllDesc', {
                          remotes: deleteDialogRemotes.join(', '),
                        })}
                      </div>
                    </div>
                  </button>
                </div>
              )}
            </div>
            <div className="sheet-footer">
              <div className="sheet-footer-right">
                <button
                  type="button"
                  className="btn"
                  disabled={deleting}
                  onClick={() => setShowDeleteConfirm(false)}
                >
                  {t(locale, 'cancel')}
                </button>
                <button
                  type="button"
                  className={`btn ${canFreeLocal && deleteActionMode === 'free_local' ? 'btn-primary' : 'btn-danger-solid'}`}
                  disabled={deleting}
                  onClick={handleDelete}
                >
                  {deleting
                    ? t(locale, 'deletingBtn')
                    : canFreeLocal && deleteActionMode === 'free_local'
                      ? t(locale, 'confirmFreeLocalBtn')
                      : isPureCloudOnly
                        ? t(locale, 'confirmDeleteCloudBtn')
                        : deleteDialogRemotes.length > 0
                          ? t(locale, 'confirmDeleteBoth')
                          : t(locale, 'confirmDelete')}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Safe Restore Sheet */}
      {showRestore && m && (
        <div className="sheet-backdrop" onClick={() => setShowRestore(false)}>
          <div className="sheet" onClick={(e) => e.stopPropagation()} role="dialog">
            <div className="sheet-header">
              <div>
                <div className="sheet-title">{t(locale, 'restoreTitle')}</div>
                <div className="sheet-subtitle">{t(locale, 'restoreSubtitle')}</div>
              </div>
              <button type="button" className="btn btn-ghost btn-icon" onClick={() => setShowRestore(false)}>
                <CloseIcon size={16} />
              </button>
            </div>
            <div className="sheet-body">
              <div className="form-stack">
                <div className="field">
                  <label className="field-label">{t(locale, 'restoreTargetLabel')}</label>
                  <div className="input-row">
                    <input
                      className="input input-mono"
                      placeholder={m.source_path}
                      value={restoreTo}
                      onChange={(e) => setRestoreTo(e.target.value)}
                    />
                    {isWailsRuntime() && (
                      <button
                        type="button"
                        className="btn"
                        onClick={async () => {
                          const p = await api.pickDirectory(t(locale, 'chooseFolder'));
                          if (p) setRestoreTo(p);
                        }}
                      >
                        <FolderIcon size={14} />
                      </button>
                    )}
                  </div>
                  <span className="field-hint">{t(locale, 'restoreTargetHint')}</span>
                </div>

                {m.source_type === 'dir' && (
                  <div className="inset-group">
                    <div className="inset-row">
                      <div className="inset-row-label">
                        <div className="inset-row-title">
                          {restoreMirror ? t(locale, 'restoreMirrorMode') : t(locale, 'restoreOverlayMode')}
                        </div>
                        <div className="inset-row-desc">
                          {restoreMirror ? t(locale, 'restoreMirrorDesc') : t(locale, 'restoreOverlayDesc')}
                        </div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={restoreMirror}
                        className={`apple-switch ${restoreMirror ? 'checked' : ''}`}
                        onClick={() => setRestoreMirror((v) => !v)}
                      >
                        <span className="apple-switch-knob" />
                      </button>
                    </div>
                  </div>
                )}

                <div className="inset-group">
                  <div className="inset-row">
                    <div className="inset-row-label">
                      <div className="inset-row-title">{t(locale, 'restoreSafetyToggle')}</div>
                    </div>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={restoreSafety}
                      className={`apple-switch ${restoreSafety ? 'checked' : ''}`}
                      onClick={() => setRestoreSafety((v) => !v)}
                    >
                      <span className="apple-switch-knob" />
                    </button>
                  </div>
                </div>

                {restorePreview && (
                  <div className="policy-card backup">
                    <div className="policy-head">{t(locale, 'restorePreviewResult')}</div>
                    <div className="policy-reason">
                      {t(locale, 'restoreWillWrite', {
                        count:
                          (restorePreview.restored_files?.length || 0) +
                          (restorePreview.restored_symlinks?.length || 0),
                      })}
                      {(restorePreview.deleted_files?.length || 0) > 0 &&
                        ` · ${t(locale, 'restoreWillDelete', {
                          count: restorePreview.deleted_files?.length || 0,
                        })}`}
                    </div>
                  </div>
                )}
              </div>
            </div>
            <div className="sheet-footer">
              <button
                type="button"
                className="btn"
                disabled={restoreBusy}
                onClick={() => runRestore(true)}
              >
                {t(locale, 'restorePreviewBtn')}
              </button>
              <div className="sheet-footer-right">
                <button type="button" className="btn" onClick={() => setShowRestore(false)}>
                  {t(locale, 'cancel')}
                </button>
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={restoreBusy}
                  onClick={() => runRestore(false)}
                >
                  {t(locale, 'restoreApplyBtn')}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
