import { useEffect, useState } from 'react';
import { api, isWailsRuntime } from '../api';
import { retentionLabel, t } from '../i18n';
import type { DaemonStatus, Locale, OverviewResponse, RetentionClass, ThemeMode } from '../types';
import { ArrowsExchangeIcon, FolderIcon, LockIcon, RefreshIcon } from './Icons';

interface Props {
  locale: Locale;
  onLocaleChange: (loc: Locale) => void;
  theme: ThemeMode;
  onThemeChange: (th: ThemeMode) => void;
  overview: OverviewResponse;
  autoCloudTargets?: string[];
  daemonStatus: DaemonStatus | null;
  onDaemonStatusChange: (st: DaemonStatus) => void;
  onChanged: () => void;
  onOpenRelocate: () => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

const RETENTIONS: RetentionClass[] = ['ephemeral', 'working', 'milestone', 'archive'];
const DAEMON_INTERVALS = [60, 300, 900, 1800, 3600];

function formatDaemonTime(iso: string | undefined, locale: Locale): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '—';
  return d.toLocaleTimeString(locale === 'zh-CN' ? 'zh-CN' : 'en-US', {
    hour12: false,
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

export function SettingsView({
  locale,
  onLocaleChange,
  theme,
  onThemeChange,
  overview,
  autoCloudTargets = [],
  daemonStatus,
  onDaemonStatusChange,
  onChanged,
  onOpenRelocate,
  onNotify,
}: Props) {
  const [retention, setRetention] = useState<RetentionClass>(
    overview.default_retention_class || 'working',
  );
  const [maxMB, setMaxMB] = useState<number>(
    Math.max(1, Math.round((overview.max_file_size || 1024 * 1024 * 1024) / (1024 * 1024))),
  );
  const [savingDefaults, setSavingDefaults] = useState(false);
  const [daemonBusy, setDaemonBusy] = useState(false);
  const [logsOpen, setLogsOpen] = useState(false);
  const [logsLoading, setLogsLoading] = useState(false);
  const [logsContent, setLogsContent] = useState('');
  const [logsPath, setLogsPath] = useState('');

  useEffect(() => {
    void api
      .getDaemonStatus()
      .then((st) => onDaemonStatusChange(st))
      .catch(() => {});
  }, [onDaemonStatusChange]);

  const loadDaemonLogs = async () => {
    setLogsLoading(true);
    try {
      const res = await api.getDaemonLogs(80);
      setLogsContent(res.content || '');
      setLogsPath(res.log_path || '');
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setLogsLoading(false);
    }
  };

  const handleToggleDaemon = async () => {
    const nextEnabled = !(daemonStatus?.installed || daemonStatus?.running);
    setDaemonBusy(true);
    try {
      const st = await api.setDaemonEnabled({
        enabled: nextEnabled,
        interval_seconds: daemonStatus?.interval_seconds || 300,
        pull_index: daemonStatus?.pull_index ?? true,
      });
      onDaemonStatusChange(st);
      onNotify(t(locale, nextEnabled ? 'daemonEnabledMsg' : 'daemonDisabledMsg'));
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setDaemonBusy(false);
    }
  };

  const handleUpdateInterval = async (seconds: number) => {
    setDaemonBusy(true);
    try {
      const st = await api.updateDaemonConfig({ interval_seconds: seconds });
      onDaemonStatusChange(st);
      onNotify(t(locale, 'daemonConfigSavedMsg'));
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setDaemonBusy(false);
    }
  };

  const handleTogglePullIndex = async () => {
    const nextPull = !(daemonStatus?.pull_index ?? true);
    setDaemonBusy(true);
    try {
      const st = await api.updateDaemonConfig({ pull_index: nextPull });
      onDaemonStatusChange(st);
      onNotify(t(locale, 'daemonConfigSavedMsg'));
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setDaemonBusy(false);
    }
  };

  const handleTriggerDaemonSync = async () => {
    setDaemonBusy(true);
    try {
      const st = await api.triggerDaemonSync('');
      onDaemonStatusChange({ ...st, syncing: true });
      onNotify(t(locale, 'daemonTriggeredMsg'));
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setDaemonBusy(false);
    }
  };

  const handleToggleLogs = async () => {
    const next = !logsOpen;
    setLogsOpen(next);
    if (next) {
      await loadDaemonLogs();
    }
  };

  const handleSaveDefaults = async () => {
    setSavingDefaults(true);
    try {
      await api.updateDefaults({
        retention_class: retention,
        max_file_size_mb: maxMB,
        auto_sync_remotes: overview.auto_sync_remotes,
      });
      onNotify(t(locale, 'defaultsSaved'));
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setSavingDefaults(false);
    }
  };

  return (
    <div className="content-scroll">
      <div style={{ maxWidth: 820, display: 'flex', flexDirection: 'column', gap: 22 }}>
        <div style={{ fontSize: 18, fontWeight: 650, letterSpacing: '-0.02em' }}>
          {t(locale, 'settingsTitle')}
        </div>

        {/* General */}
        <section>
          <div className="section-header">
            <span className="section-title">{t(locale, 'settingsGeneral')}</span>
          </div>
          <div className="inset-group">
            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'language')}</div>
              </div>
              <div className="segmented">
                <button
                  type="button"
                  className={`seg-btn ${locale === 'zh-CN' ? 'active' : ''}`}
                  onClick={() => onLocaleChange('zh-CN')}
                >
                  简体中文
                </button>
                <button
                  type="button"
                  className={`seg-btn ${locale === 'en' ? 'active' : ''}`}
                  onClick={() => onLocaleChange('en')}
                >
                  English
                </button>
              </div>
            </div>

            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'appearance')}</div>
              </div>
              <div className="segmented">
                <button
                  type="button"
                  className={`seg-btn ${theme === 'system' ? 'active' : ''}`}
                  onClick={() => onThemeChange('system')}
                >
                  {t(locale, 'themeSystem')}
                </button>
                <button
                  type="button"
                  className={`seg-btn ${theme === 'light' ? 'active' : ''}`}
                  onClick={() => onThemeChange('light')}
                >
                  {t(locale, 'themeLight')}
                </button>
                <button
                  type="button"
                  className={`seg-btn ${theme === 'dark' ? 'active' : ''}`}
                  onClick={() => onThemeChange('dark')}
                >
                  {t(locale, 'themeDark')}
                </button>
              </div>
            </div>
          </div>
        </section>

