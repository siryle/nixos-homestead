import { useEffect, useState } from 'react';
import { Archive, Lock, ShieldCheck, Zap } from 'lucide-react';
import { request } from '../api';
import { formatTime } from '../lib/format';

interface InfraStatus {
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

function pillClass(tone: 'ok' | 'warn' | 'muted') {
  if (tone === 'ok') return 'border-[var(--success)]/35 bg-[var(--success-soft)] text-[var(--success)]';
  if (tone === 'warn') return 'border-[var(--warning)]/35 bg-[var(--warning-soft)] text-[var(--warning)]';
  return 'border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]';
}

export function InfraStatusCard() {
  const [data, setData] = useState<InfraStatus | null>(null);

  useEffect(() => {
    const ac = new AbortController();
    void request<InfraStatus>('/api/harbordesk/infra/status', { signal: ac.signal })
      .then((res) => {
        if (!ac.signal.aborted) setData(res);
      })
      .catch(() => {});
    return () => ac.abort();
  }, []);

  if (!data || !data.snapraid || !data.https || !data.backup || !data.ups) return null;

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

  const httpsTone: 'ok' | 'warn' | 'muted' = data.https.cookieSecure
    ? 'ok'
    : data.https.caddyInstalled
      ? 'warn'
      : 'muted';

  return (
    <section
      aria-label="NAS 安全与保护概览"
      className="grid grid-cols-2 lg:grid-cols-4 gap-2.5 text-xs"
    >
      <div className={`rounded-xl border px-3.5 py-2.5 ${pillClass(backupTone)}`}>
        <div className="flex items-center gap-1.5 font-medium">
          <Archive className="w-3.5 h-3.5 shrink-0" />
          <span>数据备份</span>
        </div>
        <div className="mt-1 text-[11px] opacity-90 truncate">
          {data.backup.jobCount === 0
            ? '未配置备份任务'
            : data.backup.lastOkAt
              ? `上次成功 ${formatTime(data.backup.lastOkAt)}`
              : `${data.backup.jobCount} 个任务 · 尚无记录`}
        </div>
      </div>

      <div className={`rounded-xl border px-3.5 py-2.5 ${pillClass(upsTone)}`}>
        <div className="flex items-center gap-1.5 font-medium">
          <Zap className="w-3.5 h-3.5 shrink-0" />
          <span>UPS 保护</span>
        </div>
        <div className="mt-1 text-[11px] opacity-90 truncate">
          {!data.ups.enabled
            ? '未启用'
            : data.ups.state === 'online'
              ? `市电在线${data.ups.chargePct != null ? ` · ${data.ups.chargePct}%` : ''}`
              : data.ups.state}
        </div>
      </div>

      <div className={`rounded-xl border px-3.5 py-2.5 ${pillClass(snapTone)}`}>
        <div className="flex items-center gap-1.5 font-medium">
          <ShieldCheck className="w-3.5 h-3.5 shrink-0" />
          <span>SnapRAID</span>
        </div>
        <div className="mt-1 text-[11px] opacity-90 truncate">
          {!data.snapraid.installed
            ? '未启用校验盘'
            : data.snapraid.summary || '已安装，待首次同步'}
        </div>
      </div>

      <div className={`rounded-xl border px-3.5 py-2.5 ${pillClass(httpsTone)}`}>
        <div className="flex items-center gap-1.5 font-medium">
          <Lock className="w-3.5 h-3.5 shrink-0" />
          <span>HTTPS / DDNS</span>
        </div>
        <div className="mt-1 text-[11px] opacity-90 truncate">
          {data.https.cookieSecure
            ? `已启用${data.https.ddnsInstalled ? ' · DDNS' : ''}`
            : data.https.caddyInstalled
              ? 'Caddy 已就绪'
              : '局域网 HTTP'}
        </div>
      </div>
    </section>
  );
}
