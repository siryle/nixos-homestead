import { useCallback, useEffect, useRef, useState } from 'react';
import { Archive, Lock, RefreshCw, ShieldCheck, Zap } from 'lucide-react';
import { request } from '../api';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { formatTime } from '../lib/format';
import type { PageId } from '../types';

export interface InfraStatus {
  snapraid: {
    installed: boolean;
    operation?: string;
    ok?: boolean;
    exitCode?: number;
    summary?: string;
    updatedAt?: string;
  };
  https: {
    cookieSecure: boolean;
    trustedProxies: string;
    caddyInstalled: boolean;
    ddnsInstalled: boolean;
    ddnsEnabled?: boolean;
    ddnsStatus?: string;
  };
  backup: {
    jobCount: number;
    lastOkAt?: string;
    lastStatus?: string;
  };
  ups: {
    enabled: boolean;
    state: string;
    chargePct?: number;
    runtimeSec?: number;
  };
}

export function formatUPSStateLabel(state: string): string {
  switch (state) {
    case 'online':
      return '市电在线';
    case 'on_battery':
      return '电池供电中';
    case 'low_battery':
      return '电量告急';
    case 'unreachable':
      return '通信中断';
    case 'unknown':
      return '状态未知';
    case 'disabled':
      return '未启用';
    default:
      return state ? '状态未知' : '待检测';
  }
}

function pillClass(tone: 'ok' | 'warn' | 'muted') {
  if (tone === 'ok') return 'border-[var(--success)]/35 bg-[var(--success-soft)] text-[var(--success)]';
  if (tone === 'warn') return 'border-[var(--warning)]/35 bg-[var(--warning-soft)] text-[var(--warning)]';
  return 'border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]';
}

