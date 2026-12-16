import { useState } from 'react';
import { api } from '../api';
import { retentionLabel, t } from '../i18n';
import type { Locale, OverviewResponse } from '../types';
import {
  CheckCircleIcon,
  ConnectorBrandIcon,
  HardDriveIcon,
  LockIcon,
  PlugIcon,
} from './Icons';

interface Props {
  locale: Locale;
  overview: OverviewResponse;
  onChanged: () => void;
  onOpenLocations: () => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

const HARNESS_META: Record<string, { label: string; descZh: string; descEn: string; supportsHook: boolean }> = {
  antigravity: {
    label: 'Antigravity',
    descZh: '写入全局规则、Skill 与 PreToolUse 拦截 Hook，强制把备份路由到 BakGuard 存储位置。',
    descEn: 'Installs global rules, Skill, and PreToolUse guard hook to route all backups into BakGuard.',
    supportsHook: true,
  },
  claude: {
    label: 'Claude Code',
    descZh: '写入 CLAUDE 规范、Skill 与 PreToolUse 拦截 Hook，防止 Agent 在仓库内创建 .bak。',
    descEn: 'Installs CLAUDE rules, Skill, and PreToolUse hook to prevent rogue .bak files.',
    supportsHook: true,
  },
  codex: {
    label: 'Codex',
    descZh: '注入全局 Agent 规则与 BakGuard Skill，自动遵循托管备份位置与决策门禁。',
    descEn: 'Injects global rules and BakGuard Skill for deterministic backup routing.',
    supportsHook: false,
  },
  cursor: {
    label: 'Cursor',
    descZh: '注入 Cursor 规则与 Skill，让 Agent 修改敏感或非 Git 文件前自动存入托管位置。',
    descEn: 'Installs Cursor rules and Skill so edits back up to managed BakGuard locations.',
    supportsHook: false,
  },
  opencode: {
    label: 'OpenCode',
    descZh: '注入 OpenCode 全局规则与 Skill，让 Agent 遵循托管存储位置与备份门禁。',
    descEn: 'Installs OpenCode global rules and Skill for deterministic backup routing.',
    supportsHook: false,
  },
};

export function AgentsView({ locale, overview, onChanged, onOpenLocations, onNotify }: Props) {
  const [busyHarness, setBusyHarness] = useState('');

  const harnesses = overview.agent_harnesses || [];
  const autoRemotes = overview.connectors.filter((c) => c.auto_sync);

  const handleInstall = async (harness: string, withHook: boolean) => {
    setBusyHarness(harness);
    try {
      await api.installAgentAssets({ harness, with_hook: withHook });
      onNotify(t(locale, 'agentUpdatedMsg', { harness }));
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setBusyHarness('');
    }
  };

  return (
    <div className="content-scroll">
      <div style={{ display: 'flex', flexDirection: 'column', gap: 20, maxWidth: 1020 }}>
        {/* Header */}
        <div>
          <div style={{ fontSize: 18, fontWeight: 650, letterSpacing: '-0.02em' }}>
            {t(locale, 'agentsPageTitle')}
          </div>
          <div style={{ fontSize: 12.5, color: 'var(--text-secondary)', marginTop: 3 }}>
            {t(locale, 'agentsPageSubtitle')}
          </div>
        </div>

        {/* Active Routing Contract given to Agents */}
        <div className="route-pipeline-card">
          <div className="section-header" style={{ marginBottom: 0 }}>
            <span className="section-title">{t(locale, 'agentsActivePolicyTitle')}</span>
            <button type="button" className="btn btn-sm" onClick={onOpenLocations}>
              <PlugIcon size={13} />
              {t(locale, 'routeManageLocations')}
            </button>
          </div>
          <div className="inset-group">
            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title" style={{ display: 'flex', alignItems: 'center', gap: 7 }}>
                  <HardDriveIcon size={14} />
                  <span>{t(locale, 'localLocationTitle')}</span>
                </div>
                <div className="inset-row-desc mono selectable">{overview.vault_path}</div>
              </div>
              <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
                <span className={`pill ${overview.encrypted ? 'pill-green' : 'pill-amber'}`}>
                  <LockIcon size={10} />
                  {overview.encrypted ? t(locale, 'encrypted') : t(locale, 'unencrypted')}
                </span>
                <span className="pill">{retentionLabel(overview.default_retention_class, locale)}</span>
              </div>
            </div>

            <div className="inset-row">
              <div className="inset-row-label">
                <div className="inset-row-title">{t(locale, 'routeStageRemote')}</div>
                <div className="inset-row-desc">
                  {autoRemotes.length === 0
                    ? t(locale, 'routeNoRemoteTargets')
                    : locale === 'zh-CN'
                      ? `Agent 写入后自动加密同步到 ${autoRemotes.length} 个远程位置`
                      : `Automatically replicates encrypted snapshots to ${autoRemotes.length} remote location(s)`}
                </div>
              </div>
              <div className="route-chip-row">
                {autoRemotes.map((c) => (
                  <span key={c.name} className="pill pill-accent" style={{ gap: 5 }}>
                    <ConnectorBrandIcon type={c.type} size={12} />
                    {c.name}
                  </span>
                ))}
              </div>
            </div>
          </div>
        </div>

        {/* Agent Harness Cards */}
        <div className="agent-grid">
          {harnesses.map((h) => {
            const meta = HARNESS_META[h.harness] || {
              label: h.harness,
              descZh: 'AI Agent 规则与技能集成。',
              descEn: 'AI Agent rules and skill integration.',
              supportsHook: false,
            };
            const busy = busyHarness === h.harness;
            const fullyReady = h.rule_installed && h.skill_installed;

            return (
              <div key={h.harness} className="agent-card">
                <div className="agent-card-head">
                  <div>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      <span className="agent-card-title">{meta.label}</span>
                      <span className={`pill ${fullyReady ? 'pill-green' : 'pill-amber'}`}>
                        {fullyReady && <CheckCircleIcon size={11} />}
                        {fullyReady ? t(locale, 'agentInstalled') : t(locale, 'agentNotInstalled')}
                      </span>
                    </div>
                    <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 4 }}>
                      {locale === 'zh-CN' ? meta.descZh : meta.descEn}
                    </div>
                  </div>
                </div>

                <div className="agent-cap-list">
                  <div className={`agent-cap-pill ${h.rule_installed ? 'installed' : ''}`}>
                    <span className="agent-cap-name">{t(locale, 'agentRule')}</span>
                    <span className="agent-cap-state">
                      {h.rule_installed ? t(locale, 'agentInstalled') : t(locale, 'agentNotInstalled')}
                    </span>
                  </div>
                  <div className={`agent-cap-pill ${h.skill_installed ? 'installed' : ''}`}>
                    <span className="agent-cap-name">{t(locale, 'agentSkill')}</span>
                    <span className="agent-cap-state">
                      {h.skill_installed ? t(locale, 'agentInstalled') : t(locale, 'agentNotInstalled')}
                    </span>
                  </div>
                  <div className={`agent-cap-pill ${h.hook_installed ? 'installed' : ''}`}>
                    <span className="agent-cap-name">{t(locale, 'agentHook')}</span>
                    <span className="agent-cap-state">
                      {meta.supportsHook
                        ? h.hook_installed
                          ? t(locale, 'agentInstalled')
                          : t(locale, 'agentNotInstalled')
                        : t(locale, 'agentsHookUnsupported')}
                    </span>
                  </div>
                </div>

                <div style={{ display: 'flex', gap: 8, marginTop: 'auto', paddingTop: 2 }}>
                  <button
                    type="button"
                    className={`btn btn-sm ${fullyReady ? '' : 'btn-primary'}`}
                    disabled={busy}
                    onClick={() => handleInstall(h.harness, false)}
                  >
                    {t(locale, 'agentInstallBtn')}
                  </button>
                  {meta.supportsHook && (
                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={busy}
                      onClick={() => handleInstall(h.harness, true)}
                    >
                      {t(locale, 'agentInstallWithHookBtn')}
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
