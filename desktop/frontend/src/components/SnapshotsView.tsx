import { useEffect, useRef, useState } from 'react';
import { api, isWailsRuntime } from '../api';
import {
  basename,
  formatBytes,
  formatDateTime,
  formatRelativeTime,
  retentionLabel,
  t,
} from '../i18n';
import type {
  DiffResult,
  Locale,
  RestoreResult,
  SnapshotDetailResponse,
  SnapshotSummary,
} from '../types';
import {
  CheckCircleIcon,
  CloseIcon,
  CopyIcon,
  FolderIcon,
  LockIcon,
  RestoreIcon,
  TrashIcon,
} from './Icons';

interface Props {
  locale: Locale;
  searchQuery: string;
  selectedID: string;
  onSelectID: (id: string) => void;
  refreshToken: number;
  onChanged: () => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

type FilterKind = 'all' | 'milestone' | 'working' | 'ephemeral' | 'archive' | 'sensitive' | 'remote';
type DetailTab = 'details' | 'diff' | 'files';

export function SnapshotsView({
  locale,
  searchQuery,
  selectedID,
  onSelectID,
  refreshToken,
  onChanged,
  onNotify,
}: Props) {
  const [filter, setFilter] = useState<FilterKind>('all');
  const [items, setItems] = useState<SnapshotSummary[]>([]);
  const [loadingList, setLoadingList] = useState(false);

  const [detail, setDetail] = useState<SnapshotDetailResponse | null>(null);
  const [detailTab, setDetailTab] = useState<DetailTab>('details');
  const [diffData, setDiffData] = useState<DiffResult | null>(null);
  const [loadingDiff, setLoadingDiff] = useState(false);
  const [copied, setCopied] = useState(false);

  // Modals
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false);
  const [deleting, setDeleting] = useState(false);

  const [showRestore, setShowRestore] = useState(false);
  const [restoreTo, setRestoreTo] = useState('');
  const [restoreMirror, setRestoreMirror] = useState(false);
  const [restoreSafety, setRestoreSafety] = useState(true);
  const [restoreBusy, setRestoreBusy] = useState(false);
  const [restorePreview, setRestorePreview] = useState<RestoreResult | null>(null);
  const selectedIDRef = useRef(selectedID);
  selectedIDRef.current = selectedID;

  useEffect(() => {
    let active = true;
    const load = async () => {
      setLoadingList(true);
      try {
        const cls =
          filter === 'milestone' || filter === 'working' || filter === 'ephemeral' || filter === 'archive'
            ? filter
            : '';
        const res = await api.listSnapshots({ q: searchQuery, class: cls, limit: 200 });
        if (!active) return;
        let list = res.snapshots || [];
        if (filter === 'sensitive') list = list.filter((s) => s.sensitive);
        if (filter === 'remote') list = list.filter((s) => !s.has_local_blobs);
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
  }, [searchQuery, filter, refreshToken, onNotify, onSelectID]);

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
  }, [selectedID, refreshToken, onNotify]);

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

  const handleDelete = async () => {
    if (!detail) return;
    setDeleting(true);
    try {
      await api.deleteSnapshot(detail.manifest.snapshot_id);
      setShowDeleteConfirm(false);
      onSelectID('');
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setDeleting(false);
    }
  };

