import { OpsPanel } from './OpsPanel';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import {
  Activity,
  Copy,
  Lock,
  Network,
  RefreshCw,
  Router,
  Wifi,
  WifiOff,
} from 'lucide-react';
import {
  applyNetworkConfig,
  confirmNetworkConfig,
  connectWifiNetwork,
  deleteNetworkConnection,
  disconnectWifiNetwork,
  fetchNetworkOverview,
  rollbackNetworkConfig,
  runNetworkDiag,
  scanWifiNetworks,
  setNetworkDeviceState,
  setWifiRadio,
  type HostNetDiagResult,
  type HostNetInterface,
  type HostNetOverview,
  type HostNetTrafficPoint,
  type HostWifiNetwork,
} from '../hostApi';
import { copyText } from '../lib/clipboard';
import { formatRate } from '../lib/format';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { ActionDialog, buttonClass, fieldBaseClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';
import { ManagementPortPanel } from './ManagementPortPanel';
import { useMeasuredWidth } from './MetricsHistoryPanel';

import {DockerNetwork} from './NasPanels';
type NetTab = 'docker' | 'interfaces' | 'routes';

function TrafficChart({ points }: { points: HostNetTrafficPoint[] }) {
  const gradId = `hdNetRxFill_${useId().replace(/:/g, '')}`;
  const [wrapRef, width] = useMeasuredWidth(640);
  const targetIface = points.length > 0 ? points[points.length - 1].interface : '';
  const filtered = targetIface ? points.filter((p) => p.interface === targetIface) : [];
  if (filtered.length < 2) {
    return (
      <div className="h-[132px] rounded-xl border border-dashed border-[var(--border)] bg-[var(--surface-2)]/35 grid place-items-center text-xs text-[var(--fg-3)]">
        正在采样实时吞吐（每 3 秒更新）…
      </div>
    );
  }
  const padT = 2;
  const plotH = 124;
  const h = plotH + padT;
  const maxVal = filtered.reduce(
    (acc, p) => Math.max(acc, p.rxBytesPerSec, p.txBytesPerSec),
    16 * 1024,
  );
  const xAt = (i: number) => (i / Math.max(1, filtered.length - 1)) * width;
  const yAt = (v: number) => padT + (1 - v / maxVal) * plotH;
  const rxLine = filtered.map((p, i) => `${i === 0 ? 'M' : 'L'}${xAt(i).toFixed(1)},${yAt(p.rxBytesPerSec).toFixed(1)}`).join(' ');
  const txLine = filtered.map((p, i) => `${i === 0 ? 'M' : 'L'}${xAt(i).toFixed(1)},${yAt(p.txBytesPerSec).toFixed(1)}`).join(' ');
  const rxArea = `${rxLine} L${width},${h} L0,${h} Z`;
  const last = filtered[filtered.length - 1];
  const midIdx = Math.floor((filtered.length - 1) / 2);

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
        <div className="flex items-center gap-4">
          <span className="inline-flex items-center gap-1.5">
            <span className="w-2.5 h-2.5 rounded-[3px] bg-[var(--accent)]" />
            下行 RX <b className="font-mono-num">{formatRate(last.rxBytesPerSec)}</b>
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="w-2.5 h-2.5 rounded-[3px] bg-[var(--success)]" />
            上行 TX <b className="font-mono-num">{formatRate(last.txBytesPerSec)}</b>
          </span>
        </div>
        <span className="text-[11px] font-mono-num text-[var(--fg-3)]">
          接口 {last.interface} · 峰值 {formatRate(maxVal)}
        </span>
      </div>
      <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-1.5 items-stretch min-w-0">
        <div
          data-axis="y"
          aria-hidden="true"
          className="flex flex-col justify-between items-end text-[9.5px] leading-none font-mono-num tabular-nums text-[var(--fg-3)] select-none whitespace-nowrap py-[1px]"
        >
          <span>{formatRate(maxVal)}</span>
          <span>{formatRate(maxVal / 2)}</span>
          <span>0</span>
        </div>
        <div ref={wrapRef} className="min-w-0 border-l border-b border-[var(--border)] bg-[var(--surface-2)]/18 leading-none overflow-hidden">
          <svg viewBox={`0 0 ${width} ${h}`} style={{ height: h }} className="w-full block select-none" role="img" aria-label="实时吞吐趋势">
            <defs>
              <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="var(--accent)" stopOpacity="0.24" />
                <stop offset="100%" stopColor="var(--accent)" stopOpacity="0.02" />
              </linearGradient>
            </defs>
            <line x1="0" y1={padT} x2={width} y2={padT} stroke="var(--border)" strokeDasharray="3 3" />
            <line x1="0" y1={padT + plotH / 2} x2={width} y2={padT + plotH / 2} stroke="var(--border)" strokeDasharray="3 3" />
            <path d={rxArea} fill={`url(#${gradId})`} />
            <path d={rxLine} fill="none" stroke="var(--accent)" strokeWidth="1.9" strokeLinejoin="round" strokeLinecap="round" />
            <path d={txLine} fill="none" stroke="var(--success)" strokeWidth="1.8" strokeLinejoin="round" strokeLinecap="round" />
          </svg>
        </div>
        <div aria-hidden="true" />
        <div
          data-axis="x"
          aria-hidden="true"
          className="flex items-center justify-between text-[9.5px] leading-none font-mono-num tabular-nums text-[var(--fg-3)] select-none whitespace-nowrap"
        >
          <span>{filtered[0].timestamp}</span>
          {filtered.length > 4 && <span>{filtered[midIdx].timestamp}</span>}
          <span>{last.timestamp}</span>
        </div>
      </div>
    </div>
  );
}

