import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import { Activity, ArrowRight, Cpu, Network, HardDrive, Boxes } from 'lucide-react';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { MemoryGovernanceCard } from './EvolutionPanels';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';
import {
  DiskIOHistoryChart,
  MetricsHistoryPanel,
  MetricsRangeSelector,
  MiniSparkline,
  NetworkHistoryChart,
  latestMetricValue,
  useMeasuredWidth,
  useMetricsHistory,
  type RangeHours,
} from './MetricsHistoryPanel';
import { request } from '../api';
import { startDiskSelfTest } from '../hostApi';
import { formatBytes } from '../lib/format';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';

const card = 'hd-card rounded-[14px] p-4 space-y-3 text-xs';
const muted = 'text-xs text-[var(--fg-2)]';
const base = '/api/host/nas/';
const post = (body: unknown) => ({ method: 'POST', body: JSON.stringify(body) });
const bytes = (v: number) => formatBytes(v, { zero: '0 B' });
function useReading<T>(path: string, delay = 0) {
  const visible = useWindowVisible();
  const [data, setData] = useState<T>(),
    [error, warn] = useState(''),
    [revision, refresh] = useState(0);
  useEffect(() => {
    if (!path) {
      warn('');
      return;
    }
    if (!visible) return;
    const c = new AbortController();
    let timer: number | undefined;
    let disposed = false;
    const schedule = () => {
      if (!delay || disposed || c.signal.aborted) return;
      clearTimeout(timer);
      timer = window.setTimeout(() => {
        if (document.hidden) return;
        void load();
      }, delay);
    };
    async function load() {
      if (disposed || c.signal.aborted || document.hidden) return;
      try {
        const v = await request<T>(base + path, { signal: c.signal });
        if (!c.signal.aborted && !disposed) {
          setData(v);
          warn('');
        }
      } catch (e) {
        if (!c.signal.aborted && !disposed) warn((e as Error).message);
      }
      schedule();
    }
    const onVisibility = () => {
      if (!document.hidden && !disposed && !c.signal.aborted) {
        clearTimeout(timer);
        void load();
      }
    };
    document.addEventListener('visibilitychange', onVisibility);
    void load();
    return () => {
      disposed = true;
      c.abort();
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [path, delay, revision, visible]);
  const triggerRefresh = useCallback(() => refresh((n) => n + 1), []);
  return {
    data,
    error,
    refresh: triggerRefresh,
    status: error ? (
      <p role="alert" className="text-xs text-[var(--danger)]">
        {error}
      </p>
    ) : path && !data ? (
      <p className={muted}>正在读取…</p>
    ) : null,
  };
}
export function Grid({
  heads,
  rows,
  rowKeys,
}: {
  heads: string[];
  rows: ReactNode[][];
  rowKeys?: string[];
}) {
  return (
    <div className="overflow-auto hd-card rounded-xl">
      <table className="w-full text-left text-xs whitespace-nowrap font-mono-num">
        <thead className="sticky top-0 bg-[var(--surface-solid)]">
          <tr>
            {heads.map((h) => (
              <th key={h} className="font-medium text-[var(--fg-2)] px-4 py-3">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row, i) => (
            <tr className="border-t border-[var(--border)] hover:bg-[var(--hover)]" key={rowKeys?.[i] ?? i}>
              {row.map((v, j) => (
                <td key={j} className="px-4 py-3">
                  {v}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
      {!rows.length && <p className="p-4 text-xs">暂无数据</p>}
    </div>
  );
}
type Proc = {
  Name: string;
  PID: number;
  Memory: number;
  CPU: number;
  Owned: boolean;
  Start: string;
};
type Rate = {
  Name: string;
  RX: number;
  TX: number;
  Read: number;
  Write: number;
  IOPS: number;
  Latency: number;
};
type Snapshot = { processes: Proc[]; rates: Record<string, Rate>; total: Record<string, Rate> };
type Stat = {
  Name: string;
  CPUPerc: string;
  MemUsage: string;
  MemPerc: string;
  NetIO: string;
  BlockIO: string;
};
const navBase = [
  { id: 'overview', label: '资源概览', icon: Activity },
  { id: 'process', label: '进程管理', icon: Cpu },
  { id: 'net', label: '网络流量', icon: Network },
  { id: 'io', label: '磁盘性能', icon: HardDrive },
  { id: 'containers', label: '容器资源', icon: Boxes },
] as const;

export const isVirtualNet = (name: string) =>
  !name ||
  name === 'lo' ||
  name.includes('.') ||
  /^(veth|docker|br-|shim-|cni|flannel|virbr|bond|tun|tap|wg|tailscale|zt|vxlan|podman|kube|cali|dummy|sit|ip6tnl)/.test(
    name,
  );

export function safeMaxFinite(values: Array<number | null | undefined>): number | null {
  let max = -Infinity;
  let found = false;
  for (let i = 0; i < values.length; i += 1) {
    const v = values[i];
    if (typeof v === 'number' && Number.isFinite(v)) {
      if (!found || v > max) {
        max = v;
        found = true;
      }
    }
  }
  return found ? max : null;
}

function parsePercent(raw: string): number {
  const n = parseFloat(String(raw || '').replace('%', ''));
  return Number.isFinite(n) ? n : 0;
}

export function ResourceView() {
  const windowVisible = useWindowVisible();
  const [tab, setTab] = useState('overview'),
    [hours, setHours] = useState<RangeHours>(24),
    [term, stop] = useState<Proc>(),
    [query, filter] = useState(''),
    [byMem, sort] = useState(false);

  const r = useReading<Snapshot>(tab === 'containers' ? '' : 'resources', 3500);
  const c = useReading<Stat[]>(
    tab === 'containers' ? 'containers' : tab === 'overview' ? 'containers' : '',
    tab === 'containers' ? 6000 : 12000,
  );
  const hist = useMetricsHistory(hours);
  const showHistoryControls = tab === 'overview' || tab === 'net' || tab === 'io';
  const refreshHist = hist.refresh;
  useVisibilityPoll(() => refreshHist(), 60_000, windowVisible && showHistoryControls);

  const rates = Object.entries(r.data?.rates || {}),
    net = rates.filter(([k]) => k.startsWith('net:')),
    io = rates.filter(([k]) => k.startsWith('io:'));
  const physicalNet = net.filter(([, v]) => !isVirtualNet(v.Name));
  const netForTotal = physicalNet.length > 0 ? physicalNet : net;

  const totalRxRate = netForTotal.reduce((n, [, v]) => n + v.RX, 0);
  const totalTxRate = netForTotal.reduce((n, [, v]) => n + v.TX, 0);
  const totalRxBytes = netForTotal.reduce((n, [k]) => n + (r.data?.total?.[k]?.RX ?? 0), 0);
  const totalTxBytes = netForTotal.reduce((n, [k]) => n + (r.data?.total?.[k]?.TX ?? 0), 0);

  const totalReadRate = io.reduce((n, [, v]) => n + v.Read, 0);
  const totalWriteRate = io.reduce((n, [, v]) => n + v.Write, 0);
  const totalIops = io.reduce((n, [, v]) => n + v.IOPS, 0);
  const activeLatencyDisks = io.filter(([, v]) => v.IOPS > 0);
  const avgLatency =
    activeLatencyDisks.length > 0
      ? activeLatencyDisks.reduce((n, [, v]) => n + v.Latency, 0) / activeLatencyDisks.length
      : 0;

  const cpuSeriesVals = useMemo(() => hist.points.map((p) => p.cpuPct), [hist.points]);
  const memSeriesVals = useMemo(() => hist.points.map((p) => p.memPct), [hist.points]);
  const latestCpu = latestMetricValue(cpuSeriesVals);
  const latestMem = latestMetricValue(memSeriesVals);
  const latestLoad = latestMetricValue(hist.points.map((p) => p.load1));
  const latestCpuTemp = latestMetricValue(hist.points.map((p) => p.cpuTempC ?? null));
  const cpuPeak = useMemo(() => safeMaxFinite(cpuSeriesVals), [cpuSeriesVals]);
  const memPeak = useMemo(() => safeMaxFinite(memSeriesVals), [memSeriesVals]);

  const containersList = useMemo(() => (Array.isArray(c.data) ? c.data : []), [c.data]);
  const sortedContainers = useMemo(
    () => [...containersList].sort((a, b) => parsePercent(b.CPUPerc) - parsePercent(a.CPUPerc)),
    [containersList],
  );
  const totalContainerCpu = sortedContainers.reduce((acc, item) => acc + parsePercent(item.CPUPerc), 0);
  const topContainerCpuMax = Math.max(1, parsePercent(sortedContainers[0]?.CPUPerc ?? '0'));

  const navItems = navBase.map((item) => {
    if (item.id === 'process' && r.data?.processes) {
      return { ...item, count: r.data.processes.length };
    }
    if (item.id === 'net' && net.length > 0) {
      return { ...item, count: net.length };
    }
    if (item.id === 'io' && io.length > 0) {
      return { ...item, count: io.length };
    }
    if (item.id === 'containers' && containersList.length > 0) {
      return { ...item, count: containersList.length };
    }
    return item;
  });

  const filteredProcs = useMemo(
    () =>
      (r.data?.processes || [])
        .filter((p) => (p.Name + ' ' + p.PID).toLowerCase().includes(query.toLowerCase()))
        .sort((a, b) => (byMem ? b.Memory - a.Memory : b.CPU - a.CPU)),
    [r.data?.processes, query, byMem],
  );
  const kpiTile =
    'rounded-[12px] border border-[var(--border)] bg-[var(--surface-2)]/75 px-3.5 py-2.5 flex flex-col gap-1 min-w-0';

  return (
    <WindowSidebarLayout items={navItems} activeId={tab} onSelect={setTab} ariaLabel="资源监控">
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 min-w-0">
          <h1 className="hd-page-title">{navBase.find((n) => n.id === tab)?.label}</h1>
          {tab !== 'containers' && (
            <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full bg-[var(--success-soft)] text-[var(--success)] text-[10.5px] font-medium whitespace-nowrap">
              <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)]" />
              实时 3.5s
            </span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {showHistoryControls && (
            <MetricsRangeSelector
              hours={hours}
              onChange={setHours}
              loading={hist.loading}
              onRefresh={() => {
                hist.refresh();
                r.refresh();
                if (tab === 'overview') c.refresh();
              }}
              compact
            />
          )}
          {tab === 'process' && (
            <div className="flex gap-2">
              <input
                aria-label="搜索进程"
                placeholder="进程名称或 PID"
                className={fieldClass}
                value={query}
                onChange={(e) => filter(e.target.value)}
              />
              <button type="button" className={buttonClass} onClick={() => sort(!byMem)}>
                {byMem ? '内存 ↓' : 'CPU ↓'}
              </button>
            </div>
          )}
        </div>
      </header>
      <div className="flex-1 min-h-0 overflow-auto p-4 space-y-3">
        {tab === 'containers' ? c.status : r.status}

        {tab === 'overview' && (
          <>
            {/* Compact 4-up KPI strip */}
            <div className="grid grid-cols-2 xl:grid-cols-4 gap-2.5">
              <div className={kpiTile}>
                <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--fg-3)] whitespace-nowrap">
                  <span>CPU 使用率</span>
                  <span className="font-mono-num">
                    {latestLoad != null ? `Load ${latestLoad.toFixed(2)}` : '—'}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-2 min-w-0">
                  <span className="text-[19px] leading-tight font-semibold font-mono-num tabular-nums">
                    {latestCpu != null ? `${latestCpu.toFixed(1)}%` : '—'}
                  </span>
                  <MiniSparkline values={cpuSeriesVals} color="var(--accent)" />
                </div>
                <div className="text-[10.5px] font-mono-num text-[var(--fg-3)] truncate">
                  {latestCpuTemp != null ? `${Math.round(latestCpuTemp)}°C` : '温度 —'}
                  {cpuPeak != null ? ` · 峰值 ${cpuPeak.toFixed(1)}%` : ''}
                </div>
              </div>

              <div className={kpiTile}>
                <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--fg-3)] whitespace-nowrap">
                  <span>内存占用</span>
                  <span className="font-mono-num">
                    {memPeak != null ? `峰值 ${memPeak.toFixed(1)}%` : '—'}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-2 min-w-0">
                  <span className="text-[19px] leading-tight font-semibold font-mono-num tabular-nums">
                    {latestMem != null ? `${latestMem.toFixed(1)}%` : '—'}
                  </span>
                  <MiniSparkline values={memSeriesVals} color="var(--success)" />
                </div>
                <div className="text-[10.5px] font-mono-num text-[var(--fg-3)] truncate">
                  {hist.points.length > 0 ? `已记录 ${hist.points.length} 个采样点` : '等待采样…'}
                </div>
              </div>

              <div className={kpiTile}>
                <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--fg-3)] whitespace-nowrap">
                  <span>网络吞吐</span>
                  <span className="font-mono-num truncate">
                    {netForTotal.length > 0 ? netForTotal.map(([, v]) => v.Name).slice(0, 2).join(', ') : '—'}
                  </span>
                </div>
                <div className="text-xs font-semibold font-mono-num tabular-nums text-[var(--accent)] leading-snug">
                  ↓ {bytes(totalRxRate)}/s
                </div>
                <div className="text-xs font-semibold font-mono-num tabular-nums text-[var(--success)] leading-snug">
                  ↑ {bytes(totalTxRate)}/s
                </div>
                <div className="text-[10.5px] font-mono-num text-[var(--fg-3)] truncate">
                  累计 ↓{bytes(totalRxBytes)} · ↑{bytes(totalTxBytes)}
                </div>
              </div>

              <div className={kpiTile}>
                <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--fg-3)] whitespace-nowrap">
                  <span>磁盘 I/O</span>
                  <span className="font-mono-num">{io.length} 块物理盘</span>
                </div>
                <div className="text-xs font-semibold font-mono-num tabular-nums text-[var(--accent)] leading-snug">
                  R {bytes(totalReadRate)}/s
                </div>
                <div className="text-xs font-semibold font-mono-num tabular-nums text-[var(--warning)] leading-snug">
                  W {bytes(totalWriteRate)}/s
                </div>
                <div className="text-[10.5px] font-mono-num text-[var(--fg-3)] truncate">
                  {Math.round(totalIops)} IOPS · 延迟 {avgLatency.toFixed(1)} ms
                </div>
              </div>
            </div>

            {/* Full-bleed hero CPU/Mem↔Load + 2-up Temp & Fan charts */}
            <MetricsHistoryPanel
              embedded
              hours={hours}
              onHoursChange={setHours}
              points={hist.points}
              loading={hist.loading}
              error={hist.error}
              onRefresh={hist.refresh}
            />

            {/* Bottom compact hotspots eliminating dead space */}
            <div className="grid grid-cols-1 lg:grid-cols-2 gap-3">
              <section className="rounded-[12px] border border-[var(--border)] bg-[var(--surface-2)]/65 px-4 py-3 space-y-2 min-w-0">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold">高占用容器 Top 3</span>
                  <button
                    type="button"
                    onClick={() => setTab('containers')}
                    className="inline-flex items-center gap-0.5 text-[11px] text-[var(--accent)] hover:underline cursor-pointer"
                  >
                    全部 {containersList.length || ''}
                    <ArrowRight className="w-3 h-3" />
                  </button>
                </div>
                {c.error ? (
                  <div className="py-1">{c.status}</div>
                ) : sortedContainers.length === 0 ? (
                  c.status ? (
                    <div className="py-1">{c.status}</div>
                  ) : (
                    <p className="text-xs text-[var(--fg-3)] m-0 py-1">暂无运行中容器统计</p>
                  )
                ) : (
                  <div className="space-y-1.5">
                    {sortedContainers.slice(0, 3).map((item, idx) => {
                      const pct = parsePercent(item.CPUPerc);
                      const barPct = Math.max(4, Math.min(100, (pct / topContainerCpuMax) * 100));
                      const fillColor =
                        idx === 0
                          ? 'var(--accent)'
                          : idx === 1
                            ? 'var(--success)'
                            : 'var(--warning)';
                      return (
                        <div
                          key={item.Name}
                          className="grid grid-cols-[minmax(0,1fr)_72px_108px] items-center gap-2 text-[11px]"
                        >
                          <span className="font-mono-num truncate text-[var(--fg)]">{item.Name}</span>
                          <div className="h-1.5 rounded-full bg-[var(--border-strong)]/60 overflow-hidden">
                            <div
                              className="h-full rounded-full"
                              style={{ width: `${barPct}%`, backgroundColor: fillColor }}
                            />
                          </div>
                          <span className="text-right font-mono-num tabular-nums text-[var(--fg-2)] truncate">
                            {item.CPUPerc} · {String(item.MemUsage || '').split('/')[0]?.trim() || '—'}
                          </span>
                        </div>
                      );
                    })}
                  </div>
                )}
              </section>

              <section className="rounded-[12px] border border-[var(--border)] bg-[var(--surface-2)]/65 px-4 py-3 space-y-2 min-w-0">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold">活跃网卡与磁盘</span>
                  <button
                    type="button"
                    onClick={() => setTab('io')}
                    className="inline-flex items-center gap-0.5 text-[11px] text-[var(--accent)] hover:underline cursor-pointer"
                  >
                    性能详情
                    <ArrowRight className="w-3 h-3" />
                  </button>
                </div>
                {netForTotal.length === 0 && io.length === 0 ? (
                  <p className="text-xs text-[var(--fg-3)] m-0 py-1">正在采集网卡与磁盘速率…</p>
                ) : (
                  <div className="space-y-1.5 text-[11px]">
                    {netForTotal.slice(0, 2).map(([k, v]) => (
                      <div key={k} className="flex items-center justify-between gap-2 min-w-0">
                        <span className="inline-flex items-baseline gap-1.5 min-w-0">
                          <span className="font-mono-num font-semibold text-[var(--fg)]">{v.Name}</span>
                          <span className="text-[10px] text-[var(--fg-3)]">网卡</span>
                        </span>
                        <span className="font-mono-num tabular-nums text-[var(--fg-2)] whitespace-nowrap">
                          ↓ {bytes(v.RX)}/s · ↑ {bytes(v.TX)}/s
                        </span>
                      </div>
                    ))}
                    {io.slice(0, 3).map(([k, v]) => (
                      <div key={k} className="flex items-center justify-between gap-2 min-w-0">
                        <span className="inline-flex items-baseline gap-1.5 min-w-0">
                          <span className="font-mono-num font-semibold text-[var(--fg)]">{v.Name}</span>
                          <span className="text-[10px] text-[var(--fg-3)]">磁盘</span>
                        </span>
                        <span className="font-mono-num tabular-nums text-[var(--fg-2)] whitespace-nowrap">
                          {bytes(v.Read)} / {bytes(v.Write)} · {v.IOPS} IOPS
                        </span>
                      </div>
                    ))}
                  </div>
                )}
              </section>
            </div>
          </>
        )}

        {tab === 'process' && (
          <Grid
            heads={['进程', 'PID', 'CPU', '驻留内存', '操作']}
            rowKeys={filteredProcs.map((p) => String(p.PID))}
            rows={filteredProcs.map((p) => [
              p.Name,
              p.PID,
              p.CPU + '%',
              bytes(p.Memory),
              p.Owned ? (
                <button type="button" className={buttonClass} onClick={() => stop(p)}>
                  结束
                </button>
              ) : (
                '—'
              ),
            ])}
          />
        )}

        {tab === 'net' && (
          <>
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
              <div className={kpiTile}>
                <div className="text-[11px] text-[var(--fg-3)]">物理网卡接收速率</div>
                <div className="text-[19px] font-semibold font-mono-num tabular-nums text-[var(--accent)]">
                  {bytes(totalRxRate)}/s
                </div>
                <div className="text-[10.5px] font-mono-num text-[var(--fg-3)]">
                  累计 {bytes(totalRxBytes)}
                </div>
              </div>
              <div className={kpiTile}>
                <div className="text-[11px] text-[var(--fg-3)]">物理网卡发送速率</div>
                <div className="text-[19px] font-semibold font-mono-num tabular-nums text-[var(--success)]">
                  {bytes(totalTxRate)}/s
                </div>
                <div className="text-[10.5px] font-mono-num text-[var(--fg-3)]">
                  累计 {bytes(totalTxBytes)}
                </div>
              </div>
              <div className={kpiTile}>
                <div className="text-[11px] text-[var(--fg-3)]">网络接口数</div>
                <div className="text-[19px] font-semibold font-mono-num tabular-nums">
                  {physicalNet.length} / {net.length}
                </div>
                <div className="text-[10.5px] text-[var(--fg-3)]">物理接口 / 全部非回环接口</div>
              </div>
            </div>
            <NetworkHistoryChart points={hist.points} hours={hours} />
            <Grid
              heads={['接口', '接收 / 秒', '发送 / 秒', '累计接收', '累计发送']}
              rowKeys={net.map(([, v]) => v.Name)}
              rows={net.map(([k, v]) => [
                v.Name,
                bytes(v.RX),
                bytes(v.TX),
                bytes(r.data?.total?.[k]?.RX ?? 0),
                bytes(r.data?.total?.[k]?.TX ?? 0),
              ])}
            />
          </>
        )}

        {tab === 'io' && (
          <>
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
              <div className={kpiTile}>
                <div className="text-[11px] text-[var(--fg-3)]">总读取速率</div>
                <div className="text-[19px] font-semibold font-mono-num tabular-nums text-[var(--accent)]">
                  {bytes(totalReadRate)}/s
                </div>
                <div className="text-[10.5px] text-[var(--fg-3)]">{io.length} 块物理盘汇总</div>
              </div>
              <div className={kpiTile}>
                <div className="text-[11px] text-[var(--fg-3)]">总写入速率</div>
                <div className="text-[19px] font-semibold font-mono-num tabular-nums text-[var(--warning)]">
                  {bytes(totalWriteRate)}/s
                </div>
                <div className="text-[10.5px] text-[var(--fg-3)]">每分钟写入 SQLite 持久化</div>
              </div>
              <div className={kpiTile}>
                <div className="text-[11px] text-[var(--fg-3)]">合计 IOPS / 延迟</div>
                <div className="text-[19px] font-semibold font-mono-num tabular-nums">
                  {Math.round(totalIops)}
                </div>
                <div className="text-[10.5px] font-mono-num text-[var(--fg-3)]">
                  平均延迟 {avgLatency.toFixed(1)} ms
                </div>
              </div>
            </div>
            <DiskIOHistoryChart points={hist.points} hours={hours} />
            <Grid
              heads={['磁盘', '读取 / 秒', '写入 / 秒', 'IOPS', '平均延迟']}
              rowKeys={io.map(([, v]) => v.Name)}
              rows={io.map(([, v]) => [
                v.Name,
                bytes(v.Read),
                bytes(v.Write),
                v.IOPS,
                v.Latency + ' ms',
              ])}
            />
          </>
        )}

        {tab === 'containers' && (
          <>
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
              <div className={kpiTile}>
                <div className="text-[11px] text-[var(--fg-3)]">运行中容器</div>
                <div className="text-[19px] font-semibold font-mono-num tabular-nums">
                  {containersList.length}
                </div>
                <div className="text-[10.5px] text-[var(--fg-3)]">每 6 秒刷新实时统计</div>
              </div>
              <div className={kpiTile}>
                <div className="text-[11px] text-[var(--fg-3)]">容器 CPU 合计</div>
                <div className="text-[19px] font-semibold font-mono-num tabular-nums text-[var(--accent)]">
                  {totalContainerCpu.toFixed(1)}%
                </div>
                <div className="text-[10.5px] text-[var(--fg-3)] truncate">
                  {sortedContainers[0] ? `Top 1: ${sortedContainers[0].Name}` : '—'}
                </div>
              </div>
              <div className={kpiTile}>
                <div className="text-[11px] text-[var(--fg-3)]">Top 1 内存占用</div>
                <div className="text-[15px] font-semibold font-mono-num tabular-nums truncate">
                  {sortedContainers[0]?.MemPerc || '—'}
                </div>
                <div className="text-[10.5px] font-mono-num text-[var(--fg-3)] truncate">
                  {sortedContainers[0]?.MemUsage || '—'}
                </div>
              </div>
            </div>
            <Grid
              heads={['容器', 'CPU', '内存', '网络收发', '磁盘读写']}
              rowKeys={sortedContainers.map((v) => v.Name)}
              rows={sortedContainers.map((v) => [v.Name, v.CPUPerc, v.MemUsage, v.NetIO, v.BlockIO])}
            />
            <MemoryGovernanceCard />
          </>
        )}

        {term && (
          <ActionDialog
            danger
            title={'结束 ' + term.Name + '（' + term.PID + '）'}
            message="将发送 SIGTERM，未保存的数据可能丢失。"
            onClose={() => stop(undefined)}
            onSubmit={async () => {
              await request(base + 'stop', post(term));
              r.refresh();
            }}
          />
        )}
      </div>
    </WindowSidebarLayout>
  );
}
type Sample = {
  standby?: boolean;
  cycles?: number;
  tempC?: number;
  percentUsed?: number;
  powerOnHours?: number;
  pending?: number;
  reallocated?: number;
  written?: number;
  tests?: string[];
  mediaErrors?: number;
};
type Disk = {
  path: string;
  serial: string;
  model: string;
  kind: string;
  smart?: Sample;
  sleepMinutes?: number;
};
type Point = { at: number; sample: Sample };

