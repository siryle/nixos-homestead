import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AlertTriangle, Check, Copy, RefreshCw, ShieldAlert } from 'lucide-react';
import { request } from '../api';
import { copyText } from '../lib/clipboard';
import { buttonClass } from './ManagementUI';

export interface ProxyCheckResult {
  remoteAddr: string;
  remoteIP?: string;
  resolvedClientIP: string;
  xForwardedFor?: string;
  xForwardedProto?: string;
  forwarded?: string;
  forwardedHeadersPresent?: boolean;
  remoteIsTrustedProxy?: boolean;
  trustedProxies?: string;
  cookieSecure: boolean;
  publicShareUrl: string;
  requestScheme: string;
  requestHost?: string;
  listenPort: number;
  recommendedMode?: string;
  warnings: string[];
}

type ProxyEngine = 'nginx' | 'caddy';
type ProxyMode = 'share-only' | 'full';

function extractHost(urlStr: string): string {
  if (!urlStr) return 'share.example.com';
  try {
    return new URL(urlStr).hostname || 'share.example.com';
  } catch {
    return 'share.example.com';
  }
}

function buildSnippet({
  engine,
  mode,
  domain,
  upstreamHost,
  listenPort,
}: {
  engine: ProxyEngine;
  mode: ProxyMode;
  domain: string;
  upstreamHost: string;
  listenPort: number;
}): string {
  const upstream = `http://${upstreamHost}:${listenPort}`;
  if (engine === 'nginx') {
    if (mode === 'share-only') {
      return `server {
  listen 443 ssl http2;
  server_name ${domain};

  # 外链页面、静态资源及公开分享 API
  location /assets/ {
    proxy_pass ${upstream};
  }
  location /api/public/shares/ {
    client_max_body_size 512m;
    proxy_pass ${upstream};
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
  }
  location /s/ {
    proxy_pass ${upstream};
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
  }

  # 拒绝公网访问管理后台
  location / {
    return 404;
  }
}`;
    }
    return `server {
  listen 443 ssl http2;
  server_name ${domain};

  # 完整工作台反代（需同时启用 HTTPS、可信代理与 Cookie Secure）
  client_max_body_size 0;

  location / {
    proxy_pass ${upstream};
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_buffering off;
  }
}`;
  }

  if (mode === 'share-only') {
    return `${domain} {
  # 外链页面、静态资源及公开分享 API
  handle /assets/* {
    reverse_proxy ${upstream}
  }
  handle /api/public/shares/* {
    reverse_proxy ${upstream}
  }
  handle /s/* {
    reverse_proxy ${upstream}
  }

  # 拒绝公网访问管理后台
  handle {
    respond "Not Found" 404
  }
}`;
  }
  return `${domain} {
  # 完整工作台反代（需同时启用 HTTPS、可信代理与 Cookie Secure）
  reverse_proxy ${upstream} {
    flush_interval -1
  }
}`;
}

function StatusCell({
  label,
  value,
  tone = 'default',
  mono = true,
  className = '',
}: {
  label: string;
  value: string;
  tone?: 'default' | 'ok' | 'warn';
  mono?: boolean;
  className?: string;
}) {
  const toneCls =
    tone === 'ok'
      ? 'text-[var(--success)]'
      : tone === 'warn'
        ? 'text-[var(--warning)]'
        : 'text-[var(--fg)]';
  return (
    <div className={`px-4 py-2.5 min-w-0 ${className}`}>
      <div className="text-[11px] text-[var(--fg-3)]">{label}</div>
      <div
        className={`text-xs font-medium mt-0.5 truncate ${mono ? 'font-mono-num' : ''} ${toneCls}`}
        title={value}
      >
        {value}
      </div>
    </div>
  );
}

