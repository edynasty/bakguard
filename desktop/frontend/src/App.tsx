import { useCallback, useEffect, useRef, useState } from 'react';
import { api, handleTitlebarDoubleClick } from './api';
import appIconDark from './assets/appicon-dark.png';
import appIconLight from './assets/appicon.png';
import { AgentsView } from './components/AgentsView';
import { ConnectorsView } from './components/ConnectorsView';
import { PlusIcon, RefreshIcon, SearchIcon, SparkleIcon } from './components/Icons';
import { InitVaultView } from './components/InitVaultView';
import { MigrationView, type MigrateSubTab } from './components/MigrationView';
import { NewBackupSheet } from './components/NewBackupSheet';
import { OverviewView } from './components/OverviewView';
import { SettingsView } from './components/SettingsView';
import { Sidebar } from './components/Sidebar';
import { SnapshotsView } from './components/SnapshotsView';
import { detectInitialLocale, t } from './i18n';
import type {
  AuthPromptEvent,
  CloudAdapterEnv,
  ConnectorTestResponse,
  ConnectorTypeSpec,
  DaemonStatus,
  Locale,
  LocationQuota,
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
    brew_available: false,
    gdrive_builtin_oauth: false,
    onedrive_builtin_oauth: false,
  });
  const [quotas, setQuotas] = useState<Record<string, LocationQuota>>({});
  const [quotasLoading, setQuotasLoading] = useState(false);
  const [loading, setLoading] = useState(true);
  const [activeTab, setActiveTab] = useState<NavTab>('overview');
  const [migrateSubTab, setMigrateSubTab] = useState<MigrateSubTab>('transfer');
  const [migrateInitialSource, setMigrateInitialSource] = useState<string>('local');
  const [searchQuery, setSearchQuery] = useState('');
  const [selectedSnapshotID, setSelectedSnapshotID] = useState('');
  const [refreshToken, setRefreshToken] = useState(0);
  const [listRefreshToken, setListRefreshToken] = useState(0);

  const [newBackupOpen, setNewBackupOpen] = useState(false);
  const [newBackupPickMode, setNewBackupPickMode] = useState<'file' | 'folder' | null>(null);
  const [openAddConnSignal, setOpenAddConnSignal] = useState(0);
  const [editConnectorName, setEditConnectorName] = useState('');
  const [testResults, setTestResults] = useState<Record<string, ConnectorTestResponse>>({});
  const [syncingAll, setSyncingAll] = useState(false);
  const [localSyncing, setLocalSyncing] = useState(false);
  const [daemonStatus, setDaemonStatus] = useState<DaemonStatus | null>(null);
  const [authPrompt, setAuthPrompt] = useState<AuthPromptEvent | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const toastIDRef = useRef(1);

  const notify = useCallback((message: string, isError = false) => {
    const id = toastIDRef.current++;
    setToasts((prev) => [...prev.slice(-3), { id, message, isError }]);
    window.setTimeout(() => {
      setToasts((prev) => prev.filter((item) => item.id !== id));
    }, 4200);
  }, []);

  // Theme management
  useEffect(() => {
    localStorage.setItem('bakguard.theme', theme);
    const apply = () => {
      const next = resolveTheme(theme);
      setResolvedTheme(next);
      document.documentElement.setAttribute('data-theme', next);
      void api.setAppIconTheme(next === 'dark').catch(() => {});
      const link = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
      if (link) {
        link.href = next === 'dark' ? appIconDark : appIconLight;
      }
    };
    apply();
    if (theme === 'system') {
      const mq = window.matchMedia('(prefers-color-scheme: dark)');
      mq.addEventListener('change', apply);
      return () => mq.removeEventListener('change', apply);
    }
    return undefined;
  }, [theme]);

  // Locale persistence
  useEffect(() => {
    localStorage.setItem('bakguard.locale', locale);
    document.documentElement.lang = locale;
  }, [locale]);

  // Global macOS keyboard shortcuts (⌘K / ⌘F search, ⌘, settings, ⌘R refresh, ⌘N new backup)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey)) return;
      const key = e.key.toLowerCase();
      if (key === 'k' || key === 'f') {
        e.preventDefault();
        setActiveTab('records');
        window.setTimeout(() => searchRef.current?.focus(), 20);
      } else if (key === ',') {
        e.preventDefault();
        setActiveTab('settings');
      } else if (key === 'r') {
        e.preventDefault();
        setRefreshToken((n) => n + 1);
      } else if (key === 'n') {
        e.preventDefault();
        setNewBackupPickMode(null);
        setNewBackupOpen(true);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  // Subscribe to Wails OAuth prompt events
  useEffect(() => {
    return api.onAuthPrompt((evt) => {
      setAuthPrompt(evt);
    });
  }, []);

  const loadQuotas = useCallback(async () => {
    setQuotasLoading(true);
    try {
      const list = await api.listLocationQuotas();
      const map: Record<string, LocationQuota> = {};
      for (const q of list || []) {
        map[q.name] = q;
      }
      setQuotas(map);
    } catch {
      // Quotas are best-effort; ignore offline errors silently.
    } finally {
      setQuotasLoading(false);
    }
  }, []);

  const lastSoftRefreshRef = useRef(0);
  const lastOverviewSigRef = useRef('');

  const loadData = useCallback(
    async (options?: { skipQuotas?: boolean; fromRefreshToken?: boolean }) => {
      try {
        const [ov, cat, env, dSt] = await Promise.all([
          api.getOverview(),
          api.listConnectorCatalog(),
          api.detectCloudAdapters().catch(() => ({
            icloud_available: false,
            rclone_installed: false,
            rclone_remotes: [],
            brew_available: false,
            gdrive_builtin_oauth: false,
            onedrive_builtin_oauth: false,
          })),
          api.getDaemonStatus().catch(() => null),
        ]);
        const nextSig = `${ov.stats.snapshot_count}:${ov.stats.local_snapshot_count}:${ov.stats.remote_only_count}:${ov.stats.local_only_count || 0}:${ov.recent_snapshots?.[0]?.snapshot_id || ''}`;
        if (!options?.fromRefreshToken && lastOverviewSigRef.current && lastOverviewSigRef.current !== nextSig) {
          setListRefreshToken((n) => n + 1);
        }
        lastOverviewSigRef.current = nextSig;
        setOverview(ov);
        setCatalog(cat || []);
        setCloudEnv(env);
        if (dSt) {
          setDaemonStatus(dSt);
        }
        lastSoftRefreshRef.current = Date.now();
        if (ov.initialized && !options?.skipQuotas) {
          void loadQuotas();
        }
      } catch (err) {
        notify(err instanceof Error ? err.message : String(err), true);
      } finally {
        setLoading(false);
      }
    },
    [notify, loadQuotas],
  );

  useEffect(() => {
    void loadData({ fromRefreshToken: true });
  }, [loadData, refreshToken]);

  // Keep sidebar & overview counts live when switching tabs or refocusing the window
  // (e.g. after CLI or an AI Agent creates/migrates backups in the background).
  useEffect(() => {
    const refreshIfStale = () => {
      if (Date.now() - lastSoftRefreshRef.current < 1500) return;
      void loadData({ skipQuotas: true });
    };
    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        refreshIfStale();
      }
    };
    window.addEventListener('focus', refreshIfStale);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.removeEventListener('focus', refreshIfStale);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [loadData]);

  useEffect(() => {
    if (Date.now() - lastSoftRefreshRef.current >= 1000) {
      void loadData({ skipQuotas: true });
    }
  }, [activeTab, loadData]);

  // Poll smoothly while either the background daemon or an in-process push is active so
  // per-file upload progress and status stay live without stalling the UI.
  const isActivelySyncing = Boolean(daemonStatus?.syncing) || syncingAll || localSyncing;
  useEffect(() => {
    if (!isActivelySyncing) return undefined;
    let inFlight = false;
    let sawSyncing = Boolean(daemonStatus?.syncing);
    const poll = async () => {
      if (inFlight) return;
      inFlight = true;
      try {
        const next = await api.getDaemonStatus();
        setDaemonStatus(next);
        if (next.syncing) {
          sawSyncing = true;
        } else if (sawSyncing && !syncingAll && !localSyncing) {
          sawSyncing = false;
          void loadData({ skipQuotas: true });
        }
      } catch {
        // Ignore transient IPC read errors.
      } finally {
        inFlight = false;
      }
    };
    const kickTimer = window.setTimeout(() => {
      void poll();
    }, 150);
    const timer = window.setInterval(() => {
      void poll();
    }, 350);
    return () => {
      window.clearTimeout(kickTimer);
      window.clearInterval(timer);
    };
  }, [isActivelySyncing, daemonStatus?.syncing, syncingAll, localSyncing, loadData]);

  const handleTotalCountSync = useCallback(
    (count: number) => {
      setOverview((prev) => {
        if (!prev || prev.stats.snapshot_count === count) return prev;
        return {
          ...prev,
          stats: {
            ...prev.stats,
            snapshot_count: count,
          },
        };
      });
    },
    [],
  );

  const handleRefreshAll = () => {
    setRefreshToken((n) => n + 1);
  };

  const openAddLocation = () => {
    setActiveTab('locations');
    setOpenAddConnSignal((n) => n + 1);
  };

  const openMigration = (sub: MigrateSubTab, src = 'local') => {
    setMigrateSubTab(sub);
    setMigrateInitialSource(src);
    setActiveTab('migrate');
  };

  const handleSyncAllPush = async () => {
    if (daemonStatus?.running) {
      setSyncingAll(true);
      try {
        const next = await api.triggerDaemonSync('');
        setDaemonStatus({ ...next, syncing: true });
        notify(t(locale, 'daemonTriggeredMsg'));
      } catch (err) {
        notify(err instanceof Error ? err.message : String(err), true);
      } finally {
        setSyncingAll(false);
      }
      return;
    }
    setSyncingAll(true);
    try {
      const res = await api.syncConnector({ direction: 'push' });
      const totalSynced = (res.reports || []).reduce((acc, r) => acc + (r.manifests_synced?.length || 0), 0);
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
    if (daemonStatus?.running) {
      try {
        const next = await api.triggerDaemonSync(name);
        setDaemonStatus({ ...next, syncing: true });
        notify(t(locale, 'daemonTriggeredMsg'));
      } catch (err) {
        notify(err instanceof Error ? err.message : String(err), true);
      }
      return;
    }
    setLocalSyncing(true);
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
    } finally {
      setLocalSyncing(false);
    }
  };

  const handleConfigureAllAgents = async () => {
    try {
      await api.installAgentAssets({ harness: 'detected', with_hook: false });
      notify(t(locale, 'agentsInstallAllDone'));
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
          resolvedTheme={resolvedTheme}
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
    locations: t(locale, 'navLocations'),
    agents: t(locale, 'navAgents'),
    migrate: t(locale, 'navMigrate'),
    records: t(locale, 'navRecords'),
    settings: t(locale, 'navSettings'),
  };

  const harnesses = overview?.agent_harnesses || [];
  const detectedHarnesses = harnesses.filter((h) => h.detected);
  const agentPool = detectedHarnesses.length > 0 ? detectedHarnesses : harnesses;
  const readyAgentsCount = agentPool.filter((h) => h.rule_installed && h.skill_installed).length;
  const sidebarAgentTotal = agentPool.length;

  const connectorNames = new Set((overview?.connectors || []).map((c) => c.name));
  const autoCloudTargets = Array.from(
    new Set(
      [
        overview?.primary_target && overview.primary_target !== 'local' ? overview.primary_target : '',
        ...(overview?.auto_sync_remotes || []),
      ].filter((name) => Boolean(name) && name !== 'local' && connectorNames.has(name)),
    ),
  );
  const defaultUploadRemote =
    autoCloudTargets[0] ||
    (overview?.connectors || []).find((c) => c.type !== 'local')?.name ||
    '';
  const daemonHasError =
    !isActivelySyncing &&
    Boolean(daemonStatus?.running && !daemonStatus.last_sync_ok && daemonStatus.last_error);

  const handleEnableAutoCloud = async () => {
    try {
      const next = await api.setDaemonEnabled({
        enabled: true,
        interval_seconds: daemonStatus?.interval_seconds || 300,
        pull_index: daemonStatus?.pull_index ?? true,
      });
      setDaemonStatus(next);
      if (defaultUploadRemote) {
        const triggered = await api.triggerDaemonSync(defaultUploadRemote);
        setDaemonStatus({ ...triggered, syncing: true });
      }
      notify(t(locale, 'daemonEnabledMsg'));
      handleRefreshAll();
    } catch (err) {
      notify(err instanceof Error ? err.message : String(err), true);
    }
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
        vaultPath={overview?.vault_path || ''}
        version={overview?.version}
        agentReadyCount={readyAgentsCount}
        agentTotalCount={sidebarAgentTotal}
        snapshotCount={overview?.stats.snapshot_count || 0}
        connectors={overview?.connectors || []}
        testResults={testResults}
        onOpenConnector={(name) => {
          setActiveTab('locations');
          setEditConnectorName(name);
        }}
        onAddConnector={openAddLocation}
      />

      <main className="main-area">
        <header className="toolbar drag-region" onDoubleClick={handleTitlebarDoubleClick}>
          <div className="toolbar-title-group">
            <span className="toolbar-title">{tabTitles[activeTab]}</span>
            {overview && (
              <button
                type="button"
                className="toolbar-status toolbar-status-btn no-drag"
                title={daemonHasError ? daemonStatus?.last_error : undefined}
                onClick={() => setActiveTab(isActivelySyncing ? 'records' : 'settings')}
              >
                <span className={`status-dot ${isActivelySyncing ? 'syncing' : daemonHasError ? 'err' : 'ok'}`} />
                {isActivelySyncing
                  ? daemonStatus?.progress && daemonStatus.progress.total > 0
                    ? t(locale, 'daemonToolbarSyncingCount', {
                        done: daemonStatus.progress.completed + daemonStatus.progress.failed,
                        total: daemonStatus.progress.total,
                      })
                    : t(locale, 'daemonToolbarSyncing')
                  : daemonHasError
                    ? t(locale, 'daemonToolbarError')
                    : daemonStatus?.running
                      ? t(locale, 'daemonToolbarActive')
                      : t(locale, 'vaultHealthy')}
              </button>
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
                  if (activeTab !== 'records' && e.target.value.trim()) {
                    setActiveTab('records');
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

            {activeTab === 'agents' ? (
              <button
                type="button"
                className="btn btn-primary"
                onClick={handleConfigureAllAgents}
              >
                <SparkleIcon size={14} />
                {t(locale, 'configureAllAgentsCta')}
              </button>
            ) : activeTab === 'records' ? (
              <button
                type="button"
                className="btn"
                onClick={() => {
                  setNewBackupPickMode(null);
                  setNewBackupOpen(true);
                }}
              >
                <PlusIcon size={14} />
                {t(locale, 'newBackup')}
              </button>
            ) : (
              <button type="button" className="btn btn-primary" onClick={openAddLocation}>
                <PlusIcon size={15} />
                {t(locale, 'addLocationCta')}
              </button>
            )}
          </div>
        </header>

        {overview && activeTab === 'overview' && (
          <OverviewView
            locale={locale}
            overview={overview}
            quotas={quotas}
            testResults={testResults}
            syncingAll={isActivelySyncing}
            onAddLocation={openAddLocation}
            onOpenAgents={() => setActiveTab('agents')}
            onOpenMigrateTransfer={() => openMigration('transfer', 'local')}
            onOpenMigrateRelocate={() => openMigration('relocate', 'local')}
            onOpenMigrateAdopt={() => openMigration('adopt', 'local')}
            onOpenLocations={() => setActiveTab('locations')}
            onOpenSnapshot={(id) => {
              setSelectedSnapshotID(id);
              setActiveTab('records');
            }}
            onViewAllSnapshots={() => setActiveTab('records')}
            onSyncAllPush={handleSyncAllPush}
            onSyncSingle={handleSyncSingle}
          />
        )}

        {overview && activeTab === 'locations' && (
          <ConnectorsView
            locale={locale}
            vaultPath={overview.vault_path}
            encrypted={overview.encrypted}
            dedupBytes={overview.stats.unique_blob_size}
            primaryTarget={overview.primary_target || 'local'}
            keepLocalCopy={overview.keep_local_copy ?? true}
            routingRules={overview.routing_rules || []}
            catalog={catalog}
            cloudEnv={cloudEnv}
            connectors={overview.connectors || []}
            quotas={quotas}
            quotasLoading={quotasLoading}
            onRefreshQuotas={loadQuotas}
            testResults={testResults}
            onTestResult={(name, res) =>
              setTestResults((prev) => ({ ...prev, [name]: res }))
            }
            onChanged={handleRefreshAll}
            onNotify={notify}
            onTriggerPush={handleSyncSingle}
            onRelocateLocal={() => openMigration('relocate', 'local')}
            onMigrateFrom={(src) => openMigration('transfer', src)}
            openAddSignal={openAddConnSignal}
            editTargetName={editConnectorName}
            onClearEditTarget={() => setEditConnectorName('')}
            authPrompt={authPrompt}
            onClearAuthPrompt={() => setAuthPrompt(null)}
          />
        )}

        {overview && activeTab === 'agents' && (
          <AgentsView
            locale={locale}
            overview={overview}
            onChanged={handleRefreshAll}
            onOpenLocations={() => setActiveTab('locations')}
            onNotify={notify}
          />
        )}

        {overview && activeTab === 'migrate' && (
          <MigrationView
            locale={locale}
            overview={overview}
            initialSubTab={migrateSubTab}
            initialSource={migrateInitialSource}
            onChanged={handleRefreshAll}
            onOpenLocations={openAddLocation}
            onNotify={notify}
          />
        )}

        {overview && activeTab === 'records' && (
          <SnapshotsView
            locale={locale}
            searchQuery={searchQuery}
            selectedID={selectedSnapshotID}
            onSelectID={setSelectedSnapshotID}
            refreshToken={refreshToken + listRefreshToken}
            syncProgress={daemonStatus?.progress ?? null}
            defaultUploadRemote={defaultUploadRemote}
            autoCloudTargets={autoCloudTargets}
            pendingLocalOnlyCount={overview.stats.local_only_count || 0}
            daemonRunning={Boolean(daemonStatus?.running)}
            daemonLastError={daemonHasError ? daemonStatus?.last_error || '' : ''}
            syncingAll={isActivelySyncing}
            onSyncAllPush={handleSyncAllPush}
            onEnableAutoCloud={handleEnableAutoCloud}
            onChanged={handleRefreshAll}
            onTotalCountSync={handleTotalCountSync}
            onNotify={notify}
          />
        )}

        {overview && activeTab === 'settings' && (
          <SettingsView
            locale={locale}
            onLocaleChange={setLocale}
            theme={theme}
            onThemeChange={setTheme}
            overview={overview}
            autoCloudTargets={autoCloudTargets}
            daemonStatus={daemonStatus}
            onDaemonStatusChange={setDaemonStatus}
            onChanged={handleRefreshAll}
            onOpenRelocate={() => openMigration('relocate', 'local')}
            onNotify={notify}
          />
        )}
      </main>

      {overview && newBackupOpen && (
        <NewBackupSheet
          locale={locale}
          defaultRetention={overview.default_retention_class}
          hasAutoSyncRemotes={overview.auto_sync_remotes.length > 0}
          initialPickMode={newBackupPickMode}
          onClose={() => {
            setNewBackupOpen(false);
            setNewBackupPickMode(null);
          }}
          onSaved={(snapID) => {
            setSelectedSnapshotID(snapID);
            handleRefreshAll();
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
    <div className="toast-host" aria-live="polite">
      {toasts.map((item) => (
        <div key={item.id} className={`toast ${item.isError ? 'err' : 'ok'}`}>
          <span className="toast-dot" />
          <span>{item.message}</span>
        </div>
      ))}
    </div>
  );
}
