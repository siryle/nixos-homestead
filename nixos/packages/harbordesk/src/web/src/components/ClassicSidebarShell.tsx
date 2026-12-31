import { useEffect, useRef, useState, type ReactNode } from 'react';
import {
  Activity,
  Archive,
  Bell,
  Box,
  FolderInput,
  FolderOpen,
  HardDrive,
  Usb,
  ListChecks,
  LogOut,
  Menu,
  Network,
  ScrollText,
  Search,
  Server,
  Settings,
  Terminal,
  X,
  XCircle,
  Zap,
} from 'lucide-react';
import { request } from '../api';
import { avatarUrl } from '../lib/avatar';
import type {
  AuthUser,
  DemoSnapshot,
  PageId,
  SystemStatus,
} from '../types';
import { formatBytes } from '../lib/format';
import { BrandLogo } from './BrandLogo';
import { useDialogFocus } from './Modal';
import { PowerMenuButton } from './PowerMenuButton';
import {
  formatTaskBytes,
  formatTaskSpeed,
  isTaskActive,
  isTransferTask,
  type WorkspaceTask,
} from '../lib/taskUtils';
import type { StoragePoolEntry } from './desktop/SystemWidget';

interface ClassicSidebarShellProps {
  activePage: PageId;
  isAdmin: boolean;
  isDemo: boolean;
  status: SystemStatus | null;
  snapshot: DemoSnapshot | null;
  storagePools: StoragePoolEntry[];
  activeTaskCount: number;
  tasks?: WorkspaceTask[];
  authUser: AuthUser | null;
  avatarVer: number;
  avatarMissing: boolean;
  onAvatarError: () => void;
  onNavigate: (page: PageId) => void;
  onInspectTask?: (taskId: string) => void;
  onOpenSearch: () => void;
  onLogout: () => void;
  onToast?: (msg: string) => void;
  children: ReactNode;
}

interface SidebarNavItem {
  id: PageId;
  label: string;
  icon: typeof FolderOpen;
  adminOnly?: boolean;
  hideInDemo?: boolean;
}

const CORE_NAV_ITEMS: readonly SidebarNavItem[] = [
  { id: 'files', label: '文件空间', icon: FolderOpen },
  { id: 'stacks', label: '容器与栈', icon: Box, adminOnly: true },
  { id: 'smb', label: '文件共享', icon: Server, adminOnly: true },
  { id: 'scripts', label: '用户脚本', icon: ScrollText, adminOnly: true },
];

const SYSTEM_NAV_ITEMS: readonly SidebarNavItem[] = [
  {id:'resources',label:'资源监控',icon:Activity,adminOnly:true},
  { id: 'disks', label: '磁盘管理', icon: HardDrive, adminOnly: true },
  { id: 'usbcopy', label: 'USB 拷贝', icon: Usb, adminOnly: true, hideInDemo: true },
  { id: 'backup', label: '数据备份', icon: Archive, adminOnly: true, hideInDemo: true },
  { id: 'ups', label: 'UPS 保护', icon: Zap, adminOnly: true },
  { id: 'network', label: '网络管理', icon: Network, adminOnly: true },
  { id: 'terminal', label: '本地终端', icon: Terminal, adminOnly: true },
  { id: 'logs', label: '运行日志', icon: ScrollText, adminOnly: true },
  { id: 'tasks', label: '任务中心', icon: ListChecks, hideInDemo: true },
  { id: 'settings', label: '控制面板', icon: Settings },
];

const PAGE_LABELS: Record<PageId, string> = {
  files: '文件空间',
  recent: '文件空间',
  starred: '文件空间',
  shares: '文件空间',
  trash: '文件空间',
  stacks: '容器与栈',
  smb: '文件共享',
  scripts: '用户脚本',
  resources:'资源监控',
  disks: '磁盘管理',
  usbcopy: 'USB 拷贝',
  backup: '数据备份',
  ups: 'UPS 保护',
  network: '网络管理',
  terminal: '本地终端',
  logs: '运行日志',
  tasks: '任务中心',
  settings: '控制面板',
};

