import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from 'react';
import { ArrowUpCircle, Ban, BellRing,
  Check,
  HardDrive,
  LayoutGrid,
  LogOut,
  Monitor,
  Moon,
  Palette,
  PanelLeft,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Settings2,
  ShieldCheck,
  Sun,
  Trash2,
  X,
  Zap,
} from 'lucide-react';
import {
  WALLPAPER_PRESETS,
  type LayoutMode,
  type WallpaperId,
} from '../lib/desktopPrefs';
import { formatBytes } from '../lib/format';
import type {
  AuthUser,
  DemoAutomation,
  DemoMount,
  DemoRegistryAccount,
  DemoStack,
  HardwareInfo,
  LiveContainer,
  LiveWorkspace,
  SystemStatus,
  ThemeMode,
} from '../types';
import { HostOverviewStrip } from './HostOverviewStrip';
import { MetricsHistoryPanel } from './MetricsHistoryPanel';
import { buttonClass, fieldClass } from './ManagementUI';
import { BackupsPanel } from './MaintenancePanels';
import { Modal } from './Modal';
import { MountEditorModal } from './MountEditorModal';
import { ScheduleField } from './ScheduleField';
import { UsersPanel } from './UsersPanel';
import { InfraStatusCard } from './InfraStatusCard';
import { WorkspaceBackupsPanel } from './WorkspaceBackupsPanel';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { TabErrorBoundary } from './TabErrorBoundary';

const NotificationsPanel = lazy(() =>
  import('./NotificationsPanel').then((m) => ({ default: m.NotificationsPanel })),
);
const SystemUpdateView = lazy(() =>
  import('./SystemUpdateView').then((m) => ({ default: m.SystemUpdateView })),
);
const DataBackupPanel = lazy(() =>
  import('./DataBackupPanel').then((m) => ({ default: m.DataBackupPanel })),
);
const UpsPanel = lazy(() =>
  import('./UpsPanel').then((m) => ({ default: m.UpsPanel })),
);

type SettingsTab = 'general' | 'appearance' | 'resources' | 'system' | 'notifications' | 'ups' | 'updates';

interface SettingsViewProps {
  live?: boolean;
  currentUser?: AuthUser | null;
  containers?: LiveContainer[];
  workspace?: LiveWorkspace;
  hardware?: HardwareInfo | null;
  isAdmin?: boolean;
  status: SystemStatus | null;
  stacks: DemoStack[];
  mounts: DemoMount[];
  registries: DemoRegistryAccount[];
  automation: DemoAutomation;
  theme?: ThemeMode;
  wallpaper?: WallpaperId;
  layoutMode?: LayoutMode;
  initialTab?: string | null;
  onClearInitialTab?: () => void;
  onThemeChange?: (next: ThemeMode) => void;
  onWallpaperChange?: (next: WallpaperId) => void;
  onLayoutModeChange?: (next: LayoutMode) => void;
  onResetDesktopLayout?: () => void;
  onRefreshStatus: () => void;
  onPasswordChanged?: () => void | Promise<void>;
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
  onToast: (msg: string) => void;
}

const SCHEDULE_OPTIONS = [
  { value: 'off', label: '关闭' },
  { value: 'daily', label: '每天一次（24 小时间隔）' },
  { value: 'weekly', label: '每周一次（7 天间隔）' },
  { value: '0 3 * * *', label: '自定义：每天 03:00 (Cron)' },
];

function formatTempC(val?: number | null): string {
  if (val == null || !Number.isFinite(val)) return '—';
  return `${Math.round(val)} °C`;
}

function shortFanLabel(label: string): string {
  const l = label.trim().toLowerCase();
  if (l === 'cpu fan' || l === 'cpu_fan') return 'CPU';
  if (l === 'system fan' || l === 'sys fan' || l === 'sys_fan') return '系统';
  return label.trim();
}

function formatDiskCapacity(bytes?: number | null): string {
  if (bytes == null || !Number.isFinite(bytes) || bytes <= 0) return '—';
  const tb = bytes / 1e12;
  if (tb >= 1) return `${tb >= 10 ? tb.toFixed(0) : tb.toFixed(tb % 1 < 0.05 ? 0 : 1)} TB`;
  const gb = bytes / 1e9;
  if (gb >= 1) return `${gb >= 100 ? gb.toFixed(0) : gb.toFixed(1)} GB`;
  return `${Math.max(1, Math.round(bytes / 1e6))} MB`;
}

function serializeAutomation(a: DemoAutomation): string {
  return JSON.stringify({
    hostLabel: a.hostLabel ?? '',
    backupSchedule: a.backupSchedule ?? 'off',
    updateCheckSchedule: a.updateCheckSchedule ?? 'off',
    autoUpdateSchedule: a.autoUpdateSchedule ?? 'off',
    blacklist: a.blacklist ?? [],
  });
}

function StatusCell({label,children}:{label:string;children:ReactNode}) {
  return <div className="settings-status-cell"><div className="text-[11px] text-[var(--fg-3)]">{label}</div><div className="settings-status-value">{children}</div></div>;
}
function StatusDivider({children}:{children:ReactNode}) {
  return <div className="flex items-center gap-2 text-[11px] text-[var(--fg-3)]"><span>{children}</span><span className="flex-1 h-px bg-[var(--border)]" /></div>;
}

