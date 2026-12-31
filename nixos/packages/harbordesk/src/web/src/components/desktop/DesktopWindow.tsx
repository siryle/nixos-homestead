import { useEffect, useRef, type PointerEvent as ReactPointerEvent, type ReactNode } from 'react';
import { Minus, Square, X } from 'lucide-react';
import type { PageId } from '../../types';
import { DesktopAppIcon } from './desktopApps';
import { WindowVisibilityContext } from './WindowVisibilityContext';

export type SnapZone = 'left' | 'right' | 'max' | null;

export interface DesktopWinState {
  id: PageId;
  title: string;
  maximized: boolean;
  minimized: boolean;
  zIndex: number;
  x: number;
  y: number;
  w: number;
  h: number;
}

interface DesktopWindowProps {
  win: DesktopWinState;
  focused: boolean;
  occluded?: boolean;
  onFocus: () => void;
  onMinimize: () => void;
  onToggleMaximize: () => void;
  onClose: () => void;
  onMove: (x: number, y: number) => void;
  onResize: (w: number, h: number) => void;
  onSnapPreview?: (zone: SnapZone) => void;
  onSnap?: (zone: Exclude<SnapZone, null>) => void;
  children: ReactNode;
}

function RestoreIcon() {
  return (
    <svg width="11" height="11" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.3" strokeLinejoin="round" aria-hidden="true">
      <rect x="2" y="4" width="6" height="6" rx="1" />
      <path d="M4 4V2.8a.8.8 0 0 1 .8-.8h4.4a.8.8 0 0 1 .8.8v4.4a.8.8 0 0 1-.8.8H8" />
    </svg>
  );
}

function detectSnapZone(clientX: number, clientY: number): SnapZone {
  if (typeof window === 'undefined' || window.innerWidth < 768) return null;
  if (clientY <= 12) return 'max';
  if (clientX <= 16) return 'left';
  if (clientX >= window.innerWidth - 16) return 'right';
  return null;
}

