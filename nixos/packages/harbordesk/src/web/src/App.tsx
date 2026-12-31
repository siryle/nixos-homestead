import { lazy, Suspense, useCallback, useEffect, useMemo, useReducer, useRef, useState } from 'react';
import {
  authLogout,
  fetchAuthMe,
  fetchDemoState,
  fetchHardware,
  fetchStatus,
  fetchSystemInfo,
  runDemoAction,
} from './api';
import { AuthGate } from './components/AuthGate';
import { TabErrorBoundary } from './components/TabErrorBoundary';
import { ClassicSidebarShell } from './components/ClassicSidebarShell';
import { DesktopTopBar } from './components/desktop/DesktopTopBar';
import {
  DesktopAppIcon,
  getAppDef,
  visibleAppsFor,
} from './components/desktop/desktopApps';
import { DesktopWindow, type DesktopWinState, type SnapZone } from './components/desktop/DesktopWindow';
import { MainMenu } from './components/desktop/MainMenu';
import {
  MobileStatusStrip,
  SystemWidget,
  type StoragePoolEntry,
} from './components/desktop/SystemWidget';
import { WindowVisibilityContext } from './components/desktop/WindowVisibilityContext';
import type { CommandItem } from './components/FileSearchModal';
import type { WorkspaceTask } from './lib/taskUtils';
import {
  DESKTOP_PINS_KEY,
  getWallpaperPreset,
  loadDesktopPins,
  loadLayoutMode,
  loadThemeMode,
  loadWallpaper,
  reorderPins,
  resolveIsDark,
  saveLayoutMode,
  saveWallpaper,
  syncThemeColorMeta,
  type LayoutMode,
  type WallpaperId,
} from './lib/desktopPrefs';
import { loadLiveSnapshot, runLiveAction } from './liveAdapter';
import type {
  AuthUser,
  DemoFile,
  DemoSnapshot,
  HardwareInfo,
  MountId,
  PageId,
  SystemStatus,
  ThemeMode,
} from './types';

const FileSearchModal = lazy(() =>
  import('./components/FileSearchModal').then((m) => ({
    default: m.FileSearchModal,
  })),
);

const ShortcutsModal = lazy(() =>
  import('./components/ShortcutsModal').then((m) => ({
    default: m.ShortcutsModal,
  })),
);

const FileActionModal = lazy(() =>
  import('./components/FileActionModal').then((m) => ({
    default: m.FileActionModal,
  })),
);

const FilesView = lazy(() =>
  import('./components/FilesView').then((m) => ({ default: m.FilesView })),
);

const SettingsView = lazy(() =>
  import('./components/SettingsView').then((m) => ({
    default: m.SettingsView,
  })),
);

const StacksView = lazy(() =>
  import('./components/StacksView').then((m) => ({ default: m.StacksView })),
);

const ScriptsView = lazy(() =>
  import('./components/ScriptsView').then((m) => ({ default: m.ScriptsView })),
);

const LogsView = lazy(() =>
  import('./components/LogsView').then((m) => ({ default: m.LogsView })),
);

const LocalTerminalView = lazy(() =>
  import('./components/LocalTerminalView').then((m) => ({
    default: m.LocalTerminalView,
  })),
);

const SmbView = lazy(() =>
  import('./components/SmbView').then((m) => ({ default: m.SmbView })),
);

const NetworkView = lazy(() =>
  import('./components/NetworkView').then((m) => ({ default: m.NetworkView })),
);

const ResourceView=lazy(()=>import('./components/NasPanels').then(m=>({default:m.ResourceView})));
const DisksView = lazy(() =>
  import('./components/DisksView').then((m) => ({ default: m.DisksView })),
);
const UsbCopyView = lazy(() =>
  import('./components/UsbCopyView').then((m) => ({ default: m.UsbCopyView })),
);
const BackupView = lazy(() =>
  import('./components/BackupView').then((m) => ({ default: m.BackupView })),
);
const UpsView = lazy(() =>
  import('./components/UpsView').then((m) => ({ default: m.UpsView })),
);

const TasksView = lazy(() =>
  import('./components/TaskCenter').then((m) => ({ default: m.TasksView })),
);

const TaskDialog = lazy(() =>
  import('./components/TaskCenter').then((m) => ({ default: m.TaskDialog })),
);

function defaultDesktopPins(): PageId[] {
  return visibleAppsFor(true, false)
    .filter((a) => a.desktop)
    .map((a) => a.id);
}

function defaultCascadeRect(index: number) {
  const vw = typeof window !== 'undefined' ? window.innerWidth : 1280;
  const vh = typeof window !== 'undefined' ? window.innerHeight : 800;
  const w = Math.min(980, Math.max(540, Math.round(vw * 0.72)));
  const h = Math.min(680, Math.max(380, Math.round(vh * 0.72)));
  const step = (index % 5) * 32;
  const x = Math.max(16, Math.min(vw - w - 16, 48 + step));
  const y = Math.max(48, Math.min(vh - h - 16, 56 + step));
  return { x, y, w, h };
}

function clampFloatingRect(win: DesktopWinState, vw: number, vh: number): DesktopWinState {
  if (win.maximized) return win;
  const maxW = Math.max(480, vw - 16);
  const maxH = Math.max(320, vh - 52);
  const w = Math.max(480, Math.min(maxW, win.w));
  const h = Math.max(320, Math.min(maxH, win.h));
  const x = Math.max(8, Math.min(Math.max(8, vw - 160), win.x));
  const y = Math.max(44, Math.min(Math.max(44, vh - 64), win.y));
  if (x === win.x && y === win.y && w === win.w && h === win.h) return win;
  return { ...win, x, y, w, h };
}

function topVisibleWindowId(windows: DesktopWinState[]): PageId | null {
  let top: DesktopWinState | null = null;
  for (const w of windows) {
    if (w.minimized) continue;
    if (!top || w.zIndex > top.zIndex) top = w;
  }
  return top?.id ?? null;
}

interface WinManagerState {
  windows: DesktopWinState[];
  focusedId: PageId | null;
  nextZ: number;
}

type WinAction =
  | { type: 'open'; id: PageId }
  | { type: 'focus'; id: PageId }
  | { type: 'minimize'; id: PageId }
  | { type: 'toggleMaximize'; id: PageId }
  | { type: 'close'; id: PageId }
  | { type: 'move'; id: PageId; x: number; y: number }
  | { type: 'resize'; id: PageId; w: number; h: number }
  | { type: 'snap'; id: PageId; zone: Exclude<SnapZone, null>; vw: number; vh: number }
  | { type: 'clampAll'; vw: number; vh: number }
  | { type: 'cycle' }
  | { type: 'showDesktop' }
  | { type: 'reset' };

