import type {
  AdoptResult,
  AuthPromptEvent,
  CheckPathResponse,
  CloudAdapterEnv,
  ConnectorAuthStatus,
  ConnectorSaveRequest,
  ConnectorSaveResponse,
  ConnectorTestResponse,
  ConnectorTypeSpec,
  ConnectorView,
  DaemonLogsResponse,
  DaemonStatus,
  DeleteSnapshotResponse,
  DeleteSnapshotsBatchResponse,
  DiffResult,
  HarnessResult,
  ListSnapshotsResponse,
  LocationQuota,
  MigrateLocationRequest,
  MigrateLocationResponse,
  OverviewResponse,
  PlatformInfo,
  ProxyConfig,
  ProxyStatusInfo,
  ProxyTestResult,
  QuickCloudConnectRequest,
  QuickCloudConnectResponse,
  RelocateVaultRequest,
  RelocateVaultResponse,
  RestoreResult,
  RouteDecision,
  RoutingRule,
  SaveSnapshotResponse,
  ScanResponse,
  SnapshotDeleteMode,
  SnapshotDetailResponse,
  SyncResponse,
  UpdateCheckResponse,
  VersionInfo,
} from './types';

declare global {
  interface Window {
    go?: {
      main?: {
        App?: Record<string, (...args: unknown[]) => Promise<unknown>>;
      };
    };
    runtime?: {
      EventsOn?: (eventName: string, callback: (...data: unknown[]) => void) => () => void;
      BrowserOpenURL?: (url: string) => void;
      WindowToggleMaximise?: () => void;
    };
  }
}

function getWailsApp(): Record<string, (...args: unknown[]) => Promise<unknown>> | null {
  return window.go?.main?.App ?? null;
}

export function isWailsRuntime(): boolean {
  return getWailsApp() !== null;
}

