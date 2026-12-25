import { useEffect, useRef, useState } from 'react';
import { Bell, LogOut, Monitor, PanelRight, Search, Settings, X } from 'lucide-react';
import type { AuthUser, PageId } from '../../types';
import type { WorkspaceTask } from '../TaskCenter';
import { DesktopAppIcon } from './desktopApps';
import type { DesktopWinState } from './DesktopWindow';

interface DesktopTopBarProps {
  menuOpen: boolean;
  isDemo: boolean;
  widgetOpen: boolean;
  activeTaskCount: number;
  tasks: WorkspaceTask[];
  windows: DesktopWinState[];
  focusedWinId: PageId | null;
  authUser: AuthUser | null;
  avatarVer: number;
  avatarMissing: boolean;
  onAvatarError: () => void;
  onToggleMenu: () => void;
  onShowDesktop: () => void;
  onTaskClick: (id: PageId) => void;
  onTaskClose: (id: PageId) => void;
  onOpenTasks: () => void;
  onOpenSettings: () => void;
  onToggleWidget: () => void;
  onOpenSearch: () => void;
  onLogout: () => void;
}

function formatClock(d: Date): string {
  const h = String(d.getHours()).padStart(2, '0');
  const m = String(d.getMinutes()).padStart(2, '0');
  return `${h}:${m}`;
}

const TASK_STATUS_LABEL: Record<string, string> = {
  queued: '排队中',
  running: '执行中',
  success: '已完成',
  error: '失败',
  canceled: '已取消',
};

