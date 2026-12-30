import { useCallback, useEffect, useRef, useState } from 'react';
import { FolderCog, HardDrive, Network } from 'lucide-react';
import {
  fetchDisksOverview,
  fetchNetworkOverview,
  fetchSMBStatus,
  type HostDiskOverview,
  type HostNetOverview,
  type HostSMBStatus,
} from '../hostApi';

export function HostOverviewStrip() {
  const [smb, setSmb] = useState<HostSMBStatus | null>(null);
  const [net, setNet] = useState<HostNetOverview | null>(null);
  const [disks, setDisks] = useState<HostDiskOverview | null>(null);

  const reqIdRef = useRef(0);
  const mountedRef = useRef(true);

  const loadOverview = useCallback(async () => {
    const reqId = ++reqIdRef.current;
    const [sRes, nRes, dRes] = await Promise.allSettled([
      fetchSMBStatus(),
      fetchNetworkOverview(),
      fetchDisksOverview(),
    ]);
    if (!mountedRef.current || reqId !== reqIdRef.current) return;
    if (sRes.status === 'fulfilled') setSmb(sRes.value);
    if (nRes.status === 'fulfilled') setNet(nRes.value);
    if (dRes.status === 'fulfilled') setDisks(dRes.value);
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    void loadOverview();
    const onRefresh = () => void loadOverview();
    window.addEventListener('harbordesk:overview-refresh', onRefresh);
    return () => {
      mountedRef.current = false;
      window.removeEventListener('harbordesk:overview-refresh', onRefresh);
    };
  }, [loadOverview]);

  const hasSmb = Array.isArray(smb?.config?.shares);
  const hasNet = Array.isArray(net?.interfaces);
  const hasDisks = Array.isArray(disks?.disks);
  if (!hasSmb && !hasNet && !hasDisks) return null;

  const upNics = hasNet ? net!.interfaces.filter((i) => i.state === 'UP').length : 0;
  const maxTemp = hasDisks
    ? disks!.disks.reduce<number | null>(
        (acc, d) => (d.tempC != null && (acc == null || d.tempC > acc) ? d.tempC : acc),
        null,
      )
    : null;
  const smartAlerts = hasDisks ? disks!.disks.filter((d) => d.health === 'FAILED').length : 0;

  return (
    <section className="rounded-[14px] hd-card p-5 space-y-3">
      <div className="flex items-center justify-between gap-2">
        <span className="text-sm font-semibold">主机与存储速览</span>
        <span className="text-[11px] text-[var(--fg-3)]">
          {net?.helperConnected || disks?.helperConnected ? 'Syshelper 已连接' : '只读采集'}
        </span>
      </div>
      <div className="grid grid-cols-1 md:grid-cols-3 gap-3 text-xs">
        <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 flex items-center gap-3 min-w-0">
          <FolderCog className="w-4 h-4 text-[var(--accent)] shrink-0" />
          <div className="min-w-0">
            <div className="text-[11px] text-[var(--fg-3)]">文件共享</div>
            <div className="font-mono-num truncate mt-0.5">
              {hasSmb ? `${smb!.config.shares.length} 个共享 · ${(smb!.sessions ?? []).length} 会话` : '—'}
            </div>
          </div>
        </div>
        <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 flex items-center gap-3 min-w-0">
          <Network className="w-4 h-4 text-[var(--accent)] shrink-0" />
          <div className="min-w-0">
            <div className="text-[11px] text-[var(--fg-3)]">网络接口</div>
            <div className="font-mono-num truncate mt-0.5">
              {hasNet ? `${upNics}/${net!.interfaces.length} 在线 · ${(net!.listeningPorts ?? []).length} 端口` : '—'}
            </div>
          </div>
        </div>
        <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5 flex items-center gap-3 min-w-0">
          <HardDrive className="w-4 h-4 text-[var(--accent)] shrink-0" />
          <div className="min-w-0">
            <div className="text-[11px] text-[var(--fg-3)]">物理磁盘</div>
            <div className="font-mono-num truncate mt-0.5">
              {hasDisks
                ? `${disks!.disks.length} 块盘${maxTemp != null ? ` · 最高 ${Math.round(maxTemp)}°C` : ''}${smartAlerts > 0 ? ` · ${smartAlerts} 告警` : ''}`
                : '—'}
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