  const runRestore = async (dryRun: boolean) => {
    if (!detail) return;
    setRestoreBusy(true);
    try {
      const res = await api.restoreSnapshot({
        snapshot_id: detail.manifest.snapshot_id,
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

  const filters: { id: FilterKind; label: string }[] = [
    { id: 'all', label: t(locale, 'filterAll') },
    { id: 'milestone', label: t(locale, 'filterMilestone') },
    { id: 'working', label: t(locale, 'filterWorking') },
    { id: 'ephemeral', label: t(locale, 'filterEphemeral') },
    { id: 'archive', label: t(locale, 'filterArchive') },
    { id: 'sensitive', label: t(locale, 'filterSensitive') },
    { id: 'remote', label: t(locale, 'filterRemoteOnly') },
  ];

  const m = detail?.manifest;

  return (
    <div className="content-fill">
      <div className="snapshots-layout">
        {/* Left List */}
        <div className="snapshots-list-pane">
          <div className="filter-bar">
            {filters.map((f) => (
              <button
                key={f.id}
                type="button"
                className={`filter-chip ${filter === f.id ? 'active' : ''}`}
                onClick={() => setFilter(f.id)}
              >
                {f.label}
              </button>
            ))}
          </div>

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
              items.map((item) => (
                <button
                  key={item.snapshot_id}
                  type="button"
                  className={`snap-row ${item.snapshot_id === selectedID ? 'selected' : ''}`}
                  onClick={() => {
                    onSelectID(item.snapshot_id);
                    setDetailTab('details');
                  }}
                >
                  <div className="snap-row-top">
                    <span className="snap-row-name">{basename(item.source_path)}</span>
                    <span className="snap-row-time">{formatRelativeTime(item.created_at, locale)}</span>
                  </div>
                  <div className="snap-row-reason">{item.reason || item.source_path}</div>
                  <div className="snap-row-meta">
                    <span className="pill">{retentionLabel(item.retention_class, locale)}</span>
                    <span className="pill tabular">{formatBytes(item.total_size)}</span>
                    {item.sensitive && (
                      <span className="pill pill-purple">{t(locale, 'sensitiveBadge')}</span>
                    )}
                    {!item.has_local_blobs && (
                      <span className="pill pill-amber">{t(locale, 'remoteOnlyBadge')}</span>
                    )}
                  </div>
                </button>
              ))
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
                <div style={{ minWidth: 0 }}>
                  <div className="inspector-title">{basename(m.source_path)}</div>
                  <div className="inspector-path selectable">{m.source_path}</div>
                </div>
                <div className="inspector-actions">
                  <button type="button" className="btn btn-sm" onClick={handleCopyID}>
                    <CopyIcon size={13} />
                    {copied ? t(locale, 'copied') : t(locale, 'copyID')}
                  </button>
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
                    onClick={() => setShowDeleteConfirm(true)}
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
                </div>

                <span className="mono" style={{ color: 'var(--text-tertiary)' }}>
                  {m.snapshot_id}
                </span>
              </div>

              <div className="inspector-body">
                {detailTab === 'details' && (
                  <div className="inset-group">
                    <div className="inset-row">
                      <span className="inset-row-desc">{t(locale, 'fieldReason')}</span>
                      <span className="inset-row-title">{m.reason || '—'}</span>
                    </div>
                    <div className="inset-row">
                      <span className="inset-row-desc">{t(locale, 'fieldCreatedAt')}</span>
                      <span className="inset-row-title tabular">{formatDateTime(m.created_at, locale)}</span>
                    </div>
                    <div className="inset-row">
                      <span className="inset-row-desc">{t(locale, 'fieldRetention')}</span>
                      <span className="pill pill-accent">{retentionLabel(m.retention_class, locale)}</span>
                    </div>
                    <div className="inset-row">
                      <span className="inset-row-desc">{t(locale, 'fieldActor')}</span>
                      <span className="inset-row-title">
                        {m.actor || 'human'} {m.origin && m.origin !== m.actor ? `(${m.origin})` : ''}
                      </span>
                    </div>
                    <div className="inset-row">
                      <span className="inset-row-desc">{t(locale, 'fieldHost')}</span>
                      <span className="mono">
                        {m.hostname || m.host_id} ({m.os})
                      </span>
                    </div>
                    <div className="inset-row">
                      <span className="inset-row-desc">{t(locale, 'fieldGit')}</span>
                      <span className="mono">
                        {m.git?.is_repo
                          ? `${m.git.branch || 'HEAD'} · ${(m.git.commit || '').slice(0, 8)} ${
                              m.git.dirty ? '(dirty)' : '(clean)'
                            }`
                          : t(locale, 'gitUntracked')}
                      </span>
                    </div>
                    <div className="inset-row">
                      <span className="inset-row-desc">{t(locale, 'fieldStorage')}</span>
                      <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', justifyContent: 'flex-end' }}>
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
                    {m.tags && m.tags.length > 0 && (
                      <div className="inset-row">
                        <span className="inset-row-desc">{t(locale, 'fieldTags')}</span>
                        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                          {m.tags.map((tag) => (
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
              </div>
            </>
          )}
        </div>
      </div>

      {/* Delete Confirm Sheet */}
      {showDeleteConfirm && m && (
        <div className="sheet-backdrop" onClick={() => setShowDeleteConfirm(false)}>
          <div className="sheet sheet-sm" onClick={(e) => e.stopPropagation()} role="dialog">
            <div className="sheet-header">
              <div className="sheet-title">{t(locale, 'deleteConfirmTitle')}</div>
            </div>
            <div className="sheet-body">
              <p style={{ margin: 0, color: 'var(--text-secondary)', fontSize: 13 }}>
                {t(locale, 'deleteConfirmBody')}
              </p>
              <div className="mono" style={{ marginTop: 10, color: 'var(--text-tertiary)' }}>
                {basename(m.source_path)} · {m.snapshot_id}
              </div>
            </div>
            <div className="sheet-footer">
              <div className="sheet-footer-right">
                <button type="button" className="btn" onClick={() => setShowDeleteConfirm(false)}>
                  {t(locale, 'cancel')}
                </button>
                <button
                  type="button"
                  className="btn btn-danger-solid"
                  disabled={deleting}
                  onClick={handleDelete}
                >
                  {t(locale, 'confirmDelete')}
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
