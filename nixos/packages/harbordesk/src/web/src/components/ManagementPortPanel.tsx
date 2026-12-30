import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Save } from 'lucide-react';
import { request } from '../api';
import type { ManagementConfig } from '../lib/workbench';
import { buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';
import { RestartWorkbenchButton } from './RestartWorkbenchButton';

export function ManagementPortPanel({
  standalone = false,
}: {
  standalone?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const formId = useId();
  const [httpPort, setHTTPPort] = useState('80');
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
      setOpen(false);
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
    <>
      <section
        aria-label="工作台访问"
        className={
          standalone
            ? 'rounded-[14px] hd-card px-5 py-3.5 flex flex-col gap-2.5'
            : 'px-5 py-4 border-b border-[var(--border)] flex flex-col gap-2.5'
        }
      >
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs">
            <span className="font-medium">工作台访问</span>
            <span className="text-[var(--fg-3)]">管理地址</span>
            <span className="font-mono-num break-all">{window.location.origin}</span>
          </div>
          <button type="button" disabled={disabled} className={`shrink-0 ${buttonClass}`} onClick={() => {
            setHTTPPort(String(management!.httpPort));
            setError('');
            setMessage('');
            setOpen(true);
          }}>修改端口</button>
        </div>
        {loading && <p role="status" className="m-0 text-xs text-[var(--fg-3)]">正在加载端口配置…</p>}
        {!loading && !loaded && <div className="flex flex-wrap items-center gap-2 text-xs">
          <p role="alert" className="m-0 text-[var(--danger)]">{error}</p>
          <button type="button" onClick={() => setLoadRevision(n => n + 1)} className="text-[var(--accent)] cursor-pointer">重新加载</button>
        </div>}
        {management?.restartRequired ? <div className="flex flex-wrap items-center justify-between gap-2">
          <p role="status" className="m-0 text-xs text-[var(--warning)]">当前监听 {management.runningPort}，已保存 {management.httpPort}，重启工作台后生效</p>
          <RestartWorkbenchButton />
        </div> : message && <p role="status" className="m-0 text-xs text-[var(--success)]">{message}</p>}
      </section>
      {open && <Modal title="修改管理端口" onClose={() => { if (!busy) setOpen(false); }} footer={<>
        <button type="button" disabled={busy} className={buttonClass} onClick={() => setOpen(false)}>取消</button>
        <button type="submit" form={formId} disabled={disabled} className="inline-flex items-center gap-1 h-8 px-3 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors">
          <Save className="w-3.5 h-3.5" />{busy ? '正在保存…' : '保存端口'}
        </button>
      </>}>
        <form id={formId} className="flex flex-col gap-4 text-xs" onSubmit={e => { e.preventDefault(); void savePort(); }}>
          <label className="flex flex-col gap-2">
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
          <p className="m-0 text-[var(--fg-3)]">修改后需重启工作台生效</p>
          {error && (
            <p role="alert" className="text-[var(--danger)] m-0">
              {error}
            </p>
          )}
        </form>
      </Modal>}
    </>
  );
}