function MobileNavDrawer({
  onClose,
  children,
}: {
  onClose: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLElement>(null);
  useDialogFocus(ref, onClose);
  return (
    <div className="fixed inset-0 z-50 md:hidden flex" onClick={onClose}>
      <div className="absolute inset-0 bg-black/40 backdrop-blur-[2px]" />
      <aside
        ref={ref}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label="主导航"
        onClick={(e) => e.stopPropagation()}
        className="relative w-[240px] max-w-[82vw] h-full hd-sidebar z-10 rounded-r-[18px] outline-none"
      >
        {children}
      </aside>
    </div>
  );
}

export function ClassicSidebarShell({
  activePage,
  isAdmin,
  isDemo,
  status,
  snapshot,
  storagePools,
  activeTaskCount,
  tasks = [],
  authUser,
  avatarVer,
  avatarMissing,
  onAvatarError,
  onNavigate,
  onInspectTask,
  onOpenSearch,
  onLogout,
  onToast,
  children,
}: ClassicSidebarShellProps) {
  const activeTransfers = tasks.filter(
    (t) => isTaskActive(t.status) && isTransferTask(t),
  );
  const [drawerOpen, setDrawerOpen] = useState(false);

  useEffect(() => {
    if (!drawerOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setDrawerOpen(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [drawerOpen]);

  const normalizedActive: PageId =
    activePage === 'recent' ||
    activePage === 'starred' ||
    activePage === 'shares' ||
    activePage === 'trash'
      ? 'files'
      : activePage;

  const filterVisible = (items: readonly SidebarNavItem[]) =>
    items.filter((item) => {
      if (item.adminOnly && !isAdmin) return false;
      if (item.hideInDemo && isDemo) return false;
      return true;
    });

  const coreItems = filterVisible(CORE_NAV_ITEMS);
  const sysItems = filterVisible(SYSTEM_NAV_ITEMS);

  const navigate = (page: PageId) => {
    setDrawerOpen(false);
    onNavigate(page);
  };

  const dockerHealthy = Boolean(snapshot?.workspace?.info?.connected ?? isDemo);
  const runningContainers =
    snapshot?.containers?.filter((c) => c.state === 'running').length ?? 0;

  const navBtn = (active: boolean) =>
    `w-full flex items-center justify-between gap-2 px-3 py-2 rounded-[10px] text-[13px] font-medium transition-colors duration-150 cursor-pointer ${
      active
        ? 'hd-nav-active'
        : 'text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)]'
    }`;

  const avatarSrc =
    authUser && !isDemo && !avatarMissing
      ? avatarUrl(avatarVer)
      : null;

  const sidebarContent = (
    <div className="flex flex-col h-full p-3 gap-3 select-none">
      {/* Brand */}
      <div className="flex items-center justify-between gap-2 px-1 pt-0.5 shrink-0">
        <div className="flex items-center gap-2.5 min-w-0">
          <BrandLogo className="w-8 h-8 rounded-[10px] shrink-0" />
          <div className="min-w-0">
            <div className="text-[13.5px] font-bold leading-tight tracking-tight truncate text-[var(--fg)]">
              HarborDesk
            </div>
            <div className="text-[10.5px] text-[var(--fg-3)] leading-tight font-mono-num truncate">
              {status?.version ? `v${status.version}` : '工作台'}
              {isDemo ? ' · 演示' : ''}
            </div>
          </div>
        </div>
        <button
          type="button"
          onClick={() => setDrawerOpen(false)}
          aria-label="关闭菜单"
          className="md:hidden w-7 h-7 grid place-items-center rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
        >
          <X className="w-4 h-4" />
        </button>
      </div>

      {/* Command Palette Trigger */}
      {!isDemo && (
        <button
          type="button"
          onClick={() => {
            setDrawerOpen(false);
            onOpenSearch();
          }}
          className="w-full h-8 px-2.5 rounded-[9px] border border-[var(--border)] bg-[var(--surface-2)]/65 hover:bg-[var(--hover)] text-[var(--fg-3)] flex items-center justify-between gap-2 text-xs cursor-pointer transition-colors shrink-0"
        >
          <span className="flex items-center gap-1.5 min-w-0">
            <Search className="w-3.5 h-3.5 shrink-0" />
            <span className="truncate">搜索 / 命令</span>
          </span>
          <kbd className="text-[10px] px-1.5 py-0.5 rounded bg-[var(--surface-solid)] border border-[var(--border)] font-mono-num shrink-0">
            Ctrl K
          </kbd>
        </button>
      )}

      {/* Navigation Groups */}
      <nav
        aria-label="经典侧栏导航"
        className="flex-1 min-h-0 overflow-y-auto no-scrollbar space-y-4 pr-0.5"
      >
        <div className="space-y-0.5">
          <div className="px-3 pb-1 text-[10.5px] font-semibold tracking-wider text-[var(--fg-3)]">
            核心功能
          </div>
          {coreItems.map((item) => {
            const Icon = item.icon;
            const active = normalizedActive === item.id;
            return (
              <button
                key={item.id}
                type="button"
                aria-current={active ? 'page' : undefined}
                onClick={() => navigate(item.id)}
                className={navBtn(active)}
              >
                <span className="flex items-center gap-2.5 min-w-0">
                  <Icon className="w-4 h-4 shrink-0" />
                  <span className="truncate">{item.label}</span>
                </span>
              </button>
            );
          })}
        </div>

        <div className="space-y-0.5">
          <div className="px-3 pb-1 text-[10.5px] font-semibold tracking-wider text-[var(--fg-3)]">
            系统管理
          </div>
          {sysItems.map((item) => {
            const Icon = item.icon;
            const active = normalizedActive === item.id;
            return (
              <button
                key={item.id}
                type="button"
                aria-current={active ? 'page' : undefined}
                onClick={() => navigate(item.id)}
                className={navBtn(active)}
              >
                <span className="flex items-center gap-2.5 min-w-0">
                  <Icon className="w-4 h-4 shrink-0" />
                  <span className="truncate">{item.label}</span>
                </span>
                {item.id === 'tasks' && activeTaskCount > 0 && (
                  <span className="min-w-[18px] h-[18px] px-1 rounded-full bg-[var(--accent-btn)] text-white text-[10px] font-semibold grid place-items-center font-mono-num">
                    {activeTaskCount}
                  </span>
                )}
              </button>
            );
          })}
        </div>
      </nav>

      {/* Compact System Status Summary */}
      <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 p-2.5 space-y-2 shrink-0">
        {isAdmin && (
          <div className="flex items-center justify-between text-[11px]">
            <span className="flex items-center gap-1.5 text-[var(--fg-2)]">
              <span
                className={`w-1.5 h-1.5 rounded-full ${
                  dockerHealthy ? 'bg-[var(--success)]' : 'bg-[var(--fg-3)]'
                }`}
              />
              Docker
            </span>
            <span className="font-mono-num text-[var(--fg-3)]">
              {dockerHealthy ? `${runningContainers} 运行` : '未就绪'}
            </span>
          </div>
        )}
        {storagePools.slice(0, 2).map((pool) => (
          <div key={pool.id} className="space-y-1" title={pool.tooltip}>
            <div className="flex items-center justify-between text-[10.5px] gap-2">
              <span className="truncate text-[var(--fg-2)]">{pool.label}</span>
              <span className="font-mono-num text-[var(--fg-3)] shrink-0">
                {formatBytes(pool.used)} / {formatBytes(pool.total)}
              </span>
            </div>
            <div className="h-1.5 rounded-full bg-[var(--border)] overflow-hidden">
              <div
                className="h-full rounded-full bg-[var(--accent)] transition-all duration-300"
                style={{ width: `${pool.pct}%` }}
              />
            </div>
          </div>
        ))}
        {storagePools.length === 0 && !isAdmin && (
          <div className="text-[11px] text-[var(--fg-3)]">暂无存储池数据</div>
        )}
      </div>

      {/* User & Logout Row (no theme toggle, no switch-to-desktop shortcut) */}
      <div className="flex items-center justify-between gap-2 pt-2 border-t border-[var(--border)] shrink-0">
        <div className="flex items-center gap-2 min-w-0">
          {avatarSrc ? (
            <img
              src={avatarSrc}
              alt=""
              onError={onAvatarError}
              className="w-7 h-7 rounded-full object-cover border border-[var(--border)] shrink-0"
            />
          ) : (
            <div className="w-7 h-7 rounded-full bg-[var(--accent-soft)] text-[var(--accent)] text-xs font-semibold grid place-items-center shrink-0">
              {(authUser?.username || 'H').slice(0, 1).toUpperCase()}
            </div>
          )}
          <div className="min-w-0">
            <div className="text-xs font-semibold truncate text-[var(--fg)]">
              {authUser?.username || '访客'}
            </div>
            <div className="text-[10px] text-[var(--fg-3)] truncate">
              {isDemo ? '演示模式' : isAdmin ? '管理员' : '普通用户'}
            </div>
          </div>
        </div>
        {isAdmin && !isDemo && <PowerMenuButton className="w-7 h-7 grid place-items-center rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--danger)] cursor-pointer shrink-0" />}
        {!isDemo && (
          <button
            type="button"
            onClick={onLogout}
            title="退出登录"
            aria-label="退出登录"
            className="w-7 h-7 grid place-items-center rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--danger)] cursor-pointer transition-colors shrink-0"
          >
            <LogOut className="w-3.5 h-3.5" />
          </button>
        )}
      </div>
    </div>
  );

  return (
    <div className="hd-classic-shell hd-classic-bg h-full w-full flex flex-col md:flex-row md:p-3 md:gap-3 overflow-hidden">
      {/* Desktop Left Sidebar */}
      <aside className="relative z-10 hidden md:block w-[212px] shrink-0 hd-sidebar md:rounded-[16px] overflow-hidden">
        {sidebarContent}
      </aside>

      {/* Mobile Drawer */}
      {drawerOpen && (
        <MobileNavDrawer onClose={() => setDrawerOpen(false)}>
          {sidebarContent}
        </MobileNavDrawer>
      )}

      {/* Main Content Area */}
      <div className="flex-1 min-w-0 min-h-0 flex flex-col md:rounded-[16px] border-0 md:border md:border-[var(--border)] bg-[var(--surface-solid)] shadow-[var(--shadow-sm)] overflow-hidden">
        {/* Mobile Header */}
        <header className="flex md:hidden items-center justify-between gap-2 px-3 py-2 border-b border-[var(--border)] bg-[var(--sidebar)] shrink-0">
          <div className="flex items-center gap-2 min-w-0">
            <button
              type="button"
              onClick={() => setDrawerOpen(true)}
              aria-label="打开菜单"
              className="w-8 h-8 grid place-items-center rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer shrink-0"
            >
              <Menu className="w-4 h-4" />
            </button>
            <span className="text-sm font-semibold truncate text-[var(--fg)]">
              {PAGE_LABELS[activePage] ?? 'HarborDesk'}
            </span>
          </div>
          <div className="flex items-center gap-1 shrink-0">
            {!isDemo && (
              <button
                type="button"
                onClick={onOpenSearch}
                aria-label="搜索"
                className="w-8 h-8 grid place-items-center rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
              >
                <Search className="w-4 h-4" />
              </button>
            )}
            {!isDemo && (
              <button
                type="button"
                onClick={() => navigate('tasks')}
                aria-label="任务中心"
                className="relative w-8 h-8 grid place-items-center rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
              >
                <Bell className="w-4 h-4" />
                {activeTaskCount > 0 && (
                  <span className="absolute top-1 right-1 w-2 h-2 rounded-full bg-[var(--accent)]" />
                )}
              </button>
            )}
          </div>
        </header>

        {!isDemo && activeTransfers.length > 0 && (
          <div
            role="region"
            aria-label="后台传输进度"
            className="flex items-center gap-3 px-4 py-1.5 border-b border-[var(--border)] bg-[var(--accent-soft)]/55 text-xs shrink-0"
          >
            <FolderInput className="w-3.5 h-3.5 text-[var(--accent)] shrink-0 animate-pulse" />
            <button
              type="button"
              onClick={() => {
                const target = activeTransfers[0];
                if (onInspectTask) onInspectTask(target.id);
                else navigate('tasks');
              }}
              className="font-medium text-[var(--fg)] hover:text-[var(--accent)] truncate max-w-[200px] cursor-pointer text-left"
              title="查看传输详情"
            >
              {activeTransfers.length > 1
                ? `${activeTransfers.length} 项传输进行中`
                : activeTransfers[0].title}
            </button>
            <div
              role="progressbar"
              aria-label="后台传输总进度"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={
                activeTransfers[0].progress > 0
                  ? Math.round(activeTransfers[0].progress)
                  : undefined
              }
              className="flex-1 min-w-[80px] max-w-[240px] h-1.5 rounded-full bg-[var(--surface)]/80 border border-[var(--border)] overflow-hidden"
            >
              <div
                className={`h-full rounded-full bg-gradient-to-r from-blue-600 to-sky-400 transition-[width] duration-300 ${
                  activeTransfers[0].progress > 0 ? '' : 'hd-progress-indeterminate'
                }`}
                style={
                  activeTransfers[0].progress > 0
                    ? { width: `${Math.min(100, Math.round(activeTransfers[0].progress))}%` }
                    : undefined
                }
              />
            </div>
            <span className="font-mono-num text-[11px] font-semibold text-[var(--accent)] shrink-0">
              {activeTransfers[0].progress > 0
                ? `${Math.min(100, Math.round(activeTransfers[0].progress))}%`
                : '处理中'}
            </span>
            {formatTaskBytes(activeTransfers[0]) && (
              <span className="hidden sm:inline font-mono-num text-[11px] text-[var(--fg-2)] shrink-0">
                {formatTaskBytes(activeTransfers[0])}
              </span>
            )}
            {formatTaskSpeed(activeTransfers[0]) && (
              <span className="hidden md:inline font-mono-num text-[11px] text-[var(--fg-2)] shrink-0">
                {formatTaskSpeed(activeTransfers[0])}
              </span>
            )}
            {activeTransfers.length === 1 && activeTransfers[0].canCancel && (
              <button
                type="button"
                aria-label="终止传输"
                title="终止传输"
                onClick={() => {
                  void request(
                    `/api/harbordesk/tasks/${encodeURIComponent(activeTransfers[0].id)}/cancel`,
                    { method: 'POST', body: '{}' },
                  ).catch((e) =>
                    onToast?.(
                      `终止传输失败：${e instanceof Error ? e.message : String(e)}`,
                    ),
                  );
                }}
                className="ml-auto text-[var(--fg-2)] hover:text-[var(--danger)] cursor-pointer shrink-0"
              >
                <XCircle className="w-3.5 h-3.5" />
              </button>
            )}
          </div>
        )}

        <main className="flex-1 min-w-0 min-h-0 flex flex-col overflow-hidden">
          {children}
        </main>
      </div>
    </div>
  );
}
