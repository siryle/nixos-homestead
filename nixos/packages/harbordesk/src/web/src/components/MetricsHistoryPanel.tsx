import { useMemo, useState, type MouseEvent } from 'react';
import { useEffect } from 'react';
import { Activity, Fan, RefreshCw, Thermometer } from 'lucide-react';
import { request } from '../api';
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
}

export interface MetricsHistoryResponse {
  hours: number;
  intervalSec: number;
  points: MetricsHistoryPoint[];
}

type RangeHours = 1 | 6 | 24 | 168 | 720;

interface SeriesDef {
  key: string;
  label: string;
  color: string;
  unit: string;
  values: Array<number | null>;
  format: (v: number) => string;
}

const CHART_W = 360;
const CHART_H = 128;
const PAD_LEFT = 36;
const PAD_RIGHT = 10;
const PAD_TOP = 10;
const PAD_BOTTOM = 20;
const PLOT_W = CHART_W - PAD_LEFT - PAD_RIGHT;
const PLOT_H = CHART_H - PAD_TOP - PAD_BOTTOM;

function toFiniteOrNull(v: unknown): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null;
}

function formatShortTime(unixSec: number, hours: RangeHours): string {
  const d = new Date(unixSec * (unixSec > 1e12 ? 1 : 1000));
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

function formatAxisTime(unixSec: number): string {
  const d = new Date(unixSec * (unixSec > 1e12 ? 1 : 1000));
  if (Number.isNaN(d.getTime())) return '';
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

function latestValue(values: Array<number | null>): number | null {
  for (let i = values.length - 1; i >= 0; i -= 1) {
    if (values[i] != null) return values[i];
  }
  return null;
}

function buildPaths(
  values: Array<number | null>,
  minY: number,
  maxY: number,
): { lineSegments: string[]; areaSegments: string[]; coords: Array<{ x: number; y: number } | null> } {
  const n = values.length;
  const spanY = Math.max(maxY - minY, 1);
  const coords: Array<{ x: number; y: number } | null> = values.map((v, i) => {
    if (v == null) return null;
    const x = n <= 1 ? PAD_LEFT + PLOT_W / 2 : PAD_LEFT + (i / (n - 1)) * PLOT_W;
    const ratio = (v - minY) / spanY;
    const y = PAD_TOP + (1 - Math.max(0, Math.min(1, ratio))) * PLOT_H;
    return { x, y };
  });

  const lineSegments: string[] = [];
  const areaSegments: string[] = [];
  let run: Array<{ x: number; y: number }> = [];

  const flushRun = () => {
    if (run.length === 0) return;
    if (run.length >= 2) {
      const lineD = run
        .map((p, idx) => `${idx === 0 ? 'M' : 'L'}${p.x.toFixed(1)},${p.y.toFixed(1)}`)
        .join(' ');
      lineSegments.push(lineD);
      const baseY = PAD_TOP + PLOT_H;
      const areaD = `${lineD} L${run[run.length - 1].x.toFixed(1)},${baseY.toFixed(1)} L${run[0].x.toFixed(1)},${baseY.toFixed(1)} Z`;
      areaSegments.push(areaD);
    }
    run = [];
  };

  for (const pt of coords) {
    if (pt) run.push(pt);
    else flushRun();
  }
  flushRun();

  return { lineSegments, areaSegments, coords };
}

function computeDynamicBounds(
  series: SeriesDef[],
  opts: { floorZero?: boolean; minSpan?: number; fixed?: [number, number] },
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
  const minSpan = opts.minSpan ?? 10;
  if (opts.floorZero) {
    const top = Math.max(max * 1.15, minSpan);
    return [0, Math.ceil(top / 100) * 100 || Math.ceil(top)];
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

interface ChartCardProps {
  title: string;
  icon: typeof Activity;
  points: MetricsHistoryPoint[];
  hours: RangeHours;
  series: SeriesDef[];
  fixedRange?: [number, number];
  floorZero?: boolean;
  minSpan?: number;
  emptySensorMessage?: string;
  tickUnit: string;
  hoverIndex: number | null;
  onHoverIndex: (idx: number | null) => void;
}

function MetricChartCard({
  title,
  icon: Icon,
  points,
  hours,
  series,
  fixedRange,
  floorZero,
  minSpan,
  emptySensorMessage,
  tickUnit,
  hoverIndex,
  onHoverIndex,
}: ChartCardProps) {
  const hasAnyValue = series.some((s) => s.values.some((v) => v != null));
  const [minY, maxY] = computeDynamicBounds(series, {
    fixed: fixedRange,
    floorZero,
    minSpan,
  });
  const midY = (minY + maxY) / 2;

  const built = useMemo(
    () => series.map((s) => ({ ...s, ...buildPaths(s.values, minY, maxY) })),
    [series, minY, maxY],
  );

  const activeIdx =
    hoverIndex != null && hoverIndex >= 0 && hoverIndex < points.length
      ? hoverIndex
      : null;

  const activeX =
    activeIdx != null && points.length > 1
      ? PAD_LEFT + (activeIdx / (points.length - 1)) * PLOT_W
      : null;

  function handleMouseMove(e: MouseEvent<SVGSVGElement>) {
    if (points.length < 2) return;
    const rect = e.currentTarget.getBoundingClientRect();
    if (!rect || rect.width <= 0) return;
    const svgX = ((e.clientX - rect.left) / rect.width) * CHART_W;
    const ratio = Math.max(0, Math.min(1, (svgX - PAD_LEFT) / PLOT_W));
    const idx = Math.round(ratio * (points.length - 1));
    onHoverIndex(idx);
  }

  return (
    <div className="rounded-[14px] hd-card p-4 flex flex-col gap-2.5 min-w-0">
      <div className="flex items-center justify-between gap-2 min-w-0">
        <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--fg)] truncate">
          <Icon className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
          <span className="truncate">{title}</span>
        </span>
        <span className="text-[11px] font-mono-num tabular-nums text-[var(--fg-3)] shrink-0">
          {activeIdx != null ? formatShortTime(points[activeIdx].at, hours) : '最新'}
        </span>
      </div>

      {/* Series summary / live hover readout */}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] min-h-[18px]">
        {series.map((s) => {
          const val = activeIdx != null ? s.values[activeIdx] : latestValue(s.values);
          return (
            <span key={s.key} className="inline-flex items-center gap-1.5 min-w-0">
              <span
                className="w-2 h-2 rounded-full shrink-0"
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

      {points.length < 2 ? (
        <div className="h-[128px] rounded-xl border border-dashed border-[var(--border)] bg-[var(--surface-2)]/35 grid place-items-center text-xs text-[var(--fg-3)] px-3 text-center">
          采样中，每分钟记录 1 个数据点…
        </div>
      ) : !hasAnyValue ? (
        <div className="h-[128px] rounded-xl border border-dashed border-[var(--border)] bg-[var(--surface-2)]/35 grid place-items-center text-xs text-[var(--fg-3)] px-3 text-center">
          {emptySensorMessage ?? '暂无传感器数据'}
        </div>
      ) : (
        <svg
          viewBox={`0 0 ${CHART_W} ${CHART_H}`}
          className="w-full h-[128px] block select-none"
          role="img"
          aria-label={title}
          onMouseMove={handleMouseMove}
          onMouseLeave={() => onHoverIndex(null)}
        >
          {/* Horizontal gridlines + Y labels */}
          {[
            { y: PAD_TOP, val: maxY },
            { y: PAD_TOP + PLOT_H / 2, val: midY },
            { y: PAD_TOP + PLOT_H, val: minY },
          ].map((tick, idx) => (
            <g key={idx}>
              <line
                x1={PAD_LEFT}
                y1={tick.y}
                x2={CHART_W - PAD_RIGHT}
                y2={tick.y}
                stroke="var(--border)"
                strokeWidth="1"
                strokeDasharray={idx === 2 ? undefined : '3 3'}
              />
              <text
                x={PAD_LEFT - 5}
                y={tick.y + 3}
                textAnchor="end"
                fontSize="9"
                fill="var(--fg-3)"
                style={{ fontVariantNumeric: 'tabular-nums' }}
              >
                {Math.round(tick.val)}
                {tickUnit}
              </text>
            </g>
          ))}

          {/* X axis start / middle / end labels */}
          <text x={PAD_LEFT} y={CHART_H - 4} fontSize="9" fill="var(--fg-3)">
            {formatAxisTime(points[0].at)}
          </text>
          <text
            x={PAD_LEFT + PLOT_W / 2}
            y={CHART_H - 4}
            textAnchor="middle"
            fontSize="9"
            fill="var(--fg-3)"
          >
            {formatAxisTime(points[Math.floor((points.length - 1) / 2)].at)}
          </text>
          <text
            x={CHART_W - PAD_RIGHT}
            y={CHART_H - 4}
            textAnchor="end"
            fontSize="9"
            fill="var(--fg-3)"
          >
            {formatAxisTime(points[points.length - 1].at)}
          </text>

          {/* Series area + line paths */}
          {built.map((s) => (
            <g key={s.key}>
              {s.areaSegments.map((d, i) => (
                <path key={`a-${i}`} d={d} fill={s.color} fillOpacity="0.12" />
              ))}
              {s.lineSegments.map((d, i) => (
                <path
                  key={`l-${i}`}
                  d={d}
                  fill="none"
                  stroke={s.color}
                  strokeWidth="1.75"
                  strokeLinejoin="round"
                  strokeLinecap="round"
                />
              ))}
            </g>
          ))}

          {/* Hover crosshair & dots */}
          {activeX != null && activeIdx != null && (
            <g>
              <line
                x1={activeX}
                y1={PAD_TOP}
                x2={activeX}
                y2={PAD_TOP + PLOT_H}
                stroke="var(--fg-3)"
                strokeWidth="1"
                strokeDasharray="2 2"
              />
              {built.map((s) => {
                const pt = s.coords[activeIdx];
                if (!pt) return null;
                return (
                  <circle
                    key={`d-${s.key}`}
                    cx={pt.x}
                    cy={pt.y}
                    r="3"
                    fill={s.color}
                    stroke="var(--surface-solid)"
                    strokeWidth="1.5"
                  />
                );
              })}
            </g>
          )}
        </svg>
      )}
    </div>
  );
}

export function MetricsHistoryPanel() {
  const [hours, setHours] = useState<RangeHours>(24);
  const [points, setPoints] = useState<MetricsHistoryPoint[]>([]);
  const [loading, setLoading] = useState<boolean>(true);
  const [error, setError] = useState<string>('');
  const [refreshTick, setRefreshTick] = useState<number>(0);
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    setHoverIndex(null);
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
  }, [hours, refreshTick]);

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
        <div className="flex flex-wrap items-center gap-2 shrink-0">
          <div
            role="group"
            aria-label="时间范围"
            className="inline-flex flex-wrap p-0.5 rounded-[9px] border border-[var(--border)] bg-[var(--surface-2)] items-center"
          >
            {(
              [
                [1, '1 小时'],
                [6, '6 小时'],
                [24, '24 小时'],[168,'7 天'],[720,'30 天'],
              ] as const
            ).map(([h, label]) => {
              const active = hours === h;
              return (
                <button
                  key={h}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setHours(h)}
                  className={`h-7 px-2.5 rounded-[7px] text-xs font-medium cursor-pointer transition-colors whitespace-nowrap ${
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
          <button
            type="button"
            disabled={loading}
            onClick={() => setRefreshTick((n) => n + 1)}
            className={`inline-flex items-center gap-1.5 h-8 px-3 ${buttonClass}`}
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            刷新
          </button>
        </div>
      </div>

      {error && (
        <div
          role="alert"
          className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-3.5 py-2.5 text-xs text-[var(--danger)] flex items-center justify-between gap-2"
        >
          <span>{error}</span>
          <button
            type="button"
            onClick={() => setRefreshTick((n) => n + 1)}
            className="underline cursor-pointer font-medium shrink-0"
          >
            重试
          </button>
        </div>
      )}

      <div className="grid grid-cols-1 xl:grid-cols-3 gap-4">
        <MetricChartCard
          title="CPU / 内存使用率 (%)"
          icon={Activity}
          points={points}
          hours={hours}
          series={cpuMemSeries}
          fixedRange={[0, 100]}
          tickUnit="%"
          hoverIndex={hoverIndex}
          onHoverIndex={setHoverIndex}
        />
        <MetricChartCard
          title="CPU / 硬盘温度 (°C)"
          icon={Thermometer}
          points={points}
          hours={hours}
          series={tempSeries}
          minSpan={10}
          tickUnit="°"
          emptySensorMessage="暂无温度传感器数据"
          hoverIndex={hoverIndex}
          onHoverIndex={setHoverIndex}
        />
        <MetricChartCard
          title="风扇转速 (RPM)"
          icon={Fan}
          points={points}
          hours={hours}
          series={fanSeries}
          floorZero
          minSpan={500}
          tickUnit=""
          emptySensorMessage="暂无风扇转速数据"
          hoverIndex={hoverIndex}
          onHoverIndex={setHoverIndex}
        />
      </div>
    </section>
  );
}