        {/* Background Sync Daemon */}
        <section>
          <div className="section-header">
            <span className="section-title">{t(locale, 'settingsDaemon')}</span>
          </div>
          <div className="inset-group">
            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'daemonEnableTitle')}</div>
                <div className="inset-row-desc">{t(locale, 'daemonEnableDesc')}</div>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={Boolean(daemonStatus?.installed || daemonStatus?.running)}
                disabled={daemonBusy}
                className={`apple-switch ${daemonStatus?.installed || daemonStatus?.running ? 'checked' : ''}`}
                onClick={handleToggleDaemon}
              >
                <span className="apple-switch-knob" />
              </button>
            </div>

            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title" style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <span>{t(locale, 'daemonStatusTitle')}</span>
                  {daemonStatus?.running ? (
                    <span className={`pill ${daemonStatus.syncing ? 'pill-blue' : 'pill-green'}`}>
                      <span className={`status-dot ${daemonStatus.syncing ? 'syncing' : 'ok'}`} />
                      {daemonStatus.syncing
                        ? t(locale, 'daemonSyncingBadge')
                        : t(locale, 'daemonRunningBadge', { pid: daemonStatus.pid || 0 })}
                    </span>
                  ) : (
                    <span className="pill pill-gray">
                      <span className="status-dot muted" />
                      {t(locale, 'daemonStoppedBadge')}
                    </span>
                  )}
                </div>
                {daemonStatus?.last_error ? (
                  <div className="inset-row-desc" style={{ color: 'var(--red)' }}>
                    {t(locale, 'daemonLastErrorLine', { error: daemonStatus.last_error })}
                  </div>
                ) : daemonStatus?.last_sync_at ? (
                  <div className="inset-row-desc">
                    {t(locale, 'daemonLastSyncLine', {
                      time: formatDaemonTime(daemonStatus.last_sync_at, locale),
                      summary: daemonStatus.last_sync_summary || 'OK',
                    })}
                  </div>
                ) : daemonStatus?.running && daemonStatus.next_sync_at ? (
                  <div className="inset-row-desc">
                    {t(locale, 'daemonNextSyncLine', {
                      time: formatDaemonTime(daemonStatus.next_sync_at, locale),
                    })}
                  </div>
                ) : null}
                {(overview.stats.local_only_count || 0) > 0 && (
                  <div className="inset-row-desc" style={{ color: 'var(--accent)' }}>
                    {t(locale, 'daemonPendingCountLine', { count: overview.stats.local_only_count || 0 })}
                  </div>
                )}
                {autoCloudTargets.length > 0 && (
                  <div className="inset-row-desc">
                    {t(locale, 'pendingCloudAutoOn', { targets: autoCloudTargets.join(', ') })}
                  </div>
                )}
                {overview.primary_target && overview.primary_target !== 'local' && !overview.keep_local_copy && (
                  <div className="inset-row-desc">{t(locale, 'daemonAutoOffloadHint')}</div>
                )}
              </div>
              <div style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
                {daemonStatus?.running && (
                  <button
                    type="button"
                    className="btn btn-sm btn-primary"
                    disabled={daemonBusy || daemonStatus.syncing}
                    onClick={handleTriggerDaemonSync}
                  >
                    <RefreshIcon size={13} />
                    {t(locale, 'daemonSyncNowBtn')}
                  </button>
                )}
                <button type="button" className="btn btn-sm" onClick={handleToggleLogs}>
                  {logsOpen ? t(locale, 'daemonHideLogsBtn') : t(locale, 'daemonViewLogsBtn')}
                </button>
                {isWailsRuntime() && (daemonStatus?.log_path || logsPath) && (
                  <button
                    type="button"
                    className="btn btn-sm"
                    onClick={() => api.revealInFinder(daemonStatus?.log_path || logsPath)}
                  >
                    <FolderIcon size={13} />
                    {t(locale, 'revealFinder')}
                  </button>
                )}
              </div>
            </div>

            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'daemonIntervalTitle')}</div>
              </div>
              <div className="segmented">
                {DAEMON_INTERVALS.map((secs) => {
                  const active = (daemonStatus?.interval_seconds || 300) === secs;
                  return (
                    <button
                      key={secs}
                      type="button"
                      disabled={daemonBusy}
                      className={`seg-btn ${active ? 'active' : ''}`}
                      onClick={() => handleUpdateInterval(secs)}
                    >
                      {t(locale, 'daemonIntervalMin', { min: Math.round(secs / 60) })}
                    </button>
                  );
                })}
              </div>
            </div>

            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'daemonPullIndexTitle')}</div>
                <div className="inset-row-desc">{t(locale, 'daemonPullIndexDesc')}</div>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={daemonStatus?.pull_index ?? true}
                disabled={daemonBusy}
                className={`apple-switch ${(daemonStatus?.pull_index ?? true) ? 'checked' : ''}`}
                onClick={handleTogglePullIndex}
              >
                <span className="apple-switch-knob" />
              </button>
            </div>

            {logsOpen && (
              <div className="inset-row" style={{ flexDirection: 'column', alignItems: 'stretch', gap: 8 }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="inset-row-desc mono selectable">
                    {logsPath || daemonStatus?.log_path || ''}
                  </span>
                  <button
                    type="button"
                    className="btn btn-sm"
                    disabled={logsLoading}
                    onClick={loadDaemonLogs}
                  >
                    <RefreshIcon size={12} />
                    {t(locale, 'refresh')}
                  </button>
                </div>
                <pre className="daemon-log-box selectable">
                  {logsContent || t(locale, 'daemonLogsEmpty')}
                </pre>
              </div>
            )}
          </div>
        </section>

        {/* Local Storage & Identity */}
        <section>
          <div className="section-header">
            <span className="section-title">{t(locale, 'settingsVault')}</span>
          </div>
          <div className="inset-group">
            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'vaultPathLabel')}</div>
                <div className="inset-row-desc mono selectable">{overview.vault_path}</div>
              </div>
              <div style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
                {isWailsRuntime() && (
                  <button
                    type="button"
                    className="btn btn-sm"
                    onClick={() => api.revealInFinder(overview.vault_path)}
                  >
                    <FolderIcon size={13} />
                    {t(locale, 'revealFinder')}
                  </button>
                )}
                <button type="button" className="btn btn-sm" onClick={onOpenRelocate}>
                  <ArrowsExchangeIcon size={13} />
                  {t(locale, 'relocateLocalBtn')}
                </button>
              </div>
            </div>

            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'configPathLabel')}</div>
                <div className="inset-row-desc mono selectable">{overview.config_path}</div>
              </div>
              {isWailsRuntime() && (
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => api.revealInFinder(overview.config_path)}
                >
                  <FolderIcon size={13} />
                  {t(locale, 'revealFinder')}
                </button>
              )}
            </div>

            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'localEncryptionLabel')}</div>
              </div>
              <span className={`pill ${overview.encrypted ? 'pill-green' : 'pill-amber'}`}>
                <LockIcon size={10} />
                {overview.encrypted ? t(locale, 'encrypted') : t(locale, 'unencrypted')}
              </span>
            </div>

            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'hostIDLabel')}</div>
                <div className="inset-row-desc mono selectable">{overview.host_id}</div>
              </div>
            </div>
          </div>
        </section>

        {/* Default Policy */}
        <section>
          <div className="section-header">
            <span className="section-title">{t(locale, 'settingsDefaults')}</span>
          </div>
          <div className="inset-group">
            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'defaultRetentionLabel')}</div>
              </div>
              <div className="segmented">
                {RETENTIONS.map((r) => (
                  <button
                    key={r}
                    type="button"
                    className={`seg-btn ${retention === r ? 'active' : ''}`}
                    onClick={() => setRetention(r)}
                  >
                    {retentionLabel(r, locale)}
                  </button>
                ))}
              </div>
            </div>
            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'maxFileSizeLabel')}</div>
              </div>
              <input
                type="number"
                min={1}
                className="input input-mono"
                style={{ width: 120 }}
                value={maxMB}
                onChange={(e) => setMaxMB(Math.max(1, Number(e.target.value) || 1024))}
              />
            </div>
            <div className="inset-row" style={{ justifyContent: 'flex-end' }}>
              <button
                type="button"
                className="btn btn-primary btn-sm"
                disabled={savingDefaults}
                onClick={handleSaveDefaults}
              >
                {t(locale, 'saveDefaultsBtn')}
              </button>
            </div>
          </div>
        </section>
      </div>
    </div>
  );
}