function winReducer(state: WinManagerState, action: WinAction): WinManagerState {
  switch (action.type) {
    case 'open': {
      const z = state.nextZ + 1;
      const existing = state.windows.find((w) => w.id === action.id);
      if (existing) {
        if (state.focusedId === action.id && !existing.minimized) return state;
        return {
          windows: state.windows.map((w) =>
            w.id === action.id ? { ...w, minimized: false, zIndex: z } : w,
          ),
          focusedId: action.id,
          nextZ: z,
        };
      }
      const rect = defaultCascadeRect(state.windows.length);
      return {
        windows: [
          ...state.windows,
          {
            id: action.id,
            title: getAppDef(action.id).name,
            maximized: true,
            minimized: false,
            zIndex: z,
            ...rect,
          },
        ],
        focusedId: action.id,
        nextZ: z,
      };
    }
    case 'focus': {
      const target = state.windows.find((w) => w.id === action.id);
      if (!target) return state;
      if (state.focusedId === action.id && !target.minimized) return state;
      const z = state.nextZ + 1;
      return {
        windows: state.windows.map((w) =>
          w.id === action.id ? { ...w, minimized: false, zIndex: z } : w,
        ),
        focusedId: action.id,
        nextZ: z,
      };
    }
    case 'minimize': {
      const windows = state.windows.map((w) =>
        w.id === action.id ? { ...w, minimized: true } : w,
      );
      const focusedId =
        state.focusedId === action.id ? topVisibleWindowId(windows) : state.focusedId;
      return { ...state, windows, focusedId };
    }
    case 'toggleMaximize': {
      const target = state.windows.find((w) => w.id === action.id);
      if (!target) return state;
      const z = state.nextZ + 1;
      return {
        windows: state.windows.map((w) =>
          w.id === action.id
            ? { ...w, maximized: !w.maximized, minimized: false, zIndex: z }
            : w,
        ),
        focusedId: action.id,
        nextZ: z,
      };
    }
    case 'close': {
      const windows = state.windows.filter((w) => w.id !== action.id);
      const focusedId =
        state.focusedId === action.id ? topVisibleWindowId(windows) : state.focusedId;
      return { ...state, windows, focusedId };
    }
    case 'move':
      return {
        ...state,
        windows: state.windows.map((w) =>
          w.id === action.id ? { ...w, x: action.x, y: action.y } : w,
        ),
      };
    case 'resize':
      return {
        ...state,
        windows: state.windows.map((w) =>
          w.id === action.id ? { ...w, w: action.w, h: action.h } : w,
        ),
      };
    case 'snap': {
      const z = state.nextZ + 1;
      return {
        windows: state.windows.map((w) => {
          if (w.id !== action.id) return w;
          if (action.zone === 'max') {
            return { ...w, maximized: true, minimized: false, zIndex: z };
          }
          const halfW = Math.max(480, Math.floor((action.vw - 24) / 2));
          const h = Math.max(320, action.vh - 52);
          const x = action.zone === 'left' ? 8 : Math.max(8, action.vw - halfW - 8);
          return { ...w, maximized: false, minimized: false, zIndex: z, x, y: 44, w: halfW, h };
        }),
        focusedId: action.id,
        nextZ: z,
      };
    }
    case 'clampAll': {
      let changed = false;
      const windows = state.windows.map((w) => {
        const next = clampFloatingRect(w, action.vw, action.vh);
        if (next !== w) changed = true;
        return next;
      });
      return changed ? { ...state, windows } : state;
    }
    case 'cycle': {
      if (state.windows.length === 0) return state;
      const sorted = [...state.windows].sort((a, b) => a.id.localeCompare(b.id));
      const curIdx = sorted.findIndex((w) => w.id === state.focusedId);
      const nextWin = sorted[(curIdx + 1) % sorted.length];
      const z = state.nextZ + 1;
      return {
        windows: state.windows.map((w) =>
          w.id === nextWin.id ? { ...w, minimized: false, zIndex: z } : w,
        ),
        focusedId: nextWin.id,
        nextZ: z,
      };
    }
    case 'showDesktop':
      return {
        ...state,
        windows: state.windows.map((w) => ({ ...w, minimized: true })),
        focusedId: null,
      };
    case 'reset':
      return { windows: [], focusedId: null, nextZ: 100 };
  }
}

function isTerminalOrCodeEditor(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return Boolean(target.closest('.xterm, .cm-editor'));
}

function isEditableElement(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.closest('.xterm')) return true;
  const tag = target.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  return target.isContentEditable;
}

function isShortcutIgnoredTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  if (
    target.closest(
      'input, textarea, select, [contenteditable]:not([contenteditable="false"]), .cm-editor, .xterm',
    )
  ) {
    return true;
  }
  return target instanceof HTMLElement && target.isContentEditable;
}

