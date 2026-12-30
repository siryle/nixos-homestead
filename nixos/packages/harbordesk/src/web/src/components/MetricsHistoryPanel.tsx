import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useState,
  type KeyboardEvent,
  type MouseEvent,
} from 'react';
import { Activity, Fan, Gauge, HardDrive, Network, RefreshCw, Thermometer } from 'lucide-react';
import { request } from '../api';
import { formatBytes } from '../lib/format';
import { buttonClass } from './ManagementUI';

export interface MetricsHistoryPoint {
  at: number; // unix seconds
  cpuPct: number;
  memPct: number;
  load1: number;
  cpuTempC?: number | null;
  diskTempC?: number | null;
  fan1Rpm?: number | null;
  fan2Rpm?: number | null;
  netRxBps?: number | null;
  netTxBps?: number | null;
  diskReadBps?: number | null;
  diskWriteBps?: number | null;
  diskIops?: number | null;
}

export interface MetricsHistoryResponse {
  hours: number;
  intervalSec: number;
  points: MetricsHistoryPoint[];
}

export type RangeHours = 1 | 6 | 24 | 168 | 720;

export const METRICS_RANGE_OPTIONS: ReadonlyArray<readonly [RangeHours, string, string]> = [
  [1, '1 小时', '1h'],
  [6, '6 小时', '6h'],
  [24, '24 小时', '24h'],
  [168, '7 天', '7d'],
  [720, '30 天', '30d'],
];

export interface SeriesDef {
  key: string;
  label: string;
  color: string;
  unit: string;
  values: Array<number | null>;
  format: (v: number) => string;
}

const PAD_TOP = 2;

function toFiniteOrNull(v: unknown): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null;
}

export function normalizeUnixMs(unixSec: number): number {
  return unixSec * (unixSec > 1e12 ? 1 : 1000);
}

function formatShortTime(unixSec: number, hours: RangeHours): string {
  const d = new Date(normalizeUnixMs(unixSec));
  if (Number.isNaN(d.getTime())) return '—';
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  if (hours >= 24) {
    const mo = String(d.getMonth() + 1).padStart(2, '0');
    const da = String(d.getDate()).padStart(2, '0');
    return `${mo}-${da} ${hh}:${mm}`;
  }
  return `${hh}:${mm}`;
}

export function formatAxisTime(unixSec: number, hours: RangeHours): string {
  const d = new Date(normalizeUnixMs(unixSec));
  if (Number.isNaN(d.getTime())) return '';
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  if (hours >= 24) {
    return `${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${hh}:${mm}`;
  }
  return `${hh}:${mm}`;
}

export function latestMetricValue(values: Array<number | null>): number | null {
  for (let i = values.length - 1; i >= 0; i -= 1) {
    if (values[i] != null) return values[i];
  }
  return null;
}

function computeSeriesStats(values: Array<number | null>): { min: number; max: number; avg: number } | null {
  let min = Infinity;
  let max = -Infinity;
  let sum = 0;
  let count = 0;
  for (const v of values) {
    if (v != null && Number.isFinite(v)) {
      if (v < min) min = v;
      if (v > max) max = v;
      sum += v;
      count += 1;
    }
  }
  if (count === 0) return null;
  return { min, max, avg: sum / count };
}

function countValidPoints(series: SeriesDef[]): number {
  let maxValid = 0;
  for (const s of series) {
    let count = 0;
    for (const v of s.values) {
      if (v != null && Number.isFinite(v)) count += 1;
    }
    if (count > maxValid) maxValid = count;
  }
  return maxValid;
}

function clampCoord(val: number, lo: number, hi: number): number {
  return Math.max(lo, Math.min(hi, val));
}

function smoothSegmentPath(
  run: Array<{ x: number; y: number }>,
  minYCoord: number,
  maxYCoord: number,
): string {
  if (run.length < 2) return '';
  if (run.length === 2) {
    return `M${run[0].x.toFixed(1)},${run[0].y.toFixed(1)} L${run[1].x.toFixed(1)},${run[1].y.toFixed(1)}`;
  }
  let d = `M${run[0].x.toFixed(1)},${run[0].y.toFixed(1)}`;
  for (let i = 0; i < run.length - 1; i += 1) {
    const p0 = run[Math.max(0, i - 1)];
    const p1 = run[i];
    const p2 = run[i + 1];
    const p3 = run[Math.min(run.length - 1, i + 2)];
    const cp1x = p1.x + (p2.x - p0.x) / 6;
    const cp1y = clampCoord(p1.y + (p2.y - p0.y) / 6, minYCoord, maxYCoord);
    const cp2x = p2.x - (p3.x - p1.x) / 6;
    const cp2y = clampCoord(p2.y - (p3.y - p1.y) / 6, minYCoord, maxYCoord);
    d += ` C${cp1x.toFixed(1)},${cp1y.toFixed(1)} ${cp2x.toFixed(1)},${cp2y.toFixed(1)} ${p2.x.toFixed(1)},${p2.y.toFixed(1)}`;
  }
  return d;
}

