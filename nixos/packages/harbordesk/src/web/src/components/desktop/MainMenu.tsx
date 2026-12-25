import { useMemo, useState } from 'react';
import { LogOut, Moon, Search, Settings, Sun } from 'lucide-react';
import type { AuthUser, PageId, ThemeMode } from '../../types';
import { DesktopAppIcon, visibleAppsFor } from './desktopApps';

interface MainMenuProps {
  open: boolean;
  isAdmin: boolean;
  isDemo: boolean;
  authUser: AuthUser | null;
  theme: ThemeMode;
  isDark: boolean;
  avatarVer: number;
  avatarMissing: boolean;
  onAvatarError: () => void;
  onOpenApp: (id: PageId) => void;
  onIconContextMenu: (id: PageId, x: number, y: number) => void;
  onToggleTheme: () => void;
  onLogout: () => void;
  onClose: () => void;
}

export function MainMenu({
  open,
  isAdmin,
  isDemo,
  authUser,
  isDark,
  avatarVer,
  avatarMissing,
  onAvatarError,
  onOpenApp,
  onIconContextMenu,
  onToggleTheme,
  onLogout,
  onClose,
}: MainMenuProps) {
  const [query, setQuery] = useState('');

  const filtered = useMemo(() => {
    const list = visibleAppsFor(isAdmin, isDemo);
    const q = query.trim().toLowerCase();
    if (!q) return list;
    return list.filter(
      (a) =>
        a.name.toLowerCase().includes(q) ||
        a.keywords.toLowerCase().includes(q) ||
        a.id.toLowerCase().includes(q),
    );
  }, [isAdmin, isDemo, query]);

  if (!open) return null;

  const core = filtered.filter((a) => a.group === 'core');
  const sys = filtered.filter((a) => a.group === 'sys');

  const launch = (id: PageId) => {
    setQuery('');
    onClose();
    onOpenApp(id);
  };

  return (
    <div
      role="region"
      aria-label="主菜单"
      onClick={(e) => e.stopPropagation()}
      className="hd-os-menu"
    >
      <div className="flex items-center gap-2 h-8 px-2.5 rounded-[9px] bg-white/10 border border-white/15">
        <Search className="w-3.5 h-3.5 text-white/60 shrink-0" />
        <input
          type="text"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="搜索应用、容器或设置…"
          autoFocus
          className="w-full bg-transparent text-[12px] text-white placeholder:text-white/50 outline-none"
        />
      </div>

      <div className="max-h-[340px] overflow-y-auto no-scrollbar space-y-3 py-0.5">
        {core.length > 0 && (
          <div>
            <div className="px-1.5 mb-1 text-[10px] font-medium tracking-wide text-white/50">
              核心应用
            </div>
            <div className="grid grid-cols-4 gap-1">
              {core.map((app) => (
                <button
                  key={app.id}
                  type="button"
                  onClick={() => launch(app.id)}
                  onContextMenu={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    onIconContextMenu(app.id, e.clientX, e.clientY);
                  }}
                  className="flex flex-col items-center gap-1.5 py-2 px-1 rounded-[10px] hover:bg-white/12 active:scale-95 transition-all cursor-pointer"
                >
                  <div className="w-8 h-8 drop-shadow-[0_4px_10px_rgba(0,0,0,0.3)]">
                    <DesktopAppIcon id={app.id} />
                  </div>
                  <span className="text-[11px] text-white/92 truncate max-w-full">
                    {app.name}
                  </span>
                </button>
              ))}
            </div>
          </div>
        )}

        {sys.length > 0 && (
          <div>
            <div className="px-1.5 mb-1 text-[10px] font-medium tracking-wide text-white/50">
              主机与系统
            </div>
            <div className="grid grid-cols-4 gap-1">
              {sys.map((app) => (
                <button
                  key={app.id}
                  type="button"
                  onClick={() => launch(app.id)}
                  onContextMenu={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    onIconContextMenu(app.id, e.clientX, e.clientY);
                  }}
                  className="flex flex-col items-center gap-1.5 py-2 px-1 rounded-[10px] hover:bg-white/12 active:scale-95 transition-all cursor-pointer"
                >
                  <div className="w-8 h-8 drop-shadow-[0_4px_10px_rgba(0,0,0,0.3)]">
                    <DesktopAppIcon id={app.id} />
                  </div>
                  <span className="text-[11px] text-white/92 truncate max-w-full">
                    {app.name}
                  </span>
                </button>
              ))}
            </div>
          </div>
        )}

        {core.length === 0 && sys.length === 0 && (
          <div className="py-6 text-center text-xs text-white/55">
            未找到匹配的应用
          </div>
        )}
      </div>

      {/* Bottom User Anchor */}
      <div className="flex items-center justify-between gap-2 pt-2.5 border-t border-white/12">
        <div className="flex items-center gap-2 min-w-0">
          <div className="w-6 h-6 rounded-full bg-white/16 text-white text-[11px] font-semibold grid place-items-center shrink-0 overflow-hidden">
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
          </div>
          <div className="min-w-0 leading-tight">
            <div className="text-[11.5px] font-medium text-white truncate">
              {authUser?.username ?? 'admin'}
            </div>
            <div className="text-[9.5px] text-white/55">
              {authUser?.role === 'admin' ? '管理员' : '普通用户'}
            </div>
          </div>
        </div>
        <div className="flex items-center gap-0.5 shrink-0">
          <button
            type="button"
            onClick={onToggleTheme}
            aria-label="切换明暗主题"
            title="切换明暗主题"
            className="w-7 h-7 rounded-lg hover:bg-white/14 text-white/80 grid place-items-center cursor-pointer"
          >
            {isDark ? <Sun className="w-3.5 h-3.5" /> : <Moon className="w-3.5 h-3.5" />}
          </button>
          <button
            type="button"
            onClick={() => launch('settings')}
            aria-label="打开控制面板"
            title="控制面板"
            className="w-7 h-7 rounded-lg hover:bg-white/14 text-white/80 grid place-items-center cursor-pointer"
          >
            <Settings className="w-3.5 h-3.5" />
          </button>
          {!isDemo && (
            <button
              type="button"
              onClick={onLogout}
              title="退出登录"
              aria-label="退出登录"
              className="w-7 h-7 rounded-lg hover:bg-red-500/25 hover:text-red-200 text-white/80 grid place-items-center cursor-pointer"
            >
              <LogOut className="w-3.5 h-3.5" />
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