export function NetworkView({ onToast }: { onToast: (msg: string) => void }) {
  const windowVisible = useWindowVisible();
  const [tab, setTab] = useState<NetTab>('interfaces');
  const [overview, setOverview] = useState<HostNetOverview | null>(null);
  const [error, setError] = useState('');
  const [editIface, setEditIface] = useState<HostNetInterface | null>(null);
  const [ipMethod, setIpMethod] = useState<'manual' | 'auto'>('manual');
  const [address, setAddress] = useState('');
  const [gateway, setGateway] = useState('');
  const [dns, setDns] = useState('');
  const [saving, setSaving] = useState(false);
  const [busyIface, setBusyIface] = useState<string | null>(null);

  // Wi-Fi modal
  const [wifiIface, setWifiIface] = useState<string | null>(null);
  const [wifiList, setWifiList] = useState<HostWifiNetwork[]>([]);
  const [wifiScanning, setWifiScanning] = useState(false);
  const [wifiSelected, setWifiSelected] = useState<HostWifiNetwork | null>(null);
  const [wifiPassword, setWifiPassword] = useState('');
  const [wifiConnecting, setWifiConnecting] = useState(false);

  // Diagnostics
  const [diagKind, setDiagKind] = useState<'ping' | 'dns' | 'tcp'>('ping');
  const [diagTarget, setDiagTarget] = useState('10.10.10.254');
  const [diagPort, setDiagPort] = useState('445');
  const [diagResult, setDiagResult] = useState<HostNetDiagResult | null>(null);
  const [diagHistory, setDiagHistory] = useState<HostNetDiagResult[]>([]);
  const [diagError, setDiagError] = useState('');
  const [diagBusy, setDiagBusy] = useState(false);
  const [confirmState, setConfirmState] = useState<{
    title: string;
    message: string;
    label: string;
    danger?: boolean;
    onSubmit: () => Promise<void>;
  } | null>(null);

  const inFlightRef = useRef(false);
  const mountedRef = useRef(true);
  const failCountRef = useRef(0);
  const nextPollAtRef = useRef(0);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);
  const load = useCallback(async (force = false) => {
    if (inFlightRef.current) return;
    if (!force && Date.now() < nextPollAtRef.current) return;
    inFlightRef.current = true;
    try {
      const ov = await fetchNetworkOverview();
      if (mountedRef.current) {
        setOverview(ov);
        setError('');
      }
      failCountRef.current = 0;
      nextPollAtRef.current = 0;
    } catch (e) {
      if (mountedRef.current) {
        setError(e instanceof Error ? e.message : String(e));
      }
      failCountRef.current = Math.min(failCountRef.current + 1, 4);
      nextPollAtRef.current = Date.now() + failCountRef.current * 3000;
    } finally {
      inFlightRef.current = false;
    }
  }, []);

  useEffect(() => {
    void load(true);
  }, [load]);

  const rollback = overview?.rollback;
  useVisibilityPoll(
    () => void load(false),
    3000,
    (tab === 'interfaces' || Boolean(rollback?.pending)) && windowVisible,
  );

  function openEdit(iface: HostNetInterface) {
    setEditIface(iface);
    setIpMethod(iface.ipv4Method === 'auto' ? 'auto' : 'manual');
    setAddress(iface.ipv4[0] || '');
    setGateway(iface.gateway || overview?.defaultGateway || '');
    setDns((iface.dns?.length ? iface.dns : overview?.dnsServers || []).join(', '));
  }

  async function handleToggleDevice(iface: HostNetInterface, action: 'up' | 'down') {
    const exec = async () => {
      setBusyIface(iface.name);
      try {
        const ov = await setNetworkDeviceState(iface.name, action);
        setOverview(ov);
        onToast(action === 'up' ? `已启用网卡 ${iface.name}` : `已停用网卡 ${iface.name}`);
      } catch (err) {
        onToast(`${action === 'up' ? '启用' : '停用'}网卡失败：${err instanceof Error ? err.message : String(err)}`);
        throw err;
      } finally {
        setBusyIface(null);
      }
    };
    if (action === 'down') {
      setConfirmState({
        title: `停用网卡 ${iface.name}`,
        message: `确定停用网卡 ${iface.name} 吗？停用后通过该网卡的连接将会中断。`,
        label: '确认停用',
        danger: true,
        onSubmit: exec,
      });
      return;
    }
    await exec().catch(() => {});
  }

  async function handleToggleWifiRadio(enabled: boolean) {
    setBusyIface('wifi-radio');
    try {
      const ov = await setWifiRadio(enabled);
      setOverview(ov);
      onToast(enabled ? '已开启 Wi-Fi' : '已关闭 Wi-Fi');
    } catch (err) {
      onToast(`切换 Wi-Fi 失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusyIface(null);
    }
  }

  async function openWifiModal(ifaceName: string) {
    setWifiIface(ifaceName);
    setWifiSelected(null);
    setWifiPassword('');
    setWifiScanning(true);
    try {
      const res = await scanWifiNetworks(ifaceName);
      setWifiList(res.networks ?? []);
      await load(true);
    } catch (err) {
      setWifiList([]);
      onToast(`扫描 Wi-Fi 失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setWifiScanning(false);
    }
  }

  async function rescanWifi() {
    if (!wifiIface) return;
    setWifiScanning(true);
    try {
      const res = await scanWifiNetworks(wifiIface);
      setWifiList(res.networks ?? []);
    } catch (err) {
      onToast(`扫描 Wi-Fi 失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setWifiScanning(false);
    }
  }

  async function handleConnectWifi(e: React.FormEvent) {
    e.preventDefault();
    if (!wifiIface || !wifiSelected) return;
    setWifiConnecting(true);
    try {
      const ov = await connectWifiNetwork({
        interface: wifiIface,
        ssid: wifiSelected.ssid,
        password: wifiPassword || undefined,
      });
      setOverview(ov);
      setWifiIface(null);
      setWifiSelected(null);
      setWifiPassword('');
      onToast(`已连接 Wi-Fi：${wifiSelected.ssid}`);
    } catch (err) {
      onToast(`连接 Wi-Fi 失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setWifiConnecting(false);
    }
  }

  async function handleDisconnectWifi(ifaceName: string) {
    setBusyIface(ifaceName);
    try {
      const ov = await disconnectWifiNetwork(ifaceName);
      setOverview(ov);
      onToast(`已断开 Wi-Fi（${ifaceName}）`);
    } catch (err) {
      onToast(`断开 Wi-Fi 失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusyIface(null);
    }
  }

  function handleDeleteConnection(connName: string) {
    if (!connName) return;
    setConfirmState({
      title: `删除连接配置`,
      message: `确定删除网络连接配置 "${connName}" 吗？`,
      label: '确认删除',
      danger: true,
      onSubmit: async () => {
        setBusyIface(connName);
        try {
          const ov = await deleteNetworkConnection(connName);
          setOverview(ov);
          onToast(`已删除连接配置 ${connName}`);
        } finally {
          setBusyIface(null);
        }
      },
    });
  }

  async function handleApply(e: React.FormEvent) {
    e.preventDefault();
    if (!editIface) return;
    const connName = editIface.connection || editIface.savedConnection || '';
    setSaving(true);
    try {
      await applyNetworkConfig({
        connection: connName,
        interface: editIface.name,
        ipv4Method: ipMethod,
        address: ipMethod === 'manual' ? address.trim() : undefined,
        gateway: ipMethod === 'manual' ? gateway.trim() : undefined,
        dns:
          ipMethod === 'manual'
            ? dns
                .split(/[\s,;]+/)
                .map((x) => x.trim())
                .filter(Boolean)
            : undefined,
      });
      setEditIface(null);
      onToast('网络配置已应用，请在 60 秒内点击确认保留');
      await load(true);
    } catch (err) {
      onToast(`应用网络配置失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setSaving(false);
    }
  }

  async function handleDiag(kind: 'ping' | 'dns' | 'tcp') {
    setDiagBusy(true);
    setDiagError('');
    try {
      const res = await runNetworkDiag({
        kind,
        target: diagTarget.trim(),
        port: kind === 'tcp' ? Number(diagPort) || 445 : undefined,
      });
      setDiagResult(res);
      setDiagHistory((prev) => [res, ...prev].slice(0, 5));
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setDiagResult(null);
      setDiagError(msg);
      onToast(`诊断失败：${msg}`);
    } finally {
      setDiagBusy(false);
    }
  }

  const defaultRouteCount = (overview?.interfaces ?? []).filter((i) => i.defaultRoute).length;
  const canWrite = Boolean(overview?.helperConnected);

  const sidebarItems = [
    { id: 'interfaces' as const, label: '接口与流量', icon: Activity },
    { id: 'routes' as const, label: '路由与诊断', icon: Router },
    { id: 'docker' as const, label: '容器网络', icon: Network },
  ];

  return (
    <WindowSidebarLayout
      items={sidebarItems}
      activeId={tab}
      onSelect={setTab}
      ariaLabel="网络管理导航"
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">
            {sidebarItems.find((i) => i.id === tab)?.label ?? '网络管理'}
          </h1>
        </div>
        {tab !== 'docker' && (
          <button
            type="button"
            onClick={() => void load(true)}
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
          >
            <RefreshCw className="w-3.5 h-3.5" /> 刷新状态
          </button>
        )}
      </header>

      <div className="flex-1 min-h-0 overflow-auto p-6 space-y-5">
        {error && (
          <div role="alert" className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-3.5 text-xs text-[var(--danger)]">
            {error}
          </div>
        )}

        {rollback?.pending && (
          <div className="rounded-xl border border-[var(--warning)]/40 bg-[var(--warning-soft)] px-4 py-3 flex flex-wrap items-center justify-between gap-3 text-xs">
            <span>
              <strong>回滚保护已启动：</strong>若 <b className="font-mono-num">{rollback.remainingSec ?? 0}s</b> 内未确认，将自动回滚连接{' '}
              <span className="font-mono-num">{rollback.connection}</span>。
            </span>
            <div className="flex items-center gap-2 shrink-0">
              <button
                type="button"
                onClick={() =>
                  void rollbackNetworkConfig()
                    .then(() => {
                      onToast('已触发网络配置回滚');
                      return load(true);
                    })
                    .catch((err) => onToast(`回滚失败：${err instanceof Error ? err.message : String(err)}`))
                }
                className={`h-8 ${buttonClass}`}
              >
                立即回滚
              </button>
              <button
                type="button"
                onClick={() =>
                  void confirmNetworkConfig()
                    .then(() => {
                      onToast('已确认保留当前网络配置');
                      return load(true);
                    })
                    .catch((err) => onToast(`确认失败：${err instanceof Error ? err.message : String(err)}`))
                }
                className="h-8 px-3 rounded-[10px] bg-[var(--warning-btn)] hover:bg-[var(--warning-btn-hover)] text-white font-semibold cursor-pointer transition-colors"
              >
                确认保留
              </button>
            </div>
          </div>
        )}

        {tab === 'interfaces' && (
          <>
            <section className="rounded-[14px] hd-card px-5 pt-4 pb-3.5 flex flex-col gap-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-sm font-semibold m-0">实时吞吐趋势</h2>
                <span className="text-[11px] text-[var(--fg-3)] font-mono-num">3s / 次</span>
              </div>
              <TrafficChart points={overview?.trafficHistory ?? []} />
            </section>

            <section className="rounded-[14px] hd-card overflow-hidden">
              <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
                <h2 className="text-sm font-semibold m-0">物理网卡与虚拟接口</h2>
                <span className="px-2 py-0.5 rounded-full border border-[var(--border)] bg-[var(--surface-2)] text-[11px] font-mono-num">
                  {overview?.interfaces.length ?? 0} 个接口 · {overview?.bridgeCount ?? 0} 个容器网桥
                </span>
              </div>
              <div className="p-4 grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
                {(overview?.interfaces ?? []).map((iface) => {
                  const isWireless = iface.kind === 'wireless';
                  const isBusy = busyIface === iface.name || busyIface === 'wifi-radio';
                  const isSoleDefault = Boolean(iface.defaultRoute && defaultRouteCount <= 1);
                  const isUp = iface.state === 'UP' || Boolean(iface.active);
                  const wifiOn = overview?.wifiEnabled !== false;
                  return (
                    <div key={iface.name} className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 p-4 flex flex-col gap-2.5">
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <div className="flex items-center gap-1.5">
                            {isWireless ? (
                              <Wifi className="w-3.5 h-3.5 text-[var(--accent)]" />
                            ) : (
                              <Network className="w-3.5 h-3.5 text-[var(--accent)]" />
                            )}
                            <span className="text-sm font-semibold font-mono-num">{iface.name}</span>
                          </div>
                          <div className="text-[11px] text-[var(--fg-3)] truncate mt-0.5">
                            {isWireless ? '无线网卡' : '有线网卡'}
                            {iface.connection ? ` · ${iface.connection}` : iface.savedConnection ? ` · ${iface.savedConnection}` : ''}
                          </div>
                        </div>
                        <div className="flex items-center gap-1 shrink-0">
                          {!isWireless && iface.carrier === false && (
                            <span className="px-1.5 py-0.5 rounded-full text-[10px] border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-3)]">
                              未插网线
                            </span>
                          )}
                          <span
                            className={`px-2 py-0.5 rounded-full text-[10px] font-medium ${
                              iface.state === 'UP'
                                ? 'bg-[var(--success-soft)] text-[var(--success)]'
                                : 'bg-[var(--surface)] border border-[var(--border)] text-[var(--fg-3)]'
                            }`}
                          >
                            {iface.state}
                          </span>
                        </div>
                      </div>
                      <dl className="grid grid-cols-[44px_minmax(0,1fr)] gap-y-1 gap-x-2 text-[11px] pt-2 border-t border-[var(--border)]">
                        <dt className="text-[var(--fg-3)]">IPv4</dt>
                        <dd className="font-mono-num m-0 truncate">{iface.ipv4.length ? iface.ipv4.join(', ') : '—'}</dd>
                        <dt className="text-[var(--fg-3)]">方式</dt>
                        <dd className="m-0">
                          {iface.ipv4Method === 'manual' ? '静态 manual' : iface.ipv4Method === 'auto' ? 'DHCP auto' : isWireless && !wifiOn ? 'Wi-Fi 已关闭' : '—'}
                        </dd>
                        <dt className="text-[var(--fg-3)]">MAC</dt>
                        <dd className="font-mono-num m-0 truncate">{iface.mac || '—'}</dd>
                      </dl>
                      <div className="pt-2 border-t border-[var(--border)] flex flex-wrap items-center justify-between gap-2 text-[11px]">
                        <span className="font-mono-num text-[var(--fg-3)]">
                          {iface.speedMbps ? `${iface.speedMbps} Mbps` : `MTU ${iface.mtu || '—'}`}
                        </span>
                        {isWireless ? (
                          <div className="flex items-center gap-2.5">
                            <button
                              type="button"
                              disabled={!canWrite || isBusy || (isSoleDefault && wifiOn)}
                              onClick={() => void handleToggleWifiRadio(!wifiOn)}
                              className="inline-flex items-center gap-1 text-[var(--fg-2)] hover:text-[var(--fg)] disabled:opacity-40 cursor-pointer"
                            >
                              {wifiOn ? <WifiOff className="w-3 h-3" /> : <Wifi className="w-3 h-3" />}
                              {wifiOn ? '关闭 Wi-Fi' : '开启 Wi-Fi'}
                            </button>
                            {iface.active ? (
                              <button
                                type="button"
                                disabled={!canWrite || isBusy || isSoleDefault}
                                onClick={() => void handleDisconnectWifi(iface.name)}
                                className="text-[var(--danger)] hover:underline disabled:opacity-40 cursor-pointer"
                              >
                                断开
                              </button>
                            ) : (
                              <button
                                type="button"
                                disabled={!canWrite || isBusy}
                                onClick={() => void openWifiModal(iface.name)}
                                className="text-[var(--accent)] hover:underline disabled:opacity-40 cursor-pointer"
                              >
                                扫描连接
                              </button>
                            )}
                            {!isSoleDefault && (iface.savedConnection || iface.connection) && (
                              <button
                                type="button"
                                disabled={!canWrite || isBusy}
                                onClick={() => void handleDeleteConnection(iface.connection || iface.savedConnection || '')}
                                className="text-[var(--fg-3)] hover:text-[var(--danger)] hover:underline disabled:opacity-40 cursor-pointer"
                              >
                                忘记
                              </button>
                            )}
                          </div>
                        ) : (
                          <div className="flex items-center gap-2.5">
                            {isUp ? (
                              <button
                                type="button"
                                disabled={!canWrite || isBusy || isSoleDefault}
                                title={isSoleDefault ? '禁止停用当前唯一默认路由网卡' : `停用 ${iface.name}`}
                                onClick={() => void handleToggleDevice(iface, 'down')}
                                className="text-[var(--danger)] hover:underline disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
                              >
                                停用
                              </button>
                            ) : (
                              <button
                                type="button"
                                disabled={!canWrite || isBusy}
                                onClick={() => void handleToggleDevice(iface, 'up')}
                                className="text-[var(--success)] hover:underline disabled:opacity-40 cursor-pointer"
                              >
                                启用
                              </button>
                            )}
                            <button
                              type="button"
                              disabled={!canWrite || isBusy}
                              onClick={() => openEdit(iface)}
                              className="text-[var(--accent)] hover:underline disabled:opacity-40 cursor-pointer"
                            >
                              配置 IP / DNS
                            </button>
                            {!isSoleDefault && (iface.savedConnection || iface.connection) && (
                              <button
                                type="button"
                                disabled={!canWrite || isBusy}
                                onClick={() => void handleDeleteConnection(iface.connection || iface.savedConnection || '')}
                                className="text-[var(--fg-3)] hover:text-[var(--danger)] hover:underline disabled:opacity-40 cursor-pointer"
                              >
                                删除配置
                              </button>
                            )}
                          </div>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
              <div className="px-5 pb-4 grid grid-cols-1 sm:grid-cols-3 gap-3 text-xs">
                <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
                  <div className="text-[11px] text-[var(--fg-3)]">默认网关</div>
                  <div className="font-mono-num mt-0.5">{overview?.defaultGateway || '—'}</div>
                </div>
                <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
                  <div className="text-[11px] text-[var(--fg-3)]">DNS 服务器</div>
                  <div className="font-mono-num mt-0.5 truncate">{overview?.dnsServers?.join(', ') || '—'}</div>
                </div>
                <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
                  <div className="text-[11px] text-[var(--fg-3)]">Docker 网桥</div>
                  <div className="font-mono-num mt-0.5">{overview?.bridgeCount ?? 0} 个</div>
                </div>
              </div>
            </section>
          </>
        )}

        <div className={tab === 'interfaces' ? undefined : 'hidden'} aria-hidden={tab !== 'interfaces' || undefined}>
          <ManagementPortPanel standalone />
        </div>

        {tab === 'routes' && (
          <div className="space-y-5">
            <div className="grid grid-cols-1 xl:grid-cols-2 gap-5">
              <section className="rounded-[14px] hd-card overflow-hidden">
                <div className="px-5 py-3.5 border-b border-[var(--border)]">
                  <h2 className="text-sm font-semibold m-0">路由表</h2>
                </div>
                <div className="overflow-x-auto">
                  <table className="w-full text-xs">
                    <thead className="bg-[var(--surface-2)]/70 text-[var(--fg-3)]">
                      <tr>
                        <th className="text-left px-4 py-2 font-medium">目标网段</th>
                        <th className="text-left px-4 py-2 font-medium">网关</th>
                        <th className="text-left px-4 py-2 font-medium">接口</th>
                        <th className="text-left px-4 py-2 font-medium">来源</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[var(--border)] font-mono-num">
                      {(overview?.routes ?? []).map((rt, i) => (
                        <tr key={i}>
                          <td className="px-4 py-2">{rt.destination}</td>
                          <td className="px-4 py-2">{rt.gateway || '—'}</td>
                          <td className="px-4 py-2">{rt.interface}</td>
                          <td className="px-4 py-2">{rt.proto || '—'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </section>

              <section className="rounded-[14px] hd-card overflow-hidden">
                <div className="px-5 py-3.5 border-b border-[var(--border)]">
                  <h2 className="text-sm font-semibold m-0">监听端口</h2>
                </div>
                <div className="overflow-x-auto">
                  <table className="w-full text-xs">
                    <thead className="bg-[var(--surface-2)]/70 text-[var(--fg-3)]">
                      <tr>
                        <th className="text-left px-4 py-2 font-medium">协议</th>
                        <th className="text-left px-4 py-2 font-medium">本地地址</th>
                        <th className="text-left px-4 py-2 font-medium">进程</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[var(--border)] font-mono-num">
                      {(overview?.listeningPorts ?? []).map((p, i) => (
                        <tr key={i}>
                          <td className="px-4 py-2 uppercase">{p.protocol}</td>
                          <td className="px-4 py-2">{p.local}</td>
                          <td className="px-4 py-2">{p.process || '—'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </section>
            </div>

            <section aria-label="连通性诊断" className="rounded-[14px] hd-card p-5 flex flex-col gap-3.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-sm font-semibold m-0">连通性诊断</h2>
                <span className="text-[11px] text-[var(--fg-3)]">支持 Ping、DNS 解析与 TCP 端口探测（保留最近 5 条）</span>
              </div>
              <form
                aria-label="连通性诊断表单"
                className="flex flex-wrap items-center gap-2"
                onSubmit={(e) => {
                  e.preventDefault();
                  void handleDiag(diagKind);
                }}
              >
                <select
                  aria-label="诊断类型"
                  value={diagKind}
                  onChange={(e) => setDiagKind(e.target.value as 'ping' | 'dns' | 'tcp')}
                  className={`${fieldBaseClass} w-28 shrink-0`}
                >
                  <option value="ping">Ping</option>
                  <option value="dns">DNS 解析</option>
                  <option value="tcp">TCP 探测</option>
                </select>
                <input
                  aria-label="诊断目标地址"
                  required
                  value={diagTarget}
                  onChange={(e) => setDiagTarget(e.target.value)}
                  placeholder="10.10.10.254 或 223.5.5.5"
                  className={`${fieldBaseClass} flex-1 min-w-[200px] font-mono-num`}
                />
                <input
                  aria-label="TCP 端口"
                  disabled={diagKind !== 'tcp'}
                  value={diagPort}
                  onChange={(e) => setDiagPort(e.target.value)}
                  placeholder="端口"
                  title={diagKind !== 'tcp' ? '仅 TCP 探测模式可用' : '目标 TCP 端口'}
                  className={`${fieldBaseClass} w-24 shrink-0 font-mono-num disabled:opacity-50 disabled:cursor-not-allowed`}
                />
                <button type="submit" disabled={diagBusy} className={`h-9 ${buttonClass}`}>
                  {diagBusy ? '探测中…' : '执行诊断'}
                </button>
              </form>
              {diagError && (
                <div
                  role="alert"
                  className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-3 text-xs text-[var(--danger)]"
                >
                  诊断失败：{diagError}
                </div>
              )}
              {(diagHistory.length > 0 ? diagHistory : diagResult ? [diagResult] : []).map((item, idx) => (
                <div
                  key={`${item.kind}-${item.target}-${idx}`}
                  className={`rounded-xl border p-3.5 text-xs ${
                    item.ok
                      ? 'border-[var(--success)]/35 bg-[var(--success-soft)]/50'
                      : 'border-[var(--danger)]/35 bg-[var(--danger-soft)]/50'
                  }`}
                >
                  <div className="flex items-center justify-between gap-2 mb-1.5 font-medium">
                    <span>
                      {item.ok ? '探测成功' : '探测失败'} · {item.kind.toUpperCase()} {item.target}
                      {idx === 0 && diagHistory.length > 1 && (
                        <span className="ml-2 text-[10px] font-normal text-[var(--fg-3)]">最新</span>
                      )}
                    </span>
                    <div className="flex items-center gap-2 shrink-0">
                      {item.latency && <span className="font-mono-num text-[11px]">{item.latency}</span>}
                      <button
                        type="button"
                        onClick={() =>
                          void copyText(
                            `${item.kind.toUpperCase()} ${item.target} (${item.ok ? '成功' : '失败'}${item.latency ? ` · ${item.latency}` : ''})\n${item.output}`,
                          )
                            .then(() => onToast('已复制诊断结果'))
                            .catch((e) =>
                              onToast(`复制失败：${e instanceof Error ? e.message : String(e)}`),
                            )
                        }
                        className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface)] text-[10.5px] font-normal text-[var(--fg-2)] hover:text-[var(--fg)] cursor-pointer"
                        aria-label={`复制 ${item.kind.toUpperCase()} ${item.target} 结果`}
                      >
                        <Copy className="w-3 h-3" /> 复制
                      </button>
                    </div>
                  </div>
                  <pre className="m-0 font-mono-num whitespace-pre-wrap break-words text-[11px]">{item.output}</pre>
                </div>
              ))}
            </section>
          </div>
        )}

        {tab === 'docker' && <><DockerNetwork /><OpsPanel view="links"/></>}
      </div>

      {editIface && (
        <Modal
          title={`配置网卡 ${editIface.name}${editIface.connection || editIface.savedConnection ? ` (${editIface.connection || editIface.savedConnection})` : ''}`}
          onClose={() => !saving && setEditIface(null)}
        >
          <form className="space-y-3.5 text-xs" onSubmit={(e) => void handleApply(e)}>
            <div className="rounded-lg border border-[var(--warning)]/35 bg-[var(--warning-soft)] p-2.5 text-[11px] text-[var(--warning)]">
              应用后将启动 60 秒自动回滚倒计时；若未手动点击「确认保留」，系统会自动恢复旧 IP 与 DNS。
            </div>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">IPv4 模式</span>
              <select value={ipMethod} onChange={(e) => setIpMethod(e.target.value as 'manual' | 'auto')} className={fieldClass}>
                <option value="manual">静态 IP (manual)</option>
                <option value="auto">自动获取 (DHCP)</option>
              </select>
            </label>
            {ipMethod === 'manual' && (
              <>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">IPv4 地址（CIDR）</span>
                  <input required value={address} onChange={(e) => setAddress(e.target.value)} placeholder="10.10.10.11/24" className={`${fieldClass} font-mono-num`} />
                </label>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">默认网关</span>
                  <input value={gateway} onChange={(e) => setGateway(e.target.value)} placeholder="10.10.10.254" className={`${fieldClass} font-mono-num`} />
                </label>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">DNS（逗号分隔）</span>
                  <input value={dns} onChange={(e) => setDns(e.target.value)} placeholder="10.10.10.254" className={`${fieldClass} font-mono-num`} />
                </label>
              </>
            )}
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" disabled={saving} onClick={() => setEditIface(null)} className={buttonClass}>
                取消
              </button>
              <button type="submit" disabled={saving} className="h-8 px-4 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer">
                {saving ? '应用中…' : '应用（60s 回滚保护）'}
              </button>
            </div>
          </form>
        </Modal>
      )}

      {wifiIface && (
        <Modal title={`连接 Wi-Fi（${wifiIface}）`} onClose={() => !wifiConnecting && setWifiIface(null)}>
          <div className="space-y-3 text-xs">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--fg-2)]">{wifiScanning ? '正在扫描附近热点…' : `找到 ${wifiList.length} 个无线网络`}</span>
              <button type="button" disabled={wifiScanning} onClick={() => void rescanWifi()} className={`inline-flex items-center gap-1 h-7 ${buttonClass}`}>
                <RefreshCw className="w-3 h-3" /> 重新扫描
              </button>
            </div>
            <div className="max-h-56 overflow-auto rounded-xl border border-[var(--border)] divide-y divide-[var(--border)]">
              {wifiList.length === 0 ? (
                <div className="p-4 text-center text-[var(--fg-3)]">
                  {wifiScanning ? '扫描中，请稍候…' : '未扫描到可用 Wi-Fi 热点'}
                </div>
              ) : (
                wifiList.map((net) => {
                  const selected = wifiSelected?.ssid === net.ssid;
                  return (
                    <button
                      key={net.ssid}
                      type="button"
                      onClick={() => {
                        setWifiSelected(net);
                        setWifiPassword('');
                      }}
                      className={`w-full px-3.5 py-2.5 flex items-center justify-between gap-2 text-left transition-colors cursor-pointer ${
                        selected ? 'bg-[var(--accent-soft)]' : 'hover:bg-[var(--hover)]'
                      }`}
                    >
                      <span className="inline-flex items-center gap-2 min-w-0">
                        <Wifi className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
                        <span className="font-medium truncate">{net.ssid}</span>
                        {net.inUse && (
                          <span className="px-1.5 py-0.5 rounded-full text-[9.5px] bg-[var(--success-soft)] text-[var(--success)]">已连接</span>
                        )}
                      </span>
                      <span className="inline-flex items-center gap-2 font-mono-num text-[11px] text-[var(--fg-3)] shrink-0">
                        {net.security && <Lock className="w-3 h-3" />}
                        {net.signal}%
                      </span>
                    </button>
                  );
                })
              )}
            </div>
            {wifiSelected && (
              <form className="space-y-3 pt-1" onSubmit={(e) => void handleConnectWifi(e)}>
                <div className="font-medium">
                  目标网络：<span className="font-mono-num text-[var(--accent)]">{wifiSelected.ssid}</span>
                </div>
                {wifiSelected.security && (
                  <label className="flex flex-col gap-1.5">
                    <span className="font-medium text-[var(--fg-2)]">Wi-Fi 密码</span>
                    <input
                      type="password"
                      required
                      value={wifiPassword}
                      onChange={(e) => setWifiPassword(e.target.value)}
                      placeholder="输入无线密码"
                      className={fieldClass}
                    />
                  </label>
                )}
                <div className="flex justify-end gap-2">
                  <button type="button" disabled={wifiConnecting} onClick={() => setWifiIface(null)} className={buttonClass}>
                    取消
                  </button>
                  <button type="submit" disabled={wifiConnecting} className="h-8 px-4 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer">
                    {wifiConnecting ? '连接中…' : '立即连接'}
                  </button>
                </div>
              </form>
            )}
          </div>
        </Modal>
      )}

      {confirmState && (
        <ActionDialog
          title={confirmState.title}
          message={confirmState.message}
          label={confirmState.label}
          danger={confirmState.danger}
          onClose={() => setConfirmState(null)}
          onSubmit={confirmState.onSubmit}
        />
      )}
    </WindowSidebarLayout>
  );
}
