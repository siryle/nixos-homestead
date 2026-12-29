import { useCallback, useEffect, useState, type ReactNode } from 'react';
import { Activity, Cpu, Network, HardDrive, Boxes } from 'lucide-react';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';
import { MetricsHistoryPanel } from './MetricsHistoryPanel';
import { request } from '../api';
import { startDiskSelfTest } from '../hostApi';
import { formatBytes } from '../lib/format';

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
    if (!path || !visible) return;
    const c = new AbortController();
    let timer: number;
    async function load() {
      try {
        const v = await request<T>(base + path, { signal: c.signal });
        if (!c.signal.aborted) {
          setData(v);
          warn('');
        }
      } catch (e) {
        if (!c.signal.aborted) warn((e as Error).message);
      }
      if (delay && !c.signal.aborted)
        timer = window.setTimeout(() => {
          if (!document.hidden) void load();
          else timer = window.setTimeout(load, 30000);
        }, delay);
    }
    void load();
    return () => {
      c.abort();
      clearTimeout(timer);
    };
  }, [path, delay, revision, visible]);
  const triggerRefresh = useCallback(() => refresh((n) => n + 1), []);
  return {
    data,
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
export function Grid({ heads, rows }: { heads: string[]; rows: ReactNode[][] }) {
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
            <tr className="border-t border-[var(--border)] hover:bg-[var(--hover)]" key={i}>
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
const nav = [
  { id: 'overview', label: '资源概览', icon: Activity },
  { id: 'process', label: '进程管理', icon: Cpu },
  { id: 'net', label: '网络流量', icon: Network },
  { id: 'io', label: '磁盘性能', icon: HardDrive },
  { id: 'containers', label: '容器资源', icon: Boxes },
  { id: 'history', label: '温度与历史', icon: Activity },
];
export function ResourceView() {
  const [tab, setTab] = useState('overview'),
    [term, stop] = useState<Proc>(),
    [query, filter] = useState(''),
    [byMem, sort] = useState(false);
  const r = useReading<Snapshot>(['containers', 'history'].includes(tab) ? '' : 'resources', 3500);
  const c = useReading<Stat[]>(tab === 'containers' ? 'containers' : '', 6000);
  const rates = Object.entries(r.data?.rates || {}),
    net = rates.filter(([k]) => k.startsWith('net:')),
    io = rates.filter(([k]) => k.startsWith('io:'));
  return (
    <WindowSidebarLayout items={nav} activeId={tab} onSelect={setTab} ariaLabel="资源监控">
      <header className="hd-topbar hd-page-header">
        <h1 className="hd-page-title">{nav.find((n) => n.id === tab)?.label}</h1>
        {tab === 'process' && (
          <div className="flex gap-2">
            <input
              aria-label="搜索进程"
              placeholder="进程名称或 PID"
              className={fieldClass}
              value={query}
              onChange={(e) => filter(e.target.value)}
            />
            <button className={buttonClass} onClick={() => sort(!byMem)}>
              {byMem ? '内存 ↓' : 'CPU ↓'}
            </button>
          </div>
        )}
      </header>
      <div className="flex-1 min-h-0 overflow-auto p-5 space-y-4">
        {tab === 'containers' ? c.status : tab !== 'history' && r.status}
        {tab === 'overview' && r.data && (
          <div className="grid grid-cols-2 gap-3">
            {[
              ['网卡接收', net.reduce((n, [, v]) => n + v.RX, 0)],
              ['网卡发送', net.reduce((n, [, v]) => n + v.TX, 0)],
              ['磁盘读取', io.reduce((n, [, v]) => n + v.Read, 0)],
              ['磁盘写入', io.reduce((n, [, v]) => n + v.Write, 0)],
            ].map(([label, value]) => (
              <div className={card} key={label}>
                {label}
                <div className="text-lg font-semibold">{bytes(Number(value))}/s</div>
              </div>
            ))}
          </div>
        )}
        {(tab === 'overview' || tab === 'history') && <MetricsHistoryPanel />}
        {tab === 'process' && (
          <Grid
            heads={['进程', 'PID', 'CPU', '驻留内存', '操作']}
            rows={(r.data?.processes || [])
              .filter((p) => (p.Name + ' ' + p.PID).toLowerCase().includes(query.toLowerCase()))
              .sort((a, b) => (byMem ? b.Memory - a.Memory : b.CPU - a.CPU))
              .map((p) => [
                p.Name,
                p.PID,
                p.CPU + '%',
                bytes(p.Memory),
                p.Owned ? (
                  <button className={buttonClass} onClick={() => stop(p)}>
                    结束
                  </button>
                ) : (
                  '—'
                ),
              ])}
          />
        )}
        {tab === 'net' && (
          <Grid
            heads={['接口', '接收 / 秒', '发送 / 秒', '累计接收', '累计发送']}
            rows={net.map(([k, v]) => [
              v.Name,
              bytes(v.RX),
              bytes(v.TX),
              bytes(r.data?.total?.[k]?.RX ?? 0),
              bytes(r.data?.total?.[k]?.TX ?? 0),
            ])}
          />
        )}
        {tab === 'io' && (
          <Grid
            heads={['磁盘', '读取 / 秒', '写入 / 秒', 'IOPS', '平均延迟']}
            rows={io.map(([, v]) => [
              v.Name,
              bytes(v.Read),
              bytes(v.Write),
              v.IOPS,
              v.Latency + ' ms',
            ])}
          />
        )}
        {tab === 'containers' && (
          <Grid
            heads={['容器', 'CPU', '内存', '网络收发', '磁盘读写']}
            rows={[...(c.data || [])]
              .sort((a, b) => parseFloat(b.CPUPerc) - parseFloat(a.CPUPerc))
              .map((v) => [v.Name, v.CPUPerc, v.MemUsage, v.NetIO, v.BlockIO])}
          />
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
        const valid = pts.filter((p) => p.sample.tempC != null),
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
            {valid.length > 1 && (
              <>
                <div className={muted}>
                  温度趋势 · {new Date(valid[0].at * 1000).toLocaleString()} 起
                </div>
                <svg
                  viewBox="0 0 600 80"
                  preserveAspectRatio="none"
                  className="w-full h-20 bg-[var(--surface-2)] rounded-lg"
                >
                  <polyline
                    points={valid
                      .map((p) => {
                        const span = Math.max(1, valid.at(-1)!.at - valid[0].at);
                        return [
                          ((p.at - valid[0].at) * 600) / span,
                          78 - Math.min(76, p.sample.tempC!),
                        ].join(',');
                      })
                      .join(' ')}
                    fill="none"
                    stroke="var(--accent)"
                    strokeWidth="2"
                  />
                </svg>
              </>
            )}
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
  return (
    <>
      {r.status}
      <section className={card}>
        <div className="flex items-center gap-2">
          <strong className="mr-auto">从容器测试</strong>
          <button className={buttonClass} onClick={r.refresh}>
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
          <button className={buttonClass} disabled={!running.length || busy}>
            {busy ? '测试中…' : '测试'}
          </button>
        </form>
        {result && <pre className="whitespace-pre-wrap break-all">{result}</pre>}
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
      <Grid
        heads={['容器', '网络', 'IP 地址', '网关']}
        rows={items.flatMap((i) => {
          const nets = Object.entries(i.Networks || {});
          return nets.length
            ? nets.map(([n, v]) => [
                i.Name,
                n,
                v.IPAddress ? v.IPAddress + '/' + v.IPPrefixLen : '—',
                v.Gateway || '—',
              ])
            : [[i.Name, i.Mode, '—', '—']];
        })}
      />
      <Grid
        heads={['容器', '宿主机', '容器端口', '状态']}
        rows={bindings.map((b) => [
          b.i.Name,
          <button className="text-[var(--accent)]" onClick={() => setPort(b.HostPort)}>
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
