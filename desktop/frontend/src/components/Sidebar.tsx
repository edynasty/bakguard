import type { ReactNode } from 'react';
import { handleTitlebarDoubleClick } from '../api';
import appIconDark from '../assets/appicon-dark.png';
import appIconLight from '../assets/appicon.png';
import { t } from '../i18n';
import type { ConnectorTestResponse, ConnectorView, Locale, NavTab, ThemeMode } from '../types';
import {
  ArrowsExchangeIcon,
  ClockLayersIcon,
  ConnectorBrandIcon,
  HardDriveIcon,
  MoonIcon,
  OverviewIcon,
  PlugIcon,
  PlusIcon,
  SettingsIcon,
  SparkleIcon,
  SunIcon,
} from './Icons';

interface Props {
  locale: Locale;
  onLocaleChange: (loc: Locale) => void;
  theme: ThemeMode;
  resolvedTheme: 'light' | 'dark';
  onThemeChange: (th: ThemeMode) => void;
  activeTab: NavTab;
  onSelectTab: (tab: NavTab) => void;
  vaultPath: string;
  version?: string;
  agentReadyCount: number;
  agentTotalCount: number;
  snapshotCount: number;
  connectors: ConnectorView[];
  testResults: Record<string, ConnectorTestResponse>;
  onOpenConnector: (name: string) => void;
  onAddConnector: () => void;
}

export function Sidebar({
  locale,
  onLocaleChange,
  theme: _theme,
  resolvedTheme,
  onThemeChange,
  activeTab,
  onSelectTab,
  vaultPath,
  version,
  agentReadyCount,
  agentTotalCount,
  snapshotCount,
  connectors,
  testResults,
  onOpenConnector,
  onAddConnector,
}: Props) {
  const navItems: { id: NavTab; label: string; icon: ReactNode; badge?: string | number }[] = [
    { id: 'overview', label: t(locale, 'navOverview'), icon: <OverviewIcon size={15} /> },
    {
      id: 'locations',
      label: t(locale, 'navLocations'),
      icon: <PlugIcon size={15} />,
      badge: connectors.length + 1,
    },
    {
      id: 'agents',
      label: t(locale, 'navAgents'),
      icon: <SparkleIcon size={15} />,
      badge: agentTotalCount > 0 ? `${agentReadyCount}/${agentTotalCount}` : undefined,
    },
    { id: 'migrate', label: t(locale, 'navMigrate'), icon: <ArrowsExchangeIcon size={15} /> },
    {
      id: 'records',
      label: t(locale, 'navRecords'),
      icon: <ClockLayersIcon size={15} />,
      badge: snapshotCount > 0 ? snapshotCount : undefined,
    },
  ];

  const getDotState = (c: ConnectorView): 'ok' | 'warn' | 'err' | 'muted' => {
    const tr = testResults[c.name];
    if (tr) return tr.ok ? 'ok' : 'err';
    if (c.auth?.supported) {
      if (c.auth.valid) return 'ok';
      if (c.auth.expired || !c.auth.authenticated) return 'warn';
    }
    return c.auto_sync ? 'ok' : 'muted';
  };

  return (
    <aside className="sidebar">
      <div className="sidebar-traffic-clearance drag-region" onDoubleClick={handleTitlebarDoubleClick} />

      <div className="sidebar-brand drag-region" onDoubleClick={handleTitlebarDoubleClick}>
        <div className="brand-mark">
          <img
            src={resolvedTheme === 'dark' ? appIconDark : appIconLight}
            alt="BakGuard"
            className="brand-mark-img"
            draggable={false}
          />
        </div>
        <div>
          <div className="brand-title">{t(locale, 'appName')}</div>
          <div className="brand-sub">{t(locale, 'appSubtitle')}</div>
        </div>
      </div>

      <nav className="sidebar-nav" aria-label="Main">
        {navItems.map((item) => (
          <button
            key={item.id}
            type="button"
            className={`nav-item ${activeTab === item.id ? 'active' : ''}`}
            onClick={() => onSelectTab(item.id)}
          >
            {item.icon}
            <span>{item.label}</span>
            {item.badge !== undefined && <span className="nav-badge">{item.badge}</span>}
          </button>
        ))}
      </nav>

      <div className="sidebar-section">
        <div className="sidebar-section-header">
          <span>{t(locale, 'sidebarConnectorsTitle')}</span>
          <button
            type="button"
            className="sidebar-icon-btn"
            title={t(locale, 'sidebarAddConnector')}
            aria-label={t(locale, 'sidebarAddConnector')}
            onClick={onAddConnector}
          >
            <PlusIcon size={13} />
          </button>
        </div>

        <div className="sidebar-connectors-list">
          <button
            type="button"
            className="sidebar-conn-row"
            onClick={() => onSelectTab('locations')}
            title={vaultPath}
          >
            <span className="status-dot ok" />
            <HardDriveIcon size={14} style={{ color: 'var(--accent)', flexShrink: 0 }} />
            <span className="sidebar-conn-name">{t(locale, 'sidebarLocalLocation')}</span>
            <span className="sidebar-conn-type">{locale === 'zh-CN' ? '本机' : 'LOCAL'}</span>
          </button>

          {connectors.length === 0 ? (
            <div className="sidebar-empty">{t(locale, 'sidebarNoConnectors')}</div>
          ) : (
            connectors.map((c) => (
              <button
                key={c.name}
                type="button"
                className="sidebar-conn-row"
                onClick={() => onOpenConnector(c.name)}
                title={c.target}
              >
                <span className={`status-dot ${getDotState(c)}`} />
                <ConnectorBrandIcon type={c.type} size={14} />
                <span className="sidebar-conn-name">{c.name}</span>
                <span className="sidebar-conn-type">{c.type}</span>
              </button>
            ))
          )}
        </div>
      </div>

      <div className="sidebar-footer">
        <button
          type="button"
          className={`nav-item ${activeTab === 'settings' ? 'active' : ''}`}
          onClick={() => onSelectTab('settings')}
        >
          <SettingsIcon size={15} />
          <span>{t(locale, 'navSettings')}</span>
          {version && <span className="sidebar-version-pill">v{version.replace(/^v/, '')}</span>}
        </button>

        <div className="sidebar-controls">
          <div className="segmented" role="group" aria-label={t(locale, 'language')}>
            <button
              type="button"
              className={`seg-btn ${locale === 'zh-CN' ? 'active' : ''}`}
              onClick={() => onLocaleChange('zh-CN')}
            >
              中文
            </button>
            <button
              type="button"
              className={`seg-btn ${locale === 'en' ? 'active' : ''}`}
              onClick={() => onLocaleChange('en')}
            >
              EN
            </button>
          </div>

          <div className="segmented" role="group" aria-label={t(locale, 'appearance')}>
            <button
              type="button"
              className={`seg-btn ${resolvedTheme === 'light' ? 'active' : ''}`}
              title={t(locale, 'themeLight')}
              aria-label={t(locale, 'themeLight')}
              onClick={() => onThemeChange('light')}
            >
              <SunIcon size={13} />
            </button>
            <button
              type="button"
              className={`seg-btn ${resolvedTheme === 'dark' ? 'active' : ''}`}
              title={t(locale, 'themeDark')}
              aria-label={t(locale, 'themeDark')}
              onClick={() => onThemeChange('dark')}
            >
              <MoonIcon size={13} />
            </button>
          </div>
        </div>
      </div>
    </aside>
  );
}