export function SettingsView({
  live = false,
  currentUser = null,
  containers = [],
  workspace,
  hardware = null,
  isAdmin = true,
  status,
  stacks,
  mounts,
  registries,
  automation,
  theme = 'system',
  wallpaper = 'silk',
  layoutMode = 'desktop',
  initialTab = null,
  onClearInitialTab,
  onThemeChange,
  onWallpaperChange,
  onLayoutModeChange,
  onResetDesktopLayout,
  onRefreshStatus,
  onPasswordChanged,
  onAction,
  onToast,
}: SettingsViewProps) {
  const [tab, setTab] = useState<SettingsTab>('general');
  const [mountModal, setMountModal] = useState<DemoMount | null>(null);
  const [notificationsDirty, setNotificationsDirty] = useState(false);
  const [upsDirty, setUpsDirty] = useState(false);

  const handleSelectTab = (next: SettingsTab) => {
    if (next === tab) return;
    if (tab === 'notifications' && notificationsDirty) {
      if (!window.confirm('「通知与告警」有未保存修改，确定离开并放弃？')) return;
      setNotificationsDirty(false);
    }
    if (tab === 'ups' && upsDirty) {
      if (!window.confirm('「电源与 UPS」有未保存修改，确定离开并放弃？')) return;
      setUpsDirty(false);
    }
    setTab(next);
  };

  useEffect(() => {
    if (!initialTab) return;
    if (
      initialTab === 'general' ||
      initialTab === 'appearance' ||
      (initialTab === 'resources' && isAdmin) ||
      (initialTab === 'system' && live) ||
      (initialTab === 'notifications' && isAdmin) ||
      (initialTab === 'ups' && isAdmin) ||
      (initialTab === 'updates' && isAdmin)
    ) {
      setTab(initialTab);
    }
    onClearInitialTab?.();
  }, [initialTab, isAdmin, live, onClearInitialTab]);

  // Automation draft
  const [autoDraft, setAutoDraft] = useState<DemoAutomation>(automation);
  const [pickerOpen, setPickerOpen] = useState(false);

  // Registry login modal
  const [loginOpen, setLoginOpen] = useState(false);
  const [regPlatform, setRegPlatform] = useState<
    'Docker Hub' | 'GitHub (GHCR)' | 'Gitea' | '自定义 OCI'
  >('Docker Hub');
  const [regServer, setRegServer] = useState('docker.io');
  const [regUser, setRegUser] = useState('');
  const [regPass, setRegPass] = useState('');

  function selectRegPlatform(
    p: 'Docker Hub' | 'GitHub (GHCR)' | 'Gitea' | '自定义 OCI',
  ) {
    setRegPlatform(p);
    if (p === 'Docker Hub') setRegServer('docker.io');
    else if (p === 'GitHub (GHCR)') setRegServer('ghcr.io');
    else if (p === 'Gitea') setRegServer('git.home.example.com');
    else setRegServer('');
  }

  const savedAutomation = useRef(automation);
  const [savingAutomation, setSavingAutomation] = useState(false);
  const automationDirty = serializeAutomation(autoDraft) !== serializeAutomation(automation);
  useEffect(() => {
    if (!automationDirty) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [automationDirty]);
  useEffect(() => {
    const prevSaved = savedAutomation.current;
    savedAutomation.current = automation;
    const prevKey = serializeAutomation(prevSaved);
    const nextKey = serializeAutomation(automation);
    if (prevKey === nextKey) return;
    setAutoDraft((draft) =>
      serializeAutomation(draft) === prevKey ? automation : draft,
    );
  }, [automation]);
  async function saveAutomation(scope: 'images' | 'backup' = 'images') {
    if (savingAutomation) return;
    const patch =
      scope === 'backup'
        ? { backupSchedule: autoDraft.backupSchedule }
        : {
            updateCheckSchedule: autoDraft.updateCheckSchedule,
            autoUpdateSchedule: autoDraft.autoUpdateSchedule,
            blacklist: autoDraft.blacklist,
          };
    const next = { ...savedAutomation.current, ...patch };
    setSavingAutomation(true);
    try {
      await onAction('settings.automation', next);
      savedAutomation.current = next;
    } catch {
      /* onAction surfaces the failure; do not mark the draft as saved. */
    } finally {
      setSavingAutomation(false);
    }
  }

  const tabs: readonly (readonly [SettingsTab, string, typeof Settings2])[] = [
    ['general', '常规与状态', Settings2],
    ['appearance', '外观与桌面', Palette],
    ['resources', '存储与容器', HardDrive],
    ...(live
      ? ([['system', isAdmin ? '账户与备份' : '我的账户', ShieldCheck]] as const)
      : []),
    ...(isAdmin
      ? ([['notifications', '通知与告警', BellRing]] as const)
      : []),
    ...(isAdmin
      ? ([['ups', '电源与 UPS', Zap]] as const)
      : []),
    ...(isAdmin
      ? ([['updates', '系统更新', ArrowUpCircle]] as const)
      : []),
  ];

  const visibleTabs = tabs.filter(
    ([id]) => isAdmin || id === 'general' || id === 'appearance' || id === 'system',
  );

  const sidebarItems = visibleTabs.map(([id, label, Icon]) => ({
    id,
    label,
    icon: Icon,
  }));

  return (
    <WindowSidebarLayout
      items={sidebarItems}
      activeId={tab}
      onSelect={handleSelectTab}
      ariaLabel="系统设置导航"
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5">
          <h1 className="hd-page-title">
            {sidebarItems.find((i) => i.id === tab)?.label ?? '系统设置'}
          </h1>
        </div>
        <div className="flex items-center gap-2">
        {tab === 'general' && <button
          type="button"
          onClick={onRefreshStatus}
          className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
        >
          <RefreshCw className="w-3.5 h-3.5" /> 刷新状态
        </button>}
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto [scrollbar-gutter:stable] p-6">
        <div className="w-full space-y-5">
          {/* Tab 1: General & Status */}
          {tab === 'general' && (
            <>
              <section className="settings-runtime rounded-[14px] hd-card p-5 flex flex-col gap-4">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-sm font-semibold">运行状态</span>
                  <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full bg-[var(--success-soft)] text-[var(--success)] text-[11px] font-medium">
                    <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)]" />
                    {status?.demo
                      ? '演示工作台'
                      : status
                        ? '在线'
                        : '正在连接…'}
                  </span>
                </div>

                {isAdmin && workspace?.info?.error && (
                  <div
                    role="alert"
                    className="rounded-xl border border-[var(--warning)]/35 bg-[var(--warning-soft)] p-3.5 text-xs text-[var(--warning)] whitespace-pre-wrap break-words"
                  >
                    <p className="font-semibold">
                      {workspace.info.connected
                        ? '部分数据采集异常'
                        : 'Docker 数据读取失败'}
                    </p>
                    <p className="mt-1">{workspace.info.error}</p>
                    <p className="mt-1.5 opacity-80">
                      可在 Docker CLI 中执行 docker info、docker ps -a；原生部署请确认 systemd 服务用户可访问 Docker socket，且 PATH 包含 Docker CLI。
                    </p>
                  </div>
                )}

                {isAdmin ? (
                  <>
                    <div className="settings-status-hosts">
                      <StatusCell label="主机"><span title={workspace?.info?.name || status?.hostname}>{workspace?.info?.name || status?.hostname || '—'}</span></StatusCell>
                      <StatusCell label="系统"><span title={workspace?.info?.os}>{workspace?.info?.os || (status ? status.os + ' / ' + status.arch : '—')}</span></StatusCell>
                      <StatusCell label="HarborDesk 版本">{status?.version ? `v${status.version}` : '—'}</StatusCell>
                      <StatusCell label="Docker"><span className="inline-flex items-center gap-1.5"><span className={'w-1.5 h-1.5 rounded-full shrink-0 '+(workspace?.info?.connected ? 'bg-[var(--success)]' : 'bg-[var(--fg-3)]')} /><span>{workspace?.info?.connected ? '已连接' : '未连接'}{workspace?.info?.version ? ' · ' + workspace.info.version : ''}</span></span></StatusCell>
                      <StatusCell label="容器 / 运行中">{workspace?.info?.connected ? containers.length + ' / ' + containers.filter(c=>c.state==='running').length : '—'}</StatusCell>
                      <StatusCell label="应用栈 / 运行 / 部分运行">{workspace?.info?.connected ? stacks.length + ' / ' + stacks.filter(s=>s.status==='running').length + ' / ' + stacks.filter(s=>s.status==='partial').length : '—'}</StatusCell>
                    </div>
                    <StatusDivider>硬件与散热</StatusDivider>
                    <div className="settings-status-hardware">
                      <StatusCell label="CPU">
                        <div className="settings-status-inline">
                          <span className="settings-status-primary" title={hardware?.cpuModel}>{hardware?.cpuModel || '—'}</span>
                          <div className="settings-status-metrics">
                            <span>核心 <b>{hardware?.cpuCores ? hardware.cpuCores + ' 核' : '—'} / {hardware?.cpuThreads ? hardware.cpuThreads + ' 线程' : workspace?.info?.cpus ? workspace.info.cpus + ' 线程' : '—'}</b></span>
                            <span>占用 <b>{workspace?.info?.cpu == null ? '—' : workspace.info.cpu.toFixed(1) + '%'}</b></span>
                            <span>温度 <b>{formatTempC(hardware?.cpuTempC)}</b></span>
                          </div>
                        </div>
                      </StatusCell>
                      <StatusCell label="内存">
                        <div className="settings-status-inline">
                          <span className="settings-status-primary">{workspace?.info?.usedMemory == null ? '—' : formatBytes(workspace.info.usedMemory)} / {workspace?.info?.totalMemory ? formatBytes(workspace.info.totalMemory) : '—'}</span>
                          <div className="settings-status-metrics"><span>占用 <b>{workspace?.info?.usedMemory != null && workspace.info.totalMemory > 0 ? Math.round(100 * workspace.info.usedMemory / workspace.info.totalMemory) + '%' : '—'}</b></span></div>
                        </div>
                      </StatusCell>
                      <StatusCell label="风扇转速">
                        {hardware?.fans?.length ? (
                          <div className="settings-status-fans">
                            {hardware.fans.map((f, i) => (
                              <span key={i} className="settings-status-fan-row">
                                <span className="settings-status-fan-label">{shortFanLabel(f.label)}</span>{' '}
                                <b className="settings-status-fan-rpm">{f.rpm}</b>{' '}
                                <span className="settings-status-fan-unit">RPM</span>
                              </span>
                            ))}
                          </div>
                        ) : '—'}
                      </StatusCell>
                    </div>
                    <div className="settings-status-disks">
                      {hardware?.disks?.length ? hardware.disks.map(d => (
                        <StatusCell key={d.device} label={'硬盘 · ' + d.device + (d.kind ? ' (' + d.kind + ')' : '')}>
                          <div className="settings-status-inline">
                            <span className="settings-status-primary" title={d.model}>{d.model || '—'}</span>
                            <div className="settings-status-metrics">
                              <span>容量 <b>{formatDiskCapacity(d.sizeBytes)}</b></span>
                              <span>温度 <b>{formatTempC(d.tempC)}</b></span>
                            </div>
                          </div>
                        </StatusCell>
                      )) : (
                        <StatusCell label="硬盘">
                          <div className="settings-status-inline">
                            <span className="settings-status-primary">—</span>
                            <div className="settings-status-metrics">
                              <span>容量 <b>—</b></span>
                              <span>温度 <b>—</b></span>
                            </div>
                          </div>
                        </StatusCell>
                      )}
                    </div>
                  </>
                ) : (
                  <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3">
                    <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 min-w-0">
                      <div className="text-[11px] text-[var(--fg-3)]">
                        系统平台
                      </div>
                      <div className="text-xs font-normal text-[var(--fg)] font-mono-num mt-0.5 truncate">
                        {status ? `${status.os} / ${status.arch}` : '—'}
                      </div>
                    </div>
                    <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 min-w-0">
                      <div className="text-[11px] text-[var(--fg-3)]">
                        HarborDesk 版本
                      </div>
                      <div className="text-xs font-normal text-[var(--fg)] font-mono-num mt-0.5 truncate">
                        {status?.version ? `v${status.version}` : '—'}
                      </div>
                    </div>
                    <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 min-w-0">
                      <div className="text-[11px] text-[var(--fg-3)]">
                        管理入口
                      </div>
                      <div className="text-xs font-normal text-[var(--fg)] font-mono-num mt-0.5 truncate">
                        {status
                          ? `${status.webHost || '127.0.0.1'}:${status.webPort || '80'}`
                          : '—'}
                      </div>
                    </div>
                    <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 min-w-0">
                      <div className="text-[11px] text-[var(--fg-3)]">
                        媒体转码
                      </div>
                      <div className="text-xs font-normal text-[var(--fg)] mt-0.5 truncate">
                        {status
                          ? status.ffmpeg
                            ? 'FFmpeg 已就绪'
                            : '未安装 FFmpeg'
                          : '—'}
                      </div>
                    </div>
                  </div>
                )}
              </section>

              {isAdmin && <HostOverviewStrip />}

              {isAdmin && <MetricsHistoryPanel />}

              <section className="rounded-[14px] hd-card p-5 space-y-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-sm font-semibold">路径与配置库</span>
                </div>
                <div className="grid grid-cols-1 md:grid-cols-3 gap-3">
                  <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 min-w-0">
                    <div className="text-[11px] text-[var(--fg-3)]">数据目录</div>
                    <div
                      className="text-xs font-normal text-[var(--fg-2)] font-mono-num mt-0.5 truncate"
                      title={status?.dataDir}
                    >
                      {status?.dataDir || '—'}
                    </div>
                  </div>
                  <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 min-w-0">
                    <div className="text-[11px] text-[var(--fg-3)]">配置库</div>
                    <div
                      className="text-xs font-normal text-[var(--fg-2)] font-mono-num mt-0.5 truncate"
                      title={status?.database || 'harbordesk.db'}
                    >
                      {status?.database || 'harbordesk.db'}
                    </div>
                  </div>
                  <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 min-w-0">
                    <div className="text-[11px] text-[var(--fg-3)]">
                      应用栈目录
                    </div>
                    <div
                      className="text-xs font-normal text-[var(--fg-2)] font-mono-num mt-0.5 truncate"
                      title={status?.stacksDir}
                    >
                      {status?.stacksDir || '—'}
                    </div>
                  </div>
                </div>
              </section>
            </>
          )}

          {/* Tab 2: Appearance & Desktop */}
          {tab === 'appearance' && (
            <div className="space-y-5">
              <div className="grid grid-cols-1 xl:grid-cols-2 gap-5 items-stretch">
              <section className="rounded-[14px] hd-card p-5 flex flex-col justify-between gap-4">
                <h2 className="text-sm font-semibold m-0">界面布局</h2>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  {(
                    [
                      ['desktop', '桌面多窗口', LayoutGrid],
                      ['sidebar', '经典侧栏', PanelLeft],
                    ] as const
                  ).map(([mode, label, Icon]) => {
                    const active = layoutMode === mode;
                    return (
                      <button
                        key={mode}
                        type="button"
                        aria-pressed={active}
                        onClick={() => onLayoutModeChange?.(mode)}
                        className={`flex items-center gap-3 p-3.5 min-h-[66px] rounded-xl border text-left cursor-pointer transition-all ${
                          active
                            ? 'border-[var(--selected-border)] bg-[var(--accent-soft)]'
                            : 'border-[var(--border)] bg-[var(--surface-2)]/45 hover:bg-[var(--hover)]'
                        }`}
                      >
                        <div
                          className={`w-9 h-9 rounded-lg grid place-items-center shrink-0 ${
                            active
                              ? 'bg-[var(--accent)] text-white'
                              : 'bg-[var(--surface-solid)] text-[var(--fg-2)] border border-[var(--border)]'
                          }`}
                        >
                          <Icon className="w-4 h-4" />
                        </div>
                        <div className="min-w-0 flex-1 text-xs font-semibold text-[var(--fg)] flex items-center gap-1.5">
                          {label}
                          {active && <Check className="w-3.5 h-3.5 text-[var(--accent)]" />}
                        </div>
                      </button>
                    );
                  })}
                </div>
              </section>

              <section className="rounded-[14px] hd-card p-5 flex flex-col justify-between gap-4">
                <h2 className="text-sm font-semibold m-0">主题模式</h2>
                <div className="grid grid-cols-3 gap-3">
                  {(
                    [
                      ['light', '浅色', Sun],
                      ['dark', '深色', Moon],
                      ['system', '跟随系统', Monitor],
                    ] as const
                  ).map(([mode, label, Icon]) => {
                    const active = theme === mode;
                    return (
                      <button
                        key={mode}
                        type="button"
                        aria-pressed={active}
                        onClick={() => onThemeChange?.(mode)}
                        className={`flex items-center justify-center gap-2 min-h-[66px] h-full rounded-xl border text-xs font-medium cursor-pointer transition-all ${
                          active
                            ? 'border-[var(--selected-border)] bg-[var(--accent-soft)] text-[var(--accent)] font-semibold'
                            : 'border-[var(--border)] bg-[var(--surface-2)]/55 text-[var(--fg-2)] hover:bg-[var(--hover)]'
                        }`}
                      >
                        <Icon className="w-4 h-4" />
                        {label}
                      </button>
                    );
                  })}
                </div>
              </section>
              </div>

              <section className={`rounded-[14px] hd-card p-5 flex flex-col gap-4 ${layoutMode === 'sidebar' ? 'opacity-65' : ''}`}>
                <h2 className="text-sm font-semibold m-0">
                  桌面壁纸
                  {layoutMode === 'sidebar' && (
                    <span className="ml-2 text-[11px] font-normal text-[var(--fg-3)]">
                      （仅桌面多窗口模式下生效）
                    </span>
                  )}
                </h2>
                <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3">
                  {WALLPAPER_PRESETS.map((wp) => {
                    const active = wallpaper === wp.id;
                    return (
                      <button
                        key={wp.id}
                        type="button"
                        aria-pressed={active}
                        onClick={() => onWallpaperChange?.(wp.id)}
                        className={`flex items-center xl:flex-col xl:items-stretch gap-3 p-2.5 rounded-xl border text-left cursor-pointer transition-all ${
                          active
                            ? 'border-[var(--selected-border)] bg-[var(--accent-soft)]'
                            : 'border-[var(--border)] bg-[var(--surface-2)]/45 hover:bg-[var(--hover)]'
                        }`}
                      >
                        <div
                          className="settings-wallpaper-preview w-16 h-11 xl:w-full xl:h-24 rounded-lg border border-white/15 shrink-0 bg-cover bg-center"
                          style={
                            wp.image
                              ? { backgroundImage: `url(${wp.image})` }
                              : { background: wp.swatch }
                          }
                        />
                        <div className="min-w-0 flex-1">
                          <div className="text-xs font-semibold text-[var(--fg)] flex items-center gap-1.5">
                            {wp.name}
                            {active && <Check className="w-3.5 h-3.5 text-[var(--accent)]" />}
                          </div>
                        </div>
                      </button>
                    );
                  })}
                </div>
              </section>

              <section className="rounded-[14px] hd-card p-5 flex flex-wrap items-center justify-between gap-3">
                <h2 className="text-sm font-semibold m-0">重置桌面布局</h2>
                <button
                  type="button"
                  onClick={() => {
                    onResetDesktopLayout?.();
                    onToast('已重置桌面图标与布局');
                  }}
                  className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
                >
                  <RotateCcw className="w-3.5 h-3.5" /> 重置桌面布局
                </button>
              </section>
            </div>
          )}

          {/* Storage connections and image maintenance */}
          {tab === 'resources' && <div className="space-y-5">
            <div className="grid grid-cols-1 xl:grid-cols-2 gap-5 items-stretch">
              <section className="rounded-[14px] hd-card overflow-hidden flex flex-col">
                <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
                  <h2 className="text-sm font-semibold m-0">存储挂载卷</h2>
                  <button
                    type="button"
                    onClick={() =>
                      setMountModal({
                        id: '',
                        name: '',
                        type: 'local',
                        path: '/mnt/',
                        access: 'rw',
                        note: '',
                      })
                    }
                    className="inline-flex items-center gap-1 h-8 px-3 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer transition-colors"
                  >
                    <Plus className="w-3.5 h-3.5" /> 添加挂载卷
                  </button>
                </div>
                <div className="p-4 flex flex-col gap-2.5 flex-1">
                  {mounts.map((m) => (
                    <div
                      key={m.id}
                      className="flex items-center justify-between gap-3 px-4 py-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35"
                    >
                      <div className="flex items-center gap-3 min-w-0 flex-1">
                        <HardDrive className="w-4 h-4 text-[var(--accent)] shrink-0" />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5 min-w-0">
                            <span className="text-sm font-semibold truncate">
                              {m.name}
                            </span>
                            <span className="px-1.5 py-0.5 rounded font-mono-num text-[10px] bg-[var(--surface)] border border-[var(--border)] shrink-0">
                              {m.type === 'local'
                                ? 'LOCAL'
                                : m.type === 'pan115'
                                  ? '115'
                                  : 'SMB'}
                            </span>
                            <span className="px-1.5 py-0.5 rounded font-mono-num text-[10px] bg-[var(--accent-soft)] text-[var(--accent)] shrink-0">
                              {m.access.toUpperCase()}
                            </span>
                          </div>
                          <div className="text-xs font-mono-num text-[var(--fg-2)] mt-0.5 truncate">
                            {m.path} {m.note ? `· ${m.note}` : ''}
                          </div>
                        </div>
                      </div>
                      <div className="flex items-center gap-1.5 shrink-0">
                        <button
                          type="button"
                          onClick={() => setMountModal(m)}
                          className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
                        >
                          编辑
                        </button>
                        <button
                          type="button"
                          disabled={mounts.length <= 1}
                          aria-label={`删除挂载卷 ${m.name}`}
                          onClick={() =>
                            void onAction('mount.delete', { id: m.id }).catch(
                              () => {},
                            )
                          }
                          className="w-8 h-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface)] shadow-[var(--shadow-sm)] grid place-items-center text-[var(--fg-2)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)] disabled:opacity-40 cursor-pointer transition-all"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
                {live && (
                  <section className="mt-auto border-t border-[var(--border)] bg-[var(--surface-2)]/40 px-5 py-3.5 flex flex-wrap items-center justify-between gap-3">
                    <div className="min-w-0">
                      <h2 className="text-sm font-semibold m-0">文件搜索索引</h2>
                      <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                        重建全部挂载卷的文件名检索索引
                      </p>
                    </div>
                    <button
                      type="button"
                      onClick={() =>
                        void onAction('search.reindex').catch(() => {})
                      }
                      className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
                    >
                      <RefreshCw className="w-3.5 h-3.5" /> 重建文件索引
                    </button>
                  </section>
                )}
              </section>

              <section className="rounded-[14px] hd-card overflow-hidden flex flex-col">
                <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
                  <h2 className="text-sm font-semibold m-0">镜像仓库账号</h2>
                  <button
                    type="button"
                    onClick={() => {
                      selectRegPlatform('Docker Hub');
                      setRegUser('');
                      setRegPass('');
                      setLoginOpen(true);
                    }}
                    className={`inline-flex items-center gap-1 h-8 ${buttonClass}`}
                  >
                    <Plus className="w-3.5 h-3.5" /> 登录仓库
                  </button>
                </div>
                <div className="p-4 flex flex-col gap-2.5 flex-1">
                  {registries.length === 0 ? (
                    <p className="text-xs text-[var(--fg-3)] m-0 py-6 text-center">
                      尚未登录任何镜像仓库
                    </p>
                  ) : (
                    registries.map((acc) => (
                      <div
                        key={acc.server}
                        className="flex items-center justify-between gap-3 px-4 py-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35"
                      >
                        <div className="min-w-0 flex-1">
                          <div className="text-xs font-semibold font-mono-num truncate">
                            {acc.server}
                          </div>
                          <div className="text-[11px] text-[var(--fg-3)] mt-0.5 truncate">
                            {acc.platform} · {acc.username}
                          </div>
                        </div>
                        <div className="flex items-center gap-1.5 shrink-0">
                          <button
                            type="button"
                            onClick={() =>
                              live
                                ? void onAction('registry.test', {
                                    server: acc.server,
                                  }).catch(() => {})
                                : onToast('演示：连接测试通过')
                            }
                            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
                          >
                            <Check className="w-3.5 h-3.5" /> 测试
                          </button>
                          <button
                            type="button"
                            onClick={() =>
                              void onAction('registry.logout', {
                                server: acc.server,
                              }).catch(() => {})
                            }
                            className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs font-medium shadow-[var(--shadow-sm)] cursor-pointer transition-all active:scale-[0.98]"
                          >
                            <LogOut className="w-3.5 h-3.5" /> 退出
                          </button>
                        </div>
                      </div>
                    ))
                  )}
                </div>
              </section>
            </div>
            <section className="rounded-[14px] hd-card overflow-hidden flex flex-col">
                <div className="px-5 py-3.5 border-b border-[var(--border)]">
                  <h2 className="text-sm font-semibold m-0">容器镜像维护</h2>
                </div>
                <div className="grid grid-cols-1 lg:grid-cols-2 gap-4 p-5">
                  {[
                    { key: 'updateCheckSchedule' as const, title: '定时镜像检查' },
                    { key: 'autoUpdateSchedule' as const, title: '自动更新镜像' },
                  ].map((plan) => (
                    <div
                      key={plan.key}
                      className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-4 flex flex-col gap-3"
                    >
                      <div className="min-w-0">
                        <div className="text-xs font-semibold text-[var(--fg)]">
                          {plan.title}
                        </div>
                        {workspace?.settings && (
                          <p className="text-[11px] text-[var(--fg-3)] mt-0.5 m-0 font-mono-num">
                            上次执行：
                            {workspace.settings[
                              plan.key === 'updateCheckSchedule'
                                  ? 'lastScheduledUpdateCheck'
                                  : 'lastScheduledAutoUpdate'
                            ] || '尚未执行'}
                          </p>
                        )}
                      </div>
                      {live ? (
                        <ScheduleField
                          value={autoDraft[plan.key]}
                          onChange={(value) =>
                            setAutoDraft({ ...autoDraft, [plan.key]: value })
                          }
                        />
                      ) : (
                        <select
                          value={autoDraft[plan.key]}
                          onChange={(e) =>
                            setAutoDraft({
                              ...autoDraft,
                              [plan.key]: e.target.value,
                            })
                          }
                          className={`${fieldClass} h-9`}
                        >
                          {SCHEDULE_OPTIONS.map((o) => (
                            <option key={o.value} value={o.value}>
                              {o.label}
                            </option>
                          ))}
                        </select>
                      )}
                    </div>
                  ))}
                </div>
                <div className="px-5 py-4 border-t border-[var(--border)] flex flex-col gap-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <h2 className="text-sm font-semibold m-0">自动更新排除项</h2>
                      <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                        自动更新镜像时跳过以下容器
                      </p>
                    </div>
                    <button
                      type="button"
                      onClick={() => setPickerOpen(true)}
                      className={`inline-flex items-center gap-1 h-8 ${buttonClass}`}
                    >
                      <Plus className="w-3.5 h-3.5" /> 添加
                    </button>
                  </div>

                  {autoDraft.blacklist.length === 0 ? (
                    <p className="text-xs text-[var(--fg-3)] m-0">暂无排除项</p>
                  ) : (
                    <div className="flex flex-wrap gap-2">
                      {autoDraft.blacklist.map((item) => (
                        <span
                          key={item}
                          className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs border border-[var(--border)] bg-[var(--surface-2)] font-mono-num"
                        >
                          <Ban className="w-3 h-3 text-[var(--warning)]" />
                          {item}
                          <button
                            type="button"
                            onClick={() =>
                              setAutoDraft({
                                ...autoDraft,
                                blacklist: autoDraft.blacklist.filter(
                                  (x) => x !== item,
                                ),
                              })
                            }
                            aria-label={`移除 ${item}`}
                            className="hover:text-[var(--danger)] cursor-pointer"
                          >
                            <X className="w-3 h-3" />
                          </button>
                        </span>
                      ))}
                    </div>
                  )}
                </div>
                <div className="flex items-center justify-between gap-3 px-5 py-3 border-t border-[var(--border)] bg-[var(--surface-2)]/50">
                  <span className="text-[11px] text-[var(--fg-3)]">
                    保存后立即生效
                  </span>
                  <button
                    type="button"
                    disabled={savingAutomation}
                    onClick={() => void saveAutomation()}
                    className="inline-flex items-center gap-1 h-8 px-3 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors"
                  >
                    <Save className="w-3.5 h-3.5" /> {savingAutomation ? '保存中…' : '保存策略'}
                  </button>
                </div>
              </section>
          </div>}

          {/* Tab 3: Users & Backups */}
          {tab === 'system' && live && (
            <div className="space-y-5">
              {isAdmin && <InfraStatusCard onSelectTab={handleSelectTab} />}
              <UsersPanel currentUser={currentUser} onPasswordChanged={onPasswordChanged} />
              {isAdmin && (
                <>
                  <WorkspaceBackupsPanel />
                  <TabErrorBoundary label="用户数据备份">
                    <Suspense fallback={<div className="rounded-[14px] hd-card p-5 text-xs text-[var(--fg-3)]">正在加载用户数据备份模块…</div>}>
                      <DataBackupPanel onToast={onToast} />
                    </Suspense>
                  </TabErrorBoundary>
                  <section className="rounded-[14px] hd-card p-5 space-y-4">
                    <h2 className="text-sm font-semibold">应用栈配置定时备份</h2>
                    <div className="flex flex-wrap items-end justify-between gap-4">
                      <div className="flex flex-col gap-1.5 min-w-0"><span className="text-xs text-[var(--fg-2)]">备份计划</span>
                        <ScheduleField value={autoDraft.backupSchedule} onChange={value => setAutoDraft({...autoDraft,backupSchedule:value})} />
                      </div>
                      <button type="button" disabled={savingAutomation} className={buttonClass} onClick={() => void saveAutomation('backup')}>{savingAutomation ? '保存中…' : '保存计划'}</button>
                    </div>
                    <p className="text-[11px] text-[var(--fg-3)]">上次执行：{workspace?.settings?.lastScheduledBackup || '尚未执行'}</p>
                  </section>
                  <BackupsPanel
                    backups={workspace?.backups ?? []}
                    onAction={onAction}
                  />
                </>
              )}
            </div>
          )}

          {/* Tab 4: Alert Notifications */}
          {tab === 'notifications' && isAdmin && (
            <TabErrorBoundary label="通知与告警">
              <Suspense fallback={<div className="rounded-[14px] hd-card p-5 text-xs text-[var(--fg-3)]">正在加载通知设置…</div>}>
                <NotificationsPanel onToast={onToast} onDirtyChange={setNotificationsDirty} />
              </Suspense>
            </TabErrorBoundary>
          )}

          {/* Tab 5: UPS Power Protection */}
          {tab === 'ups' && isAdmin && (
            <TabErrorBoundary label="电源与 UPS">
              <Suspense fallback={<div className="rounded-[14px] hd-card p-5 text-xs text-[var(--fg-3)]">正在加载 UPS 断电保护…</div>}>
                <UpsPanel onToast={onToast} onDirtyChange={setUpsDirty} />
              </Suspense>
            </TabErrorBoundary>
          )}

          {/* Tab 6: NixOS Updates, Rollback, GC & Power */}
          {tab === 'updates' && isAdmin && (
            <TabErrorBoundary label="系统更新">
              <Suspense fallback={<div className="rounded-[14px] hd-card p-5 text-xs text-[var(--fg-3)]">正在加载系统更新…</div>}>
                <SystemUpdateView onToast={onToast} />
              </Suspense>
            </TabErrorBoundary>
          )}
        </div>
      </div>

      {/* Mount Edit / Create Modal */}
      {mountModal && live && (
        <MountEditorModal
          mount={mountModal}
          onClose={() => setMountModal(null)}
          onSave={(payload) => onAction('mount.save', payload)}
        />
      )}
      {mountModal && !live && (
        <Modal
          title={
            mountModal.id ? `编辑挂载卷 · ${mountModal.name}` : '添加挂载卷'
          }
          subtitle="支持本地目录、115 网盘（302 直链）与纯 Go SMB2/SMB3 共享。"
          onClose={() => setMountModal(null)}
          footer={
            <>
              <button
                type="button"
                onClick={() => setMountModal(null)}
                className={`h-8 ${buttonClass}`}
              >
                取消
              </button>
              <button
                type="button"
                onClick={() => {
                  void onAction('mount.save', {
                    id: mountModal.id,
                    name: mountModal.name,
                    type: mountModal.type,
                    path: mountModal.path,
                    access: mountModal.access,
                    note: mountModal.note,
                  })
                    .then(() => setMountModal(null))
                    .catch(() => {});
                }}
                className="h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer"
              >
                保存挂载
              </button>
            </>
          }
        >
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 text-xs">
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">显示名称</span>
              <input
                value={mountModal.name}
                onChange={(e) =>
                  setMountModal({ ...mountModal, name: e.target.value })
                }
                placeholder="例如 家庭相册"
                className={`${fieldClass} h-9`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">存储后端</span>
              <select
                value={mountModal.type}
                onChange={(e) =>
                  setMountModal({
                    ...mountModal,
                    type: e.target.value as DemoMount['type'],
                    access:
                      e.target.value === 'pan115' ? '302' : mountModal.access,
                  })
                }
                className={`${fieldClass} h-9`}
              >
                <option value="local">本地目录</option>
                <option value="pan115">115 网盘（302 直链）</option>
                <option value="smb">SMB 网络共享</option>
              </select>
            </label>
            <label className="flex flex-col gap-1.5 sm:col-span-2">
              <span className="font-medium text-[var(--fg-2)]">
                {mountModal.type === 'local'
                  ? '宿主机路径'
                  : mountModal.type === 'pan115'
                    ? '根目录 CID'
                    : 'SMB 共享地址'}
              </span>
              <input
                value={mountModal.path}
                onChange={(e) =>
                  setMountModal({ ...mountModal, path: e.target.value })
                }
                placeholder={
                  mountModal.type === 'local'
                    ? '/mnt/media'
                    : mountModal.type === 'pan115'
                      ? 'cid:0'
                      : 'smb://192.168.1.20/share'
                }
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">访问模式</span>
              <select
                value={mountModal.access}
                onChange={(e) =>
                  setMountModal({
                    ...mountModal,
                    access: e.target.value as DemoMount['access'],
                  })
                }
                className={`${fieldClass} h-9`}
              >
                <option value="rw">读写 (RW)</option>
                <option value="ro">只读 (RO)</option>
                <option value="302">302 直链</option>
              </select>
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">
                备注（可选）
              </span>
              <input
                value={mountModal.note}
                onChange={(e) =>
                  setMountModal({ ...mountModal, note: e.target.value })
                }
                className={`${fieldClass} h-9`}
              />
            </label>
          </div>
        </Modal>
      )}

      {/* Blacklist Container Picker Modal */}
      {pickerOpen && (
        <Modal
          title="选择要排除自动更新的容器"
          subtitle="勾选后需点击「保存策略」生效。"
          onClose={() => setPickerOpen(false)}
          footer={
            <button
              type="button"
              onClick={() => setPickerOpen(false)}
              className="h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer"
            >
              完成
            </button>
          }
        >
          <div className="space-y-2 text-xs">
            {(live
              ? containers
                  .filter((c) => c.stack)
                  .map((c) => ({
                    name: 'container:' + c.name,
                    label: c.name,
                    desc: c.image,
                    port: 0,
                  }))
              : stacks.map((s) => ({ ...s, label: s.name + '_app' }))
            ).map((s) => {
              const checked = autoDraft.blacklist.includes(s.name);
              return (
                <label
                  key={s.name}
                  className="flex items-center justify-between gap-3 rounded-xl border border-[var(--border)] px-3.5 py-2.5 hover:bg-[var(--hover)]/60 cursor-pointer"
                >
                  <span className="flex items-center gap-2.5">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={(e) =>
                        setAutoDraft({
                          ...autoDraft,
                          blacklist: e.target.checked
                            ? [...new Set([...autoDraft.blacklist, s.name])]
                            : autoDraft.blacklist.filter((x) => x !== s.name),
                        })
                      }
                    />
                    <span>
                      <strong className="block font-mono-num">{s.label}</strong>
                      <span className="text-[var(--fg-2)]">{s.desc}</span>
                    </span>
                  </span>
                  <span className="text-[var(--fg-2)] font-mono-num">
                    :{s.port}
                  </span>
                </label>
              );
            })}
          </div>
        </Modal>
      )}

      {/* Registry Login Modal */}
      {loginOpen && (
        <Modal
          title="登录镜像仓库"
          subtitle="支持 Docker Hub、GHCR、自建 Gitea 与自定义 OCI 仓库。"
          onClose={() => setLoginOpen(false)}
          footer={
            <>
              <button
                type="button"
                onClick={() => setLoginOpen(false)}
                className={`h-8 ${buttonClass}`}
              >
                取消
              </button>
              <button
                type="button"
                disabled={!regServer.trim() || !regUser.trim() || !regPass}
                onClick={() => {
                  void onAction('registry.login', {
                    platform: regPlatform,
                    server: regServer.trim(),
                    username: regUser.trim(),
                    password: regPass,
                  })
                    .then(() => {
                      setLoginOpen(false);
                      setRegPass('');
                    })
                    .catch(() => {});
                }}
                className="h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
              >
                保存并登录
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">仓库平台</span>
                <select
                  value={regPlatform}
                  onChange={(e) =>
                    selectRegPlatform(
                      e.target.value as
                        | 'Docker Hub'
                        | 'GitHub (GHCR)'
                        | 'Gitea'
                        | '自定义 OCI',
                    )
                  }
                  className={`${fieldClass} h-9`}
                >
                  <option value="Docker Hub">Docker Hub</option>
                  <option value="GitHub (GHCR)">GitHub (GHCR)</option>
                  <option value="Gitea">Gitea</option>
                  <option value="自定义 OCI">自定义 OCI</option>
                </select>
              </label>
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">仓库地址</span>
                <input
                  value={regServer}
                  readOnly={
                    regPlatform === 'Docker Hub' ||
                    regPlatform === 'GitHub (GHCR)'
                  }
                  onChange={(e) => setRegServer(e.target.value)}
                  className={`${fieldClass} h-9 font-mono-num read-only:bg-[var(--surface-2)]`}
                />
              </label>
            </div>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">用户名</span>
              <input
                value={regUser}
                onChange={(e) => setRegUser(e.target.value)}
                className={`${fieldClass} h-9`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">
                访问令牌 / 密码
              </span>
              <input
                type="password"
                value={regPass}
                onChange={(e) => setRegPass(e.target.value)}
                className={`${fieldClass} h-9`}
              />
            </label>
          </div>
        </Modal>
      )}
    </WindowSidebarLayout>
  );
}
