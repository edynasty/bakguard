import { useEffect, useState } from 'react';
import { api, isWailsRuntime } from '../api';
import { connectorTypeLabel, formatBytes, t } from '../i18n';
import type {
  Locale,
  MigrateLocationResponse,
  OverviewResponse,
  RelocateVaultResponse,
} from '../types';
import {
  ArrowsExchangeIcon,
  CheckCircleIcon,
  ConnectorBrandIcon,
  FolderIcon,
  HardDriveIcon,
  PlugIcon,
} from './Icons';
import { ScanAdoptView } from './ScanAdoptView';

export type MigrateSubTab = 'transfer' | 'relocate' | 'adopt';

interface Props {
  locale: Locale;
  overview: OverviewResponse;
  initialSubTab?: MigrateSubTab;
  initialSource?: string;
  onChanged: () => void;
  onOpenLocations: () => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

export function MigrationView({
  locale,
  overview,
  initialSubTab = 'transfer',
  initialSource = 'local',
  onChanged,
  onOpenLocations,
  onNotify,
}: Props) {
  const [subTab, setSubTab] = useState<MigrateSubTab>(initialSubTab);

  // Location-to-location migration state
  const [source, setSource] = useState<string>(initialSource || 'local');
  const [destination, setDestination] = useState<string>(() => overview.connectors[0]?.name || '');
  const [switchAutoSync, setSwitchAutoSync] = useState(true);
  const [deactivateSource, setDeactivateSource] = useState(false);
  const [migrating, setMigrating] = useState(false);
  const [migrateResult, setMigrateResult] = useState<MigrateLocationResponse | null>(null);

  // Local vault relocation state
  const [newLocalPath, setNewLocalPath] = useState('');
  const [removeOld, setRemoveOld] = useState(false);
  const [relocating, setRelocating] = useState(false);
  const [relocateResult, setRelocateResult] = useState<RelocateVaultResponse | null>(null);

  useEffect(() => {
    setSubTab(initialSubTab);
  }, [initialSubTab]);

  useEffect(() => {
    if (initialSource) {
      setSource(initialSource);
      if (initialSource === destination) {
        const alt =
          initialSource === 'local'
            ? overview.connectors[0]?.name || ''
            : 'local';
        setDestination(alt);
      }
    }
  }, [initialSource, overview.connectors]);

  useEffect(() => {
    if (!destination && overview.connectors.length > 0) {
      const candidate = overview.connectors.find((c) => c.name !== source)?.name || overview.connectors[0].name;
      setDestination(candidate);
    }
  }, [destination, source, overview.connectors]);

  const locationOptions = [
    {
      id: 'local',
      label: `${t(locale, 'migrateLocalOption')} — ${overview.vault_path}`,
      type: 'local',
    },
    ...overview.connectors.map((c) => ({
      id: c.name,
      label: `${c.name} (${connectorTypeLabel(c.type, locale)})`,
      type: c.type,
    })),
  ];

  const handleSwap = () => {
    if (!destination) return;
    const prevSrc = source;
    setSource(destination);
    setDestination(prevSrc);
  };

  const handleMigrate = async () => {
    if (!source || !destination || source === destination) return;
    setMigrating(true);
    setMigrateResult(null);
    try {
      const res = await api.migrateLocation({
        source,
        destination,
        switch_auto_sync: switchAutoSync && destination !== 'local',
        deactivate_source: deactivateSource && source !== 'local',
      });
      setMigrateResult(res);
      onNotify(
        t(locale, 'migrateDoneSummary', {
          snaps: res.snapshots_transferred,
          skipped: res.snapshots_skipped,
          blobs: res.blobs_transferred,
          size: formatBytes(res.bytes_transferred),
        }),
      );
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setMigrating(false);
    }
  };

  const handlePickNewLocalPath = async () => {
    const picked = await api.pickDirectory(t(locale, 'relocateNewLabel'));
    if (picked) setNewLocalPath(picked);
  };

  const handleRelocate = async () => {
    if (!newLocalPath.trim()) return;
    setRelocating(true);
    setRelocateResult(null);
    try {
      const res = await api.relocateLocalVault({
        new_path: newLocalPath.trim(),
        remove_old: removeOld,
      });
      setRelocateResult(res);
      setNewLocalPath('');
      onNotify(
        t(locale, 'relocateDoneMsg', {
          path: res.new_path,
          files: res.files_moved,
          size: formatBytes(res.bytes_moved),
        }),
      );
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setRelocating(false);
    }
  };

  const renderLocationBadge = (id: string) => {
    if (id === 'local') {
      return <HardDriveIcon size={15} />;
    }
    const found = overview.connectors.find((c) => c.name === id);
    if (found) {
      return <ConnectorBrandIcon type={found.type} size={15} />;
    }
    return <PlugIcon size={15} />;
  };

  return (
    <div className="content-scroll">
      <div style={{ display: 'flex', flexDirection: 'column', gap: 20, maxWidth: 980 }}>
        {/* Header + Sub-tab Segmented Control */}
        <div className="section-header" style={{ marginBottom: 0, flexWrap: 'wrap', gap: 12 }}>
          <div>
            <div style={{ fontSize: 18, fontWeight: 650, letterSpacing: '-0.02em' }}>
              {t(locale, 'migratePageTitle')}
            </div>
            <div style={{ fontSize: 12.5, color: 'var(--text-secondary)', marginTop: 3 }}>
              {t(locale, 'migratePageSubtitle')}
            </div>
          </div>

          <div className="segmented" role="tablist">
            <button
              type="button"
              role="tab"
              aria-selected={subTab === 'transfer'}
              className={`seg-btn ${subTab === 'transfer' ? 'active' : ''}`}
              onClick={() => setSubTab('transfer')}
            >
              {t(locale, 'migrateTabTransfer')}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={subTab === 'relocate'}
              className={`seg-btn ${subTab === 'relocate' ? 'active' : ''}`}
              onClick={() => setSubTab('relocate')}
            >
              {t(locale, 'migrateTabRelocate')}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={subTab === 'adopt'}
              className={`seg-btn ${subTab === 'adopt' ? 'active' : ''}`}
              onClick={() => setSubTab('adopt')}
            >
              {t(locale, 'migrateTabAdopt')}
            </button>
          </div>
        </div>

        {/* Sub-tab 1: Cross-location migration */}
        {subTab === 'transfer' && (
          <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
            {overview.connectors.length === 0 ? (
              <div className="empty-state" style={{ padding: '26px 14px' }}>
                <div className="empty-state-title">{t(locale, 'migrateTabTransfer')}</div>
                <div className="empty-state-desc">{t(locale, 'migrateNeedMoreLocations')}</div>
                <button
                  type="button"
                  className="btn btn-primary btn-sm"
                  style={{ marginTop: 8 }}
                  onClick={onOpenLocations}
                >
                  <PlugIcon size={13} />
                  {t(locale, 'addLocationCta')}
                </button>
              </div>
            ) : (
              <>
                <div className="migrate-flow-grid">
                  <div className="migrate-box">
                    <div className="field-label" style={{ display: 'flex', alignItems: 'center', gap: 7 }}>
                      {renderLocationBadge(source)}
                      <span>{t(locale, 'migrateSourceLabel')}</span>
                    </div>
                    <select
                      className="select"
                      value={source}
                      onChange={(e) => {
                        const next = e.target.value;
                        setSource(next);
                        if (next === destination) {
                          const alt = locationOptions.find((o) => o.id !== next)?.id || '';
                          setDestination(alt);
                        }
                      }}
                    >
                      {locationOptions.map((opt) => (
                        <option key={opt.id} value={opt.id}>
                          {opt.label}
                        </option>
                      ))}
                    </select>
                  </div>

                  <button
                    type="button"
                    className="migrate-swap-btn"
                    onClick={handleSwap}
                    title={locale === 'zh-CN' ? '交换源与目标' : 'Swap source and destination'}
                  >
                    <ArrowsExchangeIcon size={15} />
                  </button>

                  <div className="migrate-box">
                    <div className="field-label" style={{ display: 'flex', alignItems: 'center', gap: 7 }}>
                      {renderLocationBadge(destination)}
                      <span>{t(locale, 'migrateDestLabel')}</span>
                    </div>
                    <select
                      className="select"
                      value={destination}
                      onChange={(e) => setDestination(e.target.value)}
                    >
                      {locationOptions
                        .filter((o) => o.id !== source)
                        .map((opt) => (
                          <option key={opt.id} value={opt.id}>
                            {opt.label}
                          </option>
                        ))}
                    </select>
                  </div>
                </div>

                {/* Routing handover options */}
                <div className="inset-group">
                  {destination !== 'local' && (
                    <div className="inset-row">
                      <div className="inset-row-label">
                        <div className="inset-row-title">{t(locale, 'migrateSwitchAutoSync')}</div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={switchAutoSync}
                        className={`apple-switch ${switchAutoSync ? 'checked' : ''}`}
                        onClick={() => setSwitchAutoSync((v) => !v)}
                      >
                        <span className="apple-switch-knob" />
                      </button>
                    </div>
                  )}
                  {source !== 'local' && (
                    <div className="inset-row">
                      <div className="inset-row-label">
                        <div className="inset-row-title">{t(locale, 'migrateDeactivateSource')}</div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={deactivateSource}
                        className={`apple-switch ${deactivateSource ? 'checked' : ''}`}
                        onClick={() => setDeactivateSource((v) => !v)}
                      >
                        <span className="apple-switch-knob" />
                      </button>
                    </div>
                  )}
                </div>

                <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 10 }}>
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={migrating || !source || !destination || source === destination}
                    onClick={handleMigrate}
                  >
                    <ArrowsExchangeIcon size={14} />
                    {migrating ? t(locale, 'migratingBtn') : t(locale, 'migrateStartBtn')}
                  </button>
                </div>

                {migrateResult && (
                  <div className="migrate-result-banner">
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12.5, fontWeight: 500 }}>
                      <CheckCircleIcon size={16} style={{ color: 'var(--green)' }} />
                      <span>
                        {t(locale, 'migrateDoneSummary', {
                          snaps: migrateResult.snapshots_transferred,
                          skipped: migrateResult.snapshots_skipped,
                          blobs: migrateResult.blobs_transferred,
                          size: formatBytes(migrateResult.bytes_transferred),
                        })}
                      </span>
                    </div>
                  </div>
                )}
              </>
            )}
          </div>
        )}

        {/* Sub-tab 2: Relocate primary local Agent vault */}
        {subTab === 'relocate' && (
          <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
            <div className="inset-group">
              <div className="inset-row">
                <div className="inset-row-label">
                  <div className="inset-row-title">{t(locale, 'relocateCurrentLabel')}</div>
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
            </div>

            <div className="field">
              <label className="field-label">{t(locale, 'relocateNewLabel')}</label>
              <div className="input-with-btn">
                <input
                  className="input input-mono"
                  placeholder={t(locale, 'relocateNewPlaceholder')}
                  value={newLocalPath}
                  onChange={(e) => setNewLocalPath(e.target.value)}
                />
                {isWailsRuntime() && (
                  <button type="button" className="btn" onClick={handlePickNewLocalPath}>
                    <FolderIcon size={14} />
                    {t(locale, 'chooseFolder')}
                  </button>
                )}
              </div>
            </div>

            <div className="inset-group">
              <div className="inset-row">
                <div className="inset-row-label">
                  <div className="inset-row-title">{t(locale, 'relocateRemoveOldLabel')}</div>
                </div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={removeOld}
                  className={`apple-switch ${removeOld ? 'checked' : ''}`}
                  onClick={() => setRemoveOld((v) => !v)}
                >
                  <span className="apple-switch-knob" />
                </button>
              </div>
            </div>

            <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
              <button
                type="button"
                className="btn btn-primary"
                disabled={relocating || !newLocalPath.trim()}
                onClick={handleRelocate}
              >
                <HardDriveIcon size={14} />
                {relocating ? t(locale, 'relocatingBtn') : t(locale, 'relocateStartBtn')}
              </button>
            </div>

            {relocateResult && (
              <div className="migrate-result-banner">
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12.5, fontWeight: 500 }}>
                  <CheckCircleIcon size={16} style={{ color: 'var(--green)' }} />
                  <span>
                    {t(locale, 'relocateDoneMsg', {
                      path: relocateResult.new_path,
                      files: relocateResult.files_moved,
                      size: formatBytes(relocateResult.bytes_moved),
                    })}
                  </span>
                </div>
              </div>
            )}
          </div>
        )}

        {/* Sub-tab 3: Adopt scattered legacy .bak files into managed location */}
        {subTab === 'adopt' && (
          <div style={{ margin: '-22px -24px -32px' }}>
            <ScanAdoptView
              locale={locale}
              defaultDir={overview.default_scan_dir}
              defaultRetention={overview.default_retention_class}
              onChanged={onChanged}
              onNotify={onNotify}
            />
          </div>
        )}
      </div>
    </div>
  );
}
