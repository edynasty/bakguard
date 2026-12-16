import {
  basename,
  connectorTypeLabel,
  formatBytes,
  formatRelativeTime,
  retentionLabel,
  t,
} from '../i18n';
import type { ConnectorTestResponse, Locale, OverviewResponse } from '../types';
import {
  ConnectorCategoryIcon,
  FileIcon,
  FolderIcon,
  LockIcon,
  PlugIcon,
  ScanBroomIcon,
  UploadCloudIcon,
} from './Icons';

interface Props {
  locale: Locale;
  overview: OverviewResponse;
  testResults: Record<string, ConnectorTestResponse>;
  syncingAll: boolean;
  onBackupFile: () => void;
  onBackupFolder: () => void;
  onAddConnector: () => void;
  onOpenScan: () => void;
  onOpenConnectors: () => void;
  onOpenSnapshot: (id: string) => void;
  onViewAllSnapshots: () => void;
  onSyncAllPush: () => void;
  onSyncSingle: (name: string) => void;
}

export function OverviewView({
  locale,
  overview,
  testResults,
  syncingAll,
  onBackupFile,
  onBackupFolder,
  onAddConnector,
  onOpenScan,
  onOpenConnectors,
  onOpenSnapshot,
  onViewAllSnapshots,
  onSyncAllPush,
  onSyncSingle,
}: Props) {
  const { stats, connectors, recent_snapshots } = overview;
  const savedPct =
    stats.total_logical_size > 0 && stats.unique_blob_size <= stats.total_logical_size
      ? Math.round(((stats.total_logical_size - stats.unique_blob_size) / stats.total_logical_size) * 100)
      : 0;

  return (
    <div className="content-scroll">
      <div className="overview-stack">
        {/* KPI Strip */}
        <div className="stats-grid">
          <div className="stat-card">
            <div className="stat-label">
              <span>{t(locale, 'statSnapshots')}</span>
              <span className={`pill ${overview.encrypted ? 'pill-green' : 'pill-amber'}`}>
                <LockIcon size={10} />
                {overview.encrypted ? t(locale, 'encrypted') : t(locale, 'unencrypted')}
              </span>
            </div>
            <div className="stat-value">{stats.snapshot_count}</div>
            <div className="stat-sub">
              {stats.total_file_count} {locale === 'zh-CN' ? '个文件版本' : 'tracked files'}
            </div>
          </div>

          <div className="stat-card">
            <div className="stat-label">
              <span>{t(locale, 'statDedupSize')}</span>
              {savedPct > 0 && (
                <span className="pill pill-accent">
                  {t(locale, 'statSavedSpace', { pct: savedPct })}
                </span>
              )}
            </div>
            <div className="stat-value">{formatBytes(stats.unique_blob_size)}</div>
            <div className="stat-sub">
              {locale === 'zh-CN' ? '逻辑总量 ' : 'Logical '}
              {formatBytes(stats.total_logical_size)}
            </div>
          </div>

          <div className="stat-card">
            <div className="stat-label">
              <span>{t(locale, 'statConnectors')}</span>
            </div>
            <div className="stat-value">{connectors.length}</div>
            <div className="stat-sub">
              {overview.auto_sync_remotes.length}{' '}
              {locale === 'zh-CN' ? '个自动同步' : 'auto-sync enabled'}
            </div>
          </div>

          <div className="stat-card">
            <div className="stat-label">
              <span>{t(locale, 'statSensitive')}</span>
            </div>
            <div className="stat-value">{stats.sensitive_count}</div>
            <div className="stat-sub">
              {locale === 'zh-CN' ? '云端强制密文保护' : 'Encrypted sync enforced'}
            </div>
          </div>
        </div>

        {/* Quick Actions */}
        <section>
          <div className="section-header">
            <span className="section-title">{t(locale, 'quickActions')}</span>
          </div>
          <div className="quick-actions-grid">
            <button type="button" className="quick-card" onClick={onBackupFile}>
              <span className="quick-card-icon" style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}>
                <FileIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickBackupFile')}</div>
              <div className="quick-card-desc">{t(locale, 'quickBackupFileDesc')}</div>
            </button>

            <button type="button" className="quick-card" onClick={onBackupFolder}>
              <span className="quick-card-icon" style={{ background: 'var(--green-soft)', color: 'var(--green)' }}>
                <FolderIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickBackupFolder')}</div>
              <div className="quick-card-desc">{t(locale, 'quickBackupFolderDesc')}</div>
            </button>

            <button type="button" className="quick-card" onClick={onAddConnector}>
              <span className="quick-card-icon" style={{ background: 'var(--purple-soft)', color: 'var(--purple)' }}>
                <PlugIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickAddConnector')}</div>
              <div className="quick-card-desc">{t(locale, 'quickAddConnectorDesc')}</div>
            </button>

            <button type="button" className="quick-card" onClick={onOpenScan}>
              <span className="quick-card-icon" style={{ background: 'var(--amber-soft)', color: 'var(--amber)' }}>
                <ScanBroomIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickScanLegacy')}</div>
              <div className="quick-card-desc">{t(locale, 'quickScanLegacyDesc')}</div>
            </button>
          </div>
        </section>

        {/* Recent Snapshots + Connectors */}
        <div className="overview-split">
          <section>
            <div className="section-header">
              <span className="section-title">{t(locale, 'recentSnapshots')}</span>
              <button type="button" className="btn btn-ghost btn-sm" onClick={onViewAllSnapshots}>
                {t(locale, 'viewAllSnapshots')}
              </button>
            </div>

            {recent_snapshots.length === 0 ? (
              <div className="card">
                <div className="empty-state" style={{ padding: '28px 16px' }}>
                  <div className="empty-state-title">{t(locale, 'emptySnapshotsTitle')}</div>
                  <div className="empty-state-desc">{t(locale, 'emptySnapshotsDesc')}</div>
                </div>
              </div>
            ) : (
              <div className="inset-group">
                {recent_snapshots.map((snap) => (
                  <div
                    key={snap.snapshot_id}
                    className="inset-row"
                    style={{ cursor: 'pointer' }}
                    onClick={() => onOpenSnapshot(snap.snapshot_id)}
                  >
                    <div className="inset-row-label">
                      <div className="inset-row-title" style={{ display: 'flex', alignItems: 'center', gap: 7 }}>
                        <span>{basename(snap.source_path)}</span>
                        {snap.sensitive && (
                          <span className="pill pill-purple">{t(locale, 'sensitiveBadge')}</span>
                        )}
                      </div>
                      <div className="inset-row-desc">
                        {snap.reason || snap.source_path}
                      </div>
                    </div>
                    <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-end', gap: 3, flexShrink: 0 }}>
                      <span className="pill">{retentionLabel(snap.retention_class, locale)}</span>
                      <span className="snap-row-time">{formatRelativeTime(snap.created_at, locale)}</span>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>

          <section>
            <div className="section-header">
              <span className="section-title">{t(locale, 'connectorsOverview')}</span>
              <div style={{ display: 'flex', gap: 6 }}>
                {connectors.length > 0 && (
                  <button
                    type="button"
                    className="btn btn-sm"
                    disabled={syncingAll}
                    onClick={onSyncAllPush}
                  >
                    <UploadCloudIcon size={13} />
                    {syncingAll ? t(locale, 'syncing') : t(locale, 'syncAllPush')}
                  </button>
                )}
                <button type="button" className="btn btn-ghost btn-sm" onClick={onOpenConnectors}>
                  {t(locale, 'manageAll')}
                </button>
              </div>
            </div>

            {connectors.length === 0 ? (
              <div className="card">
                <div className="empty-state" style={{ padding: '26px 14px' }}>
                  <div className="empty-state-title">{t(locale, 'noConnectorsTitle')}</div>
                  <div className="empty-state-desc">{t(locale, 'noConnectorsDesc')}</div>
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    style={{ marginTop: 6 }}
                    onClick={onAddConnector}
                  >
                    {t(locale, 'addConnector')}
                  </button>
                </div>
              </div>
            ) : (
              <div className="inset-group">
                {connectors.map((c) => {
                  const tr = testResults[c.name];
                  return (
                    <div key={c.name} className="inset-row">
                      <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
                        <div className={`connector-icon ${c.category}`} style={{ width: 32, height: 32 }}>
                          <ConnectorCategoryIcon category={c.category} size={15} />
                        </div>
                        <div className="inset-row-label">
                          <div className="inset-row-title" style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                            <span>{c.name}</span>
                            {tr && (
                              <span className={`status-dot ${tr.ok ? 'ok' : 'err'}`} />
                            )}
                          </div>
                          <div className="inset-row-desc" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                            {connectorTypeLabel(c.type, locale)} · {c.target}
                          </div>
                        </div>
                      </div>
                      <button
                        type="button"
                        className="btn btn-sm"
                        onClick={() => onSyncSingle(c.name)}
                      >
                        {t(locale, 'push')}
                      </button>
                    </div>
                  );
                })}
              </div>
            )}
          </section>
        </div>
      </div>
    </div>
  );
}