function buildEdgePaths(
  values: Array<number | null>,
  minY: number,
  maxY: number,
  width: number,
  plotH: number,
): {
  lineSegments: string[];
  areaSegments: string[];
  isolatedPoints: Array<{ x: number; y: number }>;
  coords: Array<{ x: number; y: number } | null>;
} {
  const n = values.length;
  const spanY = Math.max(maxY - minY, 0.001);
  const maxYCoord = PAD_TOP + plotH;
  const coords: Array<{ x: number; y: number } | null> = values.map((v, i) => {
    if (v == null) return null;
    const x = n <= 1 ? width / 2 : (i / (n - 1)) * width;
    const ratio = (v - minY) / spanY;
    const y = PAD_TOP + (1 - Math.max(0, Math.min(1, ratio))) * plotH;
    return { x, y };
  });

  const lineSegments: string[] = [];
  const areaSegments: string[] = [];
  const isolatedPoints: Array<{ x: number; y: number }> = [];
  let run: Array<{ x: number; y: number }> = [];

  const flushRun = () => {
    if (run.length === 1) {
      isolatedPoints.push(run[0]);
    } else if (run.length >= 2) {
      const lineD = smoothSegmentPath(run, PAD_TOP, maxYCoord);
      lineSegments.push(lineD);
      areaSegments.push(
        `${lineD} L${run[run.length - 1].x.toFixed(1)},${maxYCoord.toFixed(1)} L${run[0].x.toFixed(1)},${maxYCoord.toFixed(1)} Z`,
      );
    }
    run = [];
  };

  for (const pt of coords) {
    if (pt) run.push(pt);
    else flushRun();
  }
  flushRun();

  return { lineSegments, areaSegments, isolatedPoints, coords };
}

function niceByteStep(maxVal: number, intervals: number): number {
  const safeIntervals = Math.max(1, intervals);
  const target = Math.max(maxVal, 1024) / safeIntervals;
  let unit = 1;
  while (unit < 1024 ** 4 && target / unit >= 1024) unit *= 1024;
  const scaled = target / unit;
  const mag = Math.pow(10, Math.floor(Math.log10(Math.max(scaled, 1))));
  const norm = scaled / mag;
  const nice = norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 5 ? 5 : 10;
  let step = nice * mag * unit;
  if (step >= unit * 1024 && unit < 1024 ** 4) {
    const nextUnit = unit * 1024;
    const nextScaled = target / nextUnit;
    const nextNice = nextScaled <= 1 ? 1 : nextScaled <= 2 ? 2 : nextScaled <= 5 ? 5 : 10;
    step = nextNice * nextUnit;
  }
  return step;
}

function niceDecimalStep(rawStep: number): number {
  const safe = Math.max(rawStep, 0.01);
  const mag = Math.pow(10, Math.floor(Math.log10(safe)));
  const norm = safe / mag;
  const nice = norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 2.5 ? 2.5 : norm <= 5 ? 5 : 10;
  return nice * mag;
}

function niceIntStep(rawStep: number): number {
  const safe = Math.max(rawStep, 1);
  const mag = Math.pow(10, Math.floor(Math.log10(safe)));
  const norm = safe / mag;
  const nice = norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 5 ? 5 : 10;
  return Math.max(1, Math.round(nice * mag));
}

function computeDynamicBounds(
  series: SeriesDef[],
  opts: {
    floorZero?: boolean;
    minSpan?: number;
    fixed?: [number, number];
    yTickCount?: number;
    tickMode?: 'default' | 'bytes' | 'load' | 'iops' | 'temp';
  },
): [number, number] {
  if (opts.fixed) return opts.fixed;
  let min = Infinity;
  let max = -Infinity;
  for (const s of series) {
    for (const v of s.values) {
      if (v != null && Number.isFinite(v)) {
        if (v < min) min = v;
        if (v > max) max = v;
      }
    }
  }
  if (!Number.isFinite(min) || !Number.isFinite(max)) {
    return [0, 100];
  }
  const intervals = Math.max(1, (opts.yTickCount ?? 4) - 1);
  const minSpan = opts.minSpan ?? 10;
  if (opts.tickMode === 'bytes') {
    const step = niceByteStep(Math.max(max * 1.05, minSpan), intervals);
    return [0, step * intervals];
  }
  if (opts.tickMode === 'load') {
    const rawStep = Math.max(max * 1.15, minSpan) / intervals;
    const step = niceDecimalStep(rawStep);
    return [0, Number((step * intervals).toFixed(2))];
  }
  if (opts.tickMode === 'iops') {
    const rawStep = Math.max(max * 1.15, minSpan) / intervals;
    const step = niceIntStep(rawStep);
    return [0, step * intervals];
  }
  if (opts.tickMode === 'temp') {
    const pad = Math.max((max - min) * 0.2, 2);
    const rawSpan = Math.max(max - min + pad * 2, minSpan);
    const step = niceIntStep(rawSpan / intervals);
    const loBase = Math.floor((min - pad) / step) * step;
    const lo = loBase < 0 && min >= 0 ? 0 : loBase;
    let hi = lo + step * intervals;
    while (hi < max + 1) hi += step;
    const adjustedLo = hi - step * intervals;
    return [adjustedLo < 0 && min >= 0 ? 0 : adjustedLo, hi];
  }
  if (opts.floorZero) {
    const top = Math.max(max * 1.18, minSpan);
    const step = minSpan >= 100 ? niceIntStep(top / intervals) : Math.ceil(top / intervals);
    return [0, step * intervals];
  }
  const pad = Math.max((max - min) * 0.2, 2);
  let lo = Math.floor(min - pad);
  let hi = Math.ceil(max + pad);
  if (hi - lo < minSpan) {
    const mid = (lo + hi) / 2;
    lo = Math.floor(mid - minSpan / 2);
    hi = Math.ceil(mid + minSpan / 2);
  }
  if (lo < 0 && min >= 0) lo = 0;
  return [lo, hi];
}

