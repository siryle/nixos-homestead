import type { PageId, ThemeMode } from '../types';

export const THEME_KEY = 'harbordesk-theme';
export const WALLPAPER_KEY = 'harbordesk-wallpaper';
export const DESKTOP_PINS_KEY = 'harbordesk-desktop-pins';
export const WIDGET_KEY = 'harbordesk-widget-open';
export const LAYOUT_MODE_KEY = 'harbordesk-ui-layout';

export type LayoutMode = 'desktop' | 'sidebar';
export type WallpaperId = 'silk' | 'canyon' | 'harbor' | 'aurora';

export function isLayoutMode(val: unknown): val is LayoutMode {
  return val === 'desktop' || val === 'sidebar';
}

export function loadLayoutMode(): LayoutMode {
  try {
    const raw = window.localStorage.getItem(LAYOUT_MODE_KEY);
    return isLayoutMode(raw) ? raw : 'desktop';
  } catch {
    return 'desktop';
  }
}

export function saveLayoutMode(mode: LayoutMode): void {
  try {
    window.localStorage.setItem(LAYOUT_MODE_KEY, mode);
  } catch {
    /* Storage may be blocked */
  }
}

export interface WallpaperPreset {
  id: WallpaperId;
  name: string;
  desc: string;
  image?: string;
  css: string;
  swatch: string;
}

export const WALLPAPER_PRESETS: readonly WallpaperPreset[] = [
  {
    id: 'silk',
    name: '柔光绸面',
    desc: '默认高清丝绸光影壁纸',
    image: '/wallpaper-silk.webp',
    css: 'linear-gradient(135deg, #10192b 0%, #1d2d4a 52%, #0c1220 100%)',
    swatch: 'linear-gradient(135deg, #3b4b6b 0%, #18233a 55%, #0e172a 100%)',
  },
  {
    id: 'canyon',
    name: '暖雾峡谷',
    desc: '琥珀暮光与冷岩层次（纯 CSS）',
    css: 'radial-gradient(ellipse 80% 60% at 78% 18%, rgba(251, 146, 60, 0.38) 0%, transparent 62%), radial-gradient(ellipse 70% 55% at 18% 82%, rgba(56, 189, 248, 0.22) 0%, transparent 60%), linear-gradient(160deg, #1f1928 0%, #2b2135 45%, #161d2e 100%)',
    swatch: 'linear-gradient(145deg, #fb923c 0%, #6d3b47 50%, #1e293b 100%)',
  },
  {
    id: 'harbor',
    name: '海港暮色',
    desc: '深海蓝与微光天际线（纯 CSS）',
    css: 'radial-gradient(ellipse 85% 58% at 24% 20%, rgba(56, 189, 248, 0.30) 0%, transparent 58%), radial-gradient(ellipse 65% 55% at 80% 78%, rgba(99, 102, 241, 0.28) 0%, transparent 62%), linear-gradient(155deg, #0b1628 0%, #102542 48%, #0a1220 100%)',
    swatch: 'linear-gradient(145deg, #38bdf8 0%, #1d4ed8 52%, #0b1628 100%)',
  },
  {
    id: 'aurora',
    name: '静谧极光',
    desc: '青翠与靛蓝柔和光幕（纯 CSS）',
    css: 'radial-gradient(ellipse 75% 50% at 30% 24%, rgba(52, 211, 153, 0.30) 0%, transparent 60%), radial-gradient(ellipse 70% 55% at 74% 30%, rgba(96, 165, 250, 0.28) 0%, transparent 62%), radial-gradient(ellipse 65% 50% at 55% 85%, rgba(167, 139, 250, 0.22) 0%, transparent 60%), linear-gradient(165deg, #09151e 0%, #0f1c2e 55%, #0c1220 100%)',
    swatch: 'linear-gradient(145deg, #34d399 0%, #3b82f6 52%, #6366f1 100%)',
  },
];

export function isWallpaperId(val: unknown): val is WallpaperId {
  return val === 'silk' || val === 'canyon' || val === 'harbor' || val === 'aurora';
}

export function getWallpaperPreset(id: WallpaperId): WallpaperPreset {
  return WALLPAPER_PRESETS.find((w) => w.id === id) ?? WALLPAPER_PRESETS[0];
}

export function loadWallpaper(): WallpaperId {
  try {
    const raw = window.localStorage.getItem(WALLPAPER_KEY);
    return isWallpaperId(raw) ? raw : 'silk';
  } catch {
    return 'silk';
  }
}

export function saveWallpaper(id: WallpaperId): void {
  try {
    window.localStorage.setItem(WALLPAPER_KEY, id);
  } catch {
    /* Storage may be blocked */
  }
}

export function loadThemeMode(): ThemeMode {
  try {
    const saved = window.localStorage.getItem(THEME_KEY);
    return saved === 'light' || saved === 'dark' || saved === 'system' ? saved : 'system';
  } catch {
    return 'system';
  }
}

export function resolveIsDark(theme: ThemeMode, prefersDark: boolean): boolean {
  return theme === 'dark' || (theme === 'system' && prefersDark);
}

export function syncThemeColorMeta(isDark: boolean): void {
  if (typeof document === 'undefined') return;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute('content', isDark ? '#1c1e22' : '#2563EB');
  }
}

export function dedupePins(pins: readonly PageId[]): PageId[] {
  return Array.from(new Set(pins));
}

export function reorderPins(
  pins: readonly PageId[],
  fromId: PageId,
  toId: PageId,
): PageId[] {
  if (fromId === toId) return dedupePins(pins);
  const list = dedupePins(pins);
  const fromIdx = list.indexOf(fromId);
  const toIdx = list.indexOf(toId);
  if (fromIdx < 0 || toIdx < 0) return list;
  const next = list.slice();
  const [moved] = next.splice(fromIdx, 1);
  next.splice(toIdx, 0, moved);
  return next;
}

export function loadDesktopPins(defaults: PageId[]): PageId[] {
  try {
    const raw = window.localStorage.getItem(DESKTOP_PINS_KEY);
    if (!raw) return dedupePins(defaults);
    const parsed = JSON.parse(raw);
    if (Array.isArray(parsed)) {
      return dedupePins(parsed.filter((x): x is PageId => typeof x === 'string'));
    }
    return dedupePins(defaults);
  } catch {
    return dedupePins(defaults);
  }
}
