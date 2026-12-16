import { useState } from 'react';
import { api, isWailsRuntime } from '../api';
import { retentionLabel, t } from '../i18n';
import type { Locale, OverviewResponse, RetentionClass, ThemeMode } from '../types';
import { ArrowsExchangeIcon, FolderIcon, LockIcon } from './Icons';

interface Props {
  locale: Locale;
  onLocaleChange: (loc: Locale) => void;
  theme: ThemeMode;
  onThemeChange: (th: ThemeMode) => void;
  overview: OverviewResponse;
  onChanged: () => void;
  onOpenRelocate: () => void;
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