export function ProxySecurityPanel({
  onToast,
  refreshKey = 0,
  hideRefresh = false,
}: {
  onToast?: (msg: string) => void;
  refreshKey?: number;
  hideRefresh?: boolean;
}) {
  const [data, setData] = useState<ProxyCheckResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [engine, setEngine] = useState<ProxyEngine>('nginx');
  const [mode, setMode] = useState<ProxyMode>('share-only');
  const [copied, setCopied] = useState(false);

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    try {
      const res = await request<ProxyCheckResult>('/api/harbordesk/network/proxy-check', {
        signal,
      });
      if (!signal?.aborted) {
        setData(res);
        setError('');
      }
    } catch (e) {
      if (!signal?.aborted) {
        setError((e as Error).message);
      }
    } finally {
      if (!signal?.aborted) {
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load, refreshKey]);

  const upstreamHost =
    typeof window !== 'undefined' && window.location.hostname
      ? window.location.hostname
      : '10.10.10.10';
  const listenPort = data?.listenPort && data.listenPort > 0 ? data.listenPort : 80;
  const domain = extractHost(data?.publicShareUrl ?? '');

  const snippet = useMemo(
    () => buildSnippet({ engine, mode, domain, upstreamHost, listenPort }),
    [engine, mode, domain, upstreamHost, listenPort],
  );

  const forwardedDetected =
    data?.forwardedHeadersPresent ??
    Boolean(data?.xForwardedFor || data?.xForwardedProto || data?.forwarded);
  const trustedHit = Boolean(data?.remoteIsTrustedProxy);

  const copiedTimerRef = useRef<number | null>(null);
  useEffect(() => {
    return () => {
      if (copiedTimerRef.current != null) window.clearTimeout(copiedTimerRef.current);
    };
  }, []);

  async function handleCopy() {
    try {
      await copyText(snippet);
      setCopied(true);
      onToast?.('已复制反向代理配置片段');
      if (copiedTimerRef.current != null) window.clearTimeout(copiedTimerRef.current);
      copiedTimerRef.current = window.setTimeout(() => setCopied(false), 1800);
    } catch {
      onToast?.('复制失败，请手动选择复制');
    }
  }

  const warningCount = Array.isArray(data?.warnings) ? data.warnings.length : 0;

  return (
    <div aria-label="反向代理与安全自检" className="space-y-4 text-xs">
      {/* Unified self-check card */}
      <section className="rounded-[14px] hd-card overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3 border-b border-[var(--border)]">
          <div className="flex items-center gap-2">
            <ShieldAlert className="w-4 h-4 text-[var(--accent)]" />
            <h2 className="text-sm font-semibold m-0 text-[var(--fg)]">反向代理与安全自检</h2>
            {data && warningCount > 0 && (
              <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--warning-soft)] text-[var(--warning)]">
                {warningCount} 项提醒
              </span>
            )}
          </div>
          {!hideRefresh && (
            <button
              type="button"
              disabled={loading}
              onClick={() => void load()}
              className={`inline-flex items-center gap-1 h-7 px-2.5 ${buttonClass}`}
            >
              <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin' : ''}`} /> 重新检测
            </button>
          )}
        </div>

        {error && (
          <p role="alert" className="px-5 py-3 m-0 text-[var(--danger)]">
            获取自检状态失败：{error}
          </p>
        )}

        {loading && !data && (
          <p role="status" className="px-5 py-4 m-0 text-[var(--fg-3)]">
            正在检测当前请求的代理头与安全属性…
          </p>
        )}

        {data && (
          <>
            <div className="grid grid-cols-1 sm:grid-cols-3 divide-y sm:divide-y-0 divide-[var(--border)]">
              <StatusCell
                label="原始 RemoteAddr"
                value={data.remoteAddr || '—'}
                className="sm:border-r sm:border-b border-[var(--border)]"
              />
              <StatusCell
                label="解析客户端 IP"
                value={data.resolvedClientIP || '—'}
                className="sm:border-r sm:border-b border-[var(--border)]"
              />
              <StatusCell
                label="转发头检测"
                mono={false}
                value={
                  forwardedDetected
                    ? [
                        data.xForwardedFor ? 'X-Forwarded-For' : '',
                        data.xForwardedProto ? 'X-Forwarded-Proto' : '',
                        data.forwarded ? 'Forwarded' : '',
                      ]
                        .filter(Boolean)
                        .join(', ') || '已检测到'
                    : '未检测到'
                }
                tone={forwardedDetected ? 'ok' : 'default'}
                className="sm:border-b border-[var(--border)]"
              />
              <StatusCell
                label="命中 trustedProxies"
                value={
                  data.trustedProxies
                    ? `${trustedHit ? '是' : '否'} (${data.trustedProxies})`
                    : trustedHit
                      ? '是'
                      : '否'
                }
                tone={forwardedDetected ? (trustedHit ? 'ok' : 'warn') : 'default'}
                className="sm:border-r border-[var(--border)]"
              />
              <StatusCell
                label="Cookie Secure"
                mono={false}
                value={data.cookieSecure ? '已启用' : '未启用'}
                tone={data.cookieSecure ? 'ok' : 'warn'}
                className="sm:border-r border-[var(--border)]"
              />
              <StatusCell
                label="当前协议 / 端口"
                value={`${data.requestScheme || 'http'} / :${listenPort}`}
              />
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-2.5 border-t border-[var(--border)] bg-[var(--surface-2)]/40">
              <div className="min-w-0 truncate">
                <span className="text-[var(--fg-3)]">公开分享地址：</span>
                <span className="font-mono-num text-[var(--fg)]" title={data.publicShareUrl || '未配置'}>
                  {data.publicShareUrl || '未配置'}
                </span>
              </div>
              <span className="text-[11px] text-[var(--fg-3)] shrink-0">
                前往「文件空间 → 外链分享」配置
              </span>
            </div>
          </>
        )}
      </section>

      {/* Combined recommendation & warnings banner */}
      <div
        role={warningCount > 0 ? 'alert' : undefined}
        className="rounded-xl border border-[var(--warning)]/40 bg-[var(--warning-soft)] px-4 py-3 space-y-1.5 leading-relaxed"
      >
        <div className="text-[var(--warning)]">
          <strong>推荐模式：</strong>
          公网仅开放 /s/、/assets/ 和 /api/public/shares/，管理后台仅限局域网 / VPN（管理后台拥有 Docker root 等价权限）。
        </div>
        {warningCount > 0 && (
          <ul className="m-0 pl-4 space-y-1 list-disc text-[var(--danger)]">
            {data!.warnings.map((w, idx) => (
              <li key={idx} className="flex items-start gap-1.5">
                <AlertTriangle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                <span>{w}</span>
              </li>
            ))}
          </ul>
        )}
      </div>

      {/* Integrated reverse-proxy snippet card */}
      <section className="rounded-[14px] border border-[var(--border)] overflow-hidden bg-[var(--code-bg)]">
        <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2 border-b border-white/10 bg-black/20">
          <div className="flex flex-wrap items-center gap-2">
            <div className="inline-flex p-0.5 rounded-lg bg-white/10">
              {(
                [
                  ['share-only', '推荐：仅开放外链分享'],
                  ['full', '完整工作台反代'],
                ] as const
              ).map(([id, label]) => (
                <button
                  key={id}
                  type="button"
                  aria-pressed={mode === id}
                  onClick={() => setMode(id)}
                  className={`px-2.5 py-1 rounded-md text-[11px] font-medium cursor-pointer transition-colors ${
                    mode === id
                      ? 'bg-[var(--accent)]/25 text-blue-200 font-semibold'
                      : 'text-slate-300 hover:text-white'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>
            <div className="inline-flex p-0.5 rounded-lg bg-white/10">
              {(
                [
                  ['nginx', 'Nginx'],
                  ['caddy', 'Caddy'],
                ] as const
              ).map(([id, label]) => (
                <button
                  key={id}
                  type="button"
                  aria-pressed={engine === id}
                  onClick={() => setEngine(id)}
                  className={`px-2.5 py-1 rounded-md text-[11px] font-medium cursor-pointer transition-colors ${
                    engine === id
                      ? 'bg-[var(--accent)]/25 text-blue-200 font-semibold'
                      : 'text-slate-300 hover:text-white'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
          <button
            type="button"
            onClick={() => void handleCopy()}
            className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg border border-white/15 bg-white/10 hover:bg-white/15 text-slate-100 text-[11px] font-medium cursor-pointer transition-colors"
          >
            {copied ? <Check className="w-3 h-3 text-emerald-300" /> : <Copy className="w-3 h-3" />}
            {copied ? '已复制' : '复制配置'}
          </button>
        </div>
        {mode === 'full' && (
          <p className="m-0 px-4 py-2 text-[11px] text-amber-200 border-b border-white/10 bg-amber-500/10">
            完整工作台反代需同时满足：HTTPS、配置 trustedProxies、启用 Cookie Secure，并做好访问控制。
          </p>
        )}
        <pre className="m-0 p-4 text-[var(--code-fg)] font-mono-num text-[11px] leading-relaxed overflow-x-auto">
          {snippet}
        </pre>
      </section>
    </div>
  );
}