export function DesktopWindow({
  win,
  focused,
  occluded = false,
  onFocus,
  onMinimize,
  onToggleMaximize,
  onClose,
  onMove,
  onResize,
  onSnapPreview,
  onSnap,
  children,
}: DesktopWindowProps) {
  const dragRef = useRef<{ dx: number; dy: number; snap: SnapZone } | null>(null);
  const resizeRef = useRef<{ sx: number; sy: number; sw: number; sh: number } | null>(null);
  const rafRef = useRef<number | null>(null);
  const pendingRef = useRef<(() => void) | null>(null);
  const sectionRef = useRef<HTMLElement>(null);

  useEffect(() => {
    const el = sectionRef.current;
    if (!el) return;
    if (win.minimized) el.setAttribute('inert', '');
    else el.removeAttribute('inert');
  }, [win.minimized]);

  useEffect(() => {
    return () => {
      if (rafRef.current != null) {
        window.cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
      pendingRef.current = null;
    };
  }, []);

  const scheduleFrame = (fn: () => void) => {
    pendingRef.current = fn;
    if (rafRef.current != null) return;
    rafRef.current = window.requestAnimationFrame(() => {
      rafRef.current = null;
      const run = pendingRef.current;
      pendingRef.current = null;
      run?.();
    });
  };

  const clearPendingFrame = () => {
    if (rafRef.current != null) {
      window.cancelAnimationFrame(rafRef.current);
      rafRef.current = null;
    }
    pendingRef.current = null;
  };

  const handleTitlePointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if ((e.target as HTMLElement).closest('button')) return;
    if (win.maximized || window.innerWidth < 768) return;
    onFocus();
    dragRef.current = { dx: e.clientX - win.x, dy: e.clientY - win.y, snap: null };
    try {
      e.currentTarget.setPointerCapture(e.pointerId);
    } catch {
      /* synthetic pointer events may not have active capture */
    }
  };

  const handleTitlePointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current;
    if (!drag) return;
    const clientX = e.clientX;
    const clientY = e.clientY;
    const snap = detectSnapZone(clientX, clientY);
    if (snap !== drag.snap) {
      drag.snap = snap;
      onSnapPreview?.(snap);
    }
    scheduleFrame(() => {
      if (!dragRef.current) return;
      const nx = Math.max(8, Math.min(window.innerWidth - 160, clientX - drag.dx));
      const ny = Math.max(44, Math.min(window.innerHeight - 64, clientY - drag.dy));
      onMove(nx, ny);
    });
  };

  const finishDrag = (applySnap: boolean) => {
    const drag = dragRef.current;
    dragRef.current = null;
    clearPendingFrame();
    const snap = drag?.snap ?? null;
    onSnapPreview?.(null);
    if (applySnap && snap && onSnap) {
      onSnap(snap);
    }
  };

  const handleResizePointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (win.maximized || window.innerWidth < 768) return;
    e.stopPropagation();
    onFocus();
    resizeRef.current = { sx: e.clientX, sy: e.clientY, sw: win.w, sh: win.h };
    try {
      e.currentTarget.setPointerCapture(e.pointerId);
    } catch {
      /* synthetic pointer events may not have active capture */
    }
  };

  const handleResizePointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    const rz = resizeRef.current;
    if (!rz) return;
    const clientX = e.clientX;
    const clientY = e.clientY;
    scheduleFrame(() => {
      if (!resizeRef.current) return;
      const nw = Math.max(480, Math.min(window.innerWidth - win.x - 8, rz.sw + (clientX - rz.sx)));
      const nh = Math.max(320, Math.min(window.innerHeight - win.y - 8, rz.sh + (clientY - rz.sy)));
      onResize(nw, nh);
    });
  };

  const finishResize = () => {
    resizeRef.current = null;
    clearPendingFrame();
  };

  const floatingStyle = win.maximized
    ? undefined
    : {
        left: `${win.x}px`,
        top: `${win.y}px`,
        width: `${win.w}px`,
        height: `${win.h}px`,
      };

  return (
    <section
      ref={sectionRef}
      role="region"
      aria-label={win.title}
      data-window-id={win.id}
      aria-hidden={win.minimized || undefined}
      hidden={win.minimized || undefined}
      onPointerDown={onFocus}
      style={{
        zIndex: win.zIndex,
        display: win.minimized ? 'none' : undefined,
        ...floatingStyle,
      }}
      className={`hd-os-window pointer-events-auto flex flex-col overflow-hidden ${
        win.maximized ? 'hd-os-window-max' : 'hd-os-window-float'
      } ${focused && !win.minimized ? 'is-focused' : ''}`}
    >
      {/* Window Title Bar */}
      <div
        onPointerDown={handleTitlePointerDown}
        onPointerMove={handleTitlePointerMove}
        onPointerUp={() => finishDrag(true)}
        onPointerCancel={() => finishDrag(false)}
        onDoubleClick={(e) => {
          if ((e.target as HTMLElement).closest('button')) return;
          if (window.innerWidth >= 768) onToggleMaximize();
        }}
        className="hd-os-win-titlebar flex items-center justify-between gap-2 px-3 shrink-0 select-none"
      >
        <div className="flex items-center gap-2 min-w-0">
          <div className="w-[18px] h-[18px] shrink-0">
            <DesktopAppIcon id={win.id} />
          </div>
          <span className="text-[12.5px] font-semibold tracking-tight text-[var(--fg)] truncate">
            {win.title}
          </span>
        </div>
        <div className="flex items-center gap-1 shrink-0">
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              onMinimize();
            }}
            title="最小化"
            aria-label={`最小化 ${win.title}`}
            className="hd-os-win-ctrl"
          >
            <Minus className="w-3.5 h-3.5" strokeWidth={1.75} />
          </button>
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              onToggleMaximize();
            }}
            title={win.maximized ? '还原为浮窗' : '最大化'}
            aria-label={win.maximized ? `还原 ${win.title}` : `最大化 ${win.title}`}
            className="hd-os-win-ctrl hidden md:inline-grid"
          >
            {win.maximized ? <RestoreIcon /> : <Square className="w-[11px] h-[11px]" strokeWidth={1.65} />}
          </button>
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              onClose();
            }}
            title="关闭"
            aria-label={`关闭 ${win.title}`}
            className="hd-os-win-ctrl is-close"
          >
            <X className="w-3.5 h-3.5" strokeWidth={1.75} />
          </button>
        </div>
      </div>

      {/* Window Content (stays mounted while minimized to preserve PTY/state) */}
      <div className="flex-1 min-h-0 flex flex-col overflow-hidden bg-[var(--surface-solid)]">
        <WindowVisibilityContext.Provider value={!win.minimized && !occluded}>
          {children}
        </WindowVisibilityContext.Provider>
      </div>

      {/* Floating Resize Grip */}
      {!win.maximized && (
        <div
          onPointerDown={handleResizePointerDown}
          onPointerMove={handleResizePointerMove}
          onPointerUp={finishResize}
          onPointerCancel={finishResize}
          className="hidden md:block absolute bottom-0 right-0 w-3.5 h-3.5 cursor-nwse-resize"
          aria-hidden="true"
        />
      )}
    </section>
  );
}
