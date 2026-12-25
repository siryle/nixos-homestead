import { useCallback, useEffect, useRef, useState } from 'react';
import { Save } from 'lucide-react';
import { request } from '../api';
import type { ManagementConfig } from '../lib/workbench';
import { fieldClass } from './ManagementUI';

export function ManagementPortPanel() {
  const [httpPort, setHTTPPort] = useState('8090');
  const [management, setManagement] = useState<ManagementConfig | null>(null);
  const [loading, setLoading] = useState(true);
  const [loaded, setLoaded] = useState(false);
  const [loadRevision, setLoadRevision] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const stateRef = useRef({ httpPort, management, busy, loading, loaded });
  stateRef.current = { httpPort, management, busy, loading, loaded };

  const savePort = useCallback(async () => {
    const cur = stateRef.current;
    if (cur.loading || !cur.loaded) {
      setError('管理端口配置尚未成功加载，请重新加载后再保存');
      return;
    }
    if (cur.busy) return;
    setBusy(true);
    setError('');
    setMessage('');
    try {
      const parsed = Number(cur.httpPort);
      if (!cur.httpPort.trim() || !Number.isInteger(parsed) || parsed < 1 || parsed > 65535) {
        throw new Error('端口号必须是 1–65535 之间的整数');
      }
      const saved = await request<ManagementConfig>('/api/harbordesk/settings/management', {
        method: 'PUT',
        body: JSON.stringify({ httpPort: parsed }),
      });
      setManagement(saved);
      setMessage(
        saved.restartRequired
          ? `配置已保存，HTTP 管理端口 ${saved.httpPort} 将在重启工作台后生效。`
          : '已保存 HTTP 管理端口配置',
      );
      window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }, []);

  useEffect(() => {
    const c = new AbortController();
    setLoading(true);
    setLoaded(false);
    setError('');
    void request<ManagementConfig>('/api/harbordesk/settings/management', {
      signal: c.signal,
    })
      .then((m) => {
        if (c.signal.aborted) return;
        if (!Number.isInteger(m.httpPort) || m.httpPort < 1 || m.httpPort > 65535) {
          throw new Error('读取 HTTP 管理端口配置失败');
        }
        setHTTPPort(String(m.httpPort));
        setManagement(m);
        setLoaded(true);
      })
      .catch((e) => {
        if (!c.signal.aborted) setError((e as Error).message);
      })
      .finally(() => {
        if (!c.signal.aborted) setLoading(false);
      });
    return () => c.abort();
  }, [loadRevision]);

  const disabled = busy || loading || !loaded;

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void savePort();
      }}
    >
      <section className="rounded-[14px] hd-card overflow-hidden flex flex-col">
        <div className="px-5 py-3.5 border-b border-[var(--border)]">
          <h2 className="text-sm font-semibold m-0">管理端口</h2>
        </div>

        <div className="p-5 space-y-3 text-xs">
          <label className="flex flex-col gap-1.5 max-w-xs">
            <span className="text-[12px] font-medium text-[var(--fg)]">
              HTTP 管理端口
            </span>
            <input
              aria-label="HTTP 管理端口"
              required
              disabled={disabled}
              type="number"
              min={1}
              max={65535}
              className={`${fieldClass} h-9 font-mono-num`}
              value={httpPort}
              onChange={(e) => setHTTPPort(e.target.value)}
            />
          </label>
          {management?.restartRequired && (
            <p className="m-0 rounded-lg bg-[var(--warning-soft)] px-3 py-2 text-[11px] text-[var(--warning)]">
              当前监听 {management.runningPort}，已保存 {management.httpPort} 待重启生效。
            </p>
          )}
          {loading && <p className="text-[var(--fg-3)] m-0">正在加载…</p>}
          {!loading && !loaded && (
            <button
              type="button"
              onClick={() => setLoadRevision((n) => n + 1)}
              className="text-[var(--accent)] cursor-pointer"
            >
              重新加载
            </button>
          )}
          {error && (
            <p role="alert" className="text-[var(--danger)] m-0">
              {error}
            </p>
          )}
          {message && (
            <p role="status" className="text-[var(--success)] m-0">
              {message}
            </p>
          )}
        </div>

        <div className="flex items-center justify-between gap-3 px-5 py-3 border-t border-[var(--border)] bg-[var(--surface-2)]/50">
          <span className="text-[11px] text-[var(--fg-3)]">
            {management?.restartRequired
              ? `已保存 ${management.httpPort}，重启工作台后生效`
              : '修改后需重启工作台生效'}
          </span>
          <button
            type="submit"
            disabled={disabled}
            className="inline-flex items-center gap-1 h-8 px-3 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors"
          >
            <Save className="w-3.5 h-3.5" />
            {busy ? '正在保存…' : '保存端口'}
          </button>
        </div>
      </section>
    </form>
  );
}