async function callPreview<T>(method: string, payload?: unknown): Promise<T> {
  const res = await fetch(`/__preview_api/${method}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: payload !== undefined ? JSON.stringify(payload) : '{}',
  });
  const json = await res.json();
  if (!res.ok) {
    throw new Error(json?.error || `HTTP ${res.status}`);
  }
  return json.data as T;
}

async function invoke<T>(method: string, wailsArgs: unknown[], previewPayload?: unknown): Promise<T> {
  const wails = getWailsApp();
  if (wails && typeof wails[method] === 'function') {
    return (await wails[method](...wailsArgs)) as T;
  }
  return callPreview<T>(method, previewPayload);
}

export const api = {
  getPlatformInfo: () => invoke<PlatformInfo>('GetPlatformInfo', []),
  getOverview: () => invoke<OverviewResponse>('GetOverview', []),
  initVault: (path: string, encrypt: boolean) =>
    invoke<OverviewResponse>('InitVault', [{ path, encrypt }], { path, encrypt }),
  updateDefaults: (req: { retention_class: string; max_file_size_mb: number; auto_sync_remotes: string[] }) =>
    invoke<OverviewResponse>('UpdateDefaults', [req], req),

  checkPath: (path: string) => invoke<CheckPathResponse>('CheckPath', [path], { path }),
  saveSnapshot: (req: {
    path: string;
    reason: string;
    retention_class: string;
    tags: string[];
    auto_sync: boolean;
  }) => invoke<SaveSnapshotResponse>('SaveSnapshot', [req], req),

  listSnapshots: (req: {
    q?: string;
    class?: string;
    remote?: string;
    actor?: string;
    limit?: number;
  }) => invoke<ListSnapshotsResponse>('ListSnapshots', [req], req),
  getSnapshot: (id: string) => invoke<SnapshotDetailResponse>('GetSnapshot', [id], { id }),
  diffSnapshot: (id: string, toPath = '') =>
    invoke<DiffResult>('DiffSnapshot', [id, toPath], { id, to_path: toPath }),
  listFileVersions: (sourcePath: string) =>
    invoke<ListSnapshotsResponse>('ListFileVersions', [sourcePath], { source_path: sourcePath }),
  diffTwoSnapshots: (baseID: string, targetID: string) =>
    invoke<DiffResult>('DiffTwoSnapshots', [baseID, targetID], { base_id: baseID, target_id: targetID }),
  restoreSnapshot: (req: {
    snapshot_id: string;
    to?: string;
    dry_run: boolean;
    mirror: boolean;
    no_safety_backup: boolean;
  }) => invoke<RestoreResult>('RestoreSnapshot', [req], req),
  deleteSnapshot: (id: string, mode: SnapshotDeleteMode = 'delete') =>
    invoke<DeleteSnapshotResponse>(
      'DeleteSnapshotWithOptions',
      [{ snapshot_id: id, mode }],
      { snapshot_id: id, mode },
    ),
  deleteSnapshotsBatch: (ids: string[], mode: SnapshotDeleteMode = 'delete') =>
    invoke<DeleteSnapshotsBatchResponse>(
      'DeleteSnapshotsBatch',
      [{ snapshot_ids: ids, mode }],
      { snapshot_ids: ids, mode },
    ),

  listConnectorCatalog: () => invoke<ConnectorTypeSpec[]>('ListConnectorCatalog', []),
  detectCloudAdapters: () => invoke<CloudAdapterEnv>('DetectCloudAdapters', []),
  listConnectors: () => invoke<ConnectorView[]>('ListConnectors', []),
  saveConnector: (req: ConnectorSaveRequest) =>
    invoke<ConnectorSaveResponse>('SaveConnector', [req], req),
  testConnector: (req: { name?: string; draft?: ConnectorSaveRequest }) =>
    invoke<ConnectorTestResponse>('TestConnector', [req], req),
  deleteConnector: (name: string) => invoke<void>('DeleteConnector', [name], { name }),
  syncConnector: (req: {
    remote?: string;
    direction: 'push' | 'pull';
    pull_index?: boolean;
    snapshot_ids?: string[];
  }) => invoke<SyncResponse>('SyncConnector', [req], req),
  setConnectorAutoSync: (name: string, enabled: boolean) =>
    invoke<string[]>('SetConnectorAutoSync', [name, enabled], { name, enabled }),
  relocateLocalVault: (req: RelocateVaultRequest) =>
    invoke<RelocateVaultResponse>('RelocateLocalVault', [req], req),
  migrateLocation: (req: MigrateLocationRequest) =>
    invoke<MigrateLocationResponse>('MigrateLocation', [req], req),
  setDefaultRouting: (req: { primary_target: string; keep_local_copy: boolean; auto_sync_remotes?: string[] }) =>
    invoke<OverviewResponse>('SetDefaultRouting', [req], req),
  saveRoutingRule: (rule: RoutingRule) =>
    invoke<RoutingRule[]>('SaveRoutingRule', [rule], rule),
  deleteRoutingRule: (id: string) =>
    invoke<RoutingRule[]>('DeleteRoutingRule', [id], { id }),
  evaluateRoute: (req: { path: string; project?: string; retention_class?: string; sensitive?: boolean }) =>
    invoke<RouteDecision>('EvaluateRoute', [req], req),
  listLocationQuotas: () => invoke<LocationQuota[]>('ListLocationQuotas', []),
  getLocationQuota: (name: string) => invoke<LocationQuota>('GetLocationQuota', [name], { name }),
  quickCloudConnect: (req: QuickCloudConnectRequest) =>
    invoke<QuickCloudConnectResponse>('QuickCloudConnect', [req], req),
  cancelQuickAuth: () => invoke<boolean>('CancelQuickAuth', []),
  installAuthEngine: () => invoke<CloudAdapterEnv>('InstallAuthEngine', []),
  authConnectorLogin: (name: string) =>
    invoke<ConnectorAuthStatus>('AuthConnectorLogin', [name], { name }),
  authConnectorLogout: (name: string) =>
    invoke<ConnectorAuthStatus>('AuthConnectorLogout', [name], { name }),

  scanLegacy: (dir: string) => invoke<ScanResponse>('ScanLegacy', [dir], { dir }),
  adoptLegacy: (req: {
    paths: string[];
    reason: string;
    retention_class: string;
    tags?: string[];
    prune_source: boolean;
    dry_run: boolean;
  }) => invoke<AdoptResult>('AdoptLegacy', [req], req),

  getAgentStatus: () => invoke<{ results: HarnessResult[] }>('GetAgentStatus', []),
  installAgentAssets: (req: { harness: string; with_hook: boolean }) =>
    invoke<{ results: HarnessResult[] }>('InstallAgentAssets', [req], req),
  uninstallAgentAssets: (req: { harness: string; skip_hook?: boolean }) =>
    invoke<{ results: HarnessResult[] }>('UninstallAgentAssets', [req], req),
  toggleAgentComponent: (req: { harness: string; component: 'rule' | 'skill' | 'hook'; install: boolean }) =>
    invoke<HarnessResult>('ToggleAgentComponent', [req], req),

  getDaemonStatus: () => invoke<DaemonStatus>('GetDaemonStatus', []),
  setDaemonEnabled: (req: { enabled: boolean; interval_seconds?: number; concurrency?: number; pull_index?: boolean }) =>
    invoke<DaemonStatus>('SetDaemonEnabled', [req], req),
  updateDaemonConfig: (req: { interval_seconds?: number; concurrency?: number; pull_index?: boolean }) =>
    invoke<DaemonStatus>('UpdateDaemonConfig', [req], req),
  triggerDaemonSync: (remote = '') =>
    invoke<DaemonStatus>('TriggerDaemonSync', [remote], { remote }),
  getDaemonLogs: (lines = 80) =>
    invoke<DaemonLogsResponse>('GetDaemonLogs', [lines], { lines }),

  getNetworkProxy: () => invoke<ProxyStatusInfo>('GetNetworkProxy', []),
  updateNetworkProxy: (req: ProxyConfig) =>
    invoke<ProxyStatusInfo>('UpdateNetworkProxy', [req], req),
  testNetworkProxy: (req: ProxyConfig) =>
    invoke<ProxyTestResult>('TestNetworkProxy', [req], req),

  getVersionInfo: () => invoke<VersionInfo>('GetVersionInfo', []),
  checkForUpdates: () => invoke<UpdateCheckResponse>('CheckForUpdates', []),

  pickFile: async (title: string): Promise<string> => {
    const wails = getWailsApp();
    if (wails && typeof wails.PickFile === 'function') {
      return (await wails.PickFile(title)) as string;
    }
    return '';
  },
  pickDirectory: async (title: string): Promise<string> => {
    const wails = getWailsApp();
    if (wails && typeof wails.PickDirectory === 'function') {
      return (await wails.PickDirectory(title)) as string;
    }
    return '';
  },
  revealInFinder: async (path: string): Promise<void> => {
    const wails = getWailsApp();
    if (wails && typeof wails.RevealInFinder === 'function') {
      await wails.RevealInFinder(path);
    }
  },
  openExternalURL: async (url: string): Promise<void> => {
    const wails = getWailsApp();
    if (wails && typeof wails.OpenExternalURL === 'function') {
      await wails.OpenExternalURL(url);
      return;
    }
    window.open(url, '_blank', 'noopener,noreferrer');
  },
  toggleWindowMaximize: async (): Promise<void> => {
    if (typeof window.runtime?.WindowToggleMaximise === 'function') {
      window.runtime.WindowToggleMaximise();
      return;
    }
    const wails = getWailsApp();
    if (wails && typeof wails.ToggleMaximize === 'function') {
      await wails.ToggleMaximize();
    }
  },
  setAppIconTheme: async (dark: boolean): Promise<void> => {
    const wails = getWailsApp();
    if (wails && typeof wails.SetAppIconTheme === 'function') {
      await wails.SetAppIconTheme(dark);
    }
  },
  onAuthPrompt: (cb: (ev: AuthPromptEvent) => void): (() => void) => {
    if (window.runtime?.EventsOn) {
      return window.runtime.EventsOn('auth:prompt', (data) => {
        if (data && typeof data === 'object') {
          cb(data as AuthPromptEvent);
        }
      });
    }
    return () => {};
  },
};

export function handleTitlebarDoubleClick(e: { target: EventTarget | null }): void {
  const el = e.target instanceof Element ? e.target : null;
  if (el?.closest('.no-drag, button, input, textarea, select, a, [role="button"]')) {
    return;
  }
  void api.toggleWindowMaximize();
}