export function DesktopTopBar({
  menuOpen,
  isDemo,
  widgetOpen,
  activeTaskCount,
  tasks,
  windows,
  focusedWinId,
  authUser,
  avatarVer,
  avatarMissing,
  onAvatarError,
  onToggleMenu,
  onShowDesktop,
  onTaskClick,
  onTaskClose,
  onOpenTasks,
  onOpenSettings,
  onToggleWidget,
  onOpenSearch,
  onLogout,
}: DesktopTopBarProps) {
  const [clock, setClock] = useState(() => formatClock(new Date()));
  const [popoverOpen, setPopoverOpen] = useState(false);
  const bellRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const id = window.setInterval(() => setClock(formatClock(new Date())), 15000);
    return () => window.clearInterval(id);
  }, []);

  useEffect(() => {
    if (!popoverOpen) return;
    const onDocClick = (e: MouseEvent) => {
      if (bellRef.current && !bellRef.current.contains(e.target as Node)) {
        setPopoverOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setPopoverOpen(false);
    };
    window.addEventListener('click', onDocClick);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('click', onDocClick);
      window.removeEventListener('keydown', onKey);
    };
  }, [popoverOpen]);

  const recentTasks = tasks.slice(0, 6);

  return (
    <header className="hd-os-topbar">
      {/* Left: Main Menu + Show Desktop + Live Taskbar Tabs */}
      <div className="flex items-center gap-1.5 min-w-0 flex-1 pointer-events-auto">
        <div className="hd-os-pill shrink-0">
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              onToggleMenu();
            }}
            aria-label="主菜单"
            title="主菜单"
            className={`hd-os-tb-btn w-8 ${menuOpen ? 'is-active' : ''}`}
          >
            <svg width="14" height="14" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
              <rect x="2" y="2" width="4.8" height="4.8" rx="1.4" />
              <rect x="9.2" y="2" width="4.8" height="4.8" rx="1.4" />
              <rect x="2" y="9.2" width="4.8" height="4.8" rx="1.4" />
              <rect x="9.2" y="9.2" width="4.8" height="4.8" rx="1.4" />
            </svg>
          </button>
          <button
            type="button"
            onClick={onShowDesktop}
            aria-label="显示桌面"
            title="显示桌面"
            className="hd-os-tb-btn hidden sm:inline-flex"
          >
            <Monitor className="w-[14px] h-[14px]" strokeWidth={1.7} />
          </button>
        </div>

        {windows.length > 0 && (
          <div className="hd-os-pill min-w-0 max-w-full overflow-x-auto no-scrollbar">
            {windows.map((w) => {
              const active = focusedWinId === w.id && !w.minimized;
              return (
                <div
                  key={w.id}
                  className={`hd-os-tb-tab group ${active ? 'is-active' : ''} ${w.minimized ? 'is-min' : ''}`}
                >
                  <button
                    type="button"
                    onClick={() => onTaskClick(w.id)}
                    className="flex items-center gap-1.5 min-w-0 max-w-[116px] cursor-pointer"
                    title={w.title}
                  >
                    <span className="w-[15px] h-[15px] shrink-0">
                      <DesktopAppIcon id={w.id} />
                    </span>
                    <span className="text-[11.5px] font-medium truncate">{w.title}</span>
                  </button>
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      onTaskClose(w.id);
                    }}
                    aria-label={`关闭 ${w.title}`}
                    title={`关闭 ${w.title}`}
                    className="hd-os-tb-tab-x"
                  >
                    <X className="w-2.5 h-2.5" strokeWidth={2} />
                  </button>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* Right: Demo chip + Status / Account / Controls Pill */}
      <div className="flex items-center gap-1.5 shrink-0 pointer-events-auto">
        {isDemo && (
          <span className="hidden lg:inline-flex items-center h-[28px] px-2.5 rounded-[9px] text-[10.5px] font-medium text-amber-200 bg-amber-500/25 border border-amber-300/35 backdrop-blur-xl">
            演示模式
          </span>
        )}
        <div className="hd-os-pill relative">
          {!isDemo && (
            <div ref={bellRef} className="relative flex items-center">
              <button
                type="button"
                onClick={(e) => {
                  e.stopPropagation();
                  setPopoverOpen((v) => !v);
                }}
                aria-label="打开任务中心"
                aria-expanded={popoverOpen}
                title="任务与通知"
                className={`hd-os-tb-btn ${popoverOpen ? 'is-active' : ''}`}
              >
                <Bell className="w-[14px] h-[14px]" strokeWidth={1.7} />
                {activeTaskCount > 0 && <span className="hd-os-tb-badge" />}
              </button>
              {popoverOpen && (
                <div
                  role="region"
                  aria-label="最近任务"
                  onClick={(e) => e.stopPropagation()}
                  className="hd-os-popover"
                >
                  <div className="flex items-center justify-between px-3 py-2 border-b border-white/12">
                    <span className="text-[11.5px] font-semibold text-white">
                      任务与通知
                    </span>
                    {activeTaskCount > 0 && (
                      <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-sky-500/25 text-sky-200 font-mono-num">
                        {activeTaskCount} 进行中
                      </span>
                    )}
                  </div>
                  <div className="max-h-[260px] overflow-y-auto no-scrollbar divide-y divide-white/8">
                    {recentTasks.length === 0 ? (
                      <div className="py-6 text-center text-[11px] text-white/55">
                        暂无最近任务
                      </div>
                    ) : (
                      recentTasks.map((t) => {
                        const isRun = t.status === 'queued' || t.status === 'running';
                        return (
                          <div key={t.id} className="px-3 py-2.5 space-y-1.5">
                            <div className="flex items-center justify-between gap-2 text-[11px]">
                              <span className="text-white/92 truncate font-medium">
                                {t.title}
                              </span>
                              <span
                                className={`shrink-0 text-[10px] font-mono-num ${
                                  t.status === 'success'
                                    ? 'text-emerald-300'
                                    : t.status === 'error'
                                      ? 'text-rose-300'
                                      : isRun
                                        ? 'text-sky-300'
                                        : 'text-white/55'
                                }`}
                              >
                                {TASK_STATUS_LABEL[t.status] ?? t.status}
                              </span>
                            </div>
                            {isRun && (
                              <div className="h-[3px] rounded-full bg-white/14 overflow-hidden">
                                <div
                                  className="h-full rounded-full bg-gradient-to-r from-sky-400 to-blue-500 transition-[width] duration-300"
                                  style={{ width: `${Math.max(4, Math.min(100, t.progress || 10))}%` }}
                                />
                              </div>
                            )}
                          </div>
                        );
                      })
                    )}
                  </div>
                  <div className="px-2.5 py-2 border-t border-white/12">
                    <button
                      type="button"
                      onClick={() => {
                        setPopoverOpen(false);
                        onOpenTasks();
                      }}
                      className="w-full h-7 rounded-[7px] bg-white/12 hover:bg-white/20 text-[11px] font-medium text-white transition-colors cursor-pointer"
                    >
                      打开任务中心
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}

          {!isDemo && (
            <button
              type="button"
              onClick={onOpenSearch}
              aria-label="全局搜索"
              title="全局搜索与命令面板 (Ctrl+K)"
              className="hd-os-tb-btn"
            >
              <Search className="w-[14px] h-[14px]" strokeWidth={1.75} />
            </button>
          )}

          <button
            type="button"
            onClick={onToggleWidget}
            aria-label="切换系统状态挂件"
            title="系统状态挂件"
            className={`hd-os-tb-btn hidden md:inline-flex ${widgetOpen ? 'is-active' : ''}`}
          >
            <PanelRight className="w-[14px] h-[14px]" strokeWidth={1.7} />
          </button>

          <button
            type="button"
            onClick={onOpenSettings}
            aria-label="系统设置"
            title="控制面板"
            className="hd-os-tb-btn"
          >
            <Settings className="w-[14px] h-[14px]" strokeWidth={1.7} />
          </button>

          <span className="w-[0.5px] h-3.5 bg-white/20 mx-0.5 hidden sm:block" />

          <div className="hidden sm:flex items-center gap-1.5 pl-1 pr-0.5 text-[11px] font-medium text-white/90">
            <span className="w-[18px] h-[18px] rounded-full bg-white/18 text-[10px] font-semibold grid place-items-center overflow-hidden shrink-0">
              {!avatarMissing && authUser ? (
                <img
                  src={`/api/harbordesk/avatar?v=${avatarVer}`}
                  alt={authUser.username}
                  className="w-full h-full object-cover"
                  onError={onAvatarError}
                />
              ) : (
                (authUser?.username ?? 'A').slice(0, 1).toUpperCase()
              )}
            </span>
            <span className="max-w-[78px] truncate hidden md:inline">
              {authUser?.username ?? 'admin'}
            </span>
          </div>

          {!isDemo && (
            <button
              type="button"
              onClick={onLogout}
              aria-label="退出登录"
              title="退出登录"
              className="hd-os-tb-btn hover:!bg-red-500/25 hover:!text-red-200"
            >
              <LogOut className="w-[13.5px] h-[13.5px]" strokeWidth={1.7} />
            </button>
          )}

          <span className="w-[0.5px] h-3.5 bg-white/20 mx-0.5 hidden md:block" />
          <span className="hidden md:inline-block font-mono-num text-[11px] font-medium text-white/92 px-1.5">
            {clock}
          </span>
        </div>
      </div>
    </header>
  );
}
