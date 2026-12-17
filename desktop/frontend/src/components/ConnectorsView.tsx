import { useState } from 'react';
import { api, isWailsRuntime } from '../api';
import { connectorTypeDesc, connectorTypeLabel, formatBytes, t } from '../i18n';
import type {
  AuthPromptEvent,
  CloudAdapterEnv,
  ConnectorSaveRequest,
  ConnectorTestResponse,
  ConnectorTypeSpec,
  ConnectorView,
  Locale,
  LocationQuota,
  RoutingRule,
} from '../types';
import {
  AlertIcon,
  ArrowsExchangeIcon,
  CheckCircleIcon,
  CloseIcon,
  ConnectorBrandIcon,
  DownloadCloudIcon,
  ExternalLinkIcon,
  FolderIcon,
  HardDriveIcon,
  LockIcon,
  PlugIcon,
  PlusIcon,
  RefreshIcon,
  TrashIcon,
  UploadCloudIcon,
} from './Icons';
import { RoutingRulesSection } from './RoutingRulesSection';

interface Props {
  locale: Locale;
  vaultPath: string;
  encrypted: boolean;
  dedupBytes: number;
  primaryTarget: string;
  keepLocalCopy: boolean;
  routingRules: RoutingRule[];
  catalog: ConnectorTypeSpec[];
  cloudEnv: CloudAdapterEnv;
  connectors: ConnectorView[];
  quotas: Record<string, LocationQuota>;
  quotasLoading: boolean;
  onRefreshQuotas: () => void;
  testResults: Record<string, ConnectorTestResponse>;
  onTestResult: (name: string, res: ConnectorTestResponse) => void;
  onChanged: () => void;
  onNotify: (msg: string, isError?: boolean) => void;
  onTriggerPush?: (name: string) => Promise<void>;
  onRelocateLocal: () => void;
  onMigrateFrom: (source: string) => void;
  openAddSignal: number;
  editTargetName: string;
  onClearEditTarget: () => void;
  authPrompt: AuthPromptEvent | null;
  onClearAuthPrompt: () => void;
}

function defaultFormForType(type: string): ConnectorSaveRequest {
  const isCloud = ['icloud', 'gdrive', 'onedrive', 'dropbox', 'rclone'].includes(type);
  const isPrivate = ['server', 'sftp', 'webdav', 's3'].includes(type);
  const defaultNames: Record<string, string> = {
    gdrive: 'google-drive',
    onedrive: 'onedrive',
    dropbox: 'dropbox',
    icloud: 'icloud-drive',
    rclone: 'rclone-cloud',
    server: 'aio-server',
    sftp: 'aio-sftp',
    webdav: 'nas-webdav',
    s3: 's3-vault',
    mount: 'nas-mount',
    local: 'external-ssd',
  };
  return {
    name: defaultNames[type] || `${type}-backup`,
    type,
    prefix: ['gdrive', 'onedrive', 'dropbox', 'icloud'].includes(type) ? 'BakGuard' : '',
    path: type === 'rclone' ? 'BakGuard' : '',
    port: type === 'sftp' ? 22 : 0,
    scope: type === 'gdrive' ? 'drive.file' : '',
    account_type: type === 'onedrive' ? 'personal' : '',
    encrypt: isCloud || isPrivate,
    trust_private: false,
    force_single_host: false,
    auto_sync: false,
    init_repo: !['gdrive', 'onedrive', 'dropbox'].includes(type),
  };
}

function formFromView(v: ConnectorView): ConnectorSaveRequest {
  return {
    original_name: v.name,
    name: v.name,
    type: v.type,
    path: v.path || '',
    endpoint: v.endpoint || '',
    bucket: v.bucket || '',
    region: v.region || '',
    prefix: v.prefix || '',
    host: v.host || '',
    port: v.port || (v.type === 'sftp' ? 22 : 0),
    user: v.user || '',
    key_path: v.key_path || '',
    server_url: v.server_url || '',
    token_env: v.token_env || '',
    token_file: v.token_file || '',
    username: v.username || '',
    password_env: v.password_env || '',
    password_file: v.password_file || '',
    account_type: v.account_type || (v.type === 'onedrive' ? 'personal' : ''),
    tenant_id: v.tenant_id || '',
    scope: v.scope || (v.type === 'gdrive' ? 'drive.file' : ''),
    client_id: v.client_id || '',
    rclone_remote: v.rclone_remote || '',
    encrypt: v.encrypt,
    key_file: v.key_file || '',
    passphrase_env: v.passphrase_env || '',
    trust_private: v.trust_private,
    force_single_host: v.force_single_host,
    auto_sync: v.auto_sync,
    init_repo: false,
  };
}

function protocolTargetLabel(type: string): string {
  switch (type) {
    case 'gdrive':
      return 'Google Drive OAuth2';
    case 'onedrive':
      return 'Microsoft OneDrive OAuth2';
    case 'dropbox':
      return 'Dropbox OAuth2';
    case 'icloud':
      return 'Apple CloudDocs Bridge';
    case 'rclone':
      return 'rclone Protocol Bridge';
    case 'server':
      return 'BakGuard HTTPS CAS API';
    case 'sftp':
      return 'SSH / SFTP Protocol';
    case 'webdav':
      return 'WebDAV Protocol';
    case 's3':
      return 'S3 SigV4 Object API';
    case 'mount':
      return 'Mounted SMB / NFS Volume';
    default:
      return 'Local Storage Volume';
  }
}

function QuotaMeter({
  quota,
  loading,
  locale,
}: {
  quota?: LocationQuota;
  loading: boolean;
  locale: Locale;
}) {
  if (!quota) {
    if (!loading) return null;
    return (
      <div className="quota-block">
        <div className="quota-meta">
          <span>{t(locale, 'quotaLoading')}</span>
        </div>
      </div>
    );
  }

  if (quota.supported && quota.total_bytes > 0) {
    const usedPct = Math.min(100, Math.max(0, (quota.used_bytes / quota.total_bytes) * 100));
    const bgPct =
      quota.bakguard_bytes > 0
        ? Math.min(100 - usedPct, Math.max(1.5, (quota.bakguard_bytes / quota.total_bytes) * 100))
        : 0;
    const toneClass = usedPct >= 90 ? 'crit' : usedPct >= 75 ? 'warn' : '';

    return (
      <div className="quota-block">
        <div className="quota-bar" aria-label="storage-capacity">
          <div className={`quota-bar-used ${toneClass}`} style={{ width: `${usedPct}%` }} />
          {bgPct > 0 && <div className="quota-bar-bakguard" style={{ width: `${bgPct}%` }} />}
        </div>
        <div className="quota-meta">
          <span>
            {t(locale, 'quotaUsedTotal', {
              used: formatBytes(quota.used_bytes),
              total: formatBytes(quota.total_bytes),
            })}
          </span>
          <span style={{ display: 'inline-flex', gap: 10 }}>
            <strong style={{ color: 'var(--text-primary)', fontWeight: 600 }}>
              {t(locale, 'quotaFree', { free: formatBytes(quota.free_bytes) })}
            </strong>
            {quota.bakguard_bytes > 0 && (
              <span style={{ color: 'var(--green)' }}>
                {t(locale, 'quotaBakguardUsed', { size: formatBytes(quota.bakguard_bytes) })}
              </span>
            )}
          </span>
        </div>
      </div>
    );
  }

  if (quota.bakguard_bytes > 0) {
    return (
      <div className="quota-block">
        <div className="quota-meta">
          <span>{t(locale, 'quotaFootprintOnly', { size: formatBytes(quota.bakguard_bytes) })}</span>
        </div>
      </div>
    );
  }

  if (quota.error) {
    return (
      <div className="quota-block">
        <div className="quota-meta" style={{ color: 'var(--text-tertiary)' }}>
          <span>
            {t(locale, 'quotaUnavailable')} ({quota.error})
          </span>
        </div>
      </div>
    );
  }
  return null;
}

