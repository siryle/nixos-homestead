import { useEffect, useState } from 'react';
import { fetchNetworkOverview, type HostNetTrafficPoint } from '../../hostApi';
import { formatBytes, formatSpeed } from '../../lib/format';
import type { DemoMount, DemoSnapshot, HardwareInfo, PageId, SystemStatus } from '../../types';
import { BrandLogo } from '../BrandLogo';

export interface StoragePoolEntry {
  id: string;
  label: string;
  tooltip: string;
  total: number;
  used: number;
  pct: number;
}

export function formatPoolRatio(used: number, total: number): string {
  const usedStr = formatBytes(used, { compact: true });
  const totalStr = formatBytes(total, { compact: true });
  const [uv, uu] = usedStr.split(' ');
  const [tv, tu] = totalStr.split(' ');
  if (uu && uu === tu) return `${uv}/${tv} ${uu}`;
  return `${usedStr}/${totalStr}`;
}

function buildSmoothCurve(
  values: number[],
  width: number,
  height: number,
  maxVal: number,
): { d: string; endX: number; endY: number } {
  const pts =
    values.length === 0
      ? [0, 0, 0, 0]
      : values.length === 1
        ? [values[0], values[0]]
        : values;
  const safeMax = Math.max(maxVal, 1);
  const step = width / (pts.length - 1);
  const topPad = 4;
  const botPad = 3;
  const span = height - topPad - botPad;
  const coords = pts.map((v, i) => ({
    x: i * step,
    y: height - botPad - Math.max(0, Math.min(1, v / safeMax)) * span,
  }));
  let d = `M${coords[0].x.toFixed(1)},${coords[0].y.toFixed(1)}`;
  for (let i = 1; i < coords.length; i++) {
    const prev = coords[i - 1];
    const curr = coords[i];
    const cx = ((prev.x + curr.x) / 2).toFixed(1);
    d += ` C${cx},${prev.y.toFixed(1)} ${cx},${curr.y.toFixed(1)} ${curr.x.toFixed(1)},${curr.y.toFixed(1)}`;
  }
  const last = coords[coords.length - 1];
  return { d, endX: last.x, endY: last.y };
}

function aggregateTraffic(points: HostNetTrafficPoint[], preferredIface?: string): {
  rxSeries: number[];
  txSeries: number[];
  rxNow: number;
  txNow: number;
} {
  if (!points.length) {
    return { rxSeries: [], txSeries: [], rxNow: 0, txNow: 0 };
  }
  const filtered =
    preferredIface && points.some((p) => p.interface === preferredIface)
      ? points.filter((p) => p.interface === preferredIface)
      : points;
  const byTs = new Map<string, { rx: number; tx: number }>();
  for (const p of filtered) {
    if (p.interface === 'lo') continue;
    const prev = byTs.get(p.timestamp) ?? { rx: 0, tx: 0 };
    byTs.set(p.timestamp, {
      rx: prev.rx + (p.rxBytesPerSec || 0),
      tx: prev.tx + (p.txBytesPerSec || 0),
    });
  }
  const entries = Array.from(byTs.entries()).sort((a, b) => a[0].localeCompare(b[0])).slice(-18);
  const rxSeries = entries.map(([, v]) => v.rx);
  const txSeries = entries.map(([, v]) => v.tx);
  return {
    rxSeries,
    txSeries,
    rxNow: rxSeries[rxSeries.length - 1] ?? 0,
    txNow: txSeries[txSeries.length - 1] ?? 0,
  };
}

interface SystemWidgetProps {
  visible: boolean;
  live?: boolean;
  isAdmin: boolean;
  status: SystemStatus | null;
  snapshot: DemoSnapshot | null;
  hardware: HardwareInfo | null;
  storagePools: StoragePoolEntry[];
  onOpenApp: (page: PageId) => void;
}

