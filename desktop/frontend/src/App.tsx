import { useCallback, useEffect, useRef, useState } from 'react';
import { api } from './api';
import { ConnectorsView } from './components/ConnectorsView';
import { PlusIcon, RefreshIcon, SearchIcon } from './components/Icons';
import { InitVaultView } from './components/InitVaultView';
import { NewBackupSheet } from './components/NewBackupSheet';
import { OverviewView } from './components/OverviewView';
import { ScanAdoptView } from './components/ScanAdoptView';
import { SettingsView } from './components/SettingsView';
import { Sidebar } from './components/Sidebar';
import { SnapshotsView } from './components/SnapshotsView';
import { detectInitialLocale, t } from './i18n';
import type {
  AuthPromptEvent,
  CloudAdapterEnv,
  ConnectorTestResponse,
  ConnectorTypeSpec,
  Locale,
  NavTab,
  OverviewResponse,
  ThemeMode,
} from './types';

interface Toast {
  id: number;
  message: string;
  isError: boolean;
}

function resolveTheme(mode: ThemeMode): 'light' | 'dark' {
  if (mode === 'light' || mode === 'dark') return mode;
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

export function App() {
  const [locale, setLocale] = useState<Locale>(() => detectInitialLocale());
  const [theme, setTheme] = useState<ThemeMode>(() => {
    const saved = localStorage.getItem('bakguard.theme');
    if (saved === 'light' || saved === 'dark' || saved === 'system') return saved;
    return 'system';
  });

  const [resolvedTheme, setResolvedTheme] = useState<'light' | 'dark'>(() => resolveTheme(theme));
  const [overview, setOverview] = useState<OverviewResponse | null>(null);
  const [catalog, setCatalog] = useState<ConnectorTypeSpec[]>([]);
  const [cloudEnv, setCloudEnv] = useState<CloudAdapterEnv>({
    icloud_available: false,
    rclone_installed: false,
    rclone_remotes: [],
  });
  const [loading, setLoading] = useState(true);
  const [activeTab, setActiveTab] = useState<NavTab>('overview');
  const [searchQuery, setSearchQuery] = useState('');
  const [selectedSnapshotID, setSelectedSnapshotID] = useState('');
  const [refreshToken, setRefreshToken] = useState(0);

  const [newBackupOpen, setNewBackupOpen] = useState(false);
  const [newBackupPickMode, setNewBackupPickMode] = useState<'file' | 'folder' | null>(null);
  const [openAddConnSignal, setOpenAddConnSignal] = useState(0);
  const [editConnectorName, setEditConnectorName] = useState('');
  const [testResults, setTestResults] = useState<Record<string, ConnectorTestResponse>>({});
  const [syncingAll, setSyncingAll] = useState(false);
  const [authPrompt, setAuthPrompt] = useState<AuthPromptEvent | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);

  const searchRef = useRef<HTMLInputElement>(null);

  const notify = useCallback((message: string, isError = false) => {
    const id = Date.now() + Math.floor(Math.random() * 1000);
    setToasts((prev) => [...prev, { id, message, isError }]);
    window.setTimeout(() => {
      setToasts((prev) => prev.filter((item) => item.id !== id));
    }, 4200);
  }, []);

  const loadOverview = useCallback(async () => {
    try {
      const [ov, cat, env] = await Promise.all([
        api.getOverview(),
        api.listConnectorCatalog(),
        api.detectCloudAdapters(),
      ]);
      setOverview(ov);
      setCatalog(cat || []);
      if (env) setCloudEnv(env);
    } catch (err) {
      notify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setLoading(false);
    }
  }, [notify]);

  useEffect(() => {
    void loadOverview();
  }, [loadOverview]);

  useEffect(() => {
    localStorage.setItem('bakguard.locale', locale);
    document.documentElement.lang = locale;
  }, [locale]);

  useEffect(() => {
    localStorage.setItem('bakguard.theme', theme);
    const apply = () => {
      const next = resolveTheme(theme);
      setResolvedTheme(next);
      document.documentElement.dataset.theme = next;
    };
    apply();
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const listener = () => {
      if (theme === 'system') apply();
    };
    mq.addEventListener('change', listener);
    return () => mq.removeEventListener('change', listener);
  }, [theme]);

  useEffect(() => {
    return api.onAuthPrompt((ev) => setAuthPrompt(ev));
  }, []);

  // Global macOS keyboard shortcuts (⌘K search, ⌘N new backup)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        searchRef.current?.focus();
        searchRef.current?.select();
      } else if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'n') {
        if (overview?.initialized) {
          e.preventDefault();
          setNewBackupPickMode(null);
          setNewBackupOpen(true);
        }
      } else if (e.key === 'Escape') {
        setNewBackupOpen(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [overview?.initialized]);

  const handleRefreshAll = useCallback(() => {
    setRefreshToken((n) => n + 1);
    void loadOverview();
  }, [loadOverview]);

  const handleSyncAllPush = async () => {
    setSyncingAll(true);
    try {
      const res = await api.syncConnector({ direction: 'push' });
      const totalSynced = (res.reports || []).reduce(
        (acc, r) => acc + (r.manifests_synced?.length || 0),
        0,
      );
      const totalBlobs = (res.reports || []).reduce((acc, r) => acc + r.blobs_transferred, 0);
      const totalDedup = (res.reports || []).reduce((acc, r) => acc + r.blobs_deduped, 0);
      notify(t(locale, 'syncDone', { synced: totalSynced, blobs: totalBlobs, dedup: totalDedup }));
      handleRefreshAll();
    } catch (err) {
      notify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setSyncingAll(false);
    }
  };

  const handleSyncSingle = async (name: string) => {
    try {
      const res = await api.syncConnector({ remote: name, direction: 'push' });
      const rep = res.reports?.[0];
      if (rep) {
        notify(
          `${name}: ${t(locale, 'syncDone', {
            synced: rep.manifests_synced?.length || 0,
            blobs: rep.blobs_transferred,
            dedup: rep.blobs_deduped,
          })}`,
        );
      }
      handleRefreshAll();
    } catch (err) {
      notify(err instanceof Error ? err.message : String(err), true);
    }
  };

  if (loading && !overview) {
    return (
      <div className="init-screen">
        <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>BakGuard…</div>
      </div>
    );
  }

  if (overview && !overview.initialized) {
    return (
      <>
        <InitVaultView
          locale={locale}
          defaultVaultPath={overview.vault_path}
          onInitialized={(ov) => {
            setOverview(ov);
            setRefreshToken((n) => n + 1);
          }}
          onNotify={notify}
        />
        <ToastHost toasts={toasts} />
      </>
    );
  }

  const tabTitles: Record<NavTab, string> = {
    overview: t(locale, 'navOverview'),
    snapshots: t(locale, 'navSnapshots'),
    scan: t(locale, 'navScan'),
    connectors: t(locale, 'navConnectors'),
    settings: t(locale, 'navSettings'),
  };

  return (
    <div className="app-shell">
      <Sidebar
        locale={locale}
        onLocaleChange={setLocale}
        theme={theme}
        resolvedTheme={resolvedTheme}
        onThemeChange={setTheme}
        activeTab={activeTab}
        onSelectTab={setActiveTab}
        snapshotCount={overview?.stats.snapshot_count || 0}
        connectors={overview?.connectors || []}
        testResults={testResults}
        onOpenConnector={(name) => {
          setActiveTab('connectors');
          setEditConnectorName(name);
        }}
        onAddConnector={() => {
          setActiveTab('connectors');
          setOpenAddConnSignal((n) => n + 1);
        }}
      />

      <main className="main-area">
        <header className="toolbar drag-region">
          <div className="toolbar-title-group">
            <span className="toolbar-title">{tabTitles[activeTab]}</span>
            {overview && (
              <span className="pill pill-green" style={{ fontSize: 10.5 }}>
                {t(locale, 'vaultHealthy')}
              </span>
            )}
          </div>

          <div className="toolbar-right no-drag">
            <div className="search-box">
              <SearchIcon size={14} />
              <input
                ref={searchRef}
                className="search-input"
                placeholder={t(locale, 'searchPlaceholder')}
                value={searchQuery}
                onChange={(e) => {
                  setSearchQuery(e.target.value);
                  if (activeTab !== 'snapshots' && e.target.value.trim()) {
                    setActiveTab('snapshots');
                  }
                }}
              />
              {!searchQuery && <span className="search-kbd">⌘K</span>}
            </div>

            <button
              type="button"
              className="btn btn-icon"
              title={t(locale, 'refresh')}
              aria-label={t(locale, 'refresh')}
              onClick={handleRefreshAll}
            >
              <RefreshIcon size={14} />
            </button>

            <button
              type="button"
              className="btn btn-primary"
              onClick={() => {
                setNewBackupPickMode(null);
                setNewBackupOpen(true);
              }}
            >
              <PlusIcon size={15} />
              {t(locale, 'newBackup')}
            </button>
          </div>
        </header>

        {overview && activeTab === 'overview' && (
          <OverviewView
            locale={locale}
            overview={overview}
            testResults={testResults}
            syncingAll={syncingAll}
            onBackupFile={() => {
              setNewBackupPickMode('file');
              setNewBackupOpen(true);
            }}
            onBackupFolder={() => {
              setNewBackupPickMode('folder');
              setNewBackupOpen(true);
            }}
            onAddConnector={() => {
              setActiveTab('connectors');
              setOpenAddConnSignal((n) => n + 1);
            }}
            onOpenScan={() => setActiveTab('scan')}
            onOpenConnectors={() => setActiveTab('connectors')}
            onOpenSnapshot={(id) => {
              setSelectedSnapshotID(id);
              setActiveTab('snapshots');
            }}
            onViewAllSnapshots={() => setActiveTab('snapshots')}
            onSyncAllPush={handleSyncAllPush}
            onSyncSingle={handleSyncSingle}
          />
        )}

        {overview && activeTab === 'snapshots' && (
          <SnapshotsView
            locale={locale}
            searchQuery={searchQuery}
            selectedID={selectedSnapshotID}
            onSelectID={setSelectedSnapshotID}
            refreshToken={refreshToken}
            onChanged={handleRefreshAll}
            onNotify={notify}
          />
        )}

        {overview && activeTab === 'scan' && (
          <ScanAdoptView
            locale={locale}
            defaultDir={overview.default_scan_dir}
            defaultRetention={overview.default_retention_class}
            onChanged={handleRefreshAll}
            onNotify={notify}
          />
        )}

        {overview && activeTab === 'connectors' && (
          <ConnectorsView
            locale={locale}
            catalog={catalog}
            cloudEnv={cloudEnv}
            connectors={overview.connectors || []}
            testResults={testResults}
            onTestResult={(name, res) =>
              setTestResults((prev) => ({ ...prev, [name]: res }))
            }
            onChanged={handleRefreshAll}
            onNotify={notify}
            openAddSignal={openAddConnSignal}
            editTargetName={editConnectorName}
            onClearEditTarget={() => setEditConnectorName('')}
            authPrompt={authPrompt}
            onClearAuthPrompt={() => setAuthPrompt(null)}
          />
        )}

        {overview && activeTab === 'settings' && (
          <SettingsView
            locale={locale}
            onLocaleChange={setLocale}
            theme={theme}
            onThemeChange={setTheme}
            overview={overview}
            onChanged={handleRefreshAll}
            onNotify={notify}
          />
        )}
      </main>

      {newBackupOpen && overview && (
        <NewBackupSheet
          locale={locale}
          initialPickMode={newBackupPickMode}
          defaultRetention={overview.default_retention_class}
          hasAutoSyncRemotes={(overview.auto_sync_remotes || []).length > 0}
          onClose={() => setNewBackupOpen(false)}
          onSaved={(snapID, warning) => {
            setNewBackupOpen(false);
            setSelectedSnapshotID(snapID);
            notify(
              warning
                ? `${t(locale, 'snapshotCreated')} (${warning})`
                : `${t(locale, 'snapshotCreated')} · ${snapID.slice(0, 12)}`,
              Boolean(warning),
            );
            handleRefreshAll();
            setActiveTab('snapshots');
          }}
          onNotify={notify}
        />
      )}

      <ToastHost toasts={toasts} />
    </div>
  );
}

function ToastHost({ toasts }: { toasts: Toast[] }) {
  if (toasts.length === 0) return null;
  return (
    <div className="toast-container" role="status" aria-live="polite">
      {toasts.map((item) => (
        <div key={item.id} className={`toast ${item.isError ? 'error' : 'success'}`}>
          {item.message}
        </div>
      ))}
    </div>
  );
}
