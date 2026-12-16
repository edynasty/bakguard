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
  ArrowsExchangeIcon,
  ConnectorBrandIcon,
  HardDriveIcon,
  LockIcon,
  PlugIcon,
  ScanBroomIcon,
  SparkleIcon,
  UploadCloudIcon,
} from './Icons';

interface Props {
  locale: Locale;
  overview: OverviewResponse;
  testResults: Record<string, ConnectorTestResponse>;
  syncingAll: boolean;
  onAddLocation: () => void;
  onOpenAgents: () => void;
  onOpenMigrateTransfer: () => void;
  onOpenMigrateRelocate: () => void;
  onOpenMigrateAdopt: () => void;
  onOpenLocations: () => void;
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
  onAddLocation,
  onOpenAgents,
  onOpenMigrateTransfer,
  onOpenMigrateRelocate,
  onOpenMigrateAdopt,
  onOpenLocations,
  onOpenSnapshot,
  onViewAllSnapshots,
  onSyncAllPush,
  onSyncSingle,
}: Props) {
  const { stats, connectors, recent_snapshots, agent_harnesses = [] } = overview;
  const readyAgents = agent_harnesses.filter((h) => h.rule_installed && h.skill_installed);
  const autoRemotes = connectors.filter((c) => c.auto_sync);

  return (
    <div className="content-scroll">
      <div className="overview-stack">
        {/* Agent Backup Routing Pipeline Hero */}
        <div className="route-pipeline-card">
          <div className="section-header" style={{ marginBottom: 0 }}>
            <div>
              <div style={{ fontSize: 14.5, fontWeight: 650, letterSpacing: '-0.015em' }}>
                {t(locale, 'routePipelineTitle')}
              </div>
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 2 }}>
                {t(locale, 'routePipelineSub')}
              </div>
            </div>
            <button type="button" className="btn btn-sm" onClick={onOpenMigrateTransfer}>
              <ArrowsExchangeIcon size={13} />
              {t(locale, 'navMigrate')}
            </button>
          </div>

          <div className="route-flow">
            {/* Stage 1: AI Agents */}
            <div className="route-node">
              <div className="route-node-kicker">{t(locale, 'routeStageAgents')}</div>
              <div className="route-node-title">
                <SparkleIcon size={14} style={{ color: 'var(--accent)' }} />
                <span>
                  {readyAgents.length} / {agent_harnesses.length}{' '}
                  {locale === 'zh-CN' ? '已接入' : 'Connected'}
                </span>
              </div>
              <div className="route-chip-row">
                {agent_harnesses.map((h) => (
                  <span
                    key={h.harness}
                    className={`pill ${h.rule_installed && h.skill_installed ? 'pill-green' : ''}`}
                    style={{ textTransform: 'capitalize' }}
                  >
                    {h.harness}
                  </span>
                ))}
              </div>
              <button
                type="button"
                className="btn btn-ghost btn-sm"
                style={{ alignSelf: 'flex-start', paddingLeft: 4, marginTop: 'auto' }}
                onClick={onOpenAgents}
              >
                {t(locale, 'routeManageAgents')} →
              </button>
            </div>

            <div className="route-arrow">→</div>

            {/* Stage 2: Primary Local Landing Location */}
            <div className="route-node">
              <div className="route-node-kicker">{t(locale, 'routeStageLocal')}</div>
              <div className="route-node-title">
                <HardDriveIcon size={14} style={{ color: 'var(--green)' }} />
                <span>{t(locale, 'sidebarLocalLocation')}</span>
                <span className={`pill ${overview.encrypted ? 'pill-green' : 'pill-amber'}`} style={{ marginLeft: 'auto' }}>
                  <LockIcon size={10} />
                  {overview.encrypted ? t(locale, 'encrypted') : t(locale, 'unencrypted')}
                </span>
              </div>
              <div className="route-node-sub mono" title={overview.vault_path}>
                {overview.vault_path}
              </div>
              <button
                type="button"
                className="btn btn-ghost btn-sm"
                style={{ alignSelf: 'flex-start', paddingLeft: 4, marginTop: 'auto' }}
                onClick={onOpenMigrateRelocate}
              >
                {t(locale, 'routeRelocateLocal')} →
              </button>
            </div>

            <div className="route-arrow">→</div>

            {/* Stage 3: Auto-sync Remote / Cloud Locations */}
            <div className="route-node">
              <div className="route-node-kicker">{t(locale, 'routeStageRemote')}</div>
              <div className="route-node-title">
                <PlugIcon size={14} style={{ color: 'var(--purple)' }} />
                <span>
                  {autoRemotes.length} / {connectors.length}{' '}
                  {locale === 'zh-CN' ? '开启自动同步' : 'Auto-Sync'}
                </span>
              </div>
              {autoRemotes.length === 0 ? (
                <div className="route-node-sub">{t(locale, 'routeNoRemoteTargets')}</div>
              ) : (
                <div className="route-chip-row">
                  {autoRemotes.map((c) => (
                    <span key={c.name} className="pill pill-accent" style={{ gap: 5 }}>
                      <ConnectorBrandIcon type={c.type} size={11} />
                      {c.name}
                    </span>
                  ))}
                </div>
              )}
              <button
                type="button"
                className="btn btn-ghost btn-sm"
                style={{ alignSelf: 'flex-start', paddingLeft: 4, marginTop: 'auto' }}
                onClick={onOpenLocations}
              >
                {t(locale, 'routeManageLocations')} →
              </button>
            </div>
          </div>
        </div>

        {/* KPI Strip focused on Agent Governance */}
        <div className="stats-grid">
          <div className="stat-card">
            <div className="stat-label">
              <span>{t(locale, 'statAgents')}</span>
            </div>
            <div className="stat-value">
              {readyAgents.length}
              <span style={{ fontSize: 14, color: 'var(--text-tertiary)', fontWeight: 500 }}>
                {' '}
                / {agent_harnesses.length}
              </span>
            </div>
            <div className="stat-sub">
              {agent_harnesses.filter((h) => h.hook_installed).length}{' '}
              {locale === 'zh-CN' ? '个已启用防乱建 Hook' : 'with guard hook'}
            </div>
          </div>

          <div className="stat-card">
            <div className="stat-label">
              <span>{t(locale, 'statLocations')}</span>
            </div>
            <div className="stat-value">{connectors.length + 1}</div>
            <div className="stat-sub">
              {locale === 'zh-CN'
                ? `1 个本机 + ${connectors.length} 个云盘 / AIO`
                : `1 local + ${connectors.length} cloud / AIO`}
            </div>
          </div>

          <div className="stat-card">
            <div className="stat-label">
              <span>{t(locale, 'statSnapshots')}</span>
            </div>
            <div className="stat-value">{stats.snapshot_count}</div>
            <div className="stat-sub">
              {locale === 'zh-CN' ? '去重占用 ' : 'Dedup '}
              {formatBytes(stats.unique_blob_size)}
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

        {/* Control Plane Quick Actions */}
        <section>
          <div className="section-header">
            <span className="section-title">{t(locale, 'quickActions')}</span>
          </div>
          <div className="quick-actions-grid">
            <button type="button" className="quick-card" onClick={onAddLocation}>
              <span className="quick-card-icon" style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}>
                <PlugIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickAddLocation')}</div>
              <div className="quick-card-desc">{t(locale, 'quickAddLocationDesc')}</div>
            </button>

            <button type="button" className="quick-card" onClick={onOpenAgents}>
              <span className="quick-card-icon" style={{ background: 'var(--purple-soft)', color: 'var(--purple)' }}>
                <SparkleIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickConfigureAgents')}</div>
              <div className="quick-card-desc">{t(locale, 'quickConfigureAgentsDesc')}</div>
            </button>

            <button type="button" className="quick-card" onClick={onOpenMigrateTransfer}>
              <span className="quick-card-icon" style={{ background: 'var(--green-soft)', color: 'var(--green)' }}>
                <ArrowsExchangeIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickMigrateBackups')}</div>
              <div className="quick-card-desc">{t(locale, 'quickMigrateBackupsDesc')}</div>
            </button>

            <button type="button" className="quick-card" onClick={onOpenMigrateAdopt}>
              <span className="quick-card-icon" style={{ background: 'var(--amber-soft)', color: 'var(--amber)' }}>
                <ScanBroomIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickScanLegacy')}</div>
              <div className="quick-card-desc">{t(locale, 'quickScanLegacyDesc')}</div>
            </button>
          </div>
        </section>

        {/* Bottom Split: Recent Agent Backups + Managed Locations */}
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
                      <div className="inset-row-desc">{snap.reason || snap.source_path}</div>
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
                <button type="button" className="btn btn-ghost btn-sm" onClick={onOpenLocations}>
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
                    onClick={onAddLocation}
                  >
                    {t(locale, 'addLocationCta')}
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
                          <ConnectorBrandIcon type={c.type} size={18} />
                        </div>
                        <div className="inset-row-label">
                          <div className="inset-row-title" style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                            <span>{c.name}</span>
                            {c.auto_sync && <span className="pill pill-accent">{t(locale, 'autoSyncBadge')}</span>}
                            {tr && (
                              <span className={`pill ${tr.ok ? 'pill-green' : 'pill-red'}`}>
                                {tr.ok ? `${tr.latency_ms}ms` : 'ERR'}
                              </span>
                            )}
                          </div>
                          <div className="inset-row-desc">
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
