import { useEffect, useMemo, useRef, useState } from 'react';

export interface VirtualWindowOptions {
  totalCount: number;
  rowHeight: number;
  scrollTop: number;
  viewportHeight: number;
  overscan?: number;
  threshold?: number;
}

export interface VirtualWindow {
  virtualized: boolean;
  startIndex: number;
  endIndex: number;
  totalHeight: number;
  offsetTop: number;
  paddingTop: number;
  paddingBottom: number;
}

export const DEFAULT_VIRTUAL_THRESHOLD = 80;
export const DEFAULT_VIRTUAL_OVERSCAN = 8;

export function computeVirtualWindow({
  totalCount,
  rowHeight,
  scrollTop,
  viewportHeight,
  overscan = DEFAULT_VIRTUAL_OVERSCAN,
  threshold = DEFAULT_VIRTUAL_THRESHOLD,
}: VirtualWindowOptions): VirtualWindow {
  const safeCount = Math.max(0, Math.floor(totalCount));
  const safeRowHeight = Math.max(1, rowHeight);
  const totalHeight = safeCount * safeRowHeight;

  if (safeCount <= threshold) {
    return {
      virtualized: false,
      startIndex: 0,
      endIndex: safeCount,
      totalHeight,
      offsetTop: 0,
      paddingTop: 0,
      paddingBottom: 0,
    };
  }

  const safeScrollTop = Math.max(0, scrollTop);
  const safeViewport = Math.max(safeRowHeight, viewportHeight);
  const safeOverscan = Math.max(0, Math.floor(overscan));

  const visibleStart = Math.floor(safeScrollTop / safeRowHeight);
  const visibleEnd = Math.ceil((safeScrollTop + safeViewport) / safeRowHeight);

  const startIndex = Math.max(0, Math.min(safeCount, visibleStart - safeOverscan));
  const endIndex = Math.max(startIndex, Math.min(safeCount, visibleEnd + safeOverscan));

  const paddingTop = startIndex * safeRowHeight;
  const paddingBottom = Math.max(0, (safeCount - endIndex) * safeRowHeight);

  return {
    virtualized: true,
    startIndex,
    endIndex,
    totalHeight,
    offsetTop: paddingTop,
    paddingTop,
    paddingBottom,
  };
}

export interface UseVirtualListOptions {
  rowHeight: number;
  overscan?: number;
  threshold?: number;
  enabled?: boolean;
  defaultViewportHeight?: number;
}

export function useVirtualList<T>(
  items: readonly T[],
  {
    rowHeight,
    overscan = DEFAULT_VIRTUAL_OVERSCAN,
    threshold = DEFAULT_VIRTUAL_THRESHOLD,
    enabled = true,
    defaultViewportHeight = 640,
  }: UseVirtualListOptions,
) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(defaultViewportHeight);
  const shouldObserve = enabled && items.length > threshold;

  useEffect(() => {
    if (!shouldObserve) return;
    const el = containerRef.current;
    if (!el) return;

    const updateSize = () => {
      if (el.clientHeight > 0) {
        setViewportHeight(el.clientHeight);
      }
    };
    const onScroll = () => {
      setScrollTop(el.scrollTop);
    };

    updateSize();
    onScroll();
    el.addEventListener('scroll', onScroll, { passive: true });

    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(updateSize);
      ro.observe(el);
    } else if (typeof window !== 'undefined') {
      window.addEventListener('resize', updateSize);
    }

    return () => {
      el.removeEventListener('scroll', onScroll);
      ro?.disconnect();
      if (!ro && typeof window !== 'undefined') {
        window.removeEventListener('resize', updateSize);
      }
    };
  }, [shouldObserve]);

  const effectiveThreshold = enabled ? threshold : Number.POSITIVE_INFINITY;
  const windowState = useMemo(
    () =>
      computeVirtualWindow({
        totalCount: items.length,
        rowHeight,
        scrollTop,
        viewportHeight,
        overscan,
        threshold: effectiveThreshold,
      }),
    [items.length, rowHeight, scrollTop, viewportHeight, overscan, effectiveThreshold],
  );

  const visibleItems = useMemo(
    () =>
      windowState.virtualized
        ? items.slice(windowState.startIndex, windowState.endIndex)
        : items,
    [items, windowState.virtualized, windowState.startIndex, windowState.endIndex],
  );

  return {
    containerRef,
    visibleItems,
    ...windowState,
  };
}
