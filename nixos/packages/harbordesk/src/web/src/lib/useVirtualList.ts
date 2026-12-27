import { useEffect, useMemo, useRef, useState } from 'react';

export interface VirtualWindowOptions {
  totalCount: number;
  rowHeight: number;
  scrollTop: number;
  viewportHeight: number;
  overscan?: number;
  threshold?: number;
  headerOffset?: number;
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
  headerOffset = 0,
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

  const safeOffset = Math.max(0, headerOffset);
  const safeScrollTop = Math.max(0, scrollTop - safeOffset);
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
  resetKey?: string | number;
  headerOffset?: number;
}

export function useVirtualList<T>(
  items: readonly T[],
  {
    rowHeight,
    overscan = DEFAULT_VIRTUAL_OVERSCAN,
    threshold = DEFAULT_VIRTUAL_THRESHOLD,
    enabled = true,
    defaultViewportHeight = 640,
    resetKey,
    headerOffset = 0,
  }: UseVirtualListOptions,
) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(defaultViewportHeight);
  const [measuredOffset, setMeasuredOffset] = useState(headerOffset);
  const [measuredRowHeight, setMeasuredRowHeight] = useState(rowHeight);
  const shouldObserve = enabled && items.length > threshold;

  useEffect(() => {
    setMeasuredRowHeight(rowHeight);
  }, [rowHeight]);

  useEffect(() => {
    setMeasuredOffset(headerOffset);
  }, [headerOffset]);

  useEffect(() => {
    const el = containerRef.current;
    if (el) {
      el.scrollTop = 0;
    }
    setScrollTop(0);
  }, [resetKey]);

  useEffect(() => {
    if (!shouldObserve) return;
    const el = containerRef.current;
    if (!el) return;

    const measure = () => {
      if (el.clientHeight > 0) {
        setViewportHeight(el.clientHeight);
      }
      const tbody = el.querySelector('tbody');
      if (tbody && typeof el.getBoundingClientRect === 'function') {
        const elRect = el.getBoundingClientRect();
        const bodyRect = tbody.getBoundingClientRect();
        const offset = Math.max(0, bodyRect.top - elRect.top + el.scrollTop);
        if (Number.isFinite(offset)) {
          setMeasuredOffset(offset);
        }
        const sampleRow = tbody.querySelector('tr[data-virtual-row="true"]');
        if (sampleRow) {
          const h = sampleRow.getBoundingClientRect().height;
          if (Number.isFinite(h) && h >= 16) {
            setMeasuredRowHeight(h);
          }
        }
      }
    };
    const onScroll = () => {
      setScrollTop(el.scrollTop);
    };

    measure();
    onScroll();
    el.addEventListener('scroll', onScroll, { passive: true });

    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(measure);
      ro.observe(el);
    } else if (typeof window !== 'undefined') {
      window.addEventListener('resize', measure);
    }

    return () => {
      el.removeEventListener('scroll', onScroll);
      ro?.disconnect();
      if (!ro && typeof window !== 'undefined') {
        window.removeEventListener('resize', measure);
      }
    };
  }, [shouldObserve, resetKey]);

  const effectiveThreshold = enabled ? threshold : Number.POSITIVE_INFINITY;
  const effectiveRowHeight = measuredRowHeight > 0 ? measuredRowHeight : rowHeight;
  const effectiveOffset = shouldObserve ? measuredOffset : 0;
  const windowState = useMemo(
    () =>
      computeVirtualWindow({
        totalCount: items.length,
        rowHeight: effectiveRowHeight,
        scrollTop,
        viewportHeight,
        overscan,
        threshold: effectiveThreshold,
        headerOffset: effectiveOffset,
      }),
    [items.length, effectiveRowHeight, scrollTop, viewportHeight, overscan, effectiveThreshold, effectiveOffset],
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