export function ConnectorsView({
  locale,
  vaultPath,
  encrypted,
  dedupBytes,
  primaryTarget,
  keepLocalCopy,
  routingRules,
  catalog,
  cloudEnv,
  connectors,
  quotas,
  quotasLoading,
  onRefreshQuotas,
  testResults,
  onTestResult,
  onChanged,
  onNotify,
  onTriggerPush,
  onRelocateLocal,
  onMigrateFrom,
  openAddSignal,
  editTargetName,
  onClearEditTarget,
  authPrompt,
  onClearAuthPrompt,
}: Props) {
  const [busyMap, setBusyMap] = useState<Record<string, string>>({});
  const [savingRouting, setSavingRouting] = useState(false);

  const [wizardOpen, setWizardOpen] = useState(false);
  const [wizardStep, setWizardStep] = useState<'gallery' | 'form'>('gallery');
  const [isEditing, setIsEditing] = useState(false);
  const [editingView, setEditingView] = useState<ConnectorView | null>(null);
  const [selectedProvider, setSelectedProvider] = useState<string>('gdrive');
  const [form, setForm] = useState<ConnectorSaveRequest>(defaultFormForType('gdrive'));
  const [quickSetPrimary, setQuickSetPrimary] = useState(true);
  const [quickDirectMode, setQuickDirectMode] = useState(true);
  const [quickAuthorizing, setQuickAuthorizing] = useState(false);

  const [draftTest, setDraftTest] = useState<ConnectorTestResponse | null>(null);
  const [draftTesting, setDraftTesting] = useState(false);
  const [saving, setSaving] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<string>('');
  const [lastSignal, setLastSignal] = useState(openAddSignal);

  if (openAddSignal !== lastSignal) {
    setLastSignal(openAddSignal);
    setIsEditing(false);
    setEditingView(null);
    setDraftTest(null);
    setWizardStep('gallery');
    setWizardOpen(true);
  }

  if (editTargetName) {
    const found = connectors.find((c) => c.name === editTargetName);
    onClearEditTarget();
    if (found) {
      setIsEditing(true);
      setEditingView(found);
      setSelectedProvider(found.type);
      setForm(formFromView(found));
      setDraftTest(null);
      setWizardStep('form');
      setWizardOpen(true);
    }
  }

  const setBusy = (name: string, label: string) =>
    setBusyMap((prev) => ({ ...prev, [name]: label }));
  const clearBusy = (name: string) =>
    setBusyMap((prev) => {
      const next = { ...prev };
      delete next[name];
      return next;
    });

  const handleSaveDefaultRouting = async (nextTarget: string, nextKeepLocal: boolean) => {
    setSavingRouting(true);
    try {
      await api.setDefaultRouting({
        primary_target: nextTarget,
        keep_local_copy: nextTarget === 'local' ? true : nextKeepLocal,
      });
      onNotify(
        t(locale, 'routingUpdatedMsg', {
          target: nextTarget === 'local' ? t(locale, 'primaryTargetLocal') : nextTarget,
        }),
      );
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setSavingRouting(false);
    }
  };

  const handleTestSaved = async (name: string) => {
    setBusy(name, 'test');
    try {
      const res = await api.testConnector({ name });
      onTestResult(name, res);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      clearBusy(name);
    }
  };

  const handleSync = async (name: string, direction: 'push' | 'pull', pullIndex = false) => {
    setBusy(name, `${direction}-${pullIndex}`);
    try {
      if (direction === 'push' && !pullIndex && onTriggerPush) {
        await onTriggerPush(name);
        return;
      }
      const res = await api.syncConnector({ remote: name, direction, pull_index: pullIndex });
      const rep = res.reports?.[0];
      if (rep) {
        onNotify(
          t(locale, 'syncDone', {
            synced: rep.manifests_synced?.length || 0,
            blobs: rep.blobs_transferred,
            dedup: rep.blobs_deduped,
          }),
        );
      }
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      clearBusy(name);
    }
  };

  const handleOAuthLogin = async (name: string) => {
    setBusy(name, 'oauth');
    try {
      await api.authConnectorLogin(name);
      onClearAuthPrompt();
      onNotify(`${name}: ${t(locale, 'oauthConnected')}`);
      onChanged();
    } catch (err) {
      onClearAuthPrompt();
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      clearBusy(name);
    }
  };

  const handleOAuthLogout = async (name: string) => {
    setBusy(name, 'oauth');
    try {
      await api.authConnectorLogout(name);
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      clearBusy(name);
    }
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    try {
      await api.deleteConnector(deleteTarget);
      setDeleteTarget('');
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    }
  };

  const openAddWizard = () => {
    setIsEditing(false);
    setEditingView(null);
    setDraftTest(null);
    setWizardStep('gallery');
    setWizardOpen(true);
  };

  const openEditWizard = (c: ConnectorView) => {
    setIsEditing(true);
    setEditingView(c);
    setSelectedProvider(c.type);
    setForm(formFromView(c));
    setDraftTest(null);
    setWizardStep('form');
    setWizardOpen(true);
  };

  const handleCancelQuickAuth = async () => {
    try {
      await api.cancelQuickAuth();
    } catch {
      // ignore if already settled
    }
    onClearAuthPrompt();
    setQuickAuthorizing(false);
  };

  const handleQuickCloudAuth = async () => {
    if (!['gdrive', 'onedrive', 'dropbox'].includes(selectedProvider)) return;
    setQuickAuthorizing(true);
    try {
      const res = await api.quickCloudConnect({
        provider: selectedProvider as 'gdrive' | 'onedrive' | 'dropbox',
        name: form.name.trim(),
        folder: form.prefix?.trim() || 'BakGuard',
        set_as_primary: quickSetPrimary,
        keep_local_copy: !quickDirectMode,
        custom_client_id: form.client_id?.trim() || '',
        custom_client_secret: form.client_secret?.trim() || '',
        account_type: form.account_type || 'personal',
        tenant_id: form.tenant_id?.trim() || '',
        auto_install_engine: true,
      });
      onClearAuthPrompt();
      setWizardOpen(false);
      onNotify(t(locale, 'oauthQuickDoneMsg', { name: res.connector.name }));
      onChanged();
      onRefreshQuotas();
    } catch (err) {
      onClearAuthPrompt();
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setQuickAuthorizing(false);
    }
  };

  const handleDraftTest = async () => {
    setDraftTesting(true);
    setDraftTest(null);
    try {
      const res = await api.testConnector({ draft: form });
      setDraftTest(res);
    } catch (err) {
      setDraftTest({
        ok: false,
        reachable: false,
        repo_initialized: false,
        encrypted: form.encrypt,
        latency_ms: 0,
        error: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDraftTesting(false);
    }
  };

  const handleSaveConnector = async (triggerOAuthAfter = false) => {
    setSaving(true);
    try {
      const res = await api.saveConnector(form);
      setWizardOpen(false);
      onNotify(`${res.connector.name} ✓`);
      onChanged();
      onRefreshQuotas();
      if (triggerOAuthAfter && (form.type === 'gdrive' || form.type === 'onedrive')) {
        void handleOAuthLogin(res.connector.name);
      }
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setSaving(false);
    }
  };

  const handleToggleAutoSync = async (name: string, enabled: boolean) => {
    setBusy(name, 'route');
    try {
      await api.setConnectorAutoSync(name, enabled);
      onNotify(
        enabled
          ? t(locale, 'autoRouteEnabledMsg', { name })
          : t(locale, 'autoRouteDisabledMsg', { name }),
      );
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      clearBusy(name);
    }
  };

  const galleryCategories: { id: 'cloud' | 'private_server' | 'local'; label: string }[] = [
    { id: 'cloud', label: t(locale, 'catCloud') },
    { id: 'private_server', label: t(locale, 'catPrivateServer') },
    { id: 'local', label: t(locale, 'catLocal') },
  ];

  // Include Dropbox as a first-class 1-click cloud adapter alongside Google Drive, OneDrive, iCloud, rclone
  const baseCatalog = catalog.filter(
    (spec) => spec.type !== 'gdrive-sync' && spec.type !== 'onedrive-sync',
  );
  const dropboxSpec: ConnectorTypeSpec = {
    type: 'dropbox',
    category: 'cloud',
    supports_oauth: true,
    is_sync_dir: false,
    supports_encryption: true,
  };
  const primaryCatalog: ConnectorTypeSpec[] = [];
  for (const spec of baseCatalog) {
    primaryCatalog.push(spec);
    if (spec.type === 'onedrive') {
      primaryCatalog.push(dropboxSpec);
    }
  }

  const updateForm = (patch: Partial<ConnectorSaveRequest>) =>
    setForm((prev) => ({ ...prev, ...patch }));

  const isQuickOAuthProvider =
    !isEditing && ['gdrive', 'onedrive', 'dropbox'].includes(selectedProvider);
  const isDirectOAuthEdit = isEditing && (form.type === 'gdrive' || form.type === 'onedrive');

  const needsBrewHelperNotice =
    isQuickOAuthProvider &&
    !cloudEnv.rclone_installed &&
    !(selectedProvider === 'gdrive' && cloudEnv.gdrive_builtin_oauth) &&
    !(selectedProvider === 'onedrive' && cloudEnv.onedrive_builtin_oauth);

  const effectivePrimary = primaryTarget || 'local';
  const isRemotePrimary = effectivePrimary !== 'local';

  return (
    <div className="content-scroll">
      <div style={{ maxWidth: 1120, display: 'flex', flexDirection: 'column', gap: 20 }}>
        {/* Section 1: Default Agent Landing Policy (Decoupled from Agents!) */}
        <div className="routing-control-panel">
          <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 14, flexWrap: 'wrap' }}>
            <div>
              <div style={{ fontSize: 15.5, fontWeight: 650, letterSpacing: '-0.015em', display: 'flex', alignItems: 'center', gap: 8 }}>
                <span>{t(locale, 'routingPolicyTitle')}</span>
                <span className={`pill ${isRemotePrimary && !keepLocalCopy ? 'pill-accent' : 'pill-green'}`}>
                  {isRemotePrimary && !keepLocalCopy
                    ? t(locale, 'directModeBadge')
                    : t(locale, 'keepLocalCopyBadge')}
                </span>
              </div>
              <div style={{ fontSize: 12.2, color: 'var(--text-secondary)', marginTop: 3 }}>
                {t(locale, 'routingPolicyDesc')}
              </div>
            </div>
          </div>

          <div className="routing-control-grid">
            <div className="field" style={{ gap: 5 }}>
              <label className="field-label">{t(locale, 'primaryTargetLabel')}</label>
              <select
                className="select"
                disabled={savingRouting}
                value={effectivePrimary}
                onChange={(e) => {
                  const next = e.target.value;
                  void handleSaveDefaultRouting(next, next === 'local' ? true : keepLocalCopy);
                }}
              >
                <option value="local">{t(locale, 'primaryTargetLocal')}</option>
                {connectors.map((c) => (
                  <option key={c.name} value={c.name}>
                    {c.name} · {connectorTypeLabel(c.type, locale)}
                  </option>
                ))}
              </select>
            </div>

            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 12,
                padding: '10px 14px',
                borderRadius: 10,
                background: 'var(--bg-surface)',
                border: '1px solid var(--border-subtle)',
                opacity: isRemotePrimary ? 1 : 0.62,
              }}
            >
              <div style={{ minWidth: 0 }}>
                <div style={{ fontSize: 12.8, fontWeight: 600 }}>{t(locale, 'directToTargetLabel')}</div>
                <div style={{ fontSize: 11.4, color: 'var(--text-secondary)', marginTop: 2 }}>
                  {t(locale, 'directToTargetDesc')}
                </div>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={isRemotePrimary && !keepLocalCopy}
                className={`apple-switch ${isRemotePrimary && !keepLocalCopy ? 'checked' : ''}`}
                disabled={!isRemotePrimary || savingRouting}
                onClick={() => handleSaveDefaultRouting(effectivePrimary, !keepLocalCopy)}
              >
                <span className="apple-switch-knob" />
              </button>
            </div>

            <div style={{ display: 'flex', gap: 8 }}>
              <button
                type="button"
                className="btn btn-sm"
                disabled={quotasLoading}
                onClick={onRefreshQuotas}
              >
                <RefreshIcon size={13} />
                {t(locale, 'refreshQuotasBtn')}
              </button>
              <button type="button" className="btn btn-sm btn-primary" onClick={openAddWizard}>
                <PlusIcon size={13} />
                {t(locale, 'addLocationCta')}
              </button>
            </div>
          </div>
        </div>

        {/* Section 2: Local Location Card with Live Capacity Bar */}
        <div className="local-location-card" style={{ flexDirection: 'column', alignItems: 'stretch', gap: 14 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 16, flexWrap: 'wrap' }}>
            <div className="local-location-main">
              <div className="connector-icon" style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}>
                <HardDriveIcon size={20} />
              </div>
              <div style={{ minWidth: 0, flex: 1 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                  <span style={{ fontSize: 15, fontWeight: 650, letterSpacing: '-0.015em' }}>
                    {t(locale, 'localLocationTitle')}
                  </span>
                  {effectivePrimary === 'local' && (
                    <span className="pill pill-accent">{t(locale, 'primaryTargetBadge')}</span>
                  )}
                  <span className={`pill ${encrypted ? 'pill-green' : 'pill-amber'}`}>
                    <LockIcon size={10} />
                    {encrypted ? t(locale, 'encrypted') : t(locale, 'unencrypted')}
                  </span>
                  <span className="pill">{formatBytes(dedupBytes)}</span>
                </div>
                <div className="mono selectable" style={{ fontSize: 11.8, color: 'var(--text-tertiary)', marginTop: 4 }}>
                  {vaultPath}
                </div>
              </div>
            </div>

            <div className="local-location-actions">
              {effectivePrimary !== 'local' && (
                <button
                  type="button"
                  className="btn btn-sm"
                  disabled={savingRouting}
                  onClick={() => handleSaveDefaultRouting('local', true)}
                >
                  {t(locale, 'setAsPrimaryBtn')}
                </button>
              )}
              {isWailsRuntime() && (
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => api.revealInFinder(vaultPath)}
                >
                  <FolderIcon size={13} />
                  {t(locale, 'revealFinder')}
                </button>
              )}
              <button type="button" className="btn btn-sm" onClick={onRelocateLocal}>
                <ArrowsExchangeIcon size={13} />
                {t(locale, 'relocateLocalBtn')}
              </button>
              {connectors.length > 0 && (
                <button
                  type="button"
                  className="btn btn-sm btn-primary"
                  onClick={() => onMigrateFrom('local')}
                >
                  <UploadCloudIcon size={13} />
                  {t(locale, 'migrateFromHere')}
                </button>
              )}
            </div>
          </div>

          <QuotaMeter quota={quotas['local']} loading={quotasLoading} locale={locale} />
        </div>

        {/* Section 3: Cloud & Private Server Locations */}
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 14 }}>
          <div>
            <div style={{ fontSize: 16, fontWeight: 650, letterSpacing: '-0.015em' }}>
              {t(locale, 'connectorsTitle')}
            </div>
            <div style={{ fontSize: 12.2, color: 'var(--text-secondary)', marginTop: 2 }}>
              {t(locale, 'connectorsSubtitle')}
            </div>
          </div>
        </div>

        {connectors.length === 0 ? (
          <div className="card">
            <div className="empty-state">
              <div className="empty-state-icon" style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}>
                <PlugIcon size={22} />
              </div>
              <div className="empty-state-title">{t(locale, 'noConnectorsTitle')}</div>
              <div className="empty-state-desc">{t(locale, 'noConnectorsDesc')}</div>
              <button
                type="button"
                className="btn btn-primary"
                style={{ marginTop: 8 }}
                onClick={openAddWizard}
              >
                <PlusIcon size={14} />
                {t(locale, 'addConnector')}
              </button>
            </div>
          </div>
        ) : (
          <div className="connectors-grid">
            {connectors.map((c) => {
              const tr = testResults[c.name];
              const q = quotas[c.name];
              const busy = Boolean(busyMap[c.name]);
              const isPrimary = effectivePrimary === c.name;

              return (
                <div key={c.name} className="connector-card">
                  <div className="connector-card-top">
                    <div className={`connector-icon ${c.category}`}>
                      <ConnectorBrandIcon type={c.type} size={22} />
                    </div>
                    <div className="connector-title-wrap">
                      <div className="connector-name">
                        <span>{c.name}</span>
                        <span className="pill">{connectorTypeLabel(c.type, locale)}</span>
                        {isPrimary && (
                          <span className="pill pill-accent">{t(locale, 'primaryTargetBadge')}</span>
                        )}
                      </div>
                      <div className="connector-target selectable" title={c.target}>
                        {c.target}
                      </div>
                    </div>
                    <div
                      className="loc-autosync-toggle"
                      title={t(locale, 'autoRouteSwitch')}
                      style={{ flexShrink: 0 }}
                    >
                      <span>{t(locale, 'autoRouteSwitch')}</span>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={c.auto_sync}
                        className={`apple-switch ${c.auto_sync ? 'checked' : ''}`}
                        disabled={busy}
                        onClick={() => handleToggleAutoSync(c.name, !c.auto_sync)}
                      >
                        <span className="apple-switch-knob" />
                      </button>
                    </div>
                  </div>

                  {/* Third-party Live Storage Capacity Bar */}
                  <QuotaMeter quota={q} loading={quotasLoading} locale={locale} />

                  <div className="connector-pills">
                    {c.encrypt && (
                      <span className="pill pill-green">
                        <LockIcon size={10} />
                        {t(locale, 'encryptedBadge')}
                      </span>
                    )}
                    {isPrimary && !keepLocalCopy && (
                      <span className="pill pill-purple">{t(locale, 'directModeBadge')}</span>
                    )}
                    {c.auto_sync && (
                      <span className="pill pill-accent">{t(locale, 'autoSyncBadge')}</span>
                    )}
                    {c.auth?.supported && (
                      <span
                        className={`pill ${
                          c.auth.valid ? 'pill-green' : c.auth.expired ? 'pill-amber' : 'pill-red'
                        }`}
                      >
                        {c.auth.valid
                          ? t(locale, 'oauthConnected')
                          : c.auth.expired
                            ? t(locale, 'oauthExpired')
                            : t(locale, 'oauthPending')}
                      </span>
                    )}
                  </div>

                  {tr && (
                    <div className={`connector-status-banner ${tr.ok ? 'ok' : 'err'}`}>
                      {tr.ok ? (
                        <>
                          <CheckCircleIcon size={14} />
                          <span>
                            {tr.repo_initialized
                              ? t(locale, 'testSuccessInit', { ms: tr.latency_ms })
                              : t(locale, 'testSuccessUninit', { ms: tr.latency_ms })}
                          </span>
                        </>
                      ) : (
                        <span>{t(locale, 'testFailed', { err: tr.error || 'error' })}</span>
                      )}
                    </div>
                  )}

                  {/* Clean Single-Row Action Bar */}
                  <div className="connector-actions-clean">
                    {!isPrimary && (
                      <button
                        type="button"
                        className="btn btn-sm"
                        disabled={busy || savingRouting}
                        onClick={() => handleSaveDefaultRouting(c.name, keepLocalCopy)}
                      >
                        {t(locale, 'setAsPrimaryBtn')}
                      </button>
                    )}

                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={busy}
                      onClick={() => handleTestSaved(c.name)}
                    >
                      {busyMap[c.name] === 'test' ? t(locale, 'testing') : t(locale, 'testConnection')}
                    </button>

                    <button
                      type="button"
                      className="btn btn-sm btn-primary"
                      disabled={busy}
                      onClick={() => handleSync(c.name, 'push')}
                    >
                      <UploadCloudIcon size={12} />
                      {t(locale, 'push')}
                    </button>

                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={busy}
                      onClick={() => handleSync(c.name, 'pull', true)}
                      title={t(locale, 'pullIndex')}
                    >
                      <DownloadCloudIcon size={12} />
                    </button>

                    {c.auth?.supported && (
                      <button
                        type="button"
                        className="btn btn-sm"
                        disabled={busy}
                        onClick={() =>
                          c.auth.authenticated ? handleOAuthLogout(c.name) : handleOAuthLogin(c.name)
                        }
                      >
                        {c.auth.authenticated ? t(locale, 'oauthLogout') : t(locale, 'oauthLogin')}
                      </button>
                    )}

                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={busy}
                      onClick={() => onMigrateFrom(c.name)}
                      title={t(locale, 'migrateFromHere')}
                    >
                      <ArrowsExchangeIcon size={12} />
                    </button>

                    <div style={{ marginLeft: 'auto', display: 'flex', gap: 4, flexShrink: 0 }}>
                      <button
                        type="button"
                        className="btn btn-sm btn-ghost"
                        onClick={() => openEditWizard(c)}
                      >
                        {t(locale, 'edit')}
                      </button>
                      <button
                        type="button"
                        className="btn btn-sm btn-ghost"
                        style={{ color: 'var(--red)' }}
                        onClick={() => setDeleteTarget(c.name)}
                        aria-label={t(locale, 'delete')}
                      >
                        <TrashIcon size={13} />
                      </button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}

        {/* Section 4: Custom Routing Rules & Live Route Tester */}
        <RoutingRulesSection
          locale={locale}
          rules={routingRules}
          connectors={connectors}
          onChanged={onChanged}
          onNotify={onNotify}
        />
      </div>

      {/* Add / Edit Connector Sheet */}
      {wizardOpen && (
        <div className="sheet-backdrop" onClick={() => !quickAuthorizing && setWizardOpen(false)}>
          <div className="sheet sheet-wide" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true">
            <div className="sheet-header">
              <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
                {wizardStep === 'form' && (
                  <div className="connector-icon" style={{ width: 38, height: 38 }}>
                    <ConnectorBrandIcon type={selectedProvider} size={22} />
                  </div>
                )}
                <div>
                  <div className="sheet-title">
                    {wizardStep === 'gallery'
                      ? t(locale, 'connWizardSelectTitle')
                      : isEditing
                        ? `${t(locale, 'connWizardEditTitle')} · ${connectorTypeLabel(selectedProvider, locale)}`
                        : `${t(locale, 'connWizardConfigTitle')} · ${connectorTypeLabel(selectedProvider, locale)}`}
                  </div>
                  <div className="sheet-subtitle">
                    {wizardStep === 'gallery'
                      ? t(locale, 'connWizardSelectSubtitle')
                      : connectorTypeDesc(selectedProvider, locale)}
                  </div>
                </div>
              </div>
              <button
                type="button"
                className="btn btn-ghost btn-icon"
                onClick={() => {
                  if (quickAuthorizing) {
                    void handleCancelQuickAuth();
                  }
                  setWizardOpen(false);
                }}
              >
                <CloseIcon size={16} />
              </button>
            </div>

            <div className="sheet-body">
              {wizardStep === 'gallery' ? (
                <div>
                  {galleryCategories.map((cat) => {
                    const specs = primaryCatalog.filter((s) => s.category === cat.id);
                    return (
                      <div key={cat.id} className="gallery-group">
                        <div className="section-header">
                          <span className="section-title">{cat.label}</span>
                        </div>
                        <div className="gallery-grid">
                          {specs.map((spec) => (
                            <button
                              key={spec.type}
                              type="button"
                              className="gallery-tile"
                              onClick={() => {
                                setSelectedProvider(spec.type);
                                setForm(defaultFormForType(spec.type));
                                setDraftTest(null);
                                setWizardStep('form');
                              }}
                            >
                              <div className={`connector-icon ${spec.category}`} style={{ width: 38, height: 38 }}>
                                <ConnectorBrandIcon type={spec.type} size={22} />
                              </div>
                              <div>
                                <div className="gallery-tile-title">
                                  {connectorTypeLabel(spec.type, locale)}
                                </div>
                                <div className="gallery-tile-desc">
                                  {connectorTypeDesc(spec.type, locale)}
                                </div>
                              </div>
                            </button>
                          ))}
                        </div>
                      </div>
                    );
                  })}
                </div>
              ) : isQuickOAuthProvider ? (
                /* 1-CLICK WEB BROWSER OAUTH FLOW FOR GOOGLE DRIVE, ONEDRIVE, DROPBOX */
                <div className="form-stack">
                  <div className="oauth-hero-panel">
                    <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                      <ConnectorBrandIcon type={selectedProvider} size={24} />
                      <div>
                        <div style={{ fontSize: 14.5, fontWeight: 650 }}>
                          {t(locale, 'oauthHeroTitle')}
                        </div>
                        <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 2 }}>
                          {t(locale, 'oauthHeroDesc')}
                        </div>
                      </div>
                    </div>

                    <div className="form-grid-2">
                      <div className="field">
                        <label className="field-label">{t(locale, 'fieldConnName')}</label>
                        <input
                          className="input input-mono"
                          value={form.name}
                          onChange={(e) => updateForm({ name: e.target.value })}
                        />
                      </div>
                      <div className="field">
                        <label className="field-label">{t(locale, 'cloudFolderName')}</label>
                        <input
                          className="input input-mono"
                          placeholder="BakGuard"
                          value={form.prefix || ''}
                          onChange={(e) => updateForm({ prefix: e.target.value })}
                        />
                      </div>
                    </div>

                    <div className="inset-group">
                      <div className="inset-row">
                        <div className="inset-row-label">
                          <div className="inset-row-title">{t(locale, 'oauthHeroSetPrimary')}</div>
                        </div>
                        <button
                          type="button"
                          role="switch"
                          aria-checked={quickSetPrimary}
                          className={`apple-switch ${quickSetPrimary ? 'checked' : ''}`}
                          onClick={() => setQuickSetPrimary((v) => !v)}
                        >
                          <span className="apple-switch-knob" />
                        </button>
                      </div>
                      {quickSetPrimary && (
                        <div className="inset-row">
                          <div className="inset-row-label">
                            <div className="inset-row-title">{t(locale, 'oauthHeroDirectMode')}</div>
                          </div>
                          <button
                            type="button"
                            role="switch"
                            aria-checked={quickDirectMode}
                            className={`apple-switch ${quickDirectMode ? 'checked' : ''}`}
                            onClick={() => setQuickDirectMode((v) => !v)}
                          >
                            <span className="apple-switch-knob" />
                          </button>
                        </div>
                      )}
                    </div>

                    {needsBrewHelperNotice && (
                      <div style={{ fontSize: 11.8, color: 'var(--text-secondary)' }}>
                        {t(locale, 'oauthHeroAutoBrewHint')}
                      </div>
                    )}

                    <button
                      type="button"
                      className="btn btn-primary oauth-hero-cta"
                      disabled={quickAuthorizing || !form.name.trim()}
                      onClick={handleQuickCloudAuth}
                    >
                      <ExternalLinkIcon size={15} />
                      {quickAuthorizing
                        ? t(locale, 'oauthHeroWaiting')
                        : t(locale, 'oauthHeroBtn', {
                            provider: connectorTypeLabel(selectedProvider, locale),
                          })}
                    </button>
                  </div>

                  {/* Collapsed Advanced Section for custom GCP / Entra OAuth credentials */}
                  {(selectedProvider === 'gdrive' || selectedProvider === 'onedrive') && (
                    <details className="oauth-disclosure">
                      <summary>
                        <span>{t(locale, 'oauthAdvancedToggle')}</span>
                        <span style={{ fontSize: 11, color: 'var(--text-tertiary)' }}>▾</span>
                      </summary>
                      <div className="form-stack">
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldClientID')}</label>
                          <input
                            className="input input-mono"
                            placeholder="Optional custom OAuth Client ID"
                            value={form.client_id || ''}
                            onChange={(e) => updateForm({ client_id: e.target.value })}
                          />
                        </div>
                        {selectedProvider === 'gdrive' && (
                          <div className="field">
                            <label className="field-label">{t(locale, 'fieldClientSecret')}</label>
                            <input
                              type="password"
                              className="input input-mono"
                              value={form.client_secret || ''}
                              onChange={(e) => updateForm({ client_secret: e.target.value })}
                            />
                          </div>
                        )}
                        {selectedProvider === 'onedrive' && (
                          <div className="form-grid-2">
                            <div className="field">
                              <label className="field-label">{t(locale, 'fieldAccountType')}</label>
                              <select
                                className="select"
                                value={form.account_type || 'personal'}
                                onChange={(e) => updateForm({ account_type: e.target.value })}
                              >
                                <option value="personal">{t(locale, 'accountPersonal')}</option>
                                <option value="business">{t(locale, 'accountBusiness')}</option>
                              </select>
                            </div>
                            <div className="field">
                              <label className="field-label">{t(locale, 'fieldTenantID')}</label>
                              <input
                                className="input input-mono"
                                placeholder="organizations"
                                value={form.tenant_id || ''}
                                onChange={(e) => updateForm({ tenant_id: e.target.value })}
                              />
                            </div>
                          </div>
                        )}
                      </div>
                    </details>
                  )}
                </div>
              ) : (
                /* STANDARD CONFIGURATION FORM FOR ICLOUD / RCLONE / PRIVATE SERVER / LOCAL / EDIT */
                <div className="form-stack">
                  <div className="pipeline-banner">
                    <span style={{ color: 'var(--text-secondary)', fontWeight: 550 }}>
                      {t(locale, 'adapterPipelineLabel')}
                    </span>
                    <span className="pipeline-flow">
                      <span>BakGuard CAS {form.encrypt ? '(AES-256-GCM)' : ''}</span>
                      <span style={{ color: 'var(--accent)', fontWeight: 700 }}>⇄</span>
                      <span>{protocolTargetLabel(form.type)}</span>
                    </span>
                  </div>

                  <div className="field">
                    <label className="field-label">{t(locale, 'fieldConnName')}</label>
                    <input
                      className="input input-mono"
                      value={form.name}
                      onChange={(e) => updateForm({ name: e.target.value })}
                    />
                    <span className="field-hint">{t(locale, 'fieldConnNameHint')}</span>
                  </div>

                  {/* iCloud Drive */}
                  {form.type === 'icloud' && (
                    <>
                      <div className={`connector-status-banner ${cloudEnv.icloud_available ? 'ok' : 'err'}`}>
                        {cloudEnv.icloud_available ? <CheckCircleIcon size={15} /> : <AlertIcon size={15} />}
                        <span>
                          {cloudEnv.icloud_available
                            ? t(locale, 'icloudAutoReady')
                            : t(locale, 'icloudNotReady')}
                        </span>
                      </div>
                      <div className="field">
                        <label className="field-label">{t(locale, 'cloudFolderName')}</label>
                        <input
                          className="input input-mono"
                          placeholder="BakGuard"
                          value={form.prefix || ''}
                          onChange={(e) => updateForm({ prefix: e.target.value, path: '' })}
                        />
                        <span className="field-hint">{t(locale, 'cloudFolderHint')}</span>
                      </div>
                    </>
                  )}

                  {/* Editing existing native gdrive/onedrive */}
                  {isDirectOAuthEdit && (
                    <>
                      <div className="field">
                        <label className="field-label">{t(locale, 'cloudFolderName')}</label>
                        <input
                          className="input input-mono"
                          value={form.prefix || ''}
                          onChange={(e) => updateForm({ prefix: e.target.value })}
                        />
                      </div>
                      <div className="field">
                        <label className="field-label">{t(locale, 'fieldClientID')}</label>
                        <input
                          className="input input-mono"
                          value={form.client_id || ''}
                          onChange={(e) => updateForm({ client_id: e.target.value })}
                        />
                      </div>
                    </>
                  )}

                  {/* rclone */}
                  {form.type === 'rclone' && (
                    <>
                      <div className="form-grid-2">
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldRcloneRemote')}</label>
                          {cloudEnv.rclone_remotes.length > 0 ? (
                            <select
                              className="select"
                              value={form.rclone_remote || ''}
                              onChange={(e) => updateForm({ rclone_remote: e.target.value })}
                            >
                              <option value="">-- Select rclone remote --</option>
                              {cloudEnv.rclone_remotes.map((r) => (
                                <option key={r} value={r}>
                                  {r}
                                </option>
                              ))}
                            </select>
                          ) : (
                            <input
                              className="input input-mono"
                              placeholder="gdrive"
                              value={form.rclone_remote || ''}
                              onChange={(e) => updateForm({ rclone_remote: e.target.value })}
                            />
                          )}
                        </div>
                        <div className="field">
                          <label className="field-label">{t(locale, 'cloudFolderName')}</label>
                          <input
                            className="input input-mono"
                            placeholder="BakGuard"
                            value={form.path || ''}
                            onChange={(e) => updateForm({ path: e.target.value })}
                          />
                        </div>
                      </div>
                    </>
                  )}

                  {/* BakGuard Server */}
                  {form.type === 'server' && (
                    <>
                      <div className="field">
                        <label className="field-label">{t(locale, 'fieldServerURL')}</label>
                        <input
                          className="input input-mono"
                          placeholder="https://aio.tailnet.ts.net:8443"
                          value={form.server_url || ''}
                          onChange={(e) => updateForm({ server_url: e.target.value })}
                        />
                      </div>
                      <div className="field">
                        <label className="field-label">{t(locale, 'fieldInlineToken')}</label>
                        <input
                          type="password"
                          className="input input-mono"
                          placeholder={editingView?.has_token_file ? t(locale, 'fieldTokenHintExisting') : ''}
                          value={form.inline_token || ''}
                          onChange={(e) => updateForm({ inline_token: e.target.value })}
                        />
                      </div>
                    </>
                  )}

                  {/* SFTP */}
                  {form.type === 'sftp' && (
                    <>
                      <div className="form-grid-2">
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldHost')}</label>
                          <input
                            className="input input-mono"
                            placeholder="aio.local"
                            value={form.host || ''}
                            onChange={(e) => updateForm({ host: e.target.value })}
                          />
                        </div>
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldPort')}</label>
                          <input
                            type="number"
                            className="input input-mono"
                            value={form.port || 22}
                            onChange={(e) => updateForm({ port: Number(e.target.value) || 22 })}
                          />
                        </div>
                      </div>
                      <div className="form-grid-2">
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldUsername')}</label>
                          <input
                            className="input input-mono"
                            placeholder="root"
                            value={form.user || ''}
                            onChange={(e) => updateForm({ user: e.target.value })}
                          />
                        </div>
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldSSHKeyPath')}</label>
                          <div className="input-row">
                            <input
                              className="input input-mono"
                              placeholder="~/.ssh/id_ed25519"
                              value={form.key_path || ''}
                              onChange={(e) => updateForm({ key_path: e.target.value })}
                            />
                            {isWailsRuntime() && (
                              <button
                                type="button"
                                className="btn btn-icon"
                                onClick={async () => {
                                  const p = await api.pickFile(t(locale, 'chooseFile'));
                                  if (p) updateForm({ key_path: p });
                                }}
                              >
                                <FolderIcon size={13} />
                              </button>
                            )}
                          </div>
                        </div>
                      </div>
                      <div className="field">
                        <label className="field-label">{t(locale, 'fieldRemotePath')}</label>
                        <input
                          className="input input-mono"
                          placeholder="/vol1/1000/bakguard"
                          value={form.path || ''}
                          onChange={(e) => updateForm({ path: e.target.value })}
                        />
                      </div>
                    </>
                  )}

                  {/* WebDAV */}
                  {form.type === 'webdav' && (
                    <>
                      <div className="field">
                        <label className="field-label">{t(locale, 'fieldEndpoint')}</label>
                        <input
                          className="input input-mono"
                          placeholder="https://nas.local:5006/bakguard"
                          value={form.endpoint || ''}
                          onChange={(e) => updateForm({ endpoint: e.target.value })}
                        />
                      </div>
                      <div className="form-grid-2">
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldUsername')}</label>
                          <input
                            className="input"
                            value={form.username || ''}
                            onChange={(e) => updateForm({ username: e.target.value })}
                          />
                        </div>
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldInlinePassword')}</label>
                          <input
                            type="password"
                            className="input"
                            placeholder={editingView?.has_password_file ? t(locale, 'fieldPasswordHintExisting') : ''}
                            value={form.inline_password || ''}
                            onChange={(e) => updateForm({ inline_password: e.target.value })}
                          />
                        </div>
                      </div>
                    </>
                  )}

                  {/* S3 */}
                  {form.type === 's3' && (
                    <>
                      <div className="form-grid-2">
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldEndpoint')}</label>
                          <input
                            className="input input-mono"
                            placeholder="https://minio.local:9000"
                            value={form.endpoint || ''}
                            onChange={(e) => updateForm({ endpoint: e.target.value })}
                          />
                        </div>
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldBucket')}</label>
                          <input
                            className="input input-mono"
                            placeholder="bakguard-vault"
                            value={form.bucket || ''}
                            onChange={(e) => updateForm({ bucket: e.target.value })}
                          />
                        </div>
                      </div>
                      <div className="form-grid-2">
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldRegion')}</label>
                          <input
                            className="input input-mono"
                            placeholder="us-east-1"
                            value={form.region || ''}
                            onChange={(e) => updateForm({ region: e.target.value })}
                          />
                        </div>
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldPrefix')}</label>
                          <input
                            className="input input-mono"
                            placeholder="macbook"
                            value={form.prefix || ''}
                            onChange={(e) => updateForm({ prefix: e.target.value })}
                          />
                        </div>
                      </div>
                      <div className="form-grid-2">
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldUsername')}</label>
                          <input
                            className="input input-mono"
                            value={form.username || ''}
                            onChange={(e) => updateForm({ username: e.target.value })}
                          />
                        </div>
                        <div className="field">
                          <label className="field-label">{t(locale, 'fieldInlinePassword')}</label>
                          <input
                            type="password"
                            className="input input-mono"
                            placeholder={editingView?.has_password_file ? t(locale, 'fieldPasswordHintExisting') : ''}
                            value={form.inline_password || ''}
                            onChange={(e) => updateForm({ inline_password: e.target.value })}
                          />
                        </div>
                      </div>
                    </>
                  )}

                  {/* Local / Mount */}
                  {['local', 'mount', 'gdrive-sync', 'onedrive-sync'].includes(form.type) && (
                    <div className="field">
                      <label className="field-label">{t(locale, 'fieldLocalPath')}</label>
                      <div className="input-row">
                        <input
                          className="input input-mono"
                          placeholder="/Volumes/NAS/bakguard"
                          value={form.path || ''}
                          onChange={(e) => updateForm({ path: e.target.value })}
                        />
                        {isWailsRuntime() && (
                          <button
                            type="button"
                            className="btn"
                            onClick={async () => {
                              const p = await api.pickDirectory(t(locale, 'chooseFolder'));
                              if (p) updateForm({ path: p });
                            }}
                          >
                            <FolderIcon size={14} />
                            {t(locale, 'chooseFolder')}
                          </button>
                        )}
                      </div>
                    </div>
                  )}

                  {/* Security & Sync Policy */}
                  <div className="inset-group">
                    <div className="inset-row">
                      <div className="inset-row-label">
                        <div className="inset-row-title">{t(locale, 'optEncrypt')}</div>
                        <div className="inset-row-desc">{t(locale, 'optEncryptDesc')}</div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={form.encrypt}
                        className={`apple-switch ${form.encrypt ? 'checked' : ''}`}
                        onClick={() => updateForm({ encrypt: !form.encrypt })}
                      >
                        <span className="apple-switch-knob" />
                      </button>
                    </div>
                    <div className="inset-row">
                      <div className="inset-row-label">
                        <div className="inset-row-title">{t(locale, 'optAutoSync')}</div>
                        <div className="inset-row-desc">{t(locale, 'optAutoSyncDesc')}</div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={form.auto_sync}
                        className={`apple-switch ${form.auto_sync ? 'checked' : ''}`}
                        onClick={() => updateForm({ auto_sync: !form.auto_sync })}
                      >
                        <span className="apple-switch-knob" />
                      </button>
                    </div>
                    {!isDirectOAuthEdit && (
                      <div className="inset-row">
                        <div className="inset-row-label">
                          <div className="inset-row-title">{t(locale, 'optInitRepo')}</div>
                        </div>
                        <button
                          type="button"
                          role="switch"
                          aria-checked={form.init_repo}
                          className={`apple-switch ${form.init_repo ? 'checked' : ''}`}
                          onClick={() => updateForm({ init_repo: !form.init_repo })}
                        >
                          <span className="apple-switch-knob" />
                        </button>
                      </div>
                    )}
                  </div>

                  {draftTest && (
                    <div className={`connector-status-banner ${draftTest.ok ? 'ok' : 'err'}`}>
                      {draftTest.ok ? (
                        <>
                          <CheckCircleIcon size={15} />
                          <span>
                            {draftTest.repo_initialized
                              ? t(locale, 'testSuccessInit', { ms: draftTest.latency_ms })
                              : t(locale, 'testSuccessUninit', { ms: draftTest.latency_ms })}
                          </span>
                        </>
                      ) : (
                        <span>{t(locale, 'testFailed', { err: draftTest.error || 'error' })}</span>
                      )}
                    </div>
                  )}
                </div>
              )}
            </div>

            <div className="sheet-footer">
              {wizardStep === 'form' && !isEditing && (
                <button
                  type="button"
                  className="btn btn-ghost"
                  disabled={quickAuthorizing}
                  onClick={() => setWizardStep('gallery')}
                >
                  ← {t(locale, 'backToGallery')}
                </button>
              )}

              <div className="sheet-footer-right">
                {wizardStep === 'form' && !isQuickOAuthProvider && !isDirectOAuthEdit && (
                  <button
                    type="button"
                    className="btn"
                    disabled={draftTesting}
                    onClick={handleDraftTest}
                  >
                    {draftTesting ? t(locale, 'testing') : t(locale, 'testConnection')}
                  </button>
                )}
                <button
                  type="button"
                  className="btn"
                  onClick={() => {
                    if (quickAuthorizing) {
                      void handleCancelQuickAuth();
                    } else {
                      setWizardOpen(false);
                    }
                  }}
                >
                  {t(locale, 'cancel')}
                </button>
                {wizardStep === 'form' && !isQuickOAuthProvider && (
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={saving || !form.name.trim()}
                    onClick={() => handleSaveConnector(false)}
                  >
                    {saving ? t(locale, 'savingConnector') : t(locale, 'saveConnectorBtn')}
                  </button>
                )}
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Delete Confirm Sheet */}
      {deleteTarget && (
        <div className="sheet-backdrop" onClick={() => setDeleteTarget('')}>
          <div className="sheet sheet-sm" onClick={(e) => e.stopPropagation()} role="dialog">
            <div className="sheet-header">
              <div className="sheet-title">{t(locale, 'deleteConnectorTitle', { name: deleteTarget })}</div>
            </div>
            <div className="sheet-body">
              <p style={{ margin: 0, fontSize: 13, color: 'var(--text-secondary)' }}>
                {t(locale, 'deleteConnectorBody')}
              </p>
            </div>
            <div className="sheet-footer">
              <div className="sheet-footer-right">
                <button type="button" className="btn" onClick={() => setDeleteTarget('')}>
                  {t(locale, 'cancel')}
                </button>
                <button type="button" className="btn btn-danger-solid" onClick={handleDelete}>
                  {t(locale, 'delete')}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* OAuth Interactive Prompt Sheet (fallback clickable URL if browser didn't auto-focus) */}
      {authPrompt && (
        <div className="sheet-backdrop">
          <div className="sheet sheet-sm" role="dialog" aria-modal="true">
            <div className="sheet-header">
              <div className="sheet-title">{t(locale, 'oauthModalTitle')}</div>
            </div>
            <div className="sheet-body">
              <div className="form-stack">
                <p style={{ margin: 0, fontSize: 13, color: 'var(--text-secondary)' }}>
                  {t(locale, 'oauthModalDesc')}
                </p>
                {authPrompt.user_code && (
                  <div className="card" style={{ textAlign: 'center', padding: 18 }}>
                    <div style={{ fontSize: 11.5, color: 'var(--text-tertiary)', marginBottom: 6 }}>
                      {t(locale, 'oauthUserCode')}
                    </div>
                    <div
                      className="mono selectable"
                      style={{ fontSize: 24, fontWeight: 700, letterSpacing: '0.12em', color: 'var(--accent)' }}
                    >
                      {authPrompt.user_code}
                    </div>
                  </div>
                )}
                {(authPrompt.verify_uri || authPrompt.auth_url) && (
                  <button
                    type="button"
                    className="btn btn-primary"
                    onClick={() => api.openExternalURL(authPrompt.verify_uri || authPrompt.auth_url || '')}
                  >
                    <ExternalLinkIcon size={14} />
                    {t(locale, 'oauthOpenBrowser')}
                  </button>
                )}
                <div style={{ fontSize: 12, color: 'var(--text-tertiary)', textAlign: 'center' }}>
                  {t(locale, 'oauthWaiting')}
                </div>
              </div>
            </div>
            <div className="sheet-footer">
              <div className="sheet-footer-right">
                <button
                  type="button"
                  className="btn"
                  onClick={() => void handleCancelQuickAuth()}
                >
                  {t(locale, 'cancel')}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