export function useMeasuredWidth(defaultWidth: number): [(node: HTMLDivElement | null) => void, number] {
  const [node, setNode] = useState<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(defaultWidth);

  useLayoutEffect(() => {
    if (!node) return;
    const update = (next: number) => {
      const rounded = Math.max(240, Math.round(next));
      setWidth((prev) => (Math.abs(prev - rounded) >= 2 ? rounded : prev));
    };
    const rectWidth = node.getBoundingClientRect?.().width ?? 0;
    const initial = rectWidth > 0 ? rectWidth : node.clientWidth;
    if (initial > 0) update(initial);
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) {
        if (entry.contentRect.width > 0) update(entry.contentRect.width);
      }
    });
    ro.observe(node);
    return () => ro.disconnect();
  }, [node]);

  return [setNode, width];
}

export function MiniSparkline({
  values,
  color,
  width = 52,
  height = 20,
}: {
  values: Array<number | null>;
  color: string;
  width?: number;
  height?: number;
}) {
  const clean = values.filter((v): v is number => v != null && Number.isFinite(v)).slice(-20);
  if (clean.length < 2) {
    return <span className="inline-block" style={{ width, height }} aria-hidden="true" />;
  }
  const min = Math.min(...clean);
  const max = Math.max(...clean);
  const span = Math.max(max - min, 1);
  const pts = clean
    .map((v, i) => {
      const x = (i / (clean.length - 1)) * (width - 2) + 1;
      const y = height - 2 - ((v - min) / span) * (height - 4);
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
  return (
    <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} className="shrink-0" aria-hidden="true">
      <polyline
        points={pts}
        fill="none"
        stroke={color}
        strokeWidth="1.6"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

export function MetricsRangeSelector({
  hours,
  onChange,
  loading,
  onRefresh,
  compact = false,
}: {
  hours: RangeHours;
  onChange: (h: RangeHours) => void;
  loading?: boolean;
  onRefresh?: () => void;
  compact?: boolean;
}) {
  return (
    <div className="flex flex-wrap items-center gap-2 shrink-0">
      <div
        role="group"
        aria-label="时间范围"
        className="inline-flex flex-wrap p-0.5 rounded-[9px] border border-[var(--border)] bg-[var(--surface-2)] items-center"
      >
        {METRICS_RANGE_OPTIONS.map(([h, fullLabel, shortLabel]) => {
          const active = hours === h;
          return (
            <button
              key={h}
              type="button"
              aria-pressed={active}
              onClick={() => onChange(h)}
              className={`h-7 px-2.5 rounded-[7px] text-xs font-medium cursor-pointer transition-colors whitespace-nowrap ${
                active
                  ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs'
                  : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
              }`}
            >
              {compact ? shortLabel : fullLabel}
            </button>
          );
        })}
      </div>
      {onRefresh && (
        <button
          type="button"
          disabled={loading}
          onClick={onRefresh}
          className={`inline-flex items-center gap-1.5 h-8 px-3 ${buttonClass}`}
        >
          <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
          刷新
        </button>
      )}
    </div>
  );
}

export interface EdgeChartCardProps {
  title: string;
  icon: typeof Activity;
  points: MetricsHistoryPoint[];
  hours: RangeHours;
  series: SeriesDef[];
  height?: number;
  defaultWidth?: number;
  xTickCount?: number;
  yTickCount?: number;
  fixedRange?: [number, number];
  floorZero?: boolean;
  minSpan?: number;
  tickMode?: 'default' | 'bytes' | 'load' | 'iops' | 'temp';
  emptySensorMessage?: string;
  tickUnit: string;
  formatTick?: (v: number) => string;
  summaryText?: string;
  headerControls?: React.ReactNode;
  hoverIndex: number | null;
  onHoverIndex: (idx: number | null) => void;
  showHoverHint?: boolean;
}

function formatSampleSpan(pts: MetricsHistoryPoint[]): string {
  if (pts.length < 2) return '';
  const diffSec = Math.max(0, pts[pts.length - 1].at - pts[0].at);
  const mins = Math.max(1, Math.round(diffSec / 60));
  if (mins < 60) return `已采样 ${mins} 分钟`;
  const hrs = mins / 60;
  if (hrs < 48) return `已采样 ${hrs.toFixed(hrs < 10 ? 1 : 0)} 小时`;
  return `已采样 ${Math.round(hrs / 24)} 天`;
}

export function EdgeChartCard({
  title,
  icon: Icon,
  points,
  hours,
  series,
  height = 164,
  defaultWidth = 420,
  xTickCount = 3,
  yTickCount = 4,
  fixedRange,
  floorZero,
  minSpan,
  tickMode,
  emptySensorMessage,
  tickUnit,
  formatTick,
  summaryText,
  headerControls,
  hoverIndex,
  onHoverIndex,
  showHoverHint = false,
}: EdgeChartCardProps) {
  const uid = useId().replace(/:/g, '');
  const [wrapRef, width] = useMeasuredWidth(defaultWidth);
  const plotH = Math.max(88, height - 28);

  // Auto-trim leading all-null points so newly tracked metrics (net/disk/IOPS)
  // fill the chart width instead of collapsing into a 1px line at the right edge.
  const { firstValidIdx, visiblePoints, visibleSeries, validCount } = useMemo(() => {
    let first = -1;
    for (let i = 0; i < points.length; i += 1) {
      if (series.some((s) => s.values[i] != null && Number.isFinite(s.values[i] as number))) {
        first = i;
        break;
      }
    }
    if (first < 0) {
      return {
        firstValidIdx: 0,
        visiblePoints: [] as MetricsHistoryPoint[],
        visibleSeries: series.map((s) => ({ ...s, values: [] as Array<number | null> })),
        validCount: 0,
      };
    }
    const slicedPoints = first > 0 ? points.slice(first) : points;
    const slicedSeries = first > 0 ? series.map((s) => ({ ...s, values: s.values.slice(first) })) : series;
    return {
      firstValidIdx: first,
      visiblePoints: slicedPoints,
      visibleSeries: slicedSeries,
      validCount: countValidPoints(slicedSeries),
    };
  }, [points, series]);

  const isTrimmed = firstValidIdx > 0 && visiblePoints.length >= 2;
  const [minY, maxY] = computeDynamicBounds(visibleSeries, {
    fixed: fixedRange,
    floorZero,
    minSpan,
    yTickCount,
    tickMode,
  });

  const built = useMemo(
    () => visibleSeries.map((s) => ({ ...s, ...buildEdgePaths(s.values, minY, maxY, width, plotH) })),
    [visibleSeries, minY, maxY, width, plotH],
  );

  // Ordered high -> low for the outside left Y-axis column.
  const ticksDesc = useMemo(() => {
    const count = Math.max(2, yTickCount);
    const out: number[] = [];
    for (let i = count - 1; i >= 0; i -= 1) {
      out.push(minY + ((maxY - minY) * i) / (count - 1));
    }
    return out;
  }, [minY, maxY, yTickCount]);

  const activeLocalIdx =
    hoverIndex != null &&
    hoverIndex >= firstValidIdx &&
    hoverIndex - firstValidIdx < visiblePoints.length
      ? hoverIndex - firstValidIdx
      : null;
  const hoverOutOfWindow = hoverIndex != null && activeLocalIdx == null;

  const activeX =
    activeLocalIdx != null && visiblePoints.length > 1
      ? (activeLocalIdx / (visiblePoints.length - 1)) * width
      : null;

  const statsSummary = useMemo(() => {
    if (summaryText) return summaryText;
    const primary = visibleSeries[0];
    if (!primary) return '';
    const st = computeSeriesStats(primary.values);
    if (!st) return '';
    const base = `${primary.label} 均值 ${primary.format(st.avg)}${primary.unit} · 峰值 ${primary.format(st.max)}${primary.unit} · 最低 ${primary.format(st.min)}${primary.unit}`;
    if (isTrimmed) {
      const span = formatSampleSpan(visiblePoints);
      return span ? `${base} · ${span}` : base;
    }
    return base;
  }, [visibleSeries, visiblePoints, isTrimmed, summaryText]);

  const xLabels = useMemo(() => {
    if (visiblePoints.length < 2) return [];
    const targetCount = Math.min(visiblePoints.length, Math.max(2, xTickCount));
    const labels: string[] = [];
    for (let k = 0; k < targetCount; k += 1) {
      const idx = Math.round((k / (targetCount - 1)) * (visiblePoints.length - 1));
      labels.push(formatAxisTime(visiblePoints[idx].at, hours));
    }
    return labels;
  }, [visiblePoints, xTickCount, hours]);

  function handleMouseMove(e: MouseEvent<SVGSVGElement>) {
    if (visiblePoints.length < 2) return;
    const rect = e.currentTarget.getBoundingClientRect();
    if (!rect || rect.width <= 0) return;
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const localIdx = Math.round(ratio * (visiblePoints.length - 1));
    onHoverIndex(firstValidIdx + localIdx);
  }

  function handleKeyDown(e: KeyboardEvent<SVGSVGElement>) {
    if (visiblePoints.length < 2) return;
    if (e.key === 'Escape') {
      if (hoverIndex != null) {
        e.preventDefault();
        onHoverIndex(null);
      }
      return;
    }
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      const maxLocal = visiblePoints.length - 1;
      const step = e.shiftKey ? Math.max(1, Math.round(maxLocal / 10)) : 1;
      let nextLocal: number;
      if (activeLocalIdx == null) {
        nextLocal = e.key === 'ArrowLeft' ? maxLocal : 0;
      } else {
        nextLocal =
          e.key === 'ArrowLeft'
            ? Math.max(0, activeLocalIdx - step)
            : Math.min(maxLocal, activeLocalIdx + step);
      }
      onHoverIndex(firstValidIdx + nextLocal);
    }
  }

  const liveAnnouncement =
    activeLocalIdx != null
      ? `${title} ${formatShortTime(visiblePoints[activeLocalIdx].at, hours)} ` +
        visibleSeries
          .map((s) => {
            const val = s.values[activeLocalIdx];
            return `${s.label} ${val != null ? `${s.format(val)}${s.unit}` : '无数据'}`;
          })
          .join('，')
      : hoverOutOfWindow
        ? `${title} 此时段无数据`
        : '';

  return (
    <div className="rounded-[14px] hd-card px-4 pt-3.5 pb-3 flex flex-col gap-2 min-w-0">
      <div className="flex flex-col gap-1.5 min-w-0">
        <div className="flex flex-wrap items-center justify-between gap-2 min-w-0">
          <div className="flex flex-wrap items-center gap-2 min-w-0">
            <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--fg)] whitespace-nowrap">
              <Icon className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
              <span>{title}</span>
            </span>
            {headerControls}
          </div>
          {statsSummary && (
            <span className="text-[11px] font-mono-num tabular-nums text-[var(--fg-3)] whitespace-nowrap">
              {statsSummary}
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-[11px] min-h-[18px]">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            {visibleSeries.map((s) => {
              const val =
                activeLocalIdx != null
                  ? s.values[activeLocalIdx]
                  : hoverOutOfWindow
                    ? null
                    : latestMetricValue(s.values);
              return (
                <span key={s.key} className="inline-flex items-center gap-1.5 min-w-0 whitespace-nowrap">
                  <span
                    className="w-2 h-2 rounded-[2px] shrink-0"
                    style={{ backgroundColor: s.color }}
                  />
                  <span className="text-[var(--fg-2)]">{s.label}</span>
                  <span className="font-mono-num tabular-nums font-semibold text-[var(--fg)]">
                    {val != null ? `${s.format(val)}${s.unit}` : '—'}
                  </span>
                </span>
              );
            })}
          </div>
          <span className="text-[11px] font-mono-num tabular-nums text-[var(--fg-3)] shrink-0">
            {activeLocalIdx != null
              ? formatShortTime(visiblePoints[activeLocalIdx].at, hours)
              : hoverOutOfWindow
                ? '此时段无数据'
                : isTrimmed
                  ? `仅显示有效采样窗口（${formatShortTime(visiblePoints[0].at, hours)} 起）`
                  : showHoverHint
                    ? '悬停曲线查看联动读数'
                    : '最新'}
          </span>
        </div>
      </div>

      {points.length < 2 ? (
        <div
          className="rounded-xl border border-dashed border-[var(--border)] bg-[var(--surface-2)]/35 grid place-items-center text-xs text-[var(--fg-3)] px-3 text-center"
          style={{ height: plotH + 18 }}
        >
          采样中，每分钟记录 1 个数据点…
        </div>
      ) : validCount < 2 ? (
        <div
          className="rounded-xl border border-dashed border-[var(--border)] bg-[var(--surface-2)]/35 grid place-items-center text-xs text-[var(--fg-3)] px-3 text-center"
          style={{ height: plotH + 18 }}
        >
          {emptySensorMessage ?? '正在采集历史数据，稍后自动显示趋势…'}
        </div>
      ) : (
        <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-1.5 items-stretch min-w-0">
          {/* Outside left Y-axis ticks */}
          <div
            data-axis="y"
            aria-hidden="true"
            className="flex flex-col justify-between items-end text-[9.5px] leading-none font-mono-num tabular-nums text-[var(--fg-3)] select-none whitespace-nowrap py-[1px]"
          >
            {ticksDesc.map((tv, idx) => (
              <span key={idx}>
                {formatTick
                  ? formatTick(tv)
                  : `${Number.isInteger(tv) ? tv : Math.round(tv)}${tickUnit}`}
              </span>
            ))}
          </div>

          {/* Crisp bordered plot box filling 100% of remaining width */}
          <div
            ref={wrapRef}
            className="min-w-0 border-l border-b border-[var(--border)] bg-[var(--surface-2)]/18 leading-none overflow-hidden"
          >
            <svg
              viewBox={`0 0 ${width} ${plotH + PAD_TOP}`}
              style={{ height: plotH + PAD_TOP }}
              className="w-full block select-none focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]/60 rounded-sm"
              role="img"
              aria-label={title}
              tabIndex={0}
              onMouseMove={handleMouseMove}
              onMouseLeave={() => onHoverIndex(null)}
              onKeyDown={handleKeyDown}
            >
              <defs>
                {built.map((s) => (
                  <linearGradient key={`g-${s.key}`} id={`hdg_${uid}_${s.key}`} x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor={s.color} stopOpacity="0.24" />
                    <stop offset="100%" stopColor={s.color} stopOpacity="0.02" />
                  </linearGradient>
                ))}
              </defs>

              {/* Dashed horizontal gridlines only (no text inside plot) */}
              {ticksDesc.map((tv, idx) => {
                if (idx === ticksDesc.length - 1) return null;
                const ratio = (tv - minY) / Math.max(maxY - minY, 0.001);
                const y = PAD_TOP + (1 - ratio) * plotH;
                return (
                  <line
                    key={`gl-${idx}`}
                    x1={0}
                    y1={y}
                    x2={width}
                    y2={y}
                    stroke="var(--border)"
                    strokeWidth="1"
                    strokeDasharray="3 3"
                  />
                );
              })}

              {/* Edge-to-edge area fills and smooth curves */}
              {built.map((s) => (
                <g key={s.key}>
                  {s.areaSegments.map((d, i) => (
                    <path key={`a-${i}`} d={d} fill={`url(#hdg_${uid}_${s.key})`} />
                  ))}
                  {s.lineSegments.map((d, i) => (
                    <path
                      key={`l-${i}`}
                      d={d}
                      fill="none"
                      stroke={s.color}
                      strokeWidth="1.8"
                      strokeLinejoin="round"
                      strokeLinecap="round"
                    />
                  ))}
                  {s.isolatedPoints.map((pt, i) => (
                    <circle
                      key={`iso-${i}`}
                      cx={pt.x}
                      cy={pt.y}
                      r="2.6"
                      fill={s.color}
                    />
                  ))}
                </g>
              ))}

              {/* Hover crosshair & dots */}
              {activeX != null && activeLocalIdx != null && (
                <g>
                  <line
                    x1={activeX}
                    y1={0}
                    x2={activeX}
                    y2={plotH + PAD_TOP}
                    stroke="var(--fg-2)"
                    strokeOpacity="0.45"
                    strokeWidth="1"
                    strokeDasharray="2 2"
                  />
                  {built.map((s) => {
                    const pt = s.coords[activeLocalIdx];
                    if (!pt) return null;
                    return (
                      <circle
                        key={`d-${s.key}`}
                        cx={pt.x}
                        cy={pt.y}
                        r="3.5"
                        fill={s.color}
                        stroke="var(--card-bg)"
                        strokeWidth="1.6"
                      />
                    );
                  })}
                </g>
              )}
            </svg>
          </div>

          {/* Empty corner cell under Y axis + outside bottom X-axis timestamps */}
          <div aria-hidden="true" />
          <div
            data-axis="x"
            aria-hidden="true"
            className="flex items-center justify-between text-[9.5px] leading-none font-mono-num tabular-nums text-[var(--fg-3)] select-none whitespace-nowrap"
          >
            {xLabels.map((lbl, idx) => (
              <span key={idx}>{lbl}</span>
            ))}
          </div>
          <div className="sr-only" aria-live="polite">
            {liveAnnouncement}
          </div>
        </div>
      )}
    </div>
  );
}

