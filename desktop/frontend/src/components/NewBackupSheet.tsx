import { useEffect, useState } from 'react';
import { api, isWailsRuntime } from '../api';
import { formatBytes, retentionLabel, t } from '../i18n';
import type { CheckPathResponse, Locale, RetentionClass } from '../types';
import { AlertIcon, CheckCircleIcon, CloseIcon, FileIcon, FolderIcon, LockIcon } from './Icons';

interface Props {
  locale: Locale;
  initialPath?: string;
  initialPickMode?: 'file' | 'folder' | null;
  defaultRetention: RetentionClass;
  hasAutoSyncRemotes: boolean;
  onClose: () => void;
  onSaved: (snapshotID: string, warning?: string) => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

const RETENTION_OPTIONS: RetentionClass[] = ['ephemeral', 'working', 'milestone', 'archive'];

export function NewBackupSheet({
  locale,
  initialPath = '',
  initialPickMode = null,
  defaultRetention,
  hasAutoSyncRemotes,
  onClose,
  onSaved,
  onNotify,
}: Props) {
  const [path, setPath] = useState(initialPath);
  const [reason, setReason] = useState('');
  const [retention, setRetention] = useState<RetentionClass>(defaultRetention || 'working');
  const [tagsRaw, setTagsRaw] = useState('');
  const [autoSync, setAutoSync] = useState(hasAutoSyncRemotes);
  const [checking, setChecking] = useState(false);
  const [checkResult, setCheckResult] = useState<CheckPathResponse | null>(null);
  const [checkErr, setCheckErr] = useState('');
  const [saving, setSaving] = useState(false);

  const pickFile = async () => {
    const picked = await api.pickFile(t(locale, 'chooseFile'));
    if (picked) setPath(picked);
  };

  const pickFolder = async () => {
    const picked = await api.pickDirectory(t(locale, 'chooseFolder'));
    if (picked) setPath(picked);
  };

  useEffect(() => {
    if (!isWailsRuntime() || !initialPickMode) return;
    if (initialPickMode === 'file') void pickFile();
    if (initialPickMode === 'folder') void pickFolder();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const trimmed = path.trim();
    if (!trimmed) {
      setCheckResult(null);
      setCheckErr('');
      return;
    }
    const timer = window.setTimeout(async () => {
      setChecking(true);
      setCheckErr('');
      try {
        const res = await api.checkPath(trimmed);
        setCheckResult(res);
      } catch (err) {
        setCheckResult(null);
        setCheckErr(err instanceof Error ? err.message : String(err));
      } finally {
        setChecking(false);
      }
    }, 280);
    return () => window.clearTimeout(timer);
  }, [path]);

  const handleSave = async () => {
    if (!path.trim()) return;
    setSaving(true);
    try {
      const tags = tagsRaw
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await api.saveSnapshot({
        path: path.trim(),
        reason: reason.trim(),
        retention_class: retention,
        tags,
        auto_sync: autoSync,
      });
      onSaved(res.manifest.snapshot_id, res.sync_warning);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setSaving(false);
    }
  };

  const verdict = checkResult?.policy?.verdict || '';
  const isBackupVerdict = verdict === 'BACKUP_REQUIRED' || verdict === 'BACKUP_RECOMMENDED';
  const isSkipVerdict =
    verdict === 'SKIP' || verdict === 'ALREADY_BACKED_UP' || verdict === 'OPTIONAL_EPHEMERAL';
  const isAdoptVerdict = verdict === 'ADOPT_RECOMMENDED';
  const verdictTone =
    checkResult?.policy?.sensitive
      ? 'sensitive'
      : isBackupVerdict
        ? 'backup'
        : isSkipVerdict || isAdoptVerdict
          ? 'skip'
          : '';

  return (
    <div className="sheet-backdrop" onClick={onClose}>
      <div className="sheet" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true">
        <div className="sheet-header">
          <div>
            <div className="sheet-title">{t(locale, 'newBackupTitle')}</div>
            <div className="sheet-subtitle">{t(locale, 'newBackupSubtitle')}</div>
          </div>
          <button type="button" className="btn btn-ghost btn-icon" onClick={onClose}>
            <CloseIcon size={16} />
          </button>
        </div>

        <div className="sheet-body">
          <div className="form-stack">
            <div className="field">
              <label className="field-label">{t(locale, 'targetPathLabel')}</label>
              <div className="input-row">
                <input
                  className="input input-mono"
                  placeholder={t(locale, 'targetPathPlaceholder')}
                  value={path}
                  onChange={(e) => setPath(e.target.value)}
                  autoFocus
                />
                {isWailsRuntime() && (
                  <>
                    <button type="button" className="btn" onClick={pickFile}>
                      <FileIcon size={14} />
                      {t(locale, 'pickFileBtn')}
                    </button>
                    <button type="button" className="btn" onClick={pickFolder}>
                      <FolderIcon size={14} />
                      {t(locale, 'pickDirBtn')}
                    </button>
                  </>
                )}
              </div>
            </div>

            {checking && (
              <div className="policy-card">
                <div className="policy-reason">{t(locale, 'checkingPolicy')}</div>
              </div>
            )}

            {checkErr && !checking && (
              <div className="policy-card" style={{ background: 'var(--red-soft)', borderColor: 'transparent' }}>
                <div className="policy-head" style={{ color: 'var(--red)' }}>
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                    <AlertIcon size={15} />
                    {checkErr}
                  </span>
                </div>
              </div>
            )}

            {checkResult && !checking && (
              <div className={`policy-card ${verdictTone}`}>
                <div className="policy-head">
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                    {checkResult.policy.sensitive ? (
                      <LockIcon size={15} />
                    ) : isBackupVerdict ? (
                      <CheckCircleIcon size={15} />
                    ) : (
                      <AlertIcon size={15} />
                    )}
                    {isBackupVerdict
                      ? t(locale, 'verdictBackup')
                      : isSkipVerdict
                        ? t(locale, 'verdictSkip')
                        : isAdoptVerdict
                          ? t(locale, 'verdictAdopt')
                          : verdict}
                  </span>
                  <div style={{ display: 'flex', gap: 6 }}>
                    <span className="pill">
                      {checkResult.policy.git?.is_repo
                        ? checkResult.policy.git.dirty
                          ? t(locale, 'gitDirty')
                          : t(locale, 'gitClean')
                        : t(locale, 'gitUntracked')}
                    </span>
                    {!checkResult.is_dir && checkResult.size > 0 && (
                      <span className="pill tabular">{formatBytes(checkResult.size)}</span>
                    )}
                  </div>
                </div>
                <div className="policy-reason">{checkResult.policy.reason}</div>
                {checkResult.policy.sensitive && (
                  <div className="policy-reason" style={{ color: 'var(--purple)', fontWeight: 500 }}>
                    {t(locale, 'verdictSensitive')}
                  </div>
                )}
              </div>
            )}

            <div className="field">
              <label className="field-label">{t(locale, 'reasonLabel')}</label>
              <input
                className="input"
                placeholder={t(locale, 'reasonPlaceholder')}
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </div>

            <div className="field">
              <label className="field-label">{t(locale, 'retentionLabel')}</label>
              <div className="segmented" style={{ width: 'fit-content' }}>
                {RETENTION_OPTIONS.map((opt) => (
                  <button
                    key={opt}
                    type="button"
                    className={`seg-btn ${retention === opt ? 'active' : ''}`}
                    onClick={() => setRetention(opt)}
                  >
                    {retentionLabel(opt, locale)}
                  </button>
                ))}
              </div>
            </div>

            <div className="field">
              <label className="field-label">{t(locale, 'tagsLabel')}</label>
              <input
                className="input"
                placeholder={t(locale, 'tagsPlaceholder')}
                value={tagsRaw}
                onChange={(e) => setTagsRaw(e.target.value)}
              />
            </div>

            {hasAutoSyncRemotes && (
              <div className="inset-group">
                <div className="inset-row">
                  <div className="inset-row-label">
                    <div className="inset-row-title">{t(locale, 'autoSyncLabel')}</div>
                  </div>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={autoSync}
                    className={`apple-switch ${autoSync ? 'checked' : ''}`}
                    onClick={() => setAutoSync((v) => !v)}
                  >
                    <span className="apple-switch-knob" />
                  </button>
                </div>
              </div>
            )}
          </div>
        </div>

        <div className="sheet-footer">
          <div className="sheet-footer-right">
            <button type="button" className="btn" onClick={onClose}>
              {t(locale, 'cancel')}
            </button>
            <button
              type="button"
              className="btn btn-primary"
              disabled={saving || !path.trim()}
              onClick={handleSave}
            >
              {saving ? t(locale, 'saving') : t(locale, 'saveSnapshotBtn')}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
