import { useCallback, useEffect, useState } from 'react';
import { Globe, Play, RefreshCw, Save, Trash2 } from 'lucide-react';
import { request } from '../api';
import { formatTime } from '../lib/format';
import { buttonClass, fieldClass } from './ManagementUI';

type DDNSProvider = 'cloudflare' | 'duckdns' | 'custom';

interface DDNSSettingsView {
  enabled: boolean;
  provider: DDNSProvider;
  domain: string;
  zone: string;
  username: string;
  hasSecret: boolean;
  proxied: boolean;
  customUrl: string;
  intervalMinutes: number;
  enableIpv4: boolean;
  enableIpv6: boolean;
  ipv4ProbeUrl: string;
  ipv6ProbeUrl: string;
}

interface DDNSHistoryEntry {
  at: string;
  status: 'ok' | 'unchanged' | 'error';
  ipv4?: string;
  ipv6?: string;
  message: string;
}

interface DDNSStatusState {
  lastCheckAt?: string;
  lastUpdateAt?: string;
  lastIpv4?: string;
  lastIpv6?: string;
  lastStatus: string;
  lastError?: string;
  history: DDNSHistoryEntry[];
}

interface DDNSResponse {
  settings: DDNSSettingsView;
  status: DDNSStatusState;
  running: boolean;
  ddclientInstalled: boolean;
}

function statusBadge(status: string): { label: string; cls: string } {
  switch (status) {
    case 'ok':
      return { label: '同步成功', cls: 'bg-[var(--success-soft)] text-[var(--success)]' };
    case 'unchanged':
      return { label: 'IP 未变化', cls: 'bg-[var(--accent-soft)] text-[var(--accent)]' };
    case 'error':
      return { label: '同步失败', cls: 'bg-[var(--danger-soft)] text-[var(--danger)]' };
    case 'idle':
      return { label: '等待首次同步', cls: 'bg-[var(--warning-soft)] text-[var(--warning)]' };
    default:
      return { label: '未启用', cls: 'bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]' };
  }
}