export function useMetricsHistory(hours: RangeHours, enabled = true) {
  const [points, setPoints] = useState<MetricsHistoryPoint[]>([]);
  const [loading, setLoading] = useState<boolean>(enabled);
  const [error, setError] = useState<string>('');
  const [refreshTick, setRefreshTick] = useState<number>(0);

  useEffect(() => {
    if (!enabled) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setError('');
    void request<MetricsHistoryResponse>(
      `/api/harbordesk/metrics/history?hours=${hours}`,
      { signal: controller.signal },
    )
      .then((res) => {
        if (controller.signal.aborted) return;
        setPoints(Array.isArray(res?.points) ? res.points : []);
      })
      .catch((e: unknown) => {
        if (controller.signal.aborted) return;
        setError((e as Error)?.message || '加载性能趋势失败');
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [hours, refreshTick, enabled]);

  const refresh = useCallback(() => setRefreshTick((n) => n + 1), []);

  return {
    points,
    loading,
    error,
    refresh,
  };
}

export function MetricsHistoryPanel({
  embedded = false,
  hours: controlledHours,
  onHoursChange,
  points: controlledPoints,
  loading: controlledLoading,
  error: controlledError,
  onRefresh,
}: {
  embedded?: boolean;
  hours?: RangeHours;
  onHoursChange?: (h: RangeHours) => void;
  points?: MetricsHistoryPoint[];
  loading?: boolean;
  error?: string;
  onRefresh?: () => void;
} = {}) {
  const [localHours, setLocalHours] = useState<RangeHours>(24);
  const hours = controlledHours ?? localHours;
  const setHours = onHoursChange ?? setLocalHours;
  const managedExternally = controlledPoints !== undefined;
  const internal = useMetricsHistory(hours, !managedExternally);
  const points = managedExternally ? controlledPoints! : internal.points;
  const loading = managedExternally ? Boolean(controlledLoading) : internal.loading;
  const error = managedExternally ? (controlledError ?? '') : internal.error;
  const refresh = onRefresh ?? internal.refresh;

  const [heroMode, setHeroMode] = useState<'util' | 'load'>('util');
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);

  useEffect(() => {
    setHoverIndex(null);
  }, [hours, points.length]);

  const cpuMemSeries = useMemo<SeriesDef[]>(
    () => [
      {
        key: 'cpuPct',
        label: 'CPU',
        color: 'var(--accent)',
        unit: '%',
        values: points.map((p) => toFiniteOrNull(p.cpuPct)),
        format: (v) => v.toFixed(1),
      },
      {
        key: 'memPct',
        label: '内存',
        color: 'var(--success)',
        unit: '%',
        values: points.map((p) => toFiniteOrNull(p.memPct)),
        format: (v) => v.toFixed(1),
      },
    ],
    [points],
  );

  const loadSeries = useMemo<SeriesDef[]>(
    () => [
      {
        key: 'load1',
        label: 'Load 1',
        color: 'var(--warning)',
        unit: '',
        values: points.map((p) => toFiniteOrNull(p.load1)),
        format: (v) => v.toFixed(2),
      },
    ],
    [points],
  );

  const tempSeries = useMemo<SeriesDef[]>(
    () => [
      {
        key: 'cpuTempC',
        label: 'CPU',
        color: 'var(--warning)',
        unit: '°C',
        values: points.map((p) => toFiniteOrNull(p.cpuTempC)),
        format: (v) => String(Math.round(v)),
      },
      {
        key: 'diskTempC',
        label: '硬盘最高',
        color: 'var(--danger)',
        unit: '°C',
        values: points.map((p) => toFiniteOrNull(p.diskTempC)),
        format: (v) => String(Math.round(v)),
      },
    ],
    [points],
  );

  const fanSeries = useMemo<SeriesDef[]>(
    () => [
      {
        key: 'fan1Rpm',
        label: '风扇 1',
        color: 'var(--accent)',
        unit: ' RPM',
        values: points.map((p) => toFiniteOrNull(p.fan1Rpm)),
        format: (v) => String(Math.round(v)),
      },
      {
        key: 'fan2Rpm',
        label: '风扇 2',
        color: 'var(--success)',
        unit: ' RPM',
        values: points.map((p) => toFiniteOrNull(p.fan2Rpm)),
        format: (v) => String(Math.round(v)),
      },
    ],
    [points],
  );

  const heroControls = (
    <div
      role="group"
      aria-label="主曲线指标"
      className="inline-flex p-0.5 rounded-[7px] border border-[var(--border)] bg-[var(--surface-2)] items-center"
    >
      {(
        [
          ['util', '使用率'],
          ['load', '系统负载 Load1'],
        ] as const
      ).map(([mode, label]) => {
        const active = heroMode === mode;
        return (
          <button
            key={mode}
            type="button"
            aria-pressed={active}
            onClick={() => setHeroMode(mode)}
            className={`h-5 px-2 rounded-[5px] text-[10.5px] font-medium cursor-pointer transition-colors whitespace-nowrap ${
              active
                ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs'
                : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
            }`}
          >
            {label}
          </button>
        );
      })}
    </div>
  );

  const charts = (
    <div className="space-y-3">
      {error && (
        <div
          role="alert"
          className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-3.5 py-2.5 text-xs text-[var(--danger)] flex items-center justify-between gap-2"
        >
          <span>{error}</span>
          <button
            type="button"
            onClick={refresh}
            className="underline cursor-pointer font-medium shrink-0"
          >
            重试
          </button>
        </div>
      )}

      <EdgeChartCard
        title={heroMode === 'util' ? 'CPU / 内存使用率 (%)' : '系统负载 (Load 1m)'}
        icon={heroMode === 'util' ? Activity : Gauge}
        points={points}
        hours={hours}
        series={heroMode === 'util' ? cpuMemSeries : loadSeries}
        height={224}
        defaultWidth={860}
        xTickCount={5}
        yTickCount={5}
        fixedRange={heroMode === 'util' ? [0, 100] : undefined}
        floorZero={heroMode === 'load'}
        minSpan={heroMode === 'load' ? 1 : undefined}
        tickMode={heroMode === 'load' ? 'load' : undefined}
        tickUnit={heroMode === 'util' ? '%' : ''}
        formatTick={heroMode === 'load' ? (v) => v.toFixed(1) : undefined}
        headerControls={heroControls}
        hoverIndex={hoverIndex}
        onHoverIndex={setHoverIndex}
        showHoverHint
      />

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-3">
        <EdgeChartCard
          title="CPU / 硬盘温度 (°C)"
          icon={Thermometer}
          points={points}
          hours={hours}
          series={tempSeries}
          height={164}
          defaultWidth={424}
          xTickCount={3}
          yTickCount={4}
          minSpan={10}
          tickMode="temp"
          tickUnit="°"
          emptySensorMessage="暂无温度传感器数据"
          hoverIndex={hoverIndex}
          onHoverIndex={setHoverIndex}
        />
        <EdgeChartCard
          title="风扇转速 (RPM)"
          icon={Fan}
          points={points}
          hours={hours}
          series={fanSeries}
          height={164}
          defaultWidth={424}
          xTickCount={3}
          yTickCount={5}
          floorZero
          minSpan={500}
          tickUnit=""
          emptySensorMessage="暂无风扇转速数据"
          hoverIndex={hoverIndex}
          onHoverIndex={setHoverIndex}
        />
      </div>
    </div>
  );

  if (embedded) return charts;

  return (
    <section className="rounded-[14px] hd-card p-5 space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 min-w-0">
          <span className="text-sm font-semibold">性能与温度趋势</span>
          {loading && (
            <span className="text-[11px] text-[var(--fg-3)]" role="status">
              加载中…
            </span>
          )}
        </div>
        <MetricsRangeSelector
          hours={hours}
          onChange={setHours}
          loading={loading}
          onRefresh={refresh}
        />
      </div>
      {charts}
    </section>
  );
}

function formatRateTick(bps: number): string {
  if (bps <= 0) return '0';
  return `${formatBytes(bps, { zero: '0 B' })}/s`;
}

export function NetworkHistoryChart({
  points,
  hours,
}: {
  points: MetricsHistoryPoint[];
  hours: RangeHours;
}) {
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);
  useEffect(() => {
    setHoverIndex(null);
  }, [hours, points.length]);
  const series = useMemo<SeriesDef[]>(
    () => [
      {
        key: 'netRxBps',
        label: '接收',
        color: 'var(--accent)',
        unit: '/s',
        values: points.map((p) => toFiniteOrNull(p.netRxBps)),
        format: (v) => formatBytes(v, { zero: '0 B' }),
      },
      {
        key: 'netTxBps',
        label: '发送',
        color: 'var(--success)',
        unit: '/s',
        values: points.map((p) => toFiniteOrNull(p.netTxBps)),
        format: (v) => formatBytes(v, { zero: '0 B' }),
      },
    ],
    [points],
  );
  return (
    <EdgeChartCard
      title="物理网卡吞吐历史"
      icon={Network}
      points={points}
      hours={hours}
      series={series}
      height={216}
      defaultWidth={860}
      xTickCount={5}
      yTickCount={4}
      floorZero
      minSpan={1024}
      tickMode="bytes"
      tickUnit=""
      formatTick={formatRateTick}
      emptySensorMessage="已开启网络吞吐持久化采样，每分钟记录 1 个数据点…"
      hoverIndex={hoverIndex}
      onHoverIndex={setHoverIndex}
      showHoverHint
    />
  );
}

export function DiskIOHistoryChart({
  points,
  hours,
}: {
  points: MetricsHistoryPoint[];
  hours: RangeHours;
}) {
  const [mode, setMode] = useState<'throughput' | 'iops'>('throughput');
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);
  useEffect(() => {
    setHoverIndex(null);
  }, [hours, points.length, mode]);

  const throughputSeries = useMemo<SeriesDef[]>(
    () => [
      {
        key: 'diskReadBps',
        label: '读取',
        color: 'var(--accent)',
        unit: '/s',
        values: points.map((p) => toFiniteOrNull(p.diskReadBps)),
        format: (v) => formatBytes(v, { zero: '0 B' }),
      },
      {
        key: 'diskWriteBps',
        label: '写入',
        color: 'var(--warning)',
        unit: '/s',
        values: points.map((p) => toFiniteOrNull(p.diskWriteBps)),
        format: (v) => formatBytes(v, { zero: '0 B' }),
      },
    ],
    [points],
  );

  const iopsSeries = useMemo<SeriesDef[]>(
    () => [
      {
        key: 'diskIops',
        label: '合计 IOPS',
        color: 'var(--success)',
        unit: '',
        values: points.map((p) => toFiniteOrNull(p.diskIops)),
        format: (v) => String(Math.round(v)),
      },
    ],
    [points],
  );

  const controls = (
    <div
      role="group"
      aria-label="磁盘指标"
      className="inline-flex p-0.5 rounded-[7px] border border-[var(--border)] bg-[var(--surface-2)] items-center"
    >
      {(
        [
          ['throughput', '吞吐速率'],
          ['iops', 'IOPS'],
        ] as const
      ).map(([m, label]) => {
        const active = mode === m;
        return (
          <button
            key={m}
            type="button"
            aria-pressed={active}
            onClick={() => setMode(m)}
            className={`h-5 px-2 rounded-[5px] text-[10.5px] font-medium cursor-pointer transition-colors whitespace-nowrap ${
              active
                ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs'
                : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
            }`}
          >
            {label}
          </button>
        );
      })}
    </div>
  );

  return (
    <EdgeChartCard
      title={mode === 'throughput' ? '物理磁盘读写历史' : '物理磁盘 IOPS 历史'}
      icon={HardDrive}
      points={points}
      hours={hours}
      series={mode === 'throughput' ? throughputSeries : iopsSeries}
      height={216}
      defaultWidth={860}
      xTickCount={5}
      yTickCount={4}
      floorZero
      minSpan={mode === 'throughput' ? 1024 : 10}
      tickMode={mode === 'throughput' ? 'bytes' : 'iops'}
      tickUnit=""
      formatTick={mode === 'throughput' ? formatRateTick : (v) => String(Math.round(v))}
      headerControls={controls}
      emptySensorMessage="已开启磁盘读写持久化采样，每分钟记录 1 个数据点…"
      hoverIndex={hoverIndex}
      onHoverIndex={setHoverIndex}
      showHoverHint
    />
  );
}
