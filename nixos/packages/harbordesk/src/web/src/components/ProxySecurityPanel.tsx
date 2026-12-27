import { useCallback, useEffect, useMemo, useState } from 'react';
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

  # 推荐：仅将 /s/ 外链分享路径暴露公网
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
  # 推荐：仅将 /s/ 外链分享路径暴露公网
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

function StatusItem({
  label,
  value,
  tone = 'default',
}: {
  label: string;
  value: string;
  tone?: 'default' | 'ok' | 'warn';
}) {
  const toneCls =
    tone === 'ok'
      ? 'text-[var(--success)]'
      : tone === 'warn'
        ? 'text-[var(--warning)]'
        : 'text-[var(--fg)]';
  return (
    <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/45 px-3 py-2 min-w-0">
      <div className="text-[11px] text-[var(--fg-3)]">{label}</div>
      <div className={`text-xs font-mono-num mt-0.5 truncate ${toneCls}`} title={value}>
        {value}
      </div>
    </div>
  );
}

export function ProxySecurityPanel({
  onToast,
}: {
  onToast?: (msg: string) => void;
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
  }, [load]);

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

  async function handleCopy() {
    try {
      await copyText(snippet);
      setCopied(true);
      onToast?.('已复制反向代理配置片段');
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      onToast?.('复制失败，请手动选择复制');
    }
  }

  return (
    <section
      aria-label="反向代理与安全自检"
      className="px-5 py-4 border-b border-[var(--border)] space-y-3.5 text-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <ShieldAlert className="w-4 h-4 text-[var(--accent)]" />
          <span className="font-semibold text-[var(--fg)]">反向代理与安全自检</span>
        </div>
        <button
          type="button"
          disabled={loading}
          onClick={() => void load()}
          className={`inline-flex items-center gap-1 h-7 px-2.5 ${buttonClass}`}
        >
          <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin' : ''}`} /> 重新检测
        </button>
      </div>

      {/* Recommended mode banner */}
      <div className="rounded-xl border border-[var(--warning)]/40 bg-[var(--warning-soft)] px-3.5 py-2.5 text-[var(--warning)] leading-relaxed">
        <strong>推荐模式：</strong>
        强烈建议仅将 <code className="font-mono-num font-semibold">/s/</code> 外链分享路径暴露公网，管理后台仅限局域网 / VPN（管理后台拥有 Docker root 等价权限）。
      </div>

      {error && (
        <p role="alert" className="m-0 text-[var(--danger)]">
          获取自检状态失败：{error}
        </p>
      )}

      {loading && !data && (
        <p role="status" className="m-0 text-[var(--fg-3)]">
          正在检测当前请求的代理头与安全属性…
        </p>
      )}

      {data && (
        <>
          <div className="grid grid-cols-2 sm:grid-cols-3 gap-2.5">
            <StatusItem label="原始 RemoteAddr" value={data.remoteAddr || '—'} />
            <StatusItem label="解析客户端 IP" value={data.resolvedClientIP || '—'} />
            <StatusItem
              label="转发头检测"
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
            />
            <StatusItem
              label="命中 trustedProxies"
              value={
                data.trustedProxies
                  ? `${trustedHit ? '是' : '否'} (${data.trustedProxies})`
                  : trustedHit
                    ? '是'
                    : '否'
              }
              tone={forwardedDetected ? (trustedHit ? 'ok' : 'warn') : 'default'}
            />
            <StatusItem
              label="Cookie Secure"
              value={data.cookieSecure ? '已启用' : '未启用'}
              tone={data.cookieSecure ? 'ok' : 'warn'}
            />
            <StatusItem
              label="当前协议 / 端口"
              value={`${data.requestScheme || 'http'} / :${listenPort}`}
            />
            <div className="col-span-2 sm:col-span-3">
              <StatusItem
                label="公开分享地址 (publicShareUrl)"
                value={data.publicShareUrl || '未配置'}
              />
            </div>
          </div>

          {Array.isArray(data.warnings) && data.warnings.length > 0 && (
            <div
              role="alert"
              className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-3 space-y-1.5 text-[var(--danger)]"
            >
              <div className="flex items-center gap-1.5 font-semibold">
                <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
                安全风险提示（{data.warnings.length}）
              </div>
              <ul className="m-0 pl-4 space-y-1 list-disc">
                {data.warnings.map((w, idx) => (
                  <li key={idx}>{w}</li>
                ))}
              </ul>
            </div>
          )}
        </>
      )}

      {/* Snippet Controls */}
      <div className="space-y-2.5 pt-1">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="inline-flex p-0.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]">
            {(
              [
                ['share-only', '推荐：仅暴露 /s/ 外链分享'],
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
                    ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs font-semibold'
                    : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
                }`}
              >
                {label}
              </button>
            ))}
          </div>
          <div className="flex items-center gap-2">
            <div className="inline-flex p-0.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]">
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
                      ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs font-semibold'
                      : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>
            <button
              type="button"
              onClick={() => void handleCopy()}
              className={`inline-flex items-center gap-1 h-7 px-2.5 ${buttonClass}`}
            >
              {copied ? <Check className="w-3 h-3 text-[var(--success)]" /> : <Copy className="w-3 h-3" />}
              {copied ? '已复制' : '复制配置'}
            </button>
          </div>
        </div>
        {mode === 'full' && (
          <p className="m-0 text-[11px] text-[var(--warning)]">
            完整工作台反代需同时满足：HTTPS、配置 trustedProxies、启用 Cookie Secure，并做好访问控制。
          </p>
        )}
        <pre className="m-0 p-3.5 rounded-xl border border-[var(--border)] bg-[var(--code-bg)] text-[var(--code-fg)] font-mono-num text-[11px] leading-relaxed overflow-x-auto">
          {snippet}
        </pre>
      </div>
    </section>
  );
}