export function DDNSPanel({
  onToast,
  refreshKey = 0,
}: {
  onToast: (msg: string) => void;
  refreshKey?: number;
}) {
  const [data, setData] = useState<DDNSResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [saving, setSaving] = useState(false);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState('');

  // Editable form state
  const [enabled, setEnabled] = useState(false);
  const [provider, setProvider] = useState<DDNSProvider>('cloudflare');
  const [domain, setDomain] = useState('');
  const [zone, setZone] = useState('');
  const [username, setUsername] = useState('');
  const [secretInput, setSecretInput] = useState('');
  const [hasSecret, setHasSecret] = useState(false);
  const [clearSecret, setClearSecret] = useState(false);
  const [proxied, setProxied] = useState(false);
  const [customUrl, setCustomUrl] = useState('');
  const [intervalMinutes, setIntervalMinutes] = useState(5);
  const [enableIpv4, setEnableIpv4] = useState(true);
  const [enableIpv6, setEnableIpv6] = useState(false);
  const [ipv4ProbeUrl, setIpv4ProbeUrl] = useState('');
  const [ipv6ProbeUrl, setIpv6ProbeUrl] = useState('');

  const hydrate = useCallback((res: DDNSResponse) => {
    setData(res);
    const s = res.settings;
    setEnabled(Boolean(s.enabled));
    setProvider(s.provider || 'cloudflare');
    setDomain(s.domain || '');
    setZone(s.zone || '');
    setUsername(s.username || '');
    setHasSecret(Boolean(s.hasSecret));
    setSecretInput('');
    setClearSecret(false);
    setProxied(Boolean(s.proxied));
    setCustomUrl(s.customUrl || '');
    setIntervalMinutes(s.intervalMinutes || 5);
    setEnableIpv4(Boolean(s.enableIpv4));
    setEnableIpv6(Boolean(s.enableIpv6));
    setIpv4ProbeUrl(s.ipv4ProbeUrl || '');
    setIpv6ProbeUrl(s.ipv6ProbeUrl || '');
  }, []);

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    try {
      const res = await request<DDNSResponse>('/api/harbordesk/network/ddns', { signal });
      if (!signal?.aborted) {
        hydrate(res);
        setLoadError('');
      }
    } catch (e) {
      if (!signal?.aborted) {
        setLoadError((e as Error).message || '加载 DDNS 配置失败');
      }
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [hydrate]);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load, refreshKey]);

  async function handleSave(e: React.FormEvent) {
    e.preventDefault();
    if (loading || !data || saving) return;
    setSaving(true);
    setError('');
    try {
      const body: Record<string, unknown> = {
        enabled,
        provider,
        domain: domain.trim(),
        zone: zone.trim(),
        username: username.trim(),
        clearSecret,
        proxied,
        customUrl: customUrl.trim(),
        intervalMinutes: Math.max(1, Math.min(1440, Math.round(Number(intervalMinutes) || 5))),
        enableIpv4,
        enableIpv6,
        ipv4ProbeUrl: ipv4ProbeUrl.trim(),
        ipv6ProbeUrl: ipv6ProbeUrl.trim(),
      };
      if (secretInput.trim() !== '') {
        body.secret = secretInput.trim();
      }
      const saved = await request<DDNSResponse>('/api/harbordesk/network/ddns', {
        method: 'PUT',
        body: JSON.stringify(body),
      });
      hydrate(saved);
      window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
      onToast(enabled ? 'DDNS 配置已保存并启动后台更新' : 'DDNS 配置已保存');
    } catch (err) {
      setError((err as Error).message || '保存失败');
    } finally {
      setSaving(false);
    }
  }

  async function handleRunNow() {
    if (running || saving || !data) return;
    setRunning(true);
    setError('');
    try {
      const res = await request<DDNSResponse>('/api/harbordesk/network/ddns/run', {
        method: 'POST',
      });
      setData(res);
      window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
      onToast(res.status.lastStatus === 'ok' ? 'DDNS 同步成功' : '已执行 DDNS 检查');
    } catch (err) {
      setError((err as Error).message || '手动同步失败');
      void load();
    } finally {
      setRunning(false);
    }
  }

  const badge = statusBadge(data?.status.lastStatus ?? 'disabled');
  const history = Array.isArray(data?.status.history) ? data!.status.history : [];
  const disabled = loading || !data || saving;
  const secretLabel =
    provider === 'cloudflare'
      ? 'API Token（需 DNS:Edit 权限）'
      : provider === 'duckdns'
        ? 'DuckDNS Token'
        : '密码 / Secret（可选）';

  return (
    <div aria-label="DDNS 动态域名设置" className="space-y-4 text-xs">
      {/* Status Summary */}
      <section className="rounded-[14px] hd-card overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
          <div className="flex items-center gap-2 min-w-0">
            <Globe className="w-4 h-4 text-[var(--accent)] shrink-0" />
            <h2 className="text-sm font-semibold m-0">内置 DDNS 客户端</h2>
            <span className={`px-2 py-0.5 rounded-full text-[10.5px] font-medium whitespace-nowrap ${badge.cls}`}>
              {badge.label}
            </span>
          </div>
          <div className="flex items-center gap-2 shrink-0">
            <button
              type="button"
              disabled={loading || running || !data?.settings.enabled}
              onClick={() => void handleRunNow()}
              className={`inline-flex items-center gap-1.5 h-8 px-3 ${buttonClass}`}
            >
              <Play className="w-3.5 h-3.5" />
              {running ? '同步中…' : '立即同步'}
            </button>
          </div>
        </div>

        <div className="grid grid-cols-2 lg:grid-cols-4 divide-y lg:divide-y-0 lg:divide-x divide-[var(--border)]">
          <div className="px-4 py-3 min-w-0">
            <div className="text-[11px] text-[var(--fg-3)]">当前公网 IPv4</div>
            <div className="font-mono-num text-xs font-semibold mt-0.5 truncate">
              {data?.status.lastIpv4 || '—'}
            </div>
          </div>
          <div className="px-4 py-3 min-w-0">
            <div className="text-[11px] text-[var(--fg-3)]">当前公网 IPv6</div>
            <div className="font-mono-num text-xs font-semibold mt-0.5 truncate">
              {data?.status.lastIpv6 || '—'}
            </div>
          </div>
          <div className="px-4 py-3 min-w-0">
            <div className="text-[11px] text-[var(--fg-3)]">上次检测</div>
            <div className="font-mono-num text-xs mt-0.5 truncate">
              {data?.status.lastCheckAt ? formatTime(data.status.lastCheckAt) : '—'}
            </div>
          </div>
          <div className="px-4 py-3 min-w-0">
            <div className="text-[11px] text-[var(--fg-3)]">上次更新</div>
            <div className="font-mono-num text-xs mt-0.5 truncate">
              {data?.status.lastUpdateAt ? formatTime(data.status.lastUpdateAt) : '—'}
            </div>
          </div>
        </div>

        {data?.ddclientInstalled && (
          <div className="px-5 py-2 border-t border-[var(--border)] bg-[var(--warning-soft)] text-[var(--warning)] text-[11px]">
            检测到系统已启用 NixOS ddclient 服务；建议仅启用一种 DDNS 客户端，避免重复覆盖同一条 DNS 记录。
          </div>
        )}
        {data?.status.lastError && (
          <div role="alert" className="px-5 py-2.5 border-t border-[var(--border)] bg-[var(--danger-soft)] text-[var(--danger)] text-[11px]">
            最近错误：{data.status.lastError}
          </div>
        )}
      </section>

      {loadError && !data && (
        <div role="alert" className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-4 py-3 flex items-center justify-between gap-2 text-[var(--danger)]">
          <span>{loadError}</span>
          <button type="button" onClick={() => void load()} className="inline-flex items-center gap-1 underline cursor-pointer">
            <RefreshCw className="w-3 h-3" /> 重试
          </button>
        </div>
      )}

      {/* Configuration Form */}
      <form onSubmit={(e) => void handleSave(e)} className="rounded-[14px] hd-card p-5 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h3 className="text-sm font-semibold m-0">动态域名参数</h3>
            <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
              凭据加密保存于 HarborDesk 数据库，保存后立即生效，无需修改 NixOS 配置或重启系统。
            </p>
          </div>
          <label className="inline-flex items-center gap-2 cursor-pointer select-none font-medium">
            <input
              type="checkbox"
              aria-label="启用 DDNS"
              checked={enabled}
              disabled={disabled}
              onChange={(e) => setEnabled(e.target.checked)}
            />
            <span>启用后台自动更新</span>
          </label>
        </div>

        <div className="grid grid-cols-1 md:grid-cols-2 gap-3.5">
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">DNS 服务商</span>
            <select
              aria-label="DDNS 服务商"
              value={provider}
              disabled={disabled}
              onChange={(e) => setProvider(e.target.value as DDNSProvider)}
              className={`${fieldClass} h-9`}
            >
              <option value="cloudflare">Cloudflare API v4</option>
              <option value="duckdns">DuckDNS</option>
              <option value="custom">自定义更新 URL</option>
            </select>
          </label>

          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">检查间隔（分钟）</span>
            <input
              aria-label="检查间隔"
              type="number"
              min={1}
              max={1440}
              value={intervalMinutes}
              disabled={disabled}
              onChange={(e) => setIntervalMinutes(Number(e.target.value))}
              className={`${fieldClass} h-9 font-mono-num`}
            />
          </label>

          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">
              {provider === 'duckdns' ? 'DuckDNS 子域名' : '目标域名'}
            </span>
            <input
              aria-label="DDNS 域名"
              value={domain}
              disabled={disabled}
              onChange={(e) => setDomain(e.target.value)}
              placeholder={provider === 'duckdns' ? 'mynas（无需 .duckdns.org）' : 'nas.example.com'}
              className={`${fieldClass} h-9 font-mono-num`}
            />
          </label>

          {provider === 'cloudflare' && (
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">Zone ID 或根域名（可选）</span>
              <input
                aria-label="Cloudflare Zone"
                value={zone}
                disabled={disabled}
                onChange={(e) => setZone(e.target.value)}
                placeholder="留空自动解析根域名"
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
          )}

          {provider === 'custom' && (
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">用户名（可选，用于 Basic Auth 或占位符）</span>
              <input
                aria-label="DDNS 用户名"
                value={username}
                disabled={disabled}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="可选"
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
          )}
        </div>

        {provider === 'custom' && (
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">自定义更新 URL 模板</span>
            <input
              aria-label="自定义更新 URL"
              value={customUrl}
              disabled={disabled}
              onChange={(e) => setCustomUrl(e.target.value)}
              placeholder="https://ddns.example.com/update?host={domain}&ip={ip}&ipv6={ipv6}"
              className={`${fieldClass} h-9 font-mono-num`}
            />
            <span className="text-[11px] text-[var(--fg-3)]">
              支持占位符：{'{ip}'}、{'{ipv6}'}、{'{domain}'}、{'{username}'}、{'{password}'}
            </span>
          </label>
        )}

        <div className="space-y-1.5">
          <div className="flex items-center justify-between gap-2">
            <span className="font-medium text-[var(--fg-2)]">{secretLabel}</span>
            {hasSecret && !clearSecret && (
              <button
                type="button"
                disabled={disabled}
                onClick={() => {
                  setClearSecret(true);
                  setSecretInput('');
                }}
                className="inline-flex items-center gap-1 text-[11px] text-[var(--danger)] hover:underline cursor-pointer"
              >
                <Trash2 className="w-3 h-3" /> 清除已保存凭据
              </button>
            )}
          </div>
          <input
            aria-label="DDNS 凭据"
            type="password"
            autoComplete="new-password"
            value={secretInput}
            disabled={disabled}
            onChange={(e) => {
              setSecretInput(e.target.value);
              if (e.target.value) setClearSecret(false);
            }}
            placeholder={
              clearSecret
                ? '保存后将清除现有凭据'
                : hasSecret
                  ? '已加密保存（留空保持不变）'
                  : '输入 Token 或密钥'
            }
            className={`${fieldClass} h-9 font-mono-num`}
          />
        </div>

        <div className="flex flex-wrap items-center gap-x-5 gap-y-2 pt-1">
          <label className="inline-flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={enableIpv4}
              disabled={disabled}
              onChange={(e) => setEnableIpv4(e.target.checked)}
            />
            <span>同步 IPv4 (A 记录)</span>
          </label>
          <label className="inline-flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={enableIpv6}
              disabled={disabled}
              onChange={(e) => setEnableIpv6(e.target.checked)}
            />
            <span>同步 IPv6 (AAAA 记录)</span>
          </label>
          {provider === 'cloudflare' && (
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={proxied}
                disabled={disabled}
                onChange={(e) => setProxied(e.target.checked)}
              />
              <span>开启 Cloudflare 小黄云代理 (Proxied)</span>
            </label>
          )}
        </div>

        <details className="text-[11px]">
          <summary className="cursor-pointer text-[var(--fg-2)] font-medium">
            高级设置：自定义公网 IP 探测地址
          </summary>
          <div className="grid grid-cols-1 md:grid-cols-2 gap-3 mt-2.5">
            <label className="flex flex-col gap-1">
              <span className="text-[var(--fg-3)]">IPv4 探测 URL（默认 api.ipify.org）</span>
              <input
                value={ipv4ProbeUrl}
                disabled={disabled}
                onChange={(e) => setIpv4ProbeUrl(e.target.value)}
                placeholder="https://api.ipify.org"
                className={`${fieldClass} h-8 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1">
              <span className="text-[var(--fg-3)]">IPv6 探测 URL（默认 api6.ipify.org）</span>
              <input
                value={ipv6ProbeUrl}
                disabled={disabled}
                onChange={(e) => setIpv6ProbeUrl(e.target.value)}
                placeholder="https://api6.ipify.org"
                className={`${fieldClass} h-8 font-mono-num`}
              />
            </label>
          </div>
        </details>

        {error && (
          <p role="alert" className="m-0 text-[var(--danger)]">
            {error}
          </p>
        )}

        <div className="flex justify-end gap-2 pt-1">
          <button
            type="submit"
            disabled={disabled}
            className="inline-flex items-center gap-1.5 h-8 px-4 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer disabled:opacity-40"
          >
            <Save className="w-3.5 h-3.5" />
            {saving ? '保存中…' : '保存 DDNS 配置'}
          </button>
        </div>
      </form>

      {/* Sync History */}
      <section className="rounded-[14px] hd-card overflow-hidden">
        <div className="px-5 py-3 border-b border-[var(--border)] flex items-center justify-between gap-2">
          <h3 className="text-sm font-semibold m-0">最近同步记录</h3>
          <span className="text-[11px] text-[var(--fg-3)] font-mono-num">
            {history.length} 条
          </span>
        </div>
        {history.length === 0 ? (
          <p className="m-0 px-5 py-4 text-[var(--fg-3)]">暂无同步记录</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[11px] font-mono-num">
              <thead className="bg-[var(--surface-2)]/70 text-[var(--fg-3)] font-sans">
                <tr>
                  <th className="px-4 py-2 font-medium">时间</th>
                  <th className="px-3 py-2 font-medium">状态</th>
                  <th className="px-3 py-2 font-medium">IPv4 / IPv6</th>
                  <th className="px-4 py-2 font-medium">说明</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border)]">
                {history.map((h, i) => {
                  const b = statusBadge(h.status);
                  return (
                    <tr key={`${h.at}-${i}`}>
                      <td className="px-4 py-2 whitespace-nowrap">{formatTime(h.at)}</td>
                      <td className="px-3 py-2 whitespace-nowrap">
                        <span className={`px-2 py-0.5 rounded-full text-[10px] font-sans ${b.cls}`}>
                          {b.label}
                        </span>
                      </td>
                      <td className="px-3 py-2 whitespace-nowrap">
                        {[h.ipv4, h.ipv6].filter(Boolean).join(' / ') || '—'}
                      </td>
                      <td className="px-4 py-2 font-sans text-[var(--fg-2)]">{h.message}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
