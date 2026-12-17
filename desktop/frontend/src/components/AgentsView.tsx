import { useState } from 'react';
import { api } from '../api';
import { retentionLabel, t } from '../i18n';
import type { HarnessResult, Locale, OverviewResponse } from '../types';
import {
  CheckCircleIcon,
  ConnectorBrandIcon,
  HardDriveIcon,
  LockIcon,
  PlugIcon,
  SparkleIcon,
  TrashIcon,
} from './Icons';

interface Props {
  locale: Locale;
  overview: OverviewResponse;
  onChanged: () => void;
  onOpenLocations: () => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

const HARNESS_DESC: Record<string, { zh: string; en: string }> = {
  claude: {
    zh: '~/.claude · 规则、Skill 与 PreToolUse 拦截 Hook，杜绝项目内残留 .bak 文件。',
    en: '~/.claude · Rules, Skill, and PreToolUse hook to block rogue .bak files.',
  },
  codex: {
    zh: '~/.codex · 注入全局备份纪律规则与 BakGuard Skill，自动走托管存储路由。',
    en: '~/.codex · Global backup rules and Skill following managed storage routes.',
  },
  gemini: {
    zh: '~/.gemini · 为 Gemini CLI 注入备份门禁规则与 Skill，统一接入控制平面。',
    en: '~/.gemini · Injects BakGuard rules and Skill for Gemini CLI.',
  },
  antigravity: {
    zh: '~/.gemini/config · 全局规则、Skill 与 PreToolUse 拦截 Hook，零摩擦接管备份。',
    en: '~/.gemini/config · Global rules, Skill, and PreToolUse guardrail hook.',
  },
  omp: {
    zh: '~/.omp/agent · 注入 Oh My Pi 规则、Skill 与 tool_call 扩展拦截 Hook。',
    en: '~/.omp/agent · Rules, Skill, and tool_call extension guardrail for Oh My Pi.',
  },
  opencode: {
    zh: '~/.config/opencode · 注入 OpenCode 全局规则与 Skill，按用户策略自动路由。',
    en: '~/.config/opencode · Injects OpenCode global rules and BakGuard Skill.',
  },
  openclaw: {
    zh: '~/.openclaw · 注入 OpenClaw 备份纪律规则与 Skill，统一托管快照。',
    en: '~/.openclaw · Injects OpenClaw backup discipline rules and Skill.',
  },
  cursor: {
    zh: '~/.cursor · 写入 .mdc 规则与 Skill，改敏感或非 Git 文件前自动走托管通道。',
    en: '~/.cursor · Installs .mdc rule and Skill for managed backup routing.',
  },
  copilot: {
    zh: '~/.copilot · 注入 GitHub Copilot CLI 备份规范与 Skill。',
    en: '~/.copilot · Installs GitHub Copilot CLI rules and BakGuard Skill.',
  },
  codebuddy: {
    zh: '~/.codebuddy · 注入 CodeBuddy 全局规则与 BakGuard Skill。',
    en: '~/.codebuddy · Installs CodeBuddy global rules and BakGuard Skill.',
  },
  qoder: {
    zh: '~/.qoder · 注入 Qoder 备份规范规则与 BakGuard Skill。',
    en: '~/.qoder · Installs Qoder backup rules and BakGuard Skill.',
  },
  kimi: {
    zh: '~/.kimi · 注入 Kimi CLI 备份门禁规则与 BakGuard Skill。',
    en: '~/.kimi · Installs Kimi CLI backup rules and BakGuard Skill.',
  },
  hermes: {
    zh: '~/.hermes · 注入 Hermes Agent 备份规范与 BakGuard Skill。',
    en: '~/.hermes · Installs Hermes Agent rules and BakGuard Skill.',
  },
};

export function AgentsView({ locale, overview, onChanged, onOpenLocations, onNotify }: Props) {
  const harnesses = overview.agent_harnesses || [];
  const detectedHarnesses = harnesses.filter((h) => h.detected);
  const [filterMode, setFilterMode] = useState<'detected' | 'all'>(
    detectedHarnesses.length > 0 ? 'detected' : 'all',
  );
  const [busyKey, setBusyKey] = useState('');

  const visibleHarnesses = filterMode === 'detected' ? detectedHarnesses : harnesses;
  const anyInstalled = harnesses.some(
    (h) => h.rule_installed || h.skill_installed || h.hook_installed,
  );
  const primaryTarget = overview.primary_target || 'local';
  const primaryConn =
    primaryTarget !== 'local'
      ? overview.connectors.find((c) => c.name === primaryTarget)
      : undefined;
  const isDirectMode = primaryTarget !== 'local' && !overview.keep_local_copy;
  const enabledRules = (overview.routing_rules || []).filter((r) => r.enabled);

  const handleInstall = async (harness: string, withHook: boolean) => {
    setBusyKey(`inst:${harness}`);
    try {
      await api.installAgentAssets({ harness, with_hook: withHook });
      onNotify(
        harness === 'detected' || harness === 'all'
          ? t(locale, 'agentsInstallAllDone')
          : t(locale, 'agentUpdatedMsg', { harness }),
      );
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setBusyKey('');
    }
  };

  const handleUninstall = async (harness: string) => {
    setBusyKey(`uninst:${harness}`);
    try {
      await api.uninstallAgentAssets({ harness });
      onNotify(
        harness === 'all'
          ? t(locale, 'agentsUninstallAllDoneMsg')
          : t(locale, 'agentsUninstallDoneMsg', { harness }),
      );
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setBusyKey('');
    }
  };

  const handleToggleComponent = async (
    h: HarnessResult,
    component: 'rule' | 'skill' | 'hook',
    currentlyInstalled: boolean,
  ) => {
    setBusyKey(`comp:${h.harness}:${component}`);
    try {
      await api.toggleAgentComponent({
        harness: h.harness,
        component,
        install: !currentlyInstalled,
      });
      const compLabel =
        component === 'rule'
          ? t(locale, 'agentRule')
          : component === 'skill'
            ? t(locale, 'agentSkill')
            : t(locale, 'agentHook');
      onNotify(
        t(locale, 'agentsComponentUpdatedMsg', {
          harness: h.display_name || h.harness,
          component: compLabel,
        }),
      );
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setBusyKey('');
    }
  };

  return (
    <div className="content-scroll">
      <div style={{ display: 'flex', flexDirection: 'column', gap: 18, maxWidth: 1080 }}>
        {/* Header + Filter + Batch Controls */}
        <div
          style={{
            display: 'flex',
            alignItems: 'flex-end',
            justifyContent: 'space-between',
            gap: 16,
            flexWrap: 'wrap',
          }}
        >
          <div>
            <div style={{ fontSize: 18, fontWeight: 650, letterSpacing: '-0.02em' }}>
              {t(locale, 'agentsPageTitle')}
            </div>
            <div style={{ fontSize: 12.5, color: 'var(--text-secondary)', marginTop: 3 }}>
              {t(locale, 'agentsPageSubtitle')}
            </div>
          </div>

          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <div className="segmented">
              <button
                type="button"
                className={`seg-btn ${filterMode === 'detected' ? 'active' : ''}`}
                onClick={() => setFilterMode('detected')}
              >
                {t(locale, 'agentsFilterDetected', { count: detectedHarnesses.length })}
              </button>
              <button
                type="button"
                className={`seg-btn ${filterMode === 'all' ? 'active' : ''}`}
                onClick={() => setFilterMode('all')}
              >
                {t(locale, 'agentsFilterAll', { count: harnesses.length })}
              </button>
            </div>

            <button
              type="button"
              className="btn btn-sm btn-primary"
              disabled={busyKey !== ''}
              onClick={() => handleInstall('detected', false)}
            >
              <SparkleIcon size={13} />
              {t(locale, 'agentsInstallDetectedBtn')}
            </button>

            {anyInstalled && (
              <button
                type="button"
                className="btn btn-sm"
                style={{ color: 'var(--red)' }}
                disabled={busyKey !== ''}
                onClick={() => handleUninstall('all')}
              >
                <TrashIcon size={13} />
                {t(locale, 'agentsUninstallAllBtn')}
              </button>
            )}
          </div>
        </div>

        {/* Active Routing Contract (Agents stay decoupled from storage!) */}
        <div className="inset-group">
          <div className="inset-row">
            <div className="inset-row-label">
              <div className="inset-row-title" style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                {primaryConn ? (
                  <ConnectorBrandIcon type={primaryConn.type} size={15} />
                ) : (
                  <HardDriveIcon size={14} style={{ color: 'var(--accent)' }} />
                )}
                <span>{t(locale, 'agentsActivePolicyTitle')}</span>
                <span className={`pill ${isDirectMode ? 'pill-accent' : 'pill-green'}`}>
                  {isDirectMode ? t(locale, 'directModeBadge') : t(locale, 'keepLocalCopyBadge')}
                </span>
                {enabledRules.length > 0 && (
                  <span className="pill pill-purple">
                    {enabledRules.length} {locale === 'zh-CN' ? '条路由规则' : 'routing rules'}
                  </span>
                )}
              </div>
              <div className="inset-row-desc">
                {primaryConn
                  ? `${primaryConn.name} (${primaryConn.target})`
                  : `${t(locale, 'localLocationTitle')} · ${overview.vault_path}`}
              </div>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexShrink: 0 }}>
              <span className={`pill ${overview.encrypted ? 'pill-green' : 'pill-amber'}`}>
                <LockIcon size={10} />
                {overview.encrypted ? t(locale, 'encrypted') : t(locale, 'unencrypted')}
              </span>
              <span className="pill">{retentionLabel(overview.default_retention_class, locale)}</span>
              <button type="button" className="btn btn-sm" onClick={onOpenLocations}>
                <PlugIcon size={13} />
                {t(locale, 'routeManageLocations')}
              </button>
            </div>
          </div>
        </div>

