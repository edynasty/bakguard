import { useState } from 'react';
import { api, isWailsRuntime } from '../api';
import { formatBytes, formatRelativeTime, t } from '../i18n';
import type { Locale, RetentionClass, ScanMatch } from '../types';
import { CheckCircleIcon, FolderIcon, LockIcon, ScanBroomIcon } from './Icons';

interface Props {
  locale: Locale;
  defaultDir: string;
  defaultRetention: RetentionClass;
  onChanged: () => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

export function ScanAdoptView({ locale, defaultDir, defaultRetention, onChanged, onNotify }: Props) {
  const [dir, setDir] = useState(defaultDir);
  const [scanning, setScanning] = useState(false);
  const [scannedOnce, setScannedOnce] = useState(false);
  const [matches, setMatches] = useState<ScanMatch[]>([]);
  const [selected, setSelected] = useState<Record<string, boolean>>({});
  const [adopting, setAdopting] = useState(false);
  const [confirmPrune, setConfirmPrune] = useState(false);

  const runScan = async (targetDir = dir) => {
    setScanning(true);
    try {
      const res = await api.scanLegacy(targetDir);
      setDir(res.dir);
      setMatches(res.matches || []);
      const nextSel: Record<string, boolean> = {};
      for (const m of res.matches || []) {
        nextSel[m.path] = true;
      }
      setSelected(nextSel);
      setScannedOnce(true);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setScanning(false);
    }
  };

  const selectedPaths = matches.filter((m) => selected[m.path]).map((m) => m.path);

  const runAdopt = async (prune: boolean) => {
    if (selectedPaths.length === 0) return;
    setAdopting(true);
    try {
      const res = await api.adoptLegacy({
        paths: selectedPaths,
        reason: 'Adopted scattered legacy backups via BakGuard App',
        retention_class: defaultRetention || 'working',
        prune_source: prune,
        dry_run: false,
      });
      setConfirmPrune(false);
      onNotify(t(locale, 'adoptDone', { count: res.items?.length || 0 }));
      onChanged();
      await runScan(dir);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setAdopting(false);
    }
  };

  return (
    <div className="content-scroll">
      <div style={{ maxWidth: 1040, display: 'flex', flexDirection: 'column', gap: 18 }}>
        <div>
          <div style={{ fontSize: 18, fontWeight: 650, letterSpacing: '-0.02em' }}>
            {t(locale, 'scanTitle')}
          </div>
          <div style={{ fontSize: 12.5, color: 'var(--text-secondary)', marginTop: 2 }}>
            {t(locale, 'scanSubtitle')}
          </div>
        </div>

        <div className="card">
          <div className="field">
            <label className="field-label">{t(locale, 'scanDirLabel')}</label>
            <div className="input-row">
              <input
                className="input input-mono"
                value={dir}
                onChange={(e) => setDir(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void runScan(dir);
                }}
              />
              {isWailsRuntime() && (
                <button
                  type="button"
                  className="btn"
                  onClick={async () => {
                    const p = await api.pickDirectory(t(locale, 'chooseFolder'));
                    if (p) {
                      setDir(p);
                      void runScan(p);
                    }
                  }}
                >
                  <FolderIcon size={14} />
                  {t(locale, 'chooseFolder')}
                </button>
              )}
              <button
                type="button"
                className="btn btn-primary"
                disabled={scanning}
                onClick={() => runScan(dir)}
              >
                <ScanBroomIcon size={14} />
                {scanning ? t(locale, 'scanning') : t(locale, 'scanBtn')}
              </button>
            </div>
          </div>
        </div>

        {scannedOnce && matches.length === 0 && (
          <div className="card">
            <div className="empty-state">
              <div className="empty-state-icon" style={{ background: 'var(--green-soft)', color: 'var(--green)' }}>
                <CheckCircleIcon size={22} />
              </div>
              <div className="empty-state-title">{t(locale, 'scanEmptyTitle')}</div>
              <div className="empty-state-desc">{t(locale, 'scanEmptyDesc')}</div>
            </div>
          </div>
        )}

        {matches.length > 0 && (
          <div className="inset-group">
            <div className="inset-row" style={{ background: 'var(--bg-surface-secondary)' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                <span className="inset-row-title">
                  {t(locale, 'scanFoundCount', { count: matches.length })}
                </span>
                <button
                  type="button"
                  className="btn btn-ghost btn-sm"
                  onClick={() => {
                    const next: Record<string, boolean> = {};
                    for (const m of matches) next[m.path] = true;
                    setSelected(next);
                  }}
                >
                  {t(locale, 'selectAll')}
                </button>
                <button
                  type="button"
                  className="btn btn-ghost btn-sm"
                  onClick={() => setSelected({})}
                >
                  {t(locale, 'clearSelection')}
                </button>
              </div>
              <div style={{ display: 'flex', gap: 8 }}>
                <button
                  type="button"
                  className="btn btn-sm"
                  disabled={adopting || selectedPaths.length === 0}
                  onClick={() => runAdopt(false)}
                >
                  {t(locale, 'adoptKeepBtn')}
                </button>
                <button
                  type="button"
                  className="btn btn-primary btn-sm"
                  disabled={adopting || selectedPaths.length === 0}
                  onClick={() => setConfirmPrune(true)}
                >
                  {t(locale, 'adoptPruneBtn', { count: selectedPaths.length })}
                </button>
              </div>
            </div>

            <table className="apple-table">
              <thead>
                <tr>
                  <th style={{ width: 34 }} />
                  <th>Legacy File</th>
                  <th>Inferred Original</th>
                  <th>Size</th>
                  <th>Modified</th>
                </tr>
              </thead>
              <tbody>
                {matches.map((m) => (
                  <tr key={m.path}>
                    <td>
                      <input
                        type="checkbox"
                        checked={Boolean(selected[m.path])}
                        onChange={(e) =>
                          setSelected((prev) => ({ ...prev, [m.path]: e.target.checked }))
                        }
                      />
                    </td>
                    <td className="mono selectable">
                      {m.rel_path || m.path}
                      {m.sensitive && (
                        <span className="pill pill-purple" style={{ marginLeft: 8 }}>
                          <LockIcon size={10} />
                          {t(locale, 'sensitiveBadge')}
                        </span>
                      )}
                    </td>
                    <td className="mono" style={{ color: 'var(--text-secondary)' }}>
                      {m.inferred_source_path}
                    </td>
                    <td className="tabular">{formatBytes(m.size)}</td>
                    <td className="tabular" style={{ color: 'var(--text-tertiary)' }}>
                      {formatRelativeTime(m.mod_time, locale)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {confirmPrune && (
        <div className="sheet-backdrop" onClick={() => setConfirmPrune(false)}>
          <div className="sheet sheet-sm" onClick={(e) => e.stopPropagation()} role="dialog">
            <div className="sheet-header">
              <div className="sheet-title">{t(locale, 'adoptConfirmTitle')}</div>
            </div>
            <div className="sheet-body">
              <p style={{ margin: 0, fontSize: 13, color: 'var(--text-secondary)' }}>
                {t(locale, 'adoptConfirmBody', { count: selectedPaths.length })}
              </p>
            </div>
            <div className="sheet-footer">
              <div className="sheet-footer-right">
                <button type="button" className="btn" onClick={() => setConfirmPrune(false)}>
                  {t(locale, 'cancel')}
                </button>
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={adopting}
                  onClick={() => runAdopt(true)}
                >
                  {t(locale, 'adoptPruneBtn', { count: selectedPaths.length })}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