export default function App() {
  const [searchOpen, setSearchOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [globalShare, setGlobalShare] = useState<DemoFile | null>(null);
  const [fileFolder, setFileFolder] = useState('');
  const [fileSection, setFileSection] = useState<'files' | 'storage' | 'mounts' | null>(null);
  const [fileNavSeq, setFileNavSeq] = useState(0);
  const [mount, setMount] = useState<MountId>('media');
  const [status, setStatus] = useState<SystemStatus | null>(null);
  const [authUser, setAuthUser] = useState<AuthUser | null>(null);
  const currentUser = useRef<AuthUser | null>(null);
  const refreshGeneration = useRef(0);
  const hardwareGeneration = useRef(0);
  const [authReady, setAuthReady] = useState(false);
  const [needsSetup, setNeedsSetup] = useState(false);
  const [snapshot, setSnapshot] = useState<DemoSnapshot | null>(null);
  const [hardware, setHardware] = useState<HardwareInfo | null>(null);
  const [tasks, setTasks] = useState<WorkspaceTask[]>([]);
  const [tasksConnected, setTasksConnected] = useState(false);
  const [pendingTaskId, setPendingTaskId] = useState<string | null>(null);
  const [activeModalTaskId, setActiveModalTaskId] = useState<string | null>(null);
  const prevTaskStates = useRef(new Map<string, string>());
  const [toast, setToast] = useState<string | null>(null);
  const [pendingCompose, setPendingCompose] = useState<string | null>(null);
  const [pendingStackEditor, setPendingStackEditor] = useState<string | null>(null);
  const [pendingStacksTab, setPendingStacksTab] = useState<'containers' | 'stacks' | null>(null);
  const [pendingStacksTabSeq, setPendingStacksTabSeq] = useState(0);
  const [pendingSettingsTab, setPendingSettingsTab] = useState<string | null>(null);
  const [avatarVer, setAvatarVer] = useState(() => Date.now());
  const [avatarMissing, setAvatarMissing] = useState(false);

  // Unified Window Manager state (pure reducer — safe under React StrictMode)
  const [winState, dispatchWin] = useReducer(winReducer, {
    windows: [],
    focusedId: null,
    nextZ: 100,
  });
  const openWindows = winState.windows;
  const focusedWinId = winState.focusedId;

  const [snapPreview, setSnapPreview] = useState<SnapZone>(null);
  const [desktopPins, setDesktopPins] = useState<PageId[]>(() => {
    const pins = loadDesktopPins(defaultDesktopPins());
    try {
      const migratedKey = 'harbordesk-desktop-pin-usbcopy-v1';
      if (!window.localStorage.getItem(migratedKey) && !pins.includes('usbcopy')) {
        window.localStorage.setItem(migratedKey, '1');
        const next = pins.slice();
        const diskIdx = next.indexOf('disks');
        if (diskIdx >= 0) next.splice(diskIdx + 1, 0, 'usbcopy');
        else next.push('usbcopy');
        return next;
      }
    } catch {
      // Ignore storage failures.
    }
    return pins;
  });
  const [dragPinId, setDragPinId] = useState<PageId | null>(null);
  const dirtyPagesRef = useRef<Set<PageId>>(new Set());
  const setPageDirty = useCallback((page: PageId, dirty: boolean) => {
    if (dirty) dirtyPagesRef.current.add(page);
    else dirtyPagesRef.current.delete(page);
  }, []);
  const confirmLeaveDirtyPage = useCallback((page: PageId): boolean => {
    if (!dirtyPagesRef.current.has(page)) return true;
    const ok = window.confirm(`「${getAppDef(page).name}」有未保存修改，确定离开并放弃？`);
    if (ok) dirtyPagesRef.current.delete(page);
    return ok;
  }, []);
  const confirmLeaveAllDirtyPages = useCallback((): boolean => {
    if (dirtyPagesRef.current.size === 0) return true;
    const names = Array.from(dirtyPagesRef.current)
      .map((id) => getAppDef(id).name)
      .join('、');
    const ok = window.confirm(`「${names}」有未保存修改，切换布局将放弃这些更改，确定继续？`);
    if (ok) dirtyPagesRef.current.clear();
    return ok;
  }, []);
  const [dragOverPinId, setDragOverPinId] = useState<PageId | null>(null);

  const [ctxMenu, setCtxMenu] = useState<{
    source: 'desktop' | 'menu' | 'empty';
    appId?: PageId;
    x: number;
    y: number;
  } | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const [layoutMode, setLayoutMode] = useState<LayoutMode>(loadLayoutMode);
  const [classicPage, setClassicPage] = useState<PageId>('files');
  const [classicTermMounted, setClassicTermMounted] = useState(false);
  const [wallpaper, setWallpaper] = useState<WallpaperId>(loadWallpaper);
  const [theme, setTheme] = useState<ThemeMode>(loadThemeMode);
  const [isDark, setIsDark] = useState<boolean>(() => {
    const prefers =
      typeof window !== 'undefined' && window.matchMedia
        ? window.matchMedia('(prefers-color-scheme: dark)').matches
        : false;
    return resolveIsDark(loadThemeMode(), prefers);
  });

  // Track desktop viewport (>= 768px) so mobile doesn't render/poll hidden SystemWidget
  const [isDesktopViewport, setIsDesktopViewport] = useState<boolean>(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return true;
    const mq = window.matchMedia('(min-width: 768px)');
    return typeof mq.matches === 'boolean' ? mq.matches : true;
  });

  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return;
    const mq = window.matchMedia('(min-width: 768px)');
    const sync = () => {
      if (typeof mq.matches === 'boolean') setIsDesktopViewport(mq.matches);
    };
    sync();
    mq.addEventListener?.('change', sync);
    return () => mq.removeEventListener?.('change', sync);
  }, []);

  // Clamp floating windows when viewport resizes
  useEffect(() => {
    const onResize = () => {
      dispatchWin({ type: 'clampAll', vw: window.innerWidth, vh: window.innerHeight });
    };
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);

  useEffect(() => {
    try {
      window.localStorage.setItem(DESKTOP_PINS_KEY, JSON.stringify(desktopPins));
    } catch {
      /* Storage may be blocked */
    }
  }, [desktopPins]);

  useEffect(() => {
    saveWallpaper(wallpaper);
  }, [wallpaper]);

  useEffect(() => {
    saveLayoutMode(layoutMode);
  }, [layoutMode]);

  useEffect(() => {
    if (!ctxMenu) return;
    const close = () => setCtxMenu(null);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    window.addEventListener('click', close);
    window.addEventListener('resize', close);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('click', close);
      window.removeEventListener('resize', close);
      window.removeEventListener('keydown', onKey);
    };
  }, [ctxMenu]);

  useEffect(() => {
    const onAvatar = (event: Event) => {
      const ver = (event as CustomEvent<{ ver?: number }>).detail?.ver ?? Date.now();
      setAvatarVer(ver);
      setAvatarMissing(false);
    };
    window.addEventListener('harbordesk:avatar-updated', onAvatar);
    return () => window.removeEventListener('harbordesk:avatar-updated', onAvatar);
  }, []);

  useEffect(() => {
    setAvatarMissing(false);
  }, [authUser?.id]);

  useEffect(() => {
    try {
      window.localStorage.setItem('harbordesk-theme', theme);
    } catch {
      /* Theme still works when storage is unavailable. */
    }
    const apply = () => {
      const mq = window.matchMedia('(prefers-color-scheme: dark)');
      const dark = resolveIsDark(theme, Boolean(mq.matches));
      setIsDark(dark);
      document.documentElement.setAttribute('data-theme', dark ? 'dark' : 'light');
      syncThemeColorMeta(dark);
    };
    apply();
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    mq.addEventListener('change', apply);
    return () => mq.removeEventListener('change', apply);
  }, [theme]);

  const toggleTheme = useCallback(() => {
    setTheme((t) => {
      const isDarkNow =
        t === 'dark' ||
        (t === 'system' && document.documentElement.getAttribute('data-theme') === 'dark');
      return isDarkNow ? 'light' : 'dark';
    });
  }, []);

  const toastTimerRef = useRef<number | null>(null);
  useEffect(() => {
    return () => {
      if (toastTimerRef.current != null) {
        window.clearTimeout(toastTimerRef.current);
        toastTimerRef.current = null;
      }
    };
  }, []);

  const showToast = useCallback((msg: string) => {
    if (toastTimerRef.current != null) {
      window.clearTimeout(toastTimerRef.current);
    }
    setToast(msg);
    toastTimerRef.current = window.setTimeout(() => {
      toastTimerRef.current = null;
      setToast((cur) => (cur === msg ? null : cur));
    }, 4200);
  }, []);

  const normalizeClassicPage = useCallback(
    (id: PageId): PageId =>
      id === 'recent' || id === 'starred' || id === 'shares' || id === 'trash'
        ? 'files'
        : id,
    [],
  );

  // Multi-window / classic sidebar navigation helper
  const openApp = useCallback(
    (id: PageId, nextMount?: MountId) => {
      if (nextMount) setMount(nextMount);
      setMenuOpen(false);
      setCtxMenu(null);
      if (layoutMode === 'sidebar') {
        const target = normalizeClassicPage(id);
        if (target !== classicPage && !confirmLeaveDirtyPage(classicPage)) return;
        if (target === 'terminal') setClassicTermMounted(true);
        setClassicPage(target);
        return;
      }
      dispatchWin({ type: 'open', id });
    },
    [classicPage, confirmLeaveDirtyPage, layoutMode, normalizeClassicPage],
  );

  const handleLayoutModeChange = useCallback(
    (next: LayoutMode) => {
      if (next === layoutMode) return;
      if (!confirmLeaveAllDirtyPages()) return;
      setMenuOpen(false);
      setCtxMenu(null);
      setSnapPreview(null);
      if (next === 'sidebar') {
        const targetWin =
          focusedWinId && openWindows.some((w) => w.id === focusedWinId && !w.minimized)
            ? focusedWinId
            : topVisibleWindowId(openWindows);
        const target = normalizeClassicPage(targetWin ?? 'files');
        if (target === 'terminal') setClassicTermMounted(true);
        setClassicPage(target);
        setLayoutMode('sidebar');
        showToast('已切换为经典侧栏模式');
      } else {
        const target = normalizeClassicPage(classicPage);
        dispatchWin({ type: 'open', id: target });
        setLayoutMode('desktop');
        showToast('已切换为桌面多窗口模式');
      }
    },
    [classicPage, confirmLeaveAllDirtyPages, focusedWinId, layoutMode, normalizeClassicPage, openWindows, showToast],
  );

  const focusWindow = useCallback((id: PageId) => {
    dispatchWin({ type: 'focus', id });
  }, []);

  const minimizeWindow = useCallback((id: PageId) => {
    dispatchWin({ type: 'minimize', id });
  }, []);

  const toggleMaximizeWindow = useCallback((id: PageId) => {
    dispatchWin({ type: 'toggleMaximize', id });
  }, []);

  const closeWindow = useCallback((id: PageId) => {
    if (!confirmLeaveDirtyPage(id)) return;
    dispatchWin({ type: 'close', id });
  }, [confirmLeaveDirtyPage]);

  const moveWindow = useCallback((id: PageId, x: number, y: number) => {
    dispatchWin({ type: 'move', id, x, y });
  }, []);

  const resizeWindow = useCallback((id: PageId, w: number, h: number) => {
    dispatchWin({ type: 'resize', id, w, h });
  }, []);

  const snapWindow = useCallback((id: PageId, zone: Exclude<SnapZone, null>) => {
    dispatchWin({ type: 'snap', id, zone, vw: window.innerWidth, vh: window.innerHeight });
  }, []);

  const handleTaskClick = useCallback(
    (id: PageId) => {
      const target = openWindows.find((w) => w.id === id);
      if (!target) return;
      if (focusedWinId === id && !target.minimized) minimizeWindow(id);
      else focusWindow(id);
    },
    [focusWindow, focusedWinId, minimizeWindow, openWindows],
  );

  const handleShowDesktop = useCallback(() => {
    setMenuOpen(false);
    dispatchWin({ type: 'showDesktop' });
  }, []);

  const resetDesktopLayout = useCallback(() => {
    setDesktopPins(defaultDesktopPins());
    setCtxMenu(null);
  }, []);

  const refreshLive = useCallback(
    async (user: AuthUser, options?: { fresh?: boolean }) => {
      if (currentUser.current !== user) return;
      const generation = ++refreshGeneration.current;
      const { snapshot: snap, warnings } = await loadLiveSnapshot(user, options);
      if (currentUser.current !== user || generation !== refreshGeneration.current) return;
      setSnapshot(snap);
      setMount((cur) => {
        if (snap.mounts.some((m) => m.id === cur)) return cur;
        return snap.mounts[0]?.id ?? '';
      });
      if (warnings.length > 0) {
        showToast(warnings.join('；'));
      }
    },
    [showToast],
  );

  const refreshStatus = useCallback(async () => {
    try {
      const s = await fetchStatus();
      setStatus(s);
      return s;
    } catch (e) {
      showToast(`读取状态失败：${e instanceof Error ? e.message : String(e)}`);
      return null;
    }
  }, [showToast]);

  const refreshHardware = useCallback(async () => {
    const reqUser = currentUser.current;
    const reqGen = ++hardwareGeneration.current;
    try {
      const hw = await fetchHardware();
      if (currentUser.current !== reqUser || hardwareGeneration.current !== reqGen) return;
      setHardware(hw);
    } catch {
      // Hardware sensors are best-effort; keep runtime status available.
    }
  }, []);

  useEffect(() => {
    let stopped = false;
    void (async () => {
      const s = await refreshStatus();
      if (stopped) return;
      if (!s) {
        setAuthReady(true);
        return;
      }
      if (s.demo) {
        setAuthUser({ id: 0, username: 'admin', role: 'admin' });
        setAuthReady(true);
        try {
          const snap = await fetchDemoState();
          if (stopped) return;
          setSnapshot(snap);
          setMount((cur) =>
            snap.mounts.some((m) => m.id === cur) ? cur : (snap.mounts[0]?.id ?? 'media'),
          );
        } catch {
          // ignore
        }
        return;
      }

      try {
        const info = await fetchSystemInfo();
        if (stopped) return;
        setNeedsSetup(Boolean(info.needsSetup));
        if (info.needsSetup) {
          setAuthUser(null);
          setAuthReady(true);
          return;
        }
      } catch {
        // continue to probe /api/auth/me
      }

      try {
        const user = await fetchAuthMe();
        if (stopped) return;
        currentUser.current = user;
        setAuthUser(user);
        await refreshLive(user);
      } catch {
        if (!stopped) {
          currentUser.current = null;
          setAuthUser(null);
        }
      } finally {
        if (!stopped) setAuthReady(true);
      }
    })();
    return () => {
      stopped = true;
      ++refreshGeneration.current;
      ++hardwareGeneration.current;
    };
  }, [refreshLive, refreshStatus]);

  const activeTaskCount = tasks.filter(
    (t) => t.status === 'queued' || t.status === 'running',
  ).length;
  const hasActiveDockerTask = tasks.some(
    (t) =>
      (t.source === 'containers' || t.id.startsWith('container:')) &&
      (t.status === 'queued' || t.status === 'running'),
  );
  const prevStacksOpenRef = useRef(false);

  const isDemo = Boolean(status?.demo);
  const isAdmin = isDemo || authUser?.role === 'admin';
  const settingsOpen =
    layoutMode === 'sidebar'
      ? classicPage === 'settings'
      : openWindows.some((w) => w.id === 'settings' && !w.minimized);
  const stacksOpen =
    layoutMode === 'sidebar'
      ? classicPage === 'stacks'
      : openWindows.some((w) => w.id === 'stacks' && !w.minimized);
  const hasMaximizedWindow = openWindows.some((w) => !w.minimized && w.maximized);
  const showDesktopWidget =
    layoutMode === 'desktop' && isDesktopViewport && !hasMaximizedWindow;

  // Fetch hardware info whenever admin opens Settings OR while the visible desktop System Widget is expanded
  useEffect(() => {
    if (!authUser || !isAdmin) return;
    if (settingsOpen) {
      void refreshHardware();
      if (!isDemo) void refreshLive(authUser).catch(() => {});
    } else if (showDesktopWidget) {
      void refreshHardware();
    }
  }, [authUser, isAdmin, isDemo, settingsOpen, showDesktopWidget, refreshHardware, refreshLive]);

  const openAppRef = useRef(openApp);
  openAppRef.current = openApp;

  // Task center SSE stream
  useEffect(() => {
    if (!authUser || isDemo) return;
    const stream = new EventSource('/api/harbordesk/tasks/stream');
    stream.addEventListener('tasks', (event) => {
      let items: WorkspaceTask[];
      try {
        const parsed: unknown = JSON.parse((event as MessageEvent).data);
        if (!Array.isArray(parsed)) return;
        items = parsed as WorkspaceTask[];
      } catch {
        return;
      }
      let finished = false;
      let finishedDocker = false;
      for (const task of items) {
        const prev = prevTaskStates.current.get(task.id);
        const nowActive = task.status === 'queued' || task.status === 'running';
        const prevActive = prev === 'queued' || prev === 'running';
        if (prev && prevActive && !nowActive) {
          finished = true;
          if (task.source === 'containers' || task.id.startsWith('container:')) {
            finishedDocker = true;
          }
        }
        prevTaskStates.current.set(task.id, task.status);
      }
      setTasks(items);
      setTasksConnected(true);
      if (finished) {
        void refreshLive(authUser, finishedDocker ? { fresh: true } : undefined).catch(() => {});
        window.dispatchEvent(new Event('harbordesk:files-refresh'));
      }
    });
    stream.onerror = () => setTasksConnected(false);
    const onSubmitted = (event: Event) => {
      const task = (event as CustomEvent<{ id: string }>).detail;
      if (task?.id) setActiveModalTaskId(task.id);
    };
    const onOpenTasks = () => openAppRef.current('tasks');
    window.addEventListener('harbordesk:task', onSubmitted);
    window.addEventListener('harbordesk:open-tasks', onOpenTasks);
    return () => {
      stream.close();
      window.removeEventListener('harbordesk:task', onSubmitted);
      window.removeEventListener('harbordesk:open-tasks', onOpenTasks);
    };
  }, [authUser, isDemo, refreshLive]);

  // Live snapshot & telemetry polling (desktop widget / stacks)
  useEffect(() => {
    const wasStacksOpen = prevStacksOpenRef.current;
    prevStacksOpenRef.current = stacksOpen;
    if (!authUser || isDemo) return;
    const pollIntervalMs = stacksOpen ? (hasActiveDockerTask ? 2500 : 5000) : 15000;
    const refresh = () => {
      void refreshLive(authUser).catch((e) => showToast(e.message));
    };
    window.addEventListener('harbordesk:snapshot-refresh', refresh);
    let timer: number | undefined;
    let stopped = false;
    async function poll() {
      if (stopped) return;
      if (document.visibilityState === 'visible') {
        try {
          await refreshLive(authUser!);
          if (isAdmin && showDesktopWidget) await refreshHardware();
        } catch {
          /* next refresh retries */
        }
      }
      if (!stopped) timer = window.setTimeout(poll, pollIntervalMs);
    }
    const onVisible = () => {
      if (document.visibilityState !== 'visible' || !stacksOpen) return;
      window.clearTimeout(timer);
      void poll();
    };
    document.addEventListener('visibilitychange', onVisible);
    if (stacksOpen || (isAdmin && showDesktopWidget)) {
      if (stacksOpen && !wasStacksOpen && document.visibilityState === 'visible') {
        void poll();
      } else {
        timer = window.setTimeout(poll, pollIntervalMs);
      }
    }
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisible);
      window.removeEventListener('harbordesk:snapshot-refresh', refresh);
    };
  }, [authUser, isAdmin, isDemo, stacksOpen, hasActiveDockerTask, showDesktopWidget, refreshLive, refreshHardware, showToast]);

  // Global keyboard shortcuts (Escape works even in demo mode; Alt+Tab / Alt+W window control)
  useEffect(() => {
    if (!authUser) return;
    const open = () => {
      setSearchOpen(true);
    };
    const openShortcuts = () => {
      setShortcutsOpen(true);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (layoutMode === 'desktop') setMenuOpen(false);
        return;
      }
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        if (isTerminalOrCodeEditor(e.target)) return;
        e.preventDefault();
        setSearchOpen(true);
        return;
      }
      if (
        e.key === '?' &&
        !e.isComposing &&
        !e.ctrlKey &&
        !e.metaKey &&
        !e.altKey
      ) {
        if (isShortcutIgnoredTarget(e.target)) return;
        e.preventDefault();
        setShortcutsOpen((openNow) => !openNow);
        return;
      }
      if (layoutMode !== 'desktop') return;
      if (e.altKey && !e.ctrlKey && !e.metaKey && e.key === 'Tab') {
        if (openWindows.length > 0) {
          e.preventDefault();
          dispatchWin({ type: 'cycle' });
        }
        return;
      }
      if (
        e.altKey &&
        !e.ctrlKey &&
        !e.metaKey &&
        e.key.toLowerCase() === 'w' &&
        focusedWinId &&
        !isEditableElement(e.target) &&
        !document.querySelector('[role="dialog"]')
      ) {
        e.preventDefault();
        closeWindow(focusedWinId);
      }
    };
    window.addEventListener('harbordesk:search', open);
    window.addEventListener('harbordesk:shortcuts', openShortcuts);
    window.addEventListener('keydown', key);
    return () => {
      window.removeEventListener('harbordesk:search', open);
      window.removeEventListener('harbordesk:shortcuts', openShortcuts);
      window.removeEventListener('keydown', key);
    };
  }, [authUser, layoutMode, openWindows.length, focusedWinId, closeWindow]);

  const handleAction = useCallback(
    async (type: string, payload: Record<string, unknown> = {}) => {
      try {
        if (isDemo) {
          const res = await runDemoAction(type, payload);
          setSnapshot(res.state);
          showToast(res.message);
          return;
        }
        const message = await runLiveAction(type, payload);
        showToast(message);
        const isDockerAction =
          type.startsWith('stack.') ||
          type.startsWith('container.') ||
          type.startsWith('image.') ||
          type.startsWith('volume') ||
          type.startsWith('network.') ||
          type.startsWith('registry.') ||
          type.startsWith('updates.') ||
          type === 'backup.create' ||
          type === 'backup.restore' ||
          type === 'backup.delete' ||
          type === 'docker.cli';
        if (!isDockerAction) {
          window.dispatchEvent(new Event('harbordesk:files-refresh'));
        }
        const isAsyncDockerTaskAction =
          type === 'stack.state' ||
          type === 'stack.restart' ||
          type === 'stack.update' ||
          type === 'container.action' ||
          type === 'image.pull' ||
          type === 'image.push' ||
          type === 'image.prune' ||
          type === 'image.remove' ||
          type === 'volumes.cleanup' ||
          type === 'updates.check' ||
          type === 'updates.auto' ||
          type === 'backup.create' ||
          type === 'backup.restore' ||
          type === 'volume.backup' ||
          type === 'docker.cli';
        if (authUser && !isAsyncDockerTaskAction) {
          await refreshLive(authUser, isDockerAction ? { fresh: true } : undefined);
        }
      } catch (e) {
        showToast(`操作失败：${e instanceof Error ? e.message : String(e)}`);
        throw e;
      }
    },
    [authUser, isDemo, refreshLive, showToast],
  );

  const handleAuthenticated = useCallback(
    async (user: AuthUser) => {
      currentUser.current = user;
      ++refreshGeneration.current;
      ++hardwareGeneration.current;
      setNeedsSetup(false);
      setAuthUser(user);
      await refreshLive(user);
    },
    [refreshLive],
  );

  const resetSessionState = useCallback(() => {
    currentUser.current = null;
    ++refreshGeneration.current;
    ++hardwareGeneration.current;
    setAuthUser(null);
    setSnapshot(null);
    setHardware(null);
    setTasks([]);
    setTasksConnected(false);
    prevTaskStates.current.clear();
    setActiveModalTaskId(null);
    setPendingTaskId(null);
    setSearchOpen(false);
    setShortcutsOpen(false);
    setGlobalShare(null);
    setPendingCompose(null);
    setPendingStackEditor(null);
    setPendingStacksTab(null);
    setPendingStacksTabSeq(0);
    setPendingSettingsTab(null);
    setFileFolder('');
    setFileSection(null);
    setFileNavSeq(0);
    dirtyPagesRef.current.clear();
    setClassicPage('files');
    setClassicTermMounted(false);
    dispatchWin({ type: 'reset' });
    setMenuOpen(false);
    setCtxMenu(null);
  }, []);

  const handleLogout = useCallback(async () => {
    try {
      await authLogout();
    } catch (e) {
      showToast(`退出登录失败：${e instanceof Error ? e.message : String(e)}`);
      return;
    }
    resetSessionState();
  }, [resetSessionState, showToast]);

  useEffect(() => {
    const onExpired = () => {
      if (!currentUser.current) return;
      resetSessionState();
      showToast('登录会话已过期，请重新登录');
    };
    window.addEventListener('harbordesk:session-expired', onExpired);
    return () => window.removeEventListener('harbordesk:session-expired', onExpired);
  }, [resetSessionState, showToast]);

  const openShortcutMenu = useCallback(
    (source: 'desktop' | 'menu' | 'empty', appId: PageId | undefined, x: number, y: number) => {
      const clampedX = Math.max(8, Math.min(window.innerWidth - 168, x));
      const clampedY = Math.max(8, Math.min(window.innerHeight - 96, y));
      setCtxMenu({ source, appId, x: clampedX, y: clampedY });
    },
    [],
  );

  const removeFromDesktop = useCallback(
    (id: PageId) => {
      setDesktopPins((prev) => prev.filter((p) => p !== id));
      setCtxMenu(null);
      showToast(`已从桌面移除「${getAppDef(id).name}」快捷方式`);
    },
    [showToast],
  );

  const addToDesktop = useCallback(
    (id: PageId) => {
      setDesktopPins((prev) => (prev.includes(id) ? prev : [...prev, id]));
      setCtxMenu(null);
      showToast(`已将「${getAppDef(id).name}」添加到桌面`);
    },
    [showToast],
  );

  const desktopApps = useMemo(() => {
    const allowed = visibleAppsFor(isAdmin, isDemo);
    const byId = new Map(allowed.map((a) => [a.id, a]));
    return desktopPins
      .map((id) => byId.get(id))
      .filter((a): a is NonNullable<typeof a> => Boolean(a));
  }, [desktopPins, isAdmin, isDemo]);

  const storagePools: StoragePoolEntry[] = useMemo(() => {
    if (isDemo) {
      return [
        {
          id: 'demo:media',
          label: '媒体盘',
          tooltip: '媒体盘 (/mnt/media)',
          total: 2 * 1024 ** 4,
          used: 1.24 * 1024 ** 4,
          pct: 62,
        },
        {
          id: 'demo:nvme',
          label: '系统盘',
          tooltip: '系统盘 (/)',
          total: 250 * 1024 ** 3,
          used: 220 * 1024 ** 3,
          pct: 88,
        },
      ];
    }
    const groups = new Map<
      string,
      { id: string; names: string[]; paths: string[]; total: number; used: number }
    >();
    for (const m of snapshot?.mounts ?? []) {
      if (!m.disk || m.disk.total <= 0) continue;
      const id = m.disk.id || `mount:${m.id}`;
      const existing = groups.get(id);
      if (existing) {
        if (!existing.names.includes(m.name)) existing.names.push(m.name);
        if (m.path && !existing.paths.includes(m.path)) existing.paths.push(m.path);
      } else {
        groups.set(id, {
          id,
          names: [m.name],
          paths: m.path ? [m.path] : [],
          total: m.disk.total,
          used: m.disk.used,
        });
      }
    }
    return Array.from(groups.values()).map((g) => ({
      id: g.id,
      label: g.names.join(' · '),
      tooltip: g.paths.length
        ? `${g.names.join(' / ')} (${g.paths.join(', ')})`
        : g.names.join(' / '),
      total: g.total,
      used: g.used,
      pct: Math.min(100, Math.round((g.used / g.total) * 100)),
    }));
  }, [isDemo, snapshot?.mounts]);

  const paletteCommands = useMemo<CommandItem[]>(() => {
    const list: CommandItem[] = [
      {
        id: 'action:theme-toggle',
        group: 'action',
        actionId: 'theme-toggle',
        title: isDark ? '切换为浅色主题' : '切换为深色主题',
        subtitle: '外观 · 切换深浅色主题',
        keywords: 'theme dark light 主题 深色 浅色',
      },
      {
        id: 'action:layout-toggle',
        group: 'action',
        actionId: 'layout-toggle',
        title: layoutMode === 'desktop' ? '切换为经典侧栏布局' : '切换为桌面多窗口布局',
        subtitle: '外观 · 切换桌面/侧栏布局',
        keywords: 'layout desktop sidebar 布局 桌面 侧栏',
      },
      {
        id: 'action:refresh-status',
        group: 'action',
        actionId: 'refresh-status',
        title: '刷新状态',
        subtitle: '重新获取系统状态、挂载卷与硬件信息',
        keywords: 'refresh reload status 刷新 状态',
      },
    ];
    if (isAdmin && !isDemo) {
      list.push({
        id: 'action:power-menu',
        group: 'action',
        actionId: 'power-menu',
        title: '打开电源菜单',
        subtitle: '重启工作台、重启或关闭服务器',
        keywords: 'power reboot shutdown 电源 重启 关机',
      });
    }
    return list;
  }, [isAdmin, isDark, isDemo, layoutMode]);

  const handleRunCommand = useCallback(
    (cmd: CommandItem) => {
      switch (cmd.actionId) {
        case 'theme-toggle':
          toggleTheme();
          break;
        case 'layout-toggle':
          handleLayoutModeChange(layoutMode === 'desktop' ? 'sidebar' : 'desktop');
          break;
        case 'refresh-status':
          void refreshStatus();
          if (authUser && !isDemo) void refreshLive(authUser);
          if (isAdmin) void refreshHardware();
          showToast('正在刷新系统状态…');
          break;
        case 'power-menu':
          window.dispatchEvent(new Event('harbordesk:open-power-menu'));
          break;
      }
    },
    [
      authUser,
      handleLayoutModeChange,
      isAdmin,
      isDemo,
      layoutMode,
      refreshHardware,
      refreshLive,
      refreshStatus,
      showToast,
      toggleTheme,
    ],
  );

  const activeWallpaper = getWallpaperPreset(wallpaper);
  const hasVisibleWindow = openWindows.some((w) => !w.minimized);

  if (!authReady) {
    return (
      <div className="h-full min-h-screen grid place-items-center bg-[var(--bg)] text-sm text-[var(--fg-2)]">
        正在初始化 HarborDesk…
      </div>
    );
  }

  if (!isDemo && !authUser) {
    return (
      <AuthGate
        needsSetup={needsSetup}
        onAuthenticated={(user) => void handleAuthenticated(user)}
      />
    );
  }

  const renderAppContent = (page: PageId) => {
    if (!snapshot) {
      return (
        <div className="h-full grid place-items-center text-sm text-[var(--fg-2)]">
          正在加载工作台…
        </div>
      );
    }
    if (page === 'stacks' && isAdmin) {
      return (
        <StacksView
          live={!isDemo}
          workspace={snapshot.workspace}
          containers={snapshot.containers ?? []}
          stacks={snapshot.stacks}
          images={snapshot.images}
          volumes={snapshot.volumes}
          networks={snapshot.networks}
          unusedVols={snapshot.unusedVols}
          registries={snapshot.registries}
          automation={snapshot.automation}
          initialCompose={pendingCompose}
          initialEditorStack={pendingStackEditor}
          initialTab={pendingStacksTab}
          initialTabSeq={pendingStacksTabSeq}
          onClearInitialEditor={() => {
            setPendingStackEditor(null);
            setPendingCompose(null);
          }}
          onAction={handleAction}
          onToast={showToast}
          onDirtyChange={(d) => setPageDirty('stacks', d)}
        />
      );
    }
    if (page === 'scripts' && isAdmin) return <ScriptsView onToast={showToast} />;
    if (page === 'terminal' && isAdmin) return <LocalTerminalView />;
    if (page === 'logs' && isAdmin) return <LogsView onToast={showToast} />;
    if (page === 'smb' && isAdmin) return <SmbView onToast={showToast} />;
    if (page === 'network' && isAdmin) return <NetworkView onToast={showToast} />;
    if(page==='resources'&&isAdmin)return <ResourceView/>;
    if (page === 'disks' && isAdmin) return <DisksView onToast={showToast} />;
    if (page === 'usbcopy' && isAdmin && !isDemo) return <UsbCopyView onToast={showToast} />;
    if (page === 'backup' && isAdmin && !isDemo) return <BackupView onToast={showToast} />;
    if (page === 'ups' && isAdmin) return <UpsView onToast={showToast} onDirtyChange={(d) => setPageDirty('ups', d)} />;
    if (page === 'tasks' && !isDemo) {
      return (
        <TasksView
          admin={isAdmin}
          tasks={tasks}
          connected={tasksConnected}
          initialTaskId={pendingTaskId}
          onClearInitialTask={() => setPendingTaskId(null)}
        />
      );
    }
    if (page === 'settings') {
      return (
        <SettingsView
          containers={snapshot.containers ?? []}
          workspace={snapshot.workspace}
          hardware={hardware}
          currentUser={authUser}
          isAdmin={isAdmin}
          live={!isDemo}
          status={status}
          stacks={snapshot.stacks}
          theme={theme}
          wallpaper={wallpaper}
          layoutMode={layoutMode}
          initialTab={pendingSettingsTab}
          onClearInitialTab={() => setPendingSettingsTab(null)}
          onThemeChange={setTheme}
          onWallpaperChange={setWallpaper}
          onLayoutModeChange={handleLayoutModeChange}
          onResetDesktopLayout={resetDesktopLayout}
          onRefreshStatus={() => {
            void refreshStatus();
            if (authUser && !isDemo) void refreshLive(authUser);
            if (isAdmin) void refreshHardware();
            window.dispatchEvent(new Event('harbordesk:overview-refresh'));
          }}
          onPasswordChanged={() => void handleLogout()}
          onToast={showToast}
          onOpenApp={(id) => openApp(id)}
          onDirtyChange={(d) => setPageDirty('settings', d)}
        />
      );
    }
    return (
      <FilesView
        live={!isDemo}
        isAdmin={isAdmin}
        initialFolder={fileFolder}
        initialSection={fileSection}
        navigateSeq={fileNavSeq}
        onNavigateToFolder={(m, path) => {
          setMount(m);
          setFileFolder(path);
          setFileSection('files');
          setFileNavSeq((n) => n + 1);
          openApp('files', m);
        }}
        page={page}
        mount={mount}
        mounts={snapshot.mounts}
        onMountChange={(m) => {
          setMount(m);
          setFileFolder('');
        }}
        files={snapshot.files}
        shares={snapshot.shares}
        trash={snapshot.trash}
        onAction={handleAction}
        onToast={showToast}
        onOpenStackEditor={(stackName, compose) => {
          if (!isAdmin) return;
          setPendingStackEditor(stackName);
          setPendingCompose(compose ?? null);
          openApp('stacks');
        }}
      />
    );
  };

  const globalModals = (
    <TabErrorBoundary label="全局弹窗">
      <Suspense fallback={null}>
        {searchOpen && snapshot && (
        <FileSearchModal
          mounts={snapshot.mounts}
          isAdmin={isAdmin}
          isDemo={isDemo}
          openWindows={layoutMode === 'sidebar' ? [] : openWindows}
          stacks={snapshot.stacks}
          containers={snapshot.containers ?? []}
          commands={paletteCommands}
          initialMode="all"
          onClose={() => setSearchOpen(false)}
          onNavigate={(m, path) => {
            setMount(m);
            setFileFolder(path);
            setFileSection('files');
            setFileNavSeq((n) => n + 1);
            openApp('files', m);
          }}
          onOpenApp={(id) => openApp(id)}
          onOpenFilesSection={(sec) => {
            setFileSection(sec);
            setFileNavSeq((n) => n + 1);
            openApp('files');
          }}
          onOpenStacksTab={(tab) => {
            setPendingStacksTab(tab);
            setPendingStacksTabSeq((n) => n + 1);
            openApp('stacks');
          }}
          onOpenSettingsTab={(tab) => {
            setPendingSettingsTab(tab);
            openApp('settings');
          }}
          onFocusWindow={(id) => (layoutMode === 'sidebar' ? openApp(id) : focusWindow(id))}
          onRunCommand={handleRunCommand}
          onOpenShortcuts={() => setShortcutsOpen(true)}
          onAction={handleAction}
          onToast={showToast}
          onOpenStackEditor={(name, compose) => {
            if (!isAdmin) return;
            setPendingStackEditor(name);
            setPendingCompose(compose ?? null);
            openApp('stacks');
            setSearchOpen(false);
          }}
          onShare={setGlobalShare}
        />
      )}
      {shortcutsOpen && (
        <ShortcutsModal onClose={() => setShortcutsOpen(false)} />
      )}
      {globalShare && snapshot && (
        <FileActionModal
          mode="share"
          files={[globalShare]}
          mounts={snapshot.mounts}
          mountId={globalShare.mount}
          folder={globalShare.folder}
          onClose={() => setGlobalShare(null)}
          onDone={() => {
            if (authUser) void refreshLive(authUser);
          }}
        />
      )}
        {activeModalTaskId && !isDemo && (
          <TaskDialog
            taskId={activeModalTaskId}
            onClose={() => setActiveModalTaskId(null)}
            onOpenTaskCenter={() => {
              setPendingTaskId(activeModalTaskId);
              setActiveModalTaskId(null);
              openApp('tasks');
            }}
          />
        )}
      </Suspense>
    </TabErrorBoundary>
  );

  const toastBanner = toast ? (
    <div
      role="status"
      className="fixed bottom-5 right-5 z-[700] max-w-sm rounded-2xl hd-sidebar px-4 py-2.5 text-xs font-medium shadow-[var(--shadow-md)]"
    >
      {toast}
    </div>
  ) : null;

  if (layoutMode === 'sidebar') {
    const showTerm = isAdmin && classicTermMounted;
    const activeClassic = normalizeClassicPage(classicPage);
    return (
      <>
        <ClassicSidebarShell
          activePage={activeClassic}
          isAdmin={isAdmin}
          isDemo={isDemo}
          status={status}
          snapshot={snapshot}
          storagePools={storagePools}
          activeTaskCount={activeTaskCount}
          tasks={tasks}
          authUser={authUser}
          avatarVer={avatarVer}
          avatarMissing={avatarMissing}
          onAvatarError={() => setAvatarMissing(true)}
          onNavigate={(id) => openApp(id)}
          onInspectTask={(taskId) => setActiveModalTaskId(taskId)}
          onOpenSearch={() => setSearchOpen(true)}
          onLogout={() => void handleLogout()}
          onToast={showToast}
        >
          {showTerm && (
            <div
              className="flex-1 min-h-0 flex flex-col overflow-hidden"
              hidden={activeClassic !== 'terminal'}
              aria-hidden={activeClassic !== 'terminal' ? 'true' : undefined}
              style={activeClassic !== 'terminal' ? { display: 'none' } : undefined}
            >
              <WindowVisibilityContext.Provider value={activeClassic === 'terminal'}>
                <Suspense
                  fallback={
                    <div className="p-6 text-sm text-[var(--fg-2)]">正在加载页面…</div>
                  }
                >
                  <TabErrorBoundary label="终端">{renderAppContent('terminal')}</TabErrorBoundary>
                </Suspense>
              </WindowVisibilityContext.Provider>
            </div>
          )}
          {activeClassic !== 'terminal' && (
            <div className="flex-1 min-h-0 flex flex-col overflow-hidden">
              <WindowVisibilityContext.Provider value={true}>
                <Suspense
                  fallback={
                    <div className="p-6 text-sm text-[var(--fg-2)]">正在加载页面…</div>
                  }
                >
                  <TabErrorBoundary key={activeClassic} label={getAppDef(activeClassic)?.name}>
                    {renderAppContent(activeClassic)}
                  </TabErrorBoundary>
                </Suspense>
              </WindowVisibilityContext.Provider>
            </div>
          )}
        </ClassicSidebarShell>
        {globalModals}
        {toastBanner}
      </>
    );
  }

  return (
    <div
      className="hd-desktop-root select-none"
      onClick={() => {
        setMenuOpen(false);
        setCtxMenu(null);
      }}
      onContextMenu={(e) => {
        const target = e.target as HTMLElement;
        if (target.closest('.hd-os-window, .hd-os-topbar, .hd-os-menu, .hd-os-widget, .hd-os-icon')) {
          return;
        }
        e.preventDefault();
        setMenuOpen(false);
        openShortcutMenu('empty', undefined, e.clientX, e.clientY);
      }}
    >
      {/* Wallpaper (default silk image or lightweight CSS gradient preset) */}
      {activeWallpaper.image ? (
        <img
          src={activeWallpaper.image}
          alt=""
          draggable={false}
          className="hd-desktop-wallpaper"
        />
      ) : (
        <div
          aria-hidden="true"
          className="hd-desktop-wallpaper"
          style={{ background: activeWallpaper.css }}
        />
      )}
      <div className="hd-desktop-vignette" aria-hidden="true" />

      {/* Top Floating Glass Bar + Dynamic Taskbar */}
      <DesktopTopBar
        menuOpen={menuOpen}
        isDemo={isDemo}
        activeTaskCount={activeTaskCount}
        tasks={tasks}
        windows={openWindows}
        focusedWinId={focusedWinId}
        authUser={authUser}
        avatarVer={avatarVer}
        avatarMissing={avatarMissing}
        onAvatarError={() => setAvatarMissing(true)}
        onToggleMenu={() => setMenuOpen((o) => !o)}
        onShowDesktop={handleShowDesktop}
        onTaskClick={handleTaskClick}
        onTaskClose={closeWindow}
        onOpenTasks={() => openApp('tasks')}
        onInspectTask={(taskId) => setActiveModalTaskId(taskId)}
        onOpenSettings={() => openApp('settings')}
        onOpenSearch={() => setSearchOpen(true)}
        onLogout={() => void handleLogout()}
        onToast={showToast}
      />

      {/* Desktop Icons (column-first flow, single-click to open, drag to reorder, right-click to remove) */}
      <nav aria-label="桌面应用" className="hd-os-grid">
        {desktopApps.map((app) => (
          <button
            key={app.id}
            type="button"
            draggable
            onDragStart={(e) => {
              setDragPinId(app.id);
              try {
                e.dataTransfer.effectAllowed = 'move';
                e.dataTransfer.setData('text/plain', app.id);
              } catch {
                /* ignore synthetic drag events */
              }
            }}
            onDragOver={(e) => {
              if (!dragPinId || dragPinId === app.id) return;
              e.preventDefault();
              setDragOverPinId(app.id);
            }}
            onDragLeave={() => {
              setDragOverPinId((cur) => (cur === app.id ? null : cur));
            }}
            onDrop={(e) => {
              e.preventDefault();
              const fromId = dragPinId;
              setDragPinId(null);
              setDragOverPinId(null);
              if (fromId && fromId !== app.id) {
                setDesktopPins((prev) => reorderPins(prev, fromId, app.id));
              }
            }}
            onDragEnd={() => {
              setDragPinId(null);
              setDragOverPinId(null);
            }}
            onClick={(e) => {
              e.stopPropagation();
              setMenuOpen(false);
              setCtxMenu(null);
              openApp(app.id);
            }}
            onContextMenu={(e) => {
              e.preventDefault();
              e.stopPropagation();
              setMenuOpen(false);
              openShortcutMenu('desktop', app.id, e.clientX, e.clientY);
            }}
            title={`打开${app.name}`}
            className={`hd-os-icon ${dragOverPinId === app.id ? 'is-drag-over' : ''}`}
          >
            <span className="hd-os-icon-glyph">
              <DesktopAppIcon id={app.id} />
            </span>
            <span className="hd-os-icon-label">{app.name}</span>
          </button>
        ))}
      </nav>

      {/* Mobile (< 768px) compact status summary strip */}
      {!hasVisibleWindow && (
        <MobileStatusStrip
          isAdmin={isAdmin}
          snapshot={snapshot}
          storagePools={storagePools}
          onOpenApp={(id) => openApp(id)}
        />
      )}

      {/* Right-Side Unified Frosted System Status Widget (desktop viewport only) */}
      {isDesktopViewport && (
        <SystemWidget
          visible={showDesktopWidget}
          live={!isDemo}
          isAdmin={isAdmin}
          status={status}
          snapshot={snapshot}
          hardware={hardware}
          storagePools={storagePools}
          onOpenApp={(id) => openApp(id)}
        />
      )}

      {/* Main Menu Launchpad */}
      <MainMenu
        open={menuOpen}
        isAdmin={isAdmin}
        isDemo={isDemo}
        authUser={authUser}
        isDark={isDark}
        avatarVer={avatarVer}
        avatarMissing={avatarMissing}
        onAvatarError={() => setAvatarMissing(true)}
        onOpenApp={(id) => openApp(id)}
        onIconContextMenu={(id, x, y) => openShortcutMenu('menu', id, x, y)}
        onToggleTheme={toggleTheme}
        onLogout={() => void handleLogout()}
        onClose={() => setMenuOpen(false)}
      />

      {/* Window Snap Preview Highlight */}
      {snapPreview && (
        <div
          aria-hidden="true"
          className={`hd-os-snap-preview is-${snapPreview}`}
        />
      )}

      {/* Multi-Window Layer (Auto-Maximize on Open, Minimized Windows Stay Mounted) */}
      <div className="absolute inset-0 pointer-events-none z-40">
        {openWindows.map((win) => {
          const occluded = openWindows.some(
            (other) => !other.minimized && other.maximized && other.zIndex > win.zIndex,
          );
          return (
          <DesktopWindow
            key={win.id}
            win={win}
            focused={focusedWinId === win.id}
            occluded={occluded}
            onFocus={() => focusWindow(win.id)}
            onMinimize={() => minimizeWindow(win.id)}
            onToggleMaximize={() => toggleMaximizeWindow(win.id)}
            onClose={() => closeWindow(win.id)}
            onMove={(x, y) => moveWindow(win.id, x, y)}
            onResize={(w, h) => resizeWindow(win.id, w, h)}
            onSnapPreview={setSnapPreview}
            onSnap={(zone) => snapWindow(win.id, zone)}
          >
            <div className="flex-1 min-h-0 overflow-hidden select-text">
              <Suspense
                fallback={
                  <div className="p-6 text-sm text-[var(--fg-2)]">正在加载页面…</div>
                }
              >
                <TabErrorBoundary key={win.id} label={getAppDef(win.id)?.name}>
                  {renderAppContent(win.id)}
                </TabErrorBoundary>
              </Suspense>
            </div>
          </DesktopWindow>
          );
        })}
      </div>

      {/* Global Modals */}
      {globalModals}

      {/* Shortcut & Desktop Context Menu */}
      {ctxMenu && (
        <div
          role="menu"
          onClick={(e) => e.stopPropagation()}
          onContextMenu={(e) => e.preventDefault()}
          style={{ left: `${ctxMenu.x}px`, top: `${ctxMenu.y}px` }}
          className="hd-os-ctx-menu"
        >
          {ctxMenu.source === 'desktop' && ctxMenu.appId ? (
            <button
              type="button"
              role="menuitem"
              onClick={() => removeFromDesktop(ctxMenu.appId!)}
              className="hd-os-ctx-item is-danger"
            >
              删除快捷方式
            </button>
          ) : ctxMenu.source === 'menu' && ctxMenu.appId ? (
            <button
              type="button"
              role="menuitem"
              disabled={desktopPins.includes(ctxMenu.appId)}
              onClick={() => addToDesktop(ctxMenu.appId!)}
              className="hd-os-ctx-item"
            >
              添加到桌面
            </button>
          ) : (
            <>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  setPendingSettingsTab('appearance');
                  openApp('settings');
                }}
                className="hd-os-ctx-item"
              >
                外观与壁纸
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  resetDesktopLayout();
                  showToast('已重置桌面图标与布局');
                }}
                className="hd-os-ctx-item"
              >
                重置桌面布局
              </button>
            </>
          )}
        </div>
      )}

      {/* Toast */}
      {toastBanner}
    </div>
  );
}
