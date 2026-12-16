import {
  basename,
  connectorTypeLabel,
  formatBytes,
  formatRelativeTime,
  retentionLabel,
  t,
} from '../i18n';
import type {
  ConnectorTestResponse,
  Locale,
  LocationQuota,
  OverviewResponse,
} from '../types';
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
  quotas: Record<string, LocationQuota>;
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
  quotas,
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
  const {
    stats,
    connectors,
    recent_snapshots,
    agent_harnesses = [],
    routing_rules = [],
  } = overview;
  const detectedAgents = agent_harnesses.filter((h) => h.detected);
  const readyAgents = agent_harnesses.filter((h) => h.rule_installed && h.skill_installed);
  const visibleAgents = (detectedAgents.length > 0 ? detectedAgents : agent_harnesses).slice(0, 6);
  const extraAgentsCount = Math.max(
    0,
    (detectedAgents.length > 0 ? detectedAgents.length : agent_harnesses.length) - visibleAgents.length,
  );

  const primaryTarget = overview.primary_target || 'local';
  const primaryConn =
    primaryTarget !== 'local' ? connectors.find((c) => c.name === primaryTarget) : undefined;
  const isDirectMode = primaryTarget !== 'local' && !overview.keep_local_copy;
  const enabledRulesCount = routing_rules.filter((r) => r.enabled).length;
  const autoRemotes = connectors.filter((c) => c.auto_sync);
  const localQuota = quotas['local'];

  return (
    <div className="content-scroll">
      <div className="overview-stack">
        {/* Agent Backup Routing Topology */}
        <div className="route-pipeline-card">
          <div className="section-header" style={{ marginBottom: 0 }}>
            <div>
              <div style={{ fontSize: 15, fontWeight: 650, letterSpacing: '-0.015em' }}>
                {t(locale, 'routePipelineTitle')}
              </div>
              <div style={{ fontSize: 12.2, color: 'var(--text-secondary)', marginTop: 2 }}>
                {t(locale, 'routePipelineSub')}
              </div>
            </div>
            <div style={{ display: 'flex', gap: 8 }}>
              <button type="button" className="btn btn-sm" onClick={onOpenLocations}>
                <PlugIcon size={13} />
                {t(locale, 'routeManageLocations')}
              </button>
              <button type="button" className="btn btn-sm" onClick={onOpenMigrateTransfer}>
                <ArrowsExchangeIcon size={13} />
                {t(locale, 'navMigrate')}
              </button>
            </div>
          </div>

          <div className="route-flow">
            {/* Stage 1: AI Agents */}
            <div className="route-node">
              <div className="route-node-title">
                <SparkleIcon size={14} style={{ color: 'var(--accent)' }} />
                <span>{t(locale, 'routeStageAgents')}</span>
                <span className="pill" style={{ marginLeft: 'auto' }}>
                  {readyAgents.length} / {detectedAgents.length || agent_harnesses.length}
                </span>
              </div>
              <div className="route-chip-row">
                {visibleAgents.map((h) => (
                  <span
                    key={h.harness}
                    className={`pill ${h.rule_installed && h.skill_installed ? 'pill-green' : ''}`}
                  >
                    {h.display_name || h.harness}
                  </span>
                ))}
                {extraAgentsCount > 0 && <span className="pill">+{extraAgentsCount}</span>}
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

            {/* Stage 2: Active Primary Landing Target (Local OR Remote Direct-to-Target) */}
            <div className="route-node">
              <div className="route-node-title">
                {primaryConn ? (
                  <ConnectorBrandIcon type={primaryConn.type} size={15} />
                ) : (
                  <HardDriveIcon size={14} style={{ color: 'var(--green)' }} />
                )}
                <span>
                  {primaryConn ? primaryConn.name : t(locale, 'sidebarLocalLocation')}
                </span>
                <span
                  className={`pill ${isDirectMode ? 'pill-accent' : 'pill-green'}`}
                  style={{ marginLeft: 'auto' }}
                >
                  {isDirectMode ? t(locale, 'directModeBadge') : t(locale, 'keepLocalCopyBadge')}
                </span>
              </div>
              <div
                className="route-node-sub mono"
                title={primaryConn ? primaryConn.target : overview.vault_path}
              >
                {primaryConn ? primaryConn.target : overview.vault_path}
              </div>
              {localQuota?.supported && !primaryConn && (
                <div style={{ fontSize: 11.2, color: 'var(--text-tertiary)' }}>
                  {t(locale, 'quotaFree', { free: formatBytes(localQuota.free_bytes) })} ·{' '}
                  {t(locale, 'quotaBakguardUsed', { size: formatBytes(localQuota.bakguard_bytes) })}
                </div>
              )}
              <button
                type="button"
                className="btn btn-ghost btn-sm"
                style={{ alignSelf: 'flex-start', paddingLeft: 4, marginTop: 'auto' }}
                onClick={primaryConn ? onOpenLocations : onOpenMigrateRelocate}
              >
                {primaryConn ? t(locale, 'routeManageLocations') : t(locale, 'routeRelocateLocal')} →
              </button>
            </div>

            <div className="route-arrow">→</div>

            {/* Stage 3: Custom Rules & Auto-Sync Targets */}
            <div className="route-node">
              <div className="route-node-title">
                <PlugIcon size={14} style={{ color: 'var(--purple)' }} />
                <span>{t(locale, 'routingRulesTitle')}</span>
                <span className="pill pill-purple" style={{ marginLeft: 'auto' }}>
                  {enabledRulesCount} {locale === 'zh-CN' ? '条规则' : 'rules'}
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

        {/* Unified Hairline Metric Bar */}
        <div className="metric-bar">
          <div className="metric-cell">
            <div className="metric-label">{t(locale, 'statAgents')}</div>
            <div className="metric-value">
              {readyAgents.length}
              <span style={{ fontSize: 14, color: 'var(--text-tertiary)', fontWeight: 500 }}>
                {' '}
                / {detectedAgents.length || agent_harnesses.length}
              </span>
            </div>
            <div className="metric-sub">
              {agent_harnesses.filter((h) => h.hook_installed).length}{' '}
              {locale === 'zh-CN' ? '个已启用防乱建 Hook' : 'with guard hook'}
            </div>
          </div>

          <div className="metric-cell">
            <div className="metric-label">{t(locale, 'statLocations')}</div>
            <div className="metric-value">{connectors.length + 1}</div>
            <div className="metric-sub">
              {locale === 'zh-CN'
                ? `${enabledRulesCount} 条路由规则 · ${autoRemotes.length} 自动同步`
                : `${enabledRulesCount} rules · ${autoRemotes.length} auto-sync`}
            </div>
          </div>

          <div className="metric-cell">
            <div className="metric-label">{t(locale, 'statSnapshots')}</div>
            <div className="metric-value">{stats.snapshot_count}</div>
            <div className="metric-sub">
              {locale === 'zh-CN' ? '去重占用 ' : 'Dedup '}
              {formatBytes(stats.unique_blob_size)}
              {stats.remote_only_count > 0 &&
                (locale === 'zh-CN'
                  ? ` · ${stats.remote_only_count} 仅在云端`
                  : ` · ${stats.remote_only_count} cloud-only`)}
            </div>
          </div>

          <div className="metric-cell">
            <div className="metric-label">{t(locale, 'statSensitive')}</div>
            <div className="metric-value">{stats.sensitive_count}</div>
            <div className="metric-sub">
              {locale === 'zh-CN' ? '云端强制端到端加密' : 'End-to-end encrypted sync'}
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
              <span
                className="quick-card-icon"
                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
              >
                <PlugIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickAddLocation')}</div>
              <div className="quick-card-desc">{t(locale, 'quickAddLocationDesc')}</div>
            </button>

            <button type="button" className="quick-card" onClick={onOpenAgents}>
              <span
                className="quick-card-icon"
                style={{ background: 'var(--purple-soft)', color: 'var(--purple)' }}
              >
                <SparkleIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickConfigureAgents')}</div>
              <div className="quick-card-desc">{t(locale, 'quickConfigureAgentsDesc')}</div>
            </button>

            <button type="button" className="quick-card" onClick={onOpenMigrateTransfer}>
              <span
                className="quick-card-icon"
                style={{ background: 'var(--green-soft)', color: 'var(--green)' }}
              >
                <ArrowsExchangeIcon size={17} />
              </span>
              <div className="quick-card-title">{t(locale, 'quickMigrateBackups')}</div>
              <div className="quick-card-desc">{t(locale, 'quickMigrateBackupsDesc')}</div>
            </button>

            <button type="button" className="quick-card" onClick={onOpenMigrateAdopt}>
              <span
                className="quick-card-icon"
                style={{ background: 'var(--amber-soft)', color: 'var(--amber)' }}
              >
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
                      <div
                        className="inset-row-title"
                        style={{ display: 'flex', alignItems: 'center', gap: 7 }}
                      >
                        <span>{basename(snap.source_path)}</span>
                        {!snap.has_local_blobs && (
                          <span className="pill pill-accent">
                            {locale === 'zh-CN' ? '仅云端' : 'Cloud-only'}
                          </span>
                        )}
                        {snap.sensitive && (
                          <span className="pill pill-purple">{t(locale, 'sensitiveBadge')}</span>
                        )}
                      </div>
                      <div className="inset-row-desc">{snap.reason || snap.source_path}</div>
                    </div>
                    <div
                      style={{
                        display: 'flex',
                        flexDirection: 'column',
                        alignItems: 'flex-end',
                        gap: 3,
                        flexShrink: 0,
                      }}
                    >
                      <span className="pill">{retentionLabel(snap.retention_class, locale)}</span>
                      <span className="snap-row-time">
                        {formatRelativeTime(snap.created_at, locale)}
                      </span>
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
                  {t(locale, 'routeManageLocations')}
                </button>
              </div>
            </div>

            {connectors.length === 0 ? (
              <div className="card">
                <div className="empty-state" style={{ padding: '28px 16px' }}>
                  <div className="empty-state-title">{t(locale, 'noConnectorsTitle')}</div>
                  <div className="empty-state-desc">{t(locale, 'noConnectorsDesc')}</div>
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    style={{ marginTop: 8 }}
                    onClick={onAddLocation}
                  >
                    {t(locale, 'addConnector')}
                  </button>
                </div>
              </div>
            ) : (
              <div className="inset-group">
                {connectors.map((c) => {
                  const tr = testResults[c.name];
                  const q = quotas[c.name];
                  const isPrimary = primaryTarget === c.name;
                  return (
                    <div key={c.name} className="inset-row">
                      <div style={{ display: 'flex', alignItems: 'center', gap: 11, minWidth: 0, flex: 1 }}>
                        <div className={`connector-icon ${c.category}`} style={{ width: 34, height: 34 }}>
                          <ConnectorBrandIcon type={c.type} size={18} />
                        </div>
                        <div className="inset-row-label">
                          <div
                            className="inset-row-title"
                            style={{ display: 'flex', alignItems: 'center', gap: 6 }}
                          >
                            <span>{c.name}</span>
                            {isPrimary && (
                              <span className="pill pill-accent">{t(locale, 'primaryTargetBadge')}</span>
                            )}
                            {c.encrypt && (
                              <span className="pill pill-green" style={{ padding: '1px 6px' }}>
                                <LockIcon size={9} />
                              </span>
                            )}
                          </div>
                          <div className="inset-row-desc">
                            {connectorTypeLabel(c.type, locale)}
                            {q?.supported && q.total_bytes > 0
                              ? ` · ${formatBytes(q.free_bytes)} ${locale === 'zh-CN' ? '可用' : 'free'}`
                              : ` · ${c.target}`}
                          </div>
                        </div>
                      </div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexShrink: 0 }}>
                        {tr && (
                          <span className={`pill ${tr.ok ? 'pill-green' : 'pill-red'}`}>
                            {tr.ok ? `${tr.latency_ms}ms` : 'ERR'}
                          </span>
                        )}
                        <button
                          type="button"
                          className="btn btn-sm"
                          onClick={() => onSyncSingle(c.name)}
                        >
                          <UploadCloudIcon size={12} />
                          {t(locale, 'push')}
                        </button>
                      </div>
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