export function SystemWidget({
  visible,
  live = false,
  isAdmin,
  status,
  snapshot,
  hardware,
  storagePools,
  onOpenApp,
}: SystemWidgetProps) {
  const cpuRaw = snapshot?.workspace?.info?.cpu;
  const cpuPct =
    typeof cpuRaw === 'number' && Number.isFinite(cpuRaw) ? Math.max(0, Math.min(100, cpuRaw)) : null;

  const totalMem = snapshot?.workspace?.info?.totalMemory ?? 0;
  const usedMem = snapshot?.workspace?.info?.usedMemory ?? 0;
  const memPct =
    totalMem > 0 && usedMem > 0 ? Math.max(0, Math.min(100, (usedMem / totalMem) * 100)) : null;

  const [traffic, setTraffic] = useState<{
    rxSeries: number[];
    txSeries: number[];
    rxNow: number;
    txNow: number;
  }>({ rxSeries: [], txSeries: [], rxNow: 0, txNow: 0 });

  useEffect(() => {
    if (!visible || !isAdmin || !live) return;
    let stopped = false;
    let timer: number | undefined;
    const poll = async () => {
      if (stopped) return;
      if (!document.hidden) {
        try {
          const overview = await fetchNetworkOverview();
          if (stopped) return;
          const primary = overview.interfaces?.find((i) => i.defaultRoute)?.name;
          const agg = aggregateTraffic(overview.trafficHistory ?? [], primary);
          setTraffic((prev) => {
            if (agg.rxSeries.length >= 2) return agg;
            const nextRx = [...prev.rxSeries.slice(-17), agg.rxNow];
            const nextTx = [...prev.txSeries.slice(-17), agg.txNow];
            return { rxSeries: nextRx, txSeries: nextTx, rxNow: agg.rxNow, txNow: agg.txNow };
          });
        } catch {
          // Best-effort telemetry; keep rendering cleanly without blocking UI.
        }
      }
      if (!stopped) timer = window.setTimeout(() => void poll(), 5000);
    };
    void poll();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [visible, isAdmin, live]);

  const containers = snapshot?.containers ?? [];
  const runningContainers = containers.filter((c) => c.state === 'running').length;
  const totalContainers = containers.length || (snapshot?.stacks?.length ?? 0);
  const displayRunning = containers.length
    ? runningContainers
    : (snapshot?.stacks ?? []).filter((s) => s.status === 'running').length;

  const cloudMounts: DemoMount[] = (snapshot?.mounts ?? []).filter(
    (m) => (!m.disk || m.disk.total <= 0) && (m.type === 'pan115' || m.type === 'smb'),
  );

  const dockerConnected = snapshot?.workspace?.info?.connected;
  const uptime = snapshot?.workspace?.info?.uptime;
  const healthLabel =
    dockerConnected === false ? 'Docker 离线' : uptime ? `健康 · ${uptime}` : '健康 · 运行中';

  const cpuTemp = hardware?.cpuTempC != null ? `${Math.round(hardware.cpuTempC)}°C` : null;
  const primaryFan = hardware?.fans?.[0]?.rpm ? `${hardware.fans[0].rpm} RPM` : null;
  const sensorSummary = [cpuTemp, primaryFan].filter(Boolean).join(' · ');

  const cpuDash = cpuPct != null ? (cpuPct / 100) * 91 : 0;
  const memDash = memPct != null ? (memPct / 100) * 91 : 0;

  const rxSpeed = formatSpeed(traffic.rxNow);
  const txSpeed = formatSpeed(traffic.txNow);
  const maxTraffic = Math.max(...traffic.rxSeries, ...traffic.txSeries, 1024);
  const rxCurve = buildSmoothCurve(traffic.rxSeries, 198, 30, maxTraffic);
  const txCurve = buildSmoothCurve(traffic.txSeries, 198, 30, maxTraffic);

  return (
    <aside
      aria-label="系统状态挂件"
      className={`hd-os-widget ${visible ? 'is-open' : 'is-hidden'}`}
    >
      {/* Host Header */}
      <div className="hd-os-w-sec">
        <div className="flex items-center gap-2.5">
          <BrandLogo className="w-8 h-8 rounded-[9px]" />
          <div className="min-w-0 flex-1">
            <div
              className="text-[12.5px] font-semibold leading-tight tracking-tight text-white truncate"
              title={snapshot?.workspace?.info?.name || status?.hostname || 'HarborDesk'}
            >
              HarborDesk
            </div>
            <div className="flex items-center gap-1.5 text-[10px] text-white/68 mt-0.5 truncate">
              <span
                className="w-1.5 h-1.5 rounded-full shrink-0"
                style={{
                  background: dockerConnected === false ? '#fbbf24' : '#34d399',
                  boxShadow:
                    dockerConnected === false
                      ? '0 0 8px rgba(251,191,36,0.75)'
                      : '0 0 8px rgba(52,211,153,0.9)',
                }}
              />
              <span className="truncate">{healthLabel}</span>
            </div>
          </div>
          {status?.version && (
            <span className="text-[9.5px] font-mono-num px-2 py-0.5 rounded-full bg-white/10 border border-white/15 text-white/82 shrink-0">
              v{status.version}
            </span>
          )}
        </div>
      </div>

      {/* System Resources (Admin) */}
      {isAdmin && (
        <div className="hd-os-w-sec">
          <div className="flex items-center justify-between text-[10.5px] text-white/74 mb-2.5">
            <span className="font-medium">系统资源</span>
            {sensorSummary && (
              <span className="font-mono-num text-[9.5px] text-white/58">{sensorSummary}</span>
            )}
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div className="flex items-center gap-2">
              <svg className="w-9 h-9 shrink-0" viewBox="0 0 36 36" aria-hidden="true">
                <circle
                  cx="18"
                  cy="18"
                  r="14.5"
                  fill="none"
                  stroke="rgba(255,255,255,0.14)"
                  strokeWidth="2.8"
                />
                <circle
                  cx="18"
                  cy="18"
                  r="14.5"
                  fill="none"
                  stroke="#60d5fa"
                  strokeWidth="2.8"
                  strokeLinecap="round"
                  strokeDasharray={`${cpuDash.toFixed(1)} 91`}
                  transform="rotate(-90 18 18)"
                />
              </svg>
              <div className="min-w-0">
                <div className="text-[15px] font-semibold font-mono-num leading-none text-white">
                  {cpuPct != null ? (
                    <>
                      {Math.round(cpuPct)}
                      <span className="text-[9.5px] font-normal text-white/62 ml-0.5">%</span>
                    </>
                  ) : (
                    '—'
                  )}
                </div>
                <div className="text-[9.5px] text-white/62 mt-1">CPU</div>
              </div>
            </div>
            <div className="flex items-center gap-2">
              <svg className="w-9 h-9 shrink-0" viewBox="0 0 36 36" aria-hidden="true">
                <circle
                  cx="18"
                  cy="18"
                  r="14.5"
                  fill="none"
                  stroke="rgba(255,255,255,0.14)"
                  strokeWidth="2.8"
                />
                <circle
                  cx="18"
                  cy="18"
                  r="14.5"
                  fill="none"
                  stroke="#a5b4fc"
                  strokeWidth="2.8"
                  strokeLinecap="round"
                  strokeDasharray={`${memDash.toFixed(1)} 91`}
                  transform="rotate(-90 18 18)"
                />
              </svg>
              <div className="min-w-0">
                <div className="text-[15px] font-semibold font-mono-num leading-none text-white">
                  {memPct != null ? (
                    <>
                      {Math.round(memPct)}
                      <span className="text-[9.5px] font-normal text-white/62 ml-0.5">%</span>
                    </>
                  ) : (
                    '—'
                  )}
                </div>
                <div className="text-[9.5px] text-white/62 mt-1">内存</div>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Real-time Network Traffic Sparkline (Admin) */}
      {isAdmin && (
        <button
          type="button"
          onClick={() => onOpenApp('network')}
          className="hd-os-w-sec w-full text-left hover:bg-white/6 transition-colors cursor-pointer"
          title="点击打开网络管理"
        >
          <div className="flex items-baseline justify-between mb-2 font-mono-num">
            <span className="text-[11.5px] font-semibold text-emerald-300">
              ↓ {rxSpeed.value}{' '}
              <span className="text-[8.5px] font-normal text-emerald-200/70">{rxSpeed.unit}</span>
            </span>
            <span className="text-[11.5px] font-semibold text-sky-300">
              ↑ {txSpeed.value}{' '}
              <span className="text-[8.5px] font-normal text-sky-200/70">{txSpeed.unit}</span>
            </span>
          </div>
          <svg
            className="w-full h-8 block overflow-visible"
            viewBox="0 0 198 30"
            preserveAspectRatio="none"
            aria-hidden="true"
          >
            <defs>
              <linearGradient id="hdWNetRxFill" x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="#6ee7b7" stopOpacity="0.28" />
                <stop offset="100%" stopColor="#6ee7b7" stopOpacity="0" />
              </linearGradient>
            </defs>
            <path d={`${rxCurve.d} L198,30 L0,30 Z`} fill="url(#hdWNetRxFill)" />
            <path
              d={rxCurve.d}
              fill="none"
              stroke="#6ee7b7"
              strokeWidth="1.45"
              strokeLinecap="round"
            />
            <path
              d={txCurve.d}
              fill="none"
              stroke="#93c5fd"
              strokeWidth="1.2"
              strokeLinecap="round"
              strokeOpacity="0.85"
            />
            <circle cx={rxCurve.endX} cy={rxCurve.endY} r="2.4" fill="#6ee7b7" />
            <circle cx={txCurve.endX} cy={txCurve.endY} r="2.0" fill="#93c5fd" />
          </svg>
        </button>
      )}

      {/* Storage Pools */}
      <button
        type="button"
        onClick={() => onOpenApp('files')}
        className="hd-os-w-sec w-full text-left hover:bg-white/6 transition-colors cursor-pointer"
        title="点击打开文件空间"
      >
        <div className="flex items-center justify-between text-[10.5px] text-white/74 mb-2.5">
          <span className="font-medium">存储池</span>
          {storagePools.length > 0 && (
            <span className="font-mono-num text-[9.5px] text-white/58">
              {storagePools.length} 个池
            </span>
          )}
        </div>

        {storagePools.length === 0 && cloudMounts.length === 0 ? (
          <div className="text-[10px] text-white/55 py-1">暂未挂载存储卷</div>
        ) : (
          <div className="space-y-2.5 max-h-[150px] overflow-y-auto no-scrollbar">
            {storagePools.map((pool, idx) => {
              const barBg =
                pool.pct >= 95
                  ? 'linear-gradient(90deg,#f87171,#ef4444)'
                  : pool.pct >= 85
                    ? 'linear-gradient(90deg,#fbbf24,#f59e0b)'
                    : idx === 1
                      ? 'linear-gradient(90deg,#34d399,#6ee7b7)'
                      : 'linear-gradient(90deg,#60a5fa,#38bdf8)';
              return (
                <div key={pool.id} title={pool.tooltip}>
                  <div className="flex items-baseline justify-between gap-2 text-[10.5px] mb-1">
                    <span className="text-white/92 font-medium truncate min-w-0">{pool.label}</span>
                    <span className="font-mono-num text-[9.5px] text-white/66 shrink-0">
                      {formatPoolRatio(pool.used, pool.total)}
                    </span>
                  </div>
                  <div className="h-[3.5px] rounded-full bg-white/15 overflow-hidden">
                    <div
                      className="h-full rounded-full transition-[width] duration-300"
                      style={{ width: `${pool.pct}%`, background: barBg }}
                    />
                  </div>
                </div>
              );
            })}
            {cloudMounts.map((m) => (
              <div key={m.id}>
                <div className="flex items-baseline justify-between gap-2 text-[10.5px] mb-1">
                  <span className="text-white/92 font-medium truncate min-w-0">{m.name}</span>
                  <span className="font-mono-num text-[9.5px] text-amber-300/90 shrink-0">
                    {m.type === 'pan115' ? '已挂载 · 115' : '已挂载 · SMB'}
                  </span>
                </div>
                <div className="h-[3.5px] rounded-full bg-white/15 overflow-hidden">
                  <div
                    className="h-full rounded-full w-full"
                    style={{
                      background: 'linear-gradient(90deg,rgba(251,191,36,0.38),rgba(252,211,77,0.72))',
                    }}
                  />
                </div>
              </div>
            ))}
          </div>
        )}
      </button>

      {/* Bottom KPI (Admin) */}
      {isAdmin && (
        <div className="hd-os-w-sec !p-0">
          <button
            type="button"
            onClick={() => onOpenApp('stacks')}
            className="w-full py-3 px-4 flex items-center justify-between hover:bg-white/8 transition-colors cursor-pointer"
            title="打开容器与栈"
          >
            <span className="text-[10.5px] text-white/70">容器运行</span>
            <span className="text-[14px] font-semibold font-mono-num leading-tight text-white">
              {displayRunning}
              <span className="text-[10.5px] font-normal text-white/45"> / {totalContainers}</span>
            </span>
          </button>
        </div>
      )}
    </aside>
  );
}

/**
 * Compact status summary strip shown on mobile (< 768px) desktop home
 * where the right-side SystemWidget is hidden.
 */
export function MobileStatusStrip({
  isAdmin,
  snapshot,
  storagePools,
  onOpenApp,
}: {
  isAdmin: boolean;
  snapshot: DemoSnapshot | null;
  storagePools: StoragePoolEntry[];
  onOpenApp: (page: PageId) => void;
}) {
  const cpuRaw = snapshot?.workspace?.info?.cpu;
  const cpuPct =
    typeof cpuRaw === 'number' && Number.isFinite(cpuRaw) ? Math.max(0, Math.min(100, cpuRaw)) : null;
  const totalMem = snapshot?.workspace?.info?.totalMemory ?? 0;
  const usedMem = snapshot?.workspace?.info?.usedMemory ?? 0;
  const memPct =
    totalMem > 0 && usedMem > 0 ? Math.max(0, Math.min(100, (usedMem / totalMem) * 100)) : null;

  const containers = snapshot?.containers ?? [];
  const runningContainers = containers.length
    ? containers.filter((c) => c.state === 'running').length
    : (snapshot?.stacks ?? []).filter((s) => s.status === 'running').length;
  const totalContainers = containers.length || (snapshot?.stacks?.length ?? 0);
  const dockerOk = snapshot?.workspace?.info?.connected !== false;

  const primaryPool = storagePools[0];

  return (
    <section aria-label="系统状态摘要" className="hd-os-mobile-status">
      {isAdmin && (
        <>
          <button
            type="button"
            onClick={() => onOpenApp('settings')}
            className="hd-os-ms-item"
          >
            <span className="hd-os-ms-label">CPU</span>
            <span className="hd-os-ms-val font-mono-num">
              {cpuPct != null ? `${Math.round(cpuPct)}%` : '—'}
            </span>
          </button>
          <button
            type="button"
            onClick={() => onOpenApp('settings')}
            className="hd-os-ms-item"
          >
            <span className="hd-os-ms-label">内存</span>
            <span className="hd-os-ms-val font-mono-num">
              {memPct != null ? `${Math.round(memPct)}%` : '—'}
            </span>
          </button>
        </>
      )}
      <button
        type="button"
        onClick={() => onOpenApp('files')}
        className="hd-os-ms-item"
      >
        <span className="hd-os-ms-label">存储</span>
        <span className="hd-os-ms-val font-mono-num">
          {primaryPool ? `${primaryPool.pct}%` : storagePools.length ? `${storagePools.length} 池` : '—'}
        </span>
      </button>
      {isAdmin && (
        <button
          type="button"
          onClick={() => onOpenApp('stacks')}
          className="hd-os-ms-item"
        >
          <span className="hd-os-ms-label">Docker</span>
          <span className="hd-os-ms-val font-mono-num inline-flex items-center gap-1">
            <span
              className="w-1.5 h-1.5 rounded-full shrink-0"
              style={{ background: dockerOk ? '#34d399' : '#fbbf24' }}
            />
            {totalContainers > 0 ? `${runningContainers}/${totalContainers}` : dockerOk ? '在线' : '离线'}
          </span>
        </button>
      )}
    </section>
  );
}