function DiskTempChart({ points }: { points: Point[] }) {
  const [wrapRef, width] = useMeasuredWidth(560);
  const chartH = 80;
  const padY = 6;
  const plotH = chartH - padY * 2;
  let rawMin = Infinity;
  let rawMax = -Infinity;
  for (const p of points) {
    const t = p.sample.tempC!;
    if (t < rawMin) rawMin = t;
    if (t > rawMax) rawMax = t;
  }
  const minT = Math.floor(rawMin - 2);
  const maxT = Math.ceil(Math.max(rawMax + 2, rawMin + 4));
  const tempSpan = Math.max(1, maxT - minT);
  const tStart = points[0].at;
  const tEnd = points[points.length - 1].at;
  const timeSpan = Math.max(1, tEnd - tStart);
  const polyPoints = points
    .map((p) => {
      const x = ((p.at - tStart) / timeSpan) * width;
      const y = padY + (1 - (p.sample.tempC! - minT) / tempSpan) * plotH;
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
  const startLabel = new Date(tStart * 1000).toLocaleString();
  const endLabel = new Date(tEnd * 1000).toLocaleString();

  return (
    <div className="space-y-1">
      <div className={muted}>温度趋势（°C）</div>
      <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-1 items-stretch min-w-0">
        <div
          data-axis="y"
          aria-hidden="true"
          className="flex flex-col justify-between items-end text-[9.5px] leading-none font-mono-num tabular-nums text-[var(--fg-3)] select-none whitespace-nowrap py-0.5"
        >
          <span>{maxT}°C</span>
          <span>{minT}°C</span>
        </div>
        <div ref={wrapRef} className="min-w-0 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] overflow-hidden leading-none">
          <svg viewBox={`0 0 ${width} ${chartH}`} style={{ height: chartH }} className="w-full block" role="img" aria-label="磁盘温度趋势">
            <line x1={0} y1={padY} x2={width} y2={padY} stroke="var(--border)" strokeDasharray="3 3" />
            <line x1={0} y1={padY + plotH} x2={width} y2={padY + plotH} stroke="var(--border)" strokeDasharray="3 3" />
            <polyline
              points={polyPoints}
              fill="none"
              stroke="var(--accent)"
              strokeWidth="2"
              strokeLinejoin="round"
              strokeLinecap="round"
            />
          </svg>
        </div>
        <div aria-hidden="true" />
        <div
          data-axis="x"
          aria-hidden="true"
          className="flex items-center justify-between gap-2 text-[9.5px] leading-none font-mono-num tabular-nums text-[var(--fg-3)] select-none"
        >
          <span>{startLabel}</span>
          <span>{endLabel}</span>
        </div>
      </div>
    </div>
  );
}

export function DiskHealth({
  overviewLoaded = true,
  helperConnected = false,
  smartctlReady = false,
  smartLoading = false,
  onRefreshOverview,
  onOpenSmart,
  onToast,
}: {
  overviewLoaded?: boolean;
  helperConnected?: boolean;
  smartctlReady?: boolean;
  smartLoading?: boolean;
  onRefreshOverview?: () => void | Promise<void>;
  onOpenSmart?: (devicePath: string) => void;
  onToast?: (msg: string) => void;
} = {}) {
  const r = useReading<{ disks: Disk[]; series: Record<string, Point[]> }>('disks');
  const [disk, choose] = useState<Disk>(),
    [minutes, setMinutes] = useState(20),
    [testingKey, setTestingKey] = useState(''),
    [confirmLong, setConfirmLong] = useState<Disk | null>(null);

  const refreshDisks = r.refresh;
  useEffect(() => {
    const onRefresh = () => refreshDisks();
    window.addEventListener('harbordesk:disk-health-refresh', onRefresh);
    return () => window.removeEventListener('harbordesk:disk-health-refresh', onRefresh);
  }, [refreshDisks]);

  async function runSelfTest(path: string, mode: 'short' | 'long') {
    const key = `${path}:${mode}`;
    setTestingKey(key);
    try {
      const res = await startDiskSelfTest(path, mode);
      onToast?.(res.output || (mode === 'short' ? '已启动短期自检' : '已启动长期自检'));
    } catch (err) {
      onToast?.(`启动自检失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setTestingKey('');
    }
  }

  return (
    <>
      <div className="flex flex-wrap gap-3 items-center justify-between">
        <div className="flex flex-wrap items-center gap-2">
          <span className={muted}>每 15 分钟采样 · 近 30 天 · 休眠时跳过 SMART</span>
          <span className="text-[11px] px-2 py-0.5 rounded-full border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]">
            {!overviewLoaded
              ? 'smartmontools 检测中…'
              : smartctlReady
                ? 'smartmontools 已就绪'
                : 'smartmontools 未就绪'}
          </span>
        </div>
        <button
          type="button"
          className={`h-8 ${buttonClass}`}
          onClick={() => {
            r.refresh();
            void onRefreshOverview?.();
          }}
        >
          刷新趋势
        </button>
      </div>
      {r.status}
      {(Array.isArray(r.data?.disks) ? r.data.disks : []).map((d) => {
        const s = d.smart || {},
          pts = Array.isArray(r.data?.series?.[d.path]) ? r.data!.series[d.path] : [],
          awake = pts.filter((p, i) => i && pts[i - 1].sample.standby && !p.sample.standby);
        const valid = pts
            .filter((p) => p.sample.tempC != null && Number.isFinite(p.sample.tempC))
            .sort((a, b) => a.at - b.at),
          first = pts.find((p) => p.sample.reallocated != null || p.sample.pending != null)?.sample;
        const canTest = helperConnected && smartctlReady && !testingKey;
        return (
          <section key={d.path} className={card}>
            <div className="flex flex-wrap items-center gap-2">
              <strong className="mr-auto text-sm">
                {d.model} · {d.path}
              </strong>
              <span className="text-[var(--fg-2)]">{s.standby ? '休眠中' : d.kind}</span>
              {d.kind === 'HDD' && d.serial && d.path.startsWith('/dev/sd') && (
                <button
                  type="button"
                  className={`h-7 px-2.5 ${buttonClass}`}
                  onClick={() => {
                    choose(d);
                    setMinutes(d.sleepMinutes ?? 20);
                  }}
                >
                  自动休眠 ·{' '}
                  {d.sleepMinutes == null
                    ? '未设置'
                    : d.sleepMinutes
                      ? d.sleepMinutes + ' 分钟'
                      : '关闭'}
                </button>
              )}
              {onOpenSmart && (
                <button
                  type="button"
                  disabled={smartLoading || !helperConnected}
                  className={`h-7 px-2.5 ${buttonClass}`}
                  onClick={() => onOpenSmart(d.path)}
                >
                  SMART 详情
                </button>
              )}
              <button
                type="button"
                disabled={!canTest}
                className={`h-7 px-2.5 ${buttonClass}`}
                onClick={() => void runSelfTest(d.path, 'short')}
              >
                {testingKey === `${d.path}:short` ? '启动中…' : '短期自检'}
              </button>
              <button
                type="button"
                disabled={!canTest}
                className={`h-7 px-2.5 ${buttonClass}`}
                onClick={() => setConfirmLong(d)}
              >
                {testingKey === `${d.path}:long` ? '启动中…' : '长期自检'}
              </button>
            </div>
            <div className="grid grid-cols-2 md:grid-cols-4 gap-3">
              {Object.entries({
                通电小时: s.powerOnHours,
                通电次数: s.cycles,
                '温度 °C': s.tempC,
                预计剩余寿命: s.percentUsed != null ? Math.max(0, 100 - s.percentUsed) + '%' : null,
                累计写入: s.written != null ? bytes(s.written) : null,
                介质错误: s.mediaErrors,
                '重映射 · 首次 → 当前':
                  (first?.reallocated ?? '—') + ' → ' + (s.reallocated ?? '—'),
                '待处理 · 首次 → 当前': (first?.pending ?? '—') + ' → ' + (s.pending ?? '—'),
              }).map(([k, v]) => (
                <div key={k}>
                  <p className={muted}>{k}</p>
                  <p className="mt-1 font-semibold">{v ?? '—'}</p>
                </div>
              ))}
            </div>
            {valid.length > 1 && <DiskTempChart points={valid} />}
            <details>
              <summary className="cursor-pointer">自检记录与唤醒线索</summary>
              <p className="my-2">{s.tests?.join(' / ') || '暂无自检记录'}</p>
              <p>
                从休眠转为活动的采样时间 ·{' '}
                {awake
                  .slice(-8)
                  .map((p) => new Date(p.at * 1000).toLocaleString())
                  .join('、') || '暂无变化'}
              </p>
              <p className={muted}>可对照操作中心的文件任务、定时脚本和容器日志排查。</p>
            </details>
          </section>
        );
      })}
      {confirmLong && (
        <ActionDialog
          title={`启动长期自检 · ${confirmLong.path}`}
          label="启动长期自检"
          message={`将对 ${confirmLong.model || confirmLong.path} 执行全盘 SMART 长期自检，可能耗时数小时并影响机械盘休眠与读写延迟。确定继续吗？`}
          onClose={() => setConfirmLong(null)}
          onSubmit={async () => {
            const target = confirmLong.path;
            setConfirmLong(null);
            await runSelfTest(target, 'long');
          }}
        />
      )}
      {disk && (
        <ActionDialog
          title={'自动休眠 · ' + disk.path}
          message="仅支持兼容 ATA 指令的机械盘。工作台数据库每分钟写入，所在磁盘可能无法休眠。启用后自动索引间隔延长至约 4 小时。"
          onClose={() => choose(undefined)}
          onSubmit={async () => {
            await request(
              base + 'sleep',
              post({ device: disk.path, serial: disk.serial, minutes }),
            );
            r.refresh();
          }}
        >
          <select
            className={fieldClass}
            value={minutes}
            onChange={(e) => setMinutes(+e.target.value)}
          >
            {[0, 5, 10, 15, 20, 30, 60, 120].map((v) => (
              <option key={v} value={v}>
                {v ? v + ' 分钟' : '关闭'}
              </option>
            ))}
          </select>
        </ActionDialog>
      )}
    </>
  );
}
type Container = {
  Stack:string;Depends:string;Restarts:number;
  ID: string;
  Name: string;
  Running: boolean;
  Mode: string;
  Networks: Record<string, { IPAddress: string; Gateway: string; IPPrefixLen: number }>;
  Ports: Record<string, { HostIp: string; HostPort: string }[]>;
};
export function DockerNetwork() {
  const r = useReading<{
    items: Container[];
    macvlan:Record<string,{parent:string;shimName:string;routeCidr?:string;dynamicCidrs?:string[];hostAccess:boolean}>;
    rules: Record<string, string>;
    firewall: Record<string, string>;
  }>('docker-network');
  const [id, choose] = useState(''),
    [mode, setMode] = useState('http'),
    [host, setHost] = useState(location.hostname),
    [port, setPort] = useState('80'),
    [result, show] = useState(''),
    [busy, setBusy] = useState(false);
  const items = r.data?.items || [],
    running = items.filter((i) => i.Running);
  const bindings = items.flatMap((i) =>
    Object.entries(i.Ports || {}).flatMap(([dest, ports]) =>
      (ports || []).filter((p) => p.HostPort).map((p) => ({ i, dest, ...p })),
    ),
  );
  const netEntries = items.flatMap((i) => {
    const nets = Object.entries(i.Networks || {});
    return nets.length
      ? nets.map(([n, v]) => ({
          key: `${i.ID}:${n}`,
          cells: [
            i.Name,
            n,
            v.IPAddress ? v.IPAddress + '/' + v.IPPrefixLen : '—',
            v.Gateway || '—',
          ],
        }))
      : [{ key: `${i.ID}:none`, cells: [i.Name, i.Mode, '—', '—'] }];
  });
  return (
    <>
      {r.status}
      <section className={card}>
        <div className="flex items-center gap-2">
          <strong className="mr-auto">从容器测试</strong>
          <button type="button" className={buttonClass} onClick={r.refresh}>
            刷新网络
          </button>
        </div>
        <form
          className="flex gap-2 flex-wrap"
          onSubmit={async (e) => {
            e.preventDefault();
            if (busy) return;
            setBusy(true);
            show('');
            try {
              show(
                await request<string>(
                  base + 'probe',
                  post({ id: id || running[0]?.ID, mode, host, port: +port }),
                ),
              );
            } catch (e) {
              show((e as Error).message);
            } finally {
              setBusy(false);
            }
          }}
        >
          <select
            aria-label="来源容器"
            className={fieldClass + ' max-w-52'}
            value={id || running[0]?.ID || ''}
            onChange={(e) => choose(e.target.value)}
          >
            {running.map((i) => (
              <option key={i.ID} value={i.ID}>
                {i.Name}
              </option>
            ))}
          </select>
          <select
            aria-label="协议"
            className={fieldClass + ' max-w-28'}
            value={mode}
            onChange={(e) => setMode(e.target.value)}
          >
            {['http', 'https', 'tcp', 'dns'].map((v) => (
              <option key={v} value={v}>
                {v.toUpperCase()}
              </option>
            ))}
          </select>
          <input
            aria-label="目标地址"
            className={fieldClass + ' max-w-52'}
            required
            value={host}
            onChange={(e) => setHost(e.target.value)}
          />
          {mode !== 'dns' && (
            <input
              aria-label="端口"
              className={fieldClass + ' max-w-24'}
              type="number"
              required
              min={1}
              max={65535}
              value={port}
              onChange={(e) => setPort(e.target.value)}
            />
          )}
          <button type="submit" className={buttonClass} disabled={!running.length || busy}>
            {busy ? '测试中…' : '测试'}
          </button>
        </form>
        {result && (
          <pre className="max-h-48 overflow-auto rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/70 p-3 text-[11px] font-mono-num whitespace-pre-wrap break-all">
            {result}
          </pre>
        )}
        <p className={muted}>
          防火墙服务 ·{' '}
          {Object.entries(r.data?.firewall || {})
            .map(([k, v]) => k + ' ' + (v || '未知'))
            .join(' / ')}
        </p>
        <details>
          <summary className="cursor-pointer">防火墙放行规则</summary>
          {Object.entries(r.data?.rules || {}).map(([name, rules]) => (
            <div key={name} className="mt-3">
              {name}
              <pre className="mt-1 break-all whitespace-pre-wrap text-[var(--fg-2)]">{rules}</pre>
            </div>
          ))}
        </details>
      </section>
      {!!Object.keys(r.data?.macvlan||{}).length&&<section className={card}><b>macvlan 回访路由</b>{Object.entries(r.data?.macvlan||{}).map(([name,m])=><p key={name}>{m.parent} → {name} → {m.hostAccess?m.shimName+' · '+(m.dynamicCidrs?.join('、')||m.routeCidr||'暂无路由'):'未开启互通'}</p>)}</section>}
      <section className={card}><details><summary>应用依赖与重启次数</summary>{items.map(i=><p className="mt-2 break-all" key={i.ID}>{i.Stack||'独立容器'} / {i.Name} · 重启 {i.Restarts||0} 次 {i.Depends&&' · 依赖 '+i.Depends}</p>)}</details></section>
      <Grid
        heads={['容器', '网络', 'IP 地址', '网关']}
        rowKeys={netEntries.map((entry) => entry.key)}
        rows={netEntries.map((entry) => entry.cells)}
      />
      <Grid
        heads={['容器', '宿主机', '容器端口', '状态']}
        rowKeys={bindings.map(
          (b, idx) => `${b.i.ID}:${b.HostIp || '0.0.0.0'}:${b.HostPort}:${b.dest}:${idx}`,
        )}
        rows={bindings.map((b) => [
          b.i.Name,
          <button
            type="button"
            title={`填入端口 ${b.HostPort}`}
            className="text-[var(--accent)] hover:underline cursor-pointer font-mono-num"
            onClick={() => setPort(b.HostPort)}
          >
            {b.HostIp || '0.0.0.0'}:{b.HostPort}
          </button>,
          b.dest,
          bindings.some(
            (x) =>
              x !== b &&
              x.HostPort === b.HostPort &&
              x.dest.split('/')[1] === b.dest.split('/')[1] &&
              (!x.HostIp ||
                !b.HostIp ||
                x.HostIp === b.HostIp ||
                [x.HostIp, b.HostIp].includes('0.0.0.0')),
          )
            ? '可能冲突'
            : b.i.Running
              ? '运行中'
              : '已停止',
        ])}
      />
    </>
  );
}
