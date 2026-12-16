import { useState } from 'react';
import { api } from '../api';
import { retentionLabel, t } from '../i18n';
import type {
  ConnectorView,
  Locale,
  RouteDecision,
  RoutingRule,
} from '../types';
import { CloseIcon, ConnectorBrandIcon, HardDriveIcon, PlusIcon, TrashIcon } from './Icons';

interface Props {
  locale: Locale;
  rules: RoutingRule[];
  connectors: ConnectorView[];
  onChanged: () => void;
  onNotify: (msg: string, isError?: boolean) => void;
}

function emptyRule(defaultTarget: string): RoutingRule {
  return {
    id: '',
    name: '',
    enabled: true,
    path_glob: '',
    project: '',
    retention_class: '',
    sensitive_only: false,
    target: defaultTarget,
    keep_local_copy: defaultTarget === 'local',
    replicate_to: [],
  };
}

export function RoutingRulesSection({
  locale,
  rules,
  connectors,
  onChanged,
  onNotify,
}: Props) {
  const [modalOpen, setModalOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<RoutingRule>(emptyRule('local'));
  const [saving, setSaving] = useState(false);

  const [testPath, setTestPath] = useState('/Users/demo/project/.env');
  const [testSensitive, setTestSensitive] = useState(true);
  const [testResult, setTestResult] = useState<RouteDecision | null>(null);
  const [testing, setTesting] = useState(false);

  const openNew = () => {
    const firstRemote = connectors[0]?.name || 'local';
    setEditingRule(emptyRule(firstRemote));
    setModalOpen(true);
  };

  const openEdit = (r: RoutingRule) => {
    setEditingRule({ ...r, replicate_to: [...(r.replicate_to || [])] });
    setModalOpen(true);
  };

  const handleSave = async () => {
    if (!editingRule.name.trim()) return;
    setSaving(true);
    try {
      await api.saveRoutingRule({
        ...editingRule,
        name: editingRule.name.trim(),
        path_glob: editingRule.path_glob?.trim() || '',
        project: editingRule.project?.trim() || '',
      });
      setModalOpen(false);
      onNotify(t(locale, 'ruleSavedMsg'));
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setSaving(false);
    }
  };

  const handleToggleEnabled = async (r: RoutingRule) => {
    try {
      await api.saveRoutingRule({ ...r, enabled: !r.enabled });
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await api.deleteRoutingRule(id);
      onNotify(t(locale, 'ruleDeletedMsg'));
      onChanged();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    }
  };

  const handleTestRoute = async () => {
    if (!testPath.trim()) return;
    setTesting(true);
    try {
      const res = await api.evaluateRoute({
        path: testPath.trim(),
        sensitive: testSensitive,
      });
      setTestResult(res);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), true);
    } finally {
      setTesting(false);
    }
  };

  const targetLabel = (target: string) => {
    if (!target || target === 'local') return t(locale, 'primaryTargetLocal');
    return target;
  };

  const targetConn = (target: string) => connectors.find((c) => c.name === target);

  return (
    <section style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
        <div>
          <div style={{ fontSize: 16, fontWeight: 650, letterSpacing: '-0.015em' }}>
            {t(locale, 'routingRulesTitle')}
          </div>
          <div style={{ fontSize: 12.2, color: 'var(--text-secondary)', marginTop: 2 }}>
            {t(locale, 'routingRulesDesc')}
          </div>
        </div>
        <button type="button" className="btn btn-sm btn-primary" onClick={openNew}>
          <PlusIcon size={13} />
          {t(locale, 'addRuleBtn')}
        </button>
      </div>

      <div className="inset-group">
        {rules.length === 0 ? (
          <div style={{ padding: '18px 16px', fontSize: 12.5, color: 'var(--text-secondary)' }}>
            {t(locale, 'ruleEmptyDesc')}
          </div>
        ) : (
          rules.map((rule) => {
            const conn = targetConn(rule.target);
            const isDirect = rule.target !== 'local' && !rule.keep_local_copy;
            return (
              <div key={rule.id} className="rule-row" style={{ opacity: rule.enabled ? 1 : 0.56 }}>
                <div className="rule-main">
                  <div className="rule-title-line">
                    <span style={{ fontSize: 13.5, fontWeight: 600 }}>{rule.name}</span>
                    <span className="pill pill-accent" style={{ gap: 5 }}>
                      {conn ? (
                        <ConnectorBrandIcon type={conn.type} size={11} />
                      ) : (
                        <HardDriveIcon size={11} />
                      )}
                      {targetLabel(rule.target)}
                    </span>
                    <span className={`pill ${isDirect ? 'pill-purple' : 'pill-green'}`}>
                      {isDirect ? t(locale, 'directModeBadge') : t(locale, 'keepLocalCopyBadge')}
                    </span>
                  </div>

                  <div className="rule-match-chips">
                    {rule.path_glob && <span className="pill mono">{rule.path_glob}</span>}
                    {rule.project && (
                      <span className="pill">
                        {locale === 'zh-CN' ? '项目: ' : 'Project: '}
                        {rule.project}
                      </span>
                    )}
                    {rule.retention_class && (
                      <span className="pill">{retentionLabel(rule.retention_class, locale)}</span>
                    )}
                    {rule.sensitive_only && (
                      <span className="pill pill-amber">{t(locale, 'sensitiveBadge')}</span>
                    )}
                    {rule.replicate_to && rule.replicate_to.length > 0 && (
                      <span>
                        + {locale === 'zh-CN' ? '同步到 ' : 'Sync → '}
                        {rule.replicate_to.join(', ')}
                      </span>
                    )}
                  </div>
                </div>

                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexShrink: 0 }}>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={rule.enabled}
                    className={`apple-switch ${rule.enabled ? 'checked' : ''}`}
                    onClick={() => handleToggleEnabled(rule)}
                  >
                    <span className="apple-switch-knob" />
                  </button>
                  <button
                    type="button"
                    className="btn btn-sm btn-ghost"
                    onClick={() => openEdit(rule)}
                  >
                    {t(locale, 'edit')}
                  </button>
                  <button
                    type="button"
                    className="btn btn-sm btn-ghost"
                    style={{ color: 'var(--red)' }}
                    onClick={() => handleDelete(rule.id)}
                    aria-label={t(locale, 'delete')}
                  >
                    <TrashIcon size={13} />
                  </button>
                </div>
              </div>
            );
          })
        )}

        {/* Live Route Simulator */}
        <div className="rule-tester-bar">
          <input
            className="input input-mono"
            style={{ height: 32, fontSize: 12 }}
            placeholder={t(locale, 'routeTesterPlaceholder')}
            value={testPath}
            onChange={(e) => setTestPath(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') void handleTestRoute();
            }}
          />
          <label
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 6,
              fontSize: 12,
              color: 'var(--text-secondary)',
              cursor: 'pointer',
              whiteSpace: 'nowrap',
            }}
          >
            <input
              type="checkbox"
              checked={testSensitive}
              onChange={(e) => setTestSensitive(e.target.checked)}
            />
            {t(locale, 'sensitiveBadge')}
          </label>
          <button
            type="button"
            className="btn btn-sm"
            disabled={testing}
            onClick={handleTestRoute}
          >
            {t(locale, 'routeTesterBtn')}
          </button>
        </div>

        {testResult && (
          <div
            style={{
              padding: '10px 16px',
              borderTop: '1px solid var(--border-subtle)',
              background: 'var(--accent-soft)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 10,
              flexWrap: 'wrap',
              fontSize: 12.2,
            }}
          >
            <span style={{ fontWeight: 550 }}>
              {testResult.rule_name
                ? t(locale, 'routeTesterMatched', {
                    rule: testResult.rule_name,
                    target: targetLabel(testResult.primary_target),
                  })
                : t(locale, 'routeTesterDefault', {
                    target: targetLabel(testResult.primary_target),
                  })}
            </span>
            <span
              className={`pill ${
                testResult.primary_target !== 'local' && !testResult.keep_local_copy
                  ? 'pill-purple'
                  : 'pill-green'
              }`}
            >
              {testResult.primary_target !== 'local' && !testResult.keep_local_copy
                ? t(locale, 'directModeBadge')
                : t(locale, 'keepLocalCopyBadge')}
            </span>
          </div>
        )}
      </div>

      {/* Add / Edit Rule Modal */}
      {modalOpen && (
        <div className="sheet-backdrop" onClick={() => setModalOpen(false)}>
          <div className="sheet" onClick={(e) => e.stopPropagation()} role="dialog" aria-modal="true">
            <div className="sheet-header">
              <div className="sheet-title">
                {editingRule.id ? t(locale, 'editRuleTitle') : t(locale, 'newRuleTitle')}
              </div>
              <button type="button" className="btn btn-ghost btn-icon" onClick={() => setModalOpen(false)}>
                <CloseIcon size={16} />
              </button>
            </div>

            <div className="sheet-body">
              <div className="form-stack">
                <div className="field">
                  <label className="field-label">{t(locale, 'ruleNameLabel')}</label>
                  <input
                    className="input"
                    placeholder={t(locale, 'ruleNamePlaceholder')}
                    value={editingRule.name}
                    onChange={(e) => setEditingRule((p) => ({ ...p, name: e.target.value }))}
                  />
                </div>

                <div className="form-grid-2">
                  <div className="field">
                    <label className="field-label">{t(locale, 'ruleGlobLabel')}</label>
                    <input
                      className="input input-mono"
                      placeholder={t(locale, 'ruleGlobPlaceholder')}
                      value={editingRule.path_glob || ''}
                      onChange={(e) => setEditingRule((p) => ({ ...p, path_glob: e.target.value }))}
                    />
                  </div>
                  <div className="field">
                    <label className="field-label">{t(locale, 'ruleProjectLabel')}</label>
                    <input
                      className="input"
                      placeholder={t(locale, 'ruleProjectPlaceholder')}
                      value={editingRule.project || ''}
                      onChange={(e) => setEditingRule((p) => ({ ...p, project: e.target.value }))}
                    />
                  </div>
                </div>

                <div className="form-grid-2">
                  <div className="field">
                    <label className="field-label">{t(locale, 'ruleRetentionLabel')}</label>
                    <select
                      className="select"
                      value={editingRule.retention_class || ''}
                      onChange={(e) =>
                        setEditingRule((p) => ({ ...p, retention_class: e.target.value }))
                      }
                    >
                      <option value="">{t(locale, 'ruleAnyRetention')}</option>
                      <option value="ephemeral">{t(locale, 'retEphemeral')}</option>
                      <option value="working">{t(locale, 'retWorking')}</option>
                      <option value="milestone">{t(locale, 'retMilestone')}</option>
                      <option value="archive">{t(locale, 'retArchive')}</option>
                    </select>
                  </div>

                  <div className="field">
                    <label className="field-label">{t(locale, 'ruleTargetLabel')}</label>
                    <select
                      className="select"
                      value={editingRule.target}
                      onChange={(e) => {
                        const next = e.target.value;
                        setEditingRule((p) => ({
                          ...p,
                          target: next,
                          keep_local_copy: next === 'local' ? true : p.keep_local_copy,
                        }));
                      }}
                    >
                      <option value="local">{t(locale, 'primaryTargetLocal')}</option>
                      {connectors.map((c) => (
                        <option key={c.name} value={c.name}>
                          {c.name} ({c.type})
                        </option>
                      ))}
                    </select>
                  </div>
                </div>

                <div className="inset-group">
                  <div className="inset-row">
                    <div className="inset-row-label">
                      <div className="inset-row-title">{t(locale, 'ruleSensitiveOnly')}</div>
                    </div>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={Boolean(editingRule.sensitive_only)}
                      className={`apple-switch ${editingRule.sensitive_only ? 'checked' : ''}`}
                      onClick={() =>
                        setEditingRule((p) => ({ ...p, sensitive_only: !p.sensitive_only }))
                      }
                    >
                      <span className="apple-switch-knob" />
                    </button>
                  </div>

                  {editingRule.target !== 'local' && (
                    <div className="inset-row">
                      <div className="inset-row-label">
                        <div className="inset-row-title">{t(locale, 'ruleKeepLocalLabel')}</div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={editingRule.keep_local_copy}
                        className={`apple-switch ${editingRule.keep_local_copy ? 'checked' : ''}`}
                        onClick={() =>
                          setEditingRule((p) => ({ ...p, keep_local_copy: !p.keep_local_copy }))
                        }
                      >
                        <span className="apple-switch-knob" />
                      </button>
                    </div>
                  )}
                </div>

                {connectors.length > 1 && (
                  <div className="field">
                    <label className="field-label">{t(locale, 'ruleReplicateLabel')}</label>
                    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
                      {connectors
                        .filter((c) => c.name !== editingRule.target)
                        .map((c) => {
                          const checked = (editingRule.replicate_to || []).includes(c.name);
                          return (
                            <label
                              key={c.name}
                              className={`pill ${checked ? 'pill-accent' : ''}`}
                              style={{ cursor: 'pointer', padding: '5px 10px', gap: 6 }}
                            >
                              <input
                                type="checkbox"
                                checked={checked}
                                onChange={() => {
                                  const curr = editingRule.replicate_to || [];
                                  const next = checked
                                    ? curr.filter((x) => x !== c.name)
                                    : [...curr, c.name];
                                  setEditingRule((p) => ({ ...p, replicate_to: next }));
                                }}
                              />
                              {c.name}
                            </label>
                          );
                        })}
                    </div>
                  </div>
                )}
              </div>
            </div>

            <div className="sheet-footer">
              <div className="sheet-footer-right">
                <button type="button" className="btn" onClick={() => setModalOpen(false)}>
                  {t(locale, 'cancel')}
                </button>
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={saving || !editingRule.name.trim()}
                  onClick={handleSave}
                >
                  {t(locale, 'saveBtn')}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </section>
  );
}
