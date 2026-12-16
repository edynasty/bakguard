import { useState } from 'react';
import { api, isWailsRuntime } from '../api';
import { retentionLabel, t } from '../i18n';
import type { Locale, OverviewResponse, RetentionClass, ThemeMode } from '../types';
import { FolderIcon, SparkleIcon } from './Icons';

interface Props {
  locale: Locale;
  onLocaleChange: (loc: Locale) => void;
  theme: ThemeMode;
  onThemeChange: (th: ThemeMode) => void;
  overview: OverviewResponse;
  onChanged: () => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

const RETENTIONS: RetentionClass[] = ['ephemeral', 'working', 'milestone', 'archive'];

export function SettingsView({
  locale,
  onLocaleChange,
  theme,
  onThemeChange,
  overview,
  onChanged,
  onNotify,
}: Props) {
  const [retention, setRetention] = useState<RetentionClass>(
    overview.default_retention_class || 'working',
  );
  const [maxMB, setMaxMB] = useState<number>(
    Math.max(1, Math.round((overview.max_file_size || 1024 * 1024 * 1024) / (1024 * 1024))),
  );
  const [savingDefaults, setSavingDefaults] = useState(false);
  const [installingHarness, setInstallingHarness] = useState('');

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

  const handleInstallHarness = async (harness: string, withHook: boolean) => {
    setInstallingHarness(harness);
    try {
      await api.installAgentAssets({ harness, with_hook: withHook });
      onNotify(t(locale, 'agentUpdatedMsg', { harness }));
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setInstallingHarness('');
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

        {/* Local Vault */}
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
                <div className="inset-row-title">{t(locale, 'hostIDLabel')}</div>
                <div className="inset-row-desc mono selectable">{overview.host_id}</div>
              </div>
              <span className={`pill ${overview.encrypted ? 'pill-green' : 'pill-amber'}`}>
                {overview.encrypted ? t(locale, 'encrypted') : t(locale, 'unencrypted')}
              </span>
            </div>
          </div>
        </section>

        {/* Defaults */}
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

        {/* AI Agent Harnesses */}
        <section>
          <div className="section-header">
            <span className="section-title">{t(locale, 'settingsAgents')}</span>
          </div>
          <div className="inset-group">
            {(overview.agent_harnesses || []).map((h) => {
              const busy = installingHarness === h.harness;
              const supportsHook = h.harness === 'antigravity' || h.harness === 'claude';
              return (
                <div key={h.harness} className="inset-row">
                  <div className="inset-row-label">
                    <div className="inset-row-title" style={{ display: 'flex', alignItems: 'center', gap: 7, textTransform: 'capitalize' }}>
                      <SparkleIcon size={14} style={{ color: 'var(--accent)' }} />
                      <span>{h.harness}</span>
                    </div>
                    <div style={{ display: 'flex', gap: 6, marginTop: 4, flexWrap: 'wrap' }}>
                      <span className={`pill ${h.rule_installed ? 'pill-green' : ''}`}>
                        {t(locale, 'agentRule')}: {h.rule_installed ? t(locale, 'agentInstalled') : t(locale, 'agentNotInstalled')}
                      </span>
                      <span className={`pill ${h.skill_installed ? 'pill-green' : ''}`}>
                        {t(locale, 'agentSkill')}: {h.skill_installed ? t(locale, 'agentInstalled') : t(locale, 'agentNotInstalled')}
                      </span>
                      {supportsHook && (
                        <span className={`pill ${h.hook_installed ? 'pill-accent' : ''}`}>
                          {t(locale, 'agentHook')}: {h.hook_installed ? t(locale, 'agentInstalled') : t(locale, 'agentNotInstalled')}
                        </span>
                      )}
                    </div>
                  </div>
                  <div style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={busy}
                      onClick={() => handleInstallHarness(h.harness, false)}
                    >
                      {t(locale, 'agentInstallBtn')}
                    </button>
                    {supportsHook && (
                      <button
                        type="button"
                        className="btn btn-sm btn-primary"
                        disabled={busy}
                        onClick={() => handleInstallHarness(h.harness, true)}
                      >
                        {t(locale, 'agentInstallWithHookBtn')}
                      </button>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </section>
      </div>
    </div>
  );
}
