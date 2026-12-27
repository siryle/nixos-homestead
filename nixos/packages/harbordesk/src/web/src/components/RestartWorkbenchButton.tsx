import { useEffect, useState } from 'react';
import { RotateCw } from 'lucide-react';
import { request } from '../api';
import { workbenchRestartURL, type ManagementConfig } from '../lib/workbench';
import { buttonClass } from './ManagementUI';
import { Modal } from './Modal';

export function RestartWorkbenchButton({ disabled = false }: { disabled?: boolean }) {
  const [open, setOpen] = useState(false);
  const [config, setConfig] = useState<ManagementConfig | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [restarting, setRestarting] = useState<ManagementConfig | null>(null);
  const [timedOut, setTimedOut] = useState(false);

  useEffect(() => {
    if (!open || restarting) return;
    const controller = new AbortController();
    setConfig(null);
    setError('');
    void request<ManagementConfig>('/api/harbordesk/settings/management', { signal: controller.signal })
      .then(d => { if (!controller.signal.aborted) setConfig(d); })
      .catch(e => { if (!controller.signal.aborted) setError(e.message); });
    return () => controller.abort();
  }, [open, restarting]);

  useEffect(() => {
    if (!restarting) return;
    const controller = new AbortController();
    const target = workbenchRestartURL(restarting, window.location.href);
    const crossOrigin = new URL(target).origin !== window.location.origin;
    let timer: number | undefined;
    const deadline = window.setTimeout(() => { setTimedOut(true); controller.abort(); }, 60000);
    async function poll() {
      try {
        const endpoint = new URL(crossOrigin ? '/healthz' : '/api/harbordesk/settings/management', target);
        const response = await fetch(endpoint, {
          cache: 'no-store', credentials: crossOrigin ? 'omit' : 'same-origin',
          mode: crossOrigin ? 'no-cors' : 'same-origin', signal: controller.signal,
        });
        const current = !crossOrigin && response.ok ? await response.json() : null;
        const ready = crossOrigin || (typeof current?.instanceId === 'string' && current.instanceId !== restarting!.instanceId);
        if (!controller.signal.aborted && ready) {
          window.clearTimeout(deadline);
          window.location.assign(target);
          return;
        }
      } catch { /* The listener is briefly unavailable during restart. */ }
      if (!controller.signal.aborted) timer = window.setTimeout(() => void poll(), 1000);
    }
    timer = window.setTimeout(() => void poll(), 1000);
    return () => { controller.abort(); window.clearTimeout(timer); window.clearTimeout(deadline); };
  }, [restarting]);

  async function restart() {
    setBusy(true);
    setError('');
    try {
      const result = await request<ManagementConfig>('/api/harbordesk/restart', {
        method: 'POST', body: JSON.stringify({ confirm: 'RESTART' }),
      });
      setTimedOut(false);
      setRestarting(result);
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }

  const target = restarting ? workbenchRestartURL(restarting, window.location.href) : '';
  return <>
    <button type="button" disabled={disabled} className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`} onClick={() => {setTimedOut(false);setOpen(true);}}>
      <RotateCw className="w-3.5 h-3.5" /> 重启工作台
    </button>
    {open && <Modal title={restarting ? '正在重启工作台' : '重启工作台'} onClose={() => { if (!busy && !restarting) setOpen(false); }} footer={restarting ? <a href={target} className={buttonClass}>重新连接</a> : <>
      <button type="button" className={buttonClass} disabled={busy} onClick={() => setOpen(false)}>取消</button>
      <button type="button" className="rounded-[10px] px-4 py-2 hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer" disabled={!config || busy} onClick={() => void restart()}>{busy ? '正在提交…' : '确认重启'}</button>
    </>}>
      <div className="space-y-3 text-xs">
        {restarting ? <>
          <p role="status">{timedOut ? '尚未重新连接，请稍后点击“重新连接”，或检查工作台服务状态。' : '正在重新加载工作台，恢复后会自动重新连接…'}</p>
          <a className="text-[var(--accent)] break-all" href={target}>{target}</a>
          <p className="text-[var(--fg-2)]">经由反代、SSH 隧道或 Docker 端口映射访问时，需同步调整对应的转发设置。</p>
        </> : <>
          <p className="text-[var(--fg-2)]">重启会暂时断开工作台连接，进行中的管理任务可能中断。Docker 中的应用容器会继续运行。</p>
          {!config && !error && <p role="status">正在读取已保存的端口设置…</p>}
          {config && <p>HTTP 管理端口：<strong className="font-mono-num">{config.httpPort}</strong>{config.restartRequired && <span className="text-[var(--warning)]">（当前 {config.runningPort}，重启后切换）</span>}</p>}
          <p className="text-[var(--fg-2)]">本次重启仅应用已保存的配置。</p>
        </>}
        {error && <p role="alert" className="text-[var(--danger)]">{error}</p>}
      </div>
    </Modal>}
  </>;
}
