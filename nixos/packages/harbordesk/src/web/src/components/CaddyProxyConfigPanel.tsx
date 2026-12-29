import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Check, Copy, Lock, RefreshCw, Save } from 'lucide-react';
import { request } from '../api';
import { copyText } from '../lib/clipboard';
import { buttonClass, fieldClass } from './ManagementUI';
import { ShareAddressButton } from './ShareAddressButton';

interface ProxyDraftConfig {
  domain: string;
  acmeEmail: string;
  internalTls: boolean;
  openFirewall: boolean;
  harbordeskPort: number;
  extraConfig: string;
}

interface ProxyConfigView {
  draft: ProxyDraftConfig;
  caddyInstalled: boolean;
  ddclientInstalled: boolean;
  cookieSecure: boolean;
  trustedProxies: string;
  listenPort: number;
  publicShareUrl: string;
}

function escapeNixString(raw: string): string {
  return raw.replace(/\\/g, '\\\\').replace(/"/g, '\\"').replace(/\$\{/g, '\\${');
}

function buildSettingsNixSnippet(d: ProxyDraftConfig): string {
  const domain = d.domain.trim() || 'nas.example.com';
  const port = d.harbordeskPort > 0 && d.harbordeskPort <= 65535 && d.harbordeskPort !== 80 && d.harbordeskPort !== 443
    ? d.harbordeskPort
    : 8080;
  const emailLine = d.acmeEmail.trim()
    ? `    acmeEmail = "${escapeNixString(d.acmeEmail.trim())}";\n`
    : '';
  const extraBlock = d.extraConfig.trim()
    ? `    extraConfig = ''\n${d.extraConfig
        .trim()
        .split('\n')
        .map((l) => `      ${l}`)
        .join('\n')}\n    '';\n`
    : '';
  return `# 合并到 nixos/hosts/homeserver-prod/settings.nix 后执行部署
{
  harbordesk = {
    enable = true;
    host = "127.0.0.1";
    port = ${port};
    openFirewall = false;
    cookieSecure = true;
  };

  httpsProxy = {
    enable = true;
    domain = "${escapeNixString(domain)}";
${emailLine}    internalTLS = ${d.internalTls ? 'true' : 'false'};
    openFirewall = ${d.openFirewall ? 'true' : 'false'};
${extraBlock}  };
}`;
}

export function CaddyProxyConfigPanel({
  onToast,
  refreshKey = 0,
}: {
  onToast: (msg: string) => void;
  refreshKey?: number;
}) {
  const [data, setData] = useState<ProxyConfigView | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [copied, setCopied] = useState(false);
  const copiedRef = useRef<number | null>(null);

  const [domain, setDomain] = useState('');
  const [acmeEmail, setAcmeEmail] = useState('');
  const [internalTls, setInternalTls] = useState(false);
  const [openFirewall, setOpenFirewall] = useState(false);
  const [harbordeskPort, setHarbordeskPort] = useState(8080);
  const [extraConfig, setExtraConfig] = useState('');

  const hydrate = useCallback((res: ProxyConfigView) => {
    setData(res);
    setDomain(res.draft.domain || '');
    setAcmeEmail(res.draft.acmeEmail || '');
    setInternalTls(Boolean(res.draft.internalTls));
    setOpenFirewall(Boolean(res.draft.openFirewall));
    setHarbordeskPort(res.draft.harbordeskPort || 8080);
    setExtraConfig(res.draft.extraConfig || '');
  }, []);

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    try {
      const res = await request<ProxyConfigView>('/api/harbordesk/network/proxy-config', { signal });
      if (!signal?.aborted) {
        hydrate(res);
        setLoadError('');
      }
    } catch (e) {
      if (!signal?.aborted) setLoadError((e as Error).message || '读取反向代理配置失败');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [hydrate]);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load, refreshKey]);

  useEffect(() => {
    return () => {
      if (copiedRef.current != null) window.clearTimeout(copiedRef.current);
    };
  }, []);

  const nixSnippet = useMemo(
    () =>
      buildSettingsNixSnippet({
        domain,
        acmeEmail,
        internalTls,
        openFirewall,
        harbordeskPort,
        extraConfig,
      }),
    [domain, acmeEmail, internalTls, openFirewall, harbordeskPort, extraConfig],
  );

  async function handleSave(e: React.FormEvent) {
    e.preventDefault();
    if (loading || !data || saving) return;
    setSaving(true);
    setError('');
    try {
      const saved = await request<ProxyConfigView>('/api/harbordesk/network/proxy-config', {
        method: 'PUT',
        body: JSON.stringify({
          domain: domain.trim(),
          acmeEmail: acmeEmail.trim(),
          internalTls,
          openFirewall,
          harbordeskPort: Number(harbordeskPort) || 8080,
          extraConfig,
        }),
      });
      hydrate(saved);
      onToast('Caddy 反向代理草稿已保存');
    } catch (err) {
      setError((err as Error).message || '保存草稿失败');
    } finally {
      setSaving(false);
    }
  }

  async function handleCopy() {
    try {
      await copyText(nixSnippet);
      setCopied(true);
      onToast('已复制 settings.nix 反向代理配置片段');
      if (copiedRef.current != null) window.clearTimeout(copiedRef.current);
      copiedRef.current = window.setTimeout(() => setCopied(false), 1800);
    } catch {
      onToast('复制失败，请手动选择复制');
    }
  }

  const disabled = loading || !data || saving;

  return (
    <section aria-label="Caddy HTTPS 反向代理设置" className="rounded-[14px] hd-card p-5 space-y-4 text-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2 min-w-0">
          <Lock className="w-4 h-4 text-[var(--accent)] shrink-0" />
          <h2 className="text-sm font-semibold m-0">Caddy HTTPS 反向代理（NixOS 声明式）</h2>
          <span
            className={`px-2 py-0.5 rounded-full text-[10.5px] font-medium ${
              data?.caddyInstalled
                ? 'bg-[var(--success-soft)] text-[var(--success)]'
                : 'bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]'
            }`}
          >
            {data?.caddyInstalled ? 'Caddy 已启用' : '当前未启用（HTTP 直连）'}
          </span>
        </div>
        <div className="flex items-center gap-2 shrink-0">
          <ShareAddressButton onToast={onToast} />
        </div>
      </div>

      <p className="m-0 text-[11px] text-[var(--fg-3)] leading-relaxed">
        80/443 端口的 Caddy HTTPS 反向代理由 NixOS <code className="font-mono-num">settings.nix</code> 统一管理。在此保存配置草稿并复制生成的片段合并后重新部署即可启用。
      </p>

      {loadError && !data && (
        <div role="alert" className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-3.5 py-2.5 flex items-center justify-between gap-2 text-[var(--danger)]">
          <span>{loadError}</span>
          <button type="button" onClick={() => void load()} className="inline-flex items-center gap-1 underline cursor-pointer">
            <RefreshCw className="w-3 h-3" /> 重试
          </button>
        </div>
      )}

      <form onSubmit={(e) => void handleSave(e)} className="space-y-3.5">
        <div className="grid grid-cols-1 md:grid-cols-3 gap-3">
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">反代域名</span>
            <input
              aria-label="Caddy 反代域名"
              value={domain}
              disabled={disabled}
              onChange={(e) => setDomain(e.target.value)}
              placeholder="nas.example.com"
              className={`${fieldClass} h-9 font-mono-num`}
            />
          </label>
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">ACME 联系邮箱（可选）</span>
            <input
              aria-label="ACME 邮箱"
              type="email"
              value={acmeEmail}
              disabled={disabled}
              onChange={(e) => setAcmeEmail(e.target.value)}
              placeholder="admin@example.com"
              className={`${fieldClass} h-9 font-mono-num`}
            />
          </label>
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">后端 HarborDesk 端口</span>
            <input
              aria-label="后端 HarborDesk 端口"
              type="number"
              min={1}
              max={65535}
              value={harbordeskPort}
              disabled={disabled}
              onChange={(e) => setHarbordeskPort(Number(e.target.value))}
              className={`${fieldClass} h-9 font-mono-num`}
            />
          </label>
        </div>

        <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
          <label className="inline-flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={internalTls}
              disabled={disabled}
              onChange={(e) => setInternalTls(e.target.checked)}
            />
            <span>仅内网自签证书（tls internal）</span>
          </label>
          <label className="inline-flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={openFirewall}
              disabled={disabled}
              onChange={(e) => setOpenFirewall(e.target.checked)}
            />
            <span>在防火墙开放公网 80/443</span>
          </label>
        </div>

        <label className="flex flex-col gap-1.5">
          <span className="font-medium text-[var(--fg-2)]">附加 Caddyfile 指令（可选）</span>
          <textarea
            rows={2}
            value={extraConfig}
            disabled={disabled}
            onChange={(e) => setExtraConfig(e.target.value)}
            placeholder="例如：log { output file /var/log/caddy/access.log }"
            className={`${fieldClass} py-2 font-mono-num resize-y`}
          />
        </label>

        {error && (
          <p role="alert" className="m-0 text-[var(--danger)]">
            {error}
          </p>
        )}

        <div className="flex flex-wrap items-center justify-end gap-2">
          <button
            type="button"
            onClick={() => void handleCopy()}
            className={`inline-flex items-center gap-1.5 h-8 px-3 ${buttonClass}`}
          >
            {copied ? <Check className="w-3.5 h-3.5 text-[var(--success)]" /> : <Copy className="w-3.5 h-3.5" />}
            {copied ? '已复制片段' : '复制 settings.nix 片段'}
          </button>
          <button
            type="submit"
            disabled={disabled}
            className="inline-flex items-center gap-1.5 h-8 px-4 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer disabled:opacity-40"
          >
            <Save className="w-3.5 h-3.5" />
            {saving ? '保存中…' : '保存草稿'}
          </button>
        </div>
      </form>

      <details className="rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--code-bg)]">
        <summary className="px-4 py-2 text-[11px] text-slate-200 cursor-pointer select-none bg-black/20">
          预览生成的 settings.nix 片段
        </summary>
        <pre className="m-0 p-4 text-[var(--code-fg)] font-mono-num text-[11px] leading-relaxed overflow-x-auto">
          {nixSnippet}
        </pre>
      </details>
    </section>
  );
}