export function InfraStatusCard({onOpenApp}:{onOpenApp?:(page:PageId)=>void}){
    const visible=useWindowVisible();
    const abortRef=useRef<AbortController|null>(null);
  const [data, setData] = useState<InfraStatus | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);

  const load=useCallback(async()=>{
    abortRef.current?.abort();
    const controller=new AbortController();
    abortRef.current=controller;
    const signal=controller.signal;
    setLoading(true);
    try {
      const res = await request<InfraStatus>('/api/harbordesk/infra/status', { signal });
      if (!signal?.aborted) {
        setData(res);
        setError('');
      }
    } catch (e) {
      if (!signal?.aborted && (e as Error)?.name !== 'AbortError') {
        setError((e as Error).message || '读取概览状态失败');
      }
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, []);

  useEffect(()=>{
    void load();
    const refresh=()=>void load();
    window.addEventListener('harbordesk:snapshot-refresh',refresh);
    window.addEventListener('harbordesk:files-refresh',refresh);
    return ()=>{
        abortRef.current?.abort();
        window.removeEventListener('harbordesk:snapshot-refresh',refresh);
        window.removeEventListener('harbordesk:files-refresh',refresh);
    };
  },[load]);
  useVisibilityPoll(()=>void load(),15000,visible);

  if (loading && !data) {
    return (
      <section aria-label="NAS 安全与保护概览" className="text-[11px] text-[var(--fg-3)]">
        正在读取安全与保护概览…
      </section>
    );
  }
  if (error && !data) {
    return (
      <section aria-label="NAS 安全与保护概览" className="flex items-center justify-between gap-2 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] px-3.5 py-2 text-xs text-[var(--fg-2)]">
        <span>概览加载失败：{error}</span>
        <button
          type="button"
          onClick={() => void load()}
          className="inline-flex items-center gap-1 text-[var(--accent)] hover:underline cursor-pointer"
        >
          <RefreshCw className="w-3 h-3" /> 重试
        </button>
      </section>
    );
  }
  if (!data || !data.snapraid || !data.https || !data.backup || !data.ups) {
    return (
      <section aria-label="NAS 安全与保护概览" className="flex items-center justify-between gap-2 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] px-3.5 py-2 text-xs text-[var(--fg-2)]">
        <span>部分安全与保护概览数据暂不可用</span>
        <button
          type="button"
          onClick={() => void load()}
          className="inline-flex items-center gap-1 text-[var(--accent)] hover:underline cursor-pointer"
        >
          <RefreshCw className="w-3 h-3" /> 重试
        </button>
      </section>
    );
  }

  const snapTone: 'ok' | 'warn' | 'muted' = !data.snapraid.installed
    ? 'muted'
    : data.snapraid.ok === true
      ? 'ok'
      : data.snapraid.ok === false
        ? 'warn'
        : 'muted';

  const upsTone: 'ok' | 'warn' | 'muted' = !data.ups.enabled
    ? 'muted'
    : data.ups.state === 'online'
      ? 'ok'
      : data.ups.state === 'disabled'
        ? 'muted'
        : 'warn';

  const backupTone: 'ok' | 'warn' | 'muted' = data.backup.lastStatus === 'ok'
    ? 'ok'
    : data.backup.lastStatus === 'error'
      ? 'warn'
      : 'muted';

  const hasDDNS = Boolean(data.https.ddnsEnabled || data.https.ddnsInstalled);
  const ddnsLabel = data.https.ddnsEnabled
    ? data.https.ddnsStatus === 'error'
      ? 'DDNS 异常'
      : 'DDNS 运行中'
    : 'DDNS';
  const httpsTone: 'ok' | 'warn' | 'muted' =
    data.https.ddnsEnabled && data.https.ddnsStatus === 'error'
      ? 'warn'
      : data.https.cookieSecure
        ? 'ok'
        : data.https.caddyInstalled
          ? 'warn'
          : 'muted';

  const backupSummary =
    data.backup.jobCount === 0
      ? '未配置备份任务'
      : data.backup.lastStatus === 'error'
        ? `最近失败${data.backup.lastOkAt ? `（上次成功 ${formatTime(data.backup.lastOkAt)}）` : ''}`
        : data.backup.lastStatus === 'canceled'
          ? `最近已取消${data.backup.lastOkAt ? ` · 上次 ${formatTime(data.backup.lastOkAt)}` : ''}`
          : data.backup.lastOkAt
            ? `上次成功 ${formatTime(data.backup.lastOkAt)}`
            : `${data.backup.jobCount} 个任务 · 尚无记录`;

  const upsSummary = !data.ups.enabled
    ? '未启用'
    : `${formatUPSStateLabel(data.ups.state)}${data.ups.chargePct != null ? ` · ${data.ups.chargePct}%` : ''}`;

  const wrapClick = (
    action: (() => void) | undefined,
    tone: 'ok' | 'warn' | 'muted',
    icon: React.ReactNode,
    title: string,
    text: string,
  ) => {
    const cls = `text-left w-full rounded-xl border px-3.5 py-2.5 transition-opacity ${pillClass(tone)} ${action ? 'cursor-pointer hover:opacity-90' : ''}`;
    if (action) {
      return (
        <button type="button" onClick={action} className={cls}>
          <div className="flex items-center gap-1.5 font-medium">
            {icon}
            <span>{title}</span>
          </div>
          <div className="mt-1 text-[11px] opacity-90 truncate">{text}</div>
        </button>
      );
    }
    return (
      <div className={cls}>
        <div className="flex items-center gap-1.5 font-medium">
          {icon}
          <span>{title}</span>
        </div>
        <div className="mt-1 text-[11px] opacity-90 truncate">{text}</div>
      </div>
    );
  };

  return (
    <section aria-label="NAS 安全与保护概览" className="space-y-1.5 text-xs">
      <div className="flex items-center justify-end">
        <button
          type="button"
          onClick={() => void load()}
          aria-label="刷新概览"
          className="inline-flex items-center gap-1 text-[11px] text-[var(--fg-3)] hover:text-[var(--fg)] cursor-pointer"
        >
          <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin' : ''}`} /> 刷新
        </button>
      </div>
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-2.5">
        {wrapClick(
          onOpenApp ? () => onOpenApp('backup') : undefined,
          backupTone,
          <Archive className="w-3.5 h-3.5 shrink-0" />,
          '数据备份',
          backupSummary,
        )}
        {wrapClick(
          onOpenApp ? () => onOpenApp('ups') : undefined,
          upsTone,
          <Zap className="w-3.5 h-3.5 shrink-0" />,
          'UPS 保护',
          upsSummary,
        )}
        {wrapClick(
          onOpenApp ? () => onOpenApp('disks') : undefined,
          snapTone,
          <ShieldCheck className="w-3.5 h-3.5 shrink-0" />,
          'SnapRAID',
          !data.snapraid.installed ? '未启用校验盘' : data.snapraid.summary || '已安装，待首次同步',
        )}
        {wrapClick(
          onOpenApp ? () => onOpenApp('network') : undefined,
          httpsTone,
          <Lock className="w-3.5 h-3.5 shrink-0" />,
          'HTTPS / DDNS',
          data.https.cookieSecure
            ? `已启用${hasDDNS ? ` · ${ddnsLabel}` : ''}`
            : data.https.caddyInstalled
              ? `Caddy 已就绪${hasDDNS ? ` · ${ddnsLabel}` : ''}`
              : hasDDNS
                ? `局域网 HTTP · ${ddnsLabel}`
                : '局域网 HTTP',
        )}
      </div>
    </section>
  );
}
