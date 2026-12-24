import { useState } from 'react';
import { api, isWailsRuntime } from '../api';
import appIconDark from '../assets/appicon-dark.png';
import appIconLight from '../assets/appicon.png';
import { t } from '../i18n';
import type { Locale, OverviewResponse } from '../types';
import { FolderIcon } from './Icons';

interface Props {
  locale: Locale;
  resolvedTheme: 'light' | 'dark';
  defaultVaultPath: string;
  onInitialized: (overview: OverviewResponse) => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

export function InitVaultView({ locale, resolvedTheme, defaultVaultPath, onInitialized, onNotify }: Props) {
  const [vaultPath, setVaultPath] = useState(defaultVaultPath);
  const [encrypt, setEncrypt] = useState(true);
  const [busy, setBusy] = useState(false);

  const handleBrowse = async () => {
    const picked = await api.pickDirectory(t(locale, 'chooseFolder'));
    if (picked) setVaultPath(picked);
  };

  const handleInit = async () => {
    setBusy(true);
    try {
      const ov = await api.initVault(vaultPath, encrypt);
      onInitialized(ov);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="init-screen drag-region">
      <div className="init-card no-drag">
        <div className="init-hero">
          <div className="init-hero-icon">
            <img
              src={resolvedTheme === 'dark' ? appIconDark : appIconLight}
              alt="BakGuard"
              className="init-hero-icon-img"
              draggable={false}
            />
          </div>
          <h1>{t(locale, 'initTitle')}</h1>
          <p>{t(locale, 'initSubtitle')}</p>
        </div>

        <div className="form-stack">
          <div className="field">
            <label className="field-label">{t(locale, 'initVaultPathLabel')}</label>
            <div className="input-row">
              <input
                className="input input-mono"
                value={vaultPath}
                onChange={(e) => setVaultPath(e.target.value)}
              />
              {isWailsRuntime() && (
                <button className="btn" type="button" onClick={handleBrowse}>
                  <FolderIcon size={14} />
                  {t(locale, 'chooseFolder')}
                </button>
              )}
            </div>
          </div>

          <div className="inset-group">
            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'initEncryptLabel')}</div>
                <div className="inset-row-desc">{t(locale, 'initEncryptHint')}</div>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={encrypt}
                className={`apple-switch ${encrypt ? 'checked' : ''}`}
                onClick={() => setEncrypt((v) => !v)}
              >
                <span className="apple-switch-knob" />
              </button>
            </div>
          </div>

          <button
            className="btn btn-primary btn-lg"
            type="button"
            disabled={busy}
            onClick={handleInit}
          >
            {busy ? t(locale, 'initCreating') : t(locale, 'initButton')}
          </button>
        </div>
      </div>
    </div>
  );
}