        <div style={{ fontSize: 12, color: 'var(--text-tertiary)', marginTop: -8 }}>
          {t(locale, 'agentsComponentToggleHint')}
        </div>

        {/* CC Switch Parity Agent Harness Grid */}
        <div className="agent-grid">
          {visibleHarnesses.map((h) => {
            const desc = HARNESS_DESC[h.harness] || {
              zh: `${h.detect_dir || ''} · AI Agent 规则与技能集成。`,
              en: `${h.detect_dir || ''} · AI Agent rules and skill integration.`,
            };
            const busy = busyKey.includes(`:${h.harness}`);
            const fullyReady = h.rule_installed && h.skill_installed;
            const hasAny = h.rule_installed || h.skill_installed || h.hook_installed;

            return (
              <div key={h.harness} className="agent-card">
                <div className="agent-card-head">
                  <div style={{ minWidth: 0, flex: 1 }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                      <span
                        className={`agent-detected-dot ${h.detected ? 'on' : ''}`}
                        title={
                          h.detected
                            ? t(locale, 'agentsDetectedBadge')
                            : t(locale, 'agentsNotDetectedBadge')
                        }
                      />
                      <span className="agent-card-title">{h.display_name || h.harness}</span>
                      <span className={`pill ${fullyReady ? 'pill-green' : ''}`}>
                        {fullyReady && <CheckCircleIcon size={11} />}
                        {fullyReady ? t(locale, 'agentInstalled') : t(locale, 'agentNotInstalled')}
                      </span>
                      {h.detected && (
                        <span className="pill pill-accent">{t(locale, 'agentsDetectedBadge')}</span>
                      )}
                    </div>
                    <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 4 }}>
                      {locale === 'zh-CN' ? desc.zh : desc.en}
                    </div>
                  </div>
                </div>

                {/* Clickable per-component install/uninstall toggles */}
                <div className="agent-cap-list">
                  <button
                    type="button"
                    className={`agent-cap-btn ${h.rule_installed ? 'installed' : ''}`}
                    disabled={busy}
                    title={
                      h.rule_installed
                        ? t(locale, 'agentsCapClickRemove')
                        : t(locale, 'agentsCapClickInstall')
                    }
                    onClick={() => handleToggleComponent(h, 'rule', h.rule_installed)}
                  >
                    <span className="agent-cap-name">{t(locale, 'agentRule')}</span>
                    <span className="agent-cap-state">
                      {h.rule_installed ? t(locale, 'agentInstalled') : t(locale, 'agentNotInstalled')}
                    </span>
                  </button>

                  <button
                    type="button"
                    className={`agent-cap-btn ${h.skill_installed ? 'installed' : ''}`}
                    disabled={busy}
                    title={
                      h.skill_installed
                        ? t(locale, 'agentsCapClickRemove')
                        : t(locale, 'agentsCapClickInstall')
                    }
                    onClick={() => handleToggleComponent(h, 'skill', h.skill_installed)}
                  >
                    <span className="agent-cap-name">{t(locale, 'agentSkill')}</span>
                    <span className="agent-cap-state">
                      {h.skill_installed ? t(locale, 'agentInstalled') : t(locale, 'agentNotInstalled')}
                    </span>
                  </button>

                  <button
                    type="button"
                    className={`agent-cap-btn ${h.hook_installed ? 'installed' : ''}`}
                    disabled={busy || !h.supports_hook}
                    title={
                      !h.supports_hook
                        ? t(locale, 'agentsHookUnsupported')
                        : h.hook_installed
                          ? t(locale, 'agentsCapClickRemove')
                          : t(locale, 'agentsCapClickInstall')
                    }
                    onClick={() =>
                      h.supports_hook && handleToggleComponent(h, 'hook', h.hook_installed)
                    }
                  >
                    <span className="agent-cap-name">{t(locale, 'agentHook')}</span>
                    <span className="agent-cap-state">
                      {h.supports_hook
                        ? h.hook_installed
                          ? t(locale, 'agentInstalled')
                          : t(locale, 'agentNotInstalled')
                        : t(locale, 'agentsHookUnsupported')}
                    </span>
                  </button>
                </div>

                {/* Card footer: Install / Install + Hook / Uninstall */}
                <div
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    gap: 8,
                    marginTop: 'auto',
                    paddingTop: 2,
                  }}
                >
                  <button
                    type="button"
                    className={`btn btn-sm ${fullyReady ? '' : 'btn-primary'}`}
                    disabled={busy}
                    onClick={() => handleInstall(h.harness, false)}
                  >
                    {t(locale, 'agentInstallBtn')}
                  </button>
                  {h.supports_hook && (
                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={busy}
                      onClick={() => handleInstall(h.harness, true)}
                    >
                      {t(locale, 'agentInstallWithHookBtn')}
                    </button>
                  )}
                  {hasAny && (
                    <button
                      type="button"
                      className="btn btn-sm btn-ghost"
                      style={{ marginLeft: 'auto', color: 'var(--red)' }}
                      disabled={busy}
                      onClick={() => handleUninstall(h.harness)}
                    >
                      <TrashIcon size={12} />
                      {t(locale, 'agentsUninstallBtn')}
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
