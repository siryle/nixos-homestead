import { useEffect, useRef, useState } from 'react';
import { Power, RotateCcw } from 'lucide-react';
import { fetchSystemOverview, sendSystemPower, type HostSystemOverview } from '../hostApi';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import { buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';
import { RestartWorkbenchButton } from './RestartWorkbenchButton';

export function PowerMenuButton({ className = buttonClass }: { className?: string }) {
  const [open, setOpen] = useState(false);
  const [overview, setOverview] = useState<HostSystemOverview | null>(null);
  const [loadError, setLoadError] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [action, setAction] = useState<'reboot' | 'poweroff' | null>(null);
  const [confirmText, setConfirmText] = useState('');
  const revision = useRef(0);

  const busyRef = useRef(false);
  busyRef.current = busy;

  useEffect(() => {
    const onOpenPower = () => {
      if (busyRef.current) return;
      setOverview(null);
      setLoadError('');
      setError('');
      setAction(null);
      setConfirmText('');
      setOpen(true);
    };
    window.addEventListener('harbordesk:open-power-menu', onOpenPower);
    return () => window.removeEventListener('harbordesk:open-power-menu', onOpenPower);
  }, []);

  useEffect(() => {
    if (!open || busy) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    let controller: AbortController | null = null;
    async function load() {
      if (typeof document !== 'undefined' && document.hidden) {
        if (!stopped) timer = setTimeout(() => void load(), 2000);
        return;
      }
      const current = ++revision.current;
      controller?.abort();
      controller = new AbortController();
      try {
        const data = await fetchSystemOverview(controller.signal);
        if (!stopped && current === revision.current) { setOverview(data); setLoadError(''); }
      } catch (e) {
        if (!stopped && current === revision.current && (e as Error).name !== 'AbortError') {
          setLoadError((e as Error).message);
        }
      } finally {
        if (!stopped) timer = setTimeout(() => void load(), 2000);
      }
    }
    void load();
    return () => { stopped = true; clearTimeout(timer); controller?.abort(); };
  }, [open, busy]);

  useVisibilityPoll(
    () => {
      setOverview((prev) => {
        if (!prev?.power.pending) return prev;
        const remainingSec = Math.max(0, (prev.power.remainingSec ?? 0) - 1);
        return remainingSec === prev.power.remainingSec
          ? prev
          : { ...prev, power: { ...prev.power, remainingSec } };
      });
    },
    1000,
    open && Boolean(overview?.power?.pending),
  );

  const locked = busy || !overview || Boolean(loadError) || overview.job?.status === 'running' || overview.power?.pending;
  const disabled = locked || !overview?.helperConnected;
  async function submit(next: 'reboot' | 'poweroff' | 'cancel') {
    if (busy || (next !== 'cancel' && disabled)) return;
    ++revision.current;
    setBusy(true); setError('');
    try {
      const power = await sendSystemPower(next, next === 'cancel' ? undefined : confirmText);
      setOverview(prev => prev ? { ...prev, power } : prev);
      setAction(null); setConfirmText('');
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }

  return <>
    <button type="button" aria-label="电源" title="电源与重启" className={className} onClick={() => {
      setOverview(null); setLoadError(''); setError(''); setAction(null); setConfirmText(''); setOpen(true);
    }}><Power className="w-3.5 h-3.5" /></button>
    {open && <Modal title="电源与重启" onClose={() => { if (!busy) setOpen(false); }}>
      <div className="flex flex-col gap-4 text-xs">
        {!overview && !loadError && <p role="status" className="m-0 text-[var(--fg-3)]">正在读取系统状态…</p>}
        {loadError && <p role="alert" className="m-0 text-[var(--danger)]">{loadError}</p>}
        {overview?.job?.status === 'running' && <p role="status" className="m-0 text-[var(--warning)]">系统任务执行期间已锁定关机与重启</p>}
        {overview && !overview.helperConnected && <p className="m-0 text-[var(--warning)]">主机辅助服务未连接，暂时无法重启或关闭服务器。</p>}
        {overview?.power?.pending && <div role="status" className="flex flex-wrap items-center justify-between gap-3 rounded-lg bg-[var(--warning-soft)] p-3">
          <span>{overview.power.action === 'poweroff' || overview.power.action === 'reboot'
            ? `服务器将在 ${overview.power.remainingSec ?? 0} 秒后${overview.power.action === 'poweroff' ? '关机' : '重启'}`
            : '检测到电源计划，操作类型和执行时间未知'}</span>
          <button type="button" disabled={busy} className={buttonClass} onClick={() => void submit('cancel')}>取消操作</button>
        </div>}
        <div className="divide-y divide-[var(--border)]">
          <div className="flex flex-wrap items-center justify-between gap-3 py-3">
            <div><div className="font-medium">重启工作台</div><p className="m-0 mt-1 text-[var(--fg-3)]">重新加载 HarborDesk，应用容器继续运行。</p></div>
            <RestartWorkbenchButton disabled={Boolean(locked)} />
          </div>
          {(['reboot', 'poweroff'] as const).map(next => <div key={next} className="flex flex-wrap items-center justify-between gap-3 py-3">
            <div><div className="font-medium">{next === 'reboot' ? '重启服务器' : '关闭服务器'}</div><p className="m-0 mt-1 text-[var(--fg-3)]">{next === 'reboot' ? '重启整台主机。' : '安全关闭整台主机。'}</p></div>
            <button type="button" disabled={Boolean(disabled)} className={`inline-flex items-center gap-1.5 ${buttonClass} ${next === 'poweroff' ? 'text-[var(--danger)] border-[var(--danger)]/40' : ''}`} onClick={() => { setAction(next); setConfirmText(''); setError(''); }}>
              {next === 'poweroff' ? <Power className="w-3.5 h-3.5" /> : <RotateCcw className="w-3.5 h-3.5" />}{next === 'reboot' ? '重启服务器' : '关闭服务器'}
            </button>
          </div>)}
        </div>
        {error && !action && <p role="alert" className="m-0 text-[var(--danger)]">{error}</p>}
      </div>
    </Modal>}
    {open && action && <Modal title={action === 'reboot' ? '确认重启服务器' : '确认关闭服务器'} onClose={() => { if (!busy) setAction(null); }} footer={<>
      <button type="button" disabled={busy} className={buttonClass} onClick={() => setAction(null)}>取消</button>
      <button type="button" disabled={Boolean(disabled) || confirmText !== (action === 'reboot' ? 'REBOOT' : 'POWEROFF')} className="rounded-[10px] px-4 py-2 bg-[var(--danger-btn)] hover:bg-[var(--danger-btn-hover)] text-white text-xs font-semibold disabled:opacity-40 cursor-pointer transition-colors" onClick={() => void submit(action)}>{busy ? '正在提交…' : action === 'reboot' ? '确认重启' : '确认关机'}</button>
    </>}>
      <div className="flex flex-col gap-4 text-xs">
        <p className="m-0">确认后将在 5 秒倒计时结束时{action === 'reboot' ? '重启' : '关闭'}服务器，期间可取消。</p>
        <label className="flex flex-col gap-2"><span>请输入 {action === 'reboot' ? 'REBOOT' : 'POWEROFF'} 确认</span><input className={`${fieldClass} font-mono`} placeholder={action === 'reboot' ? 'REBOOT' : 'POWEROFF'} value={confirmText} onChange={e => setConfirmText(e.target.value)} /></label>
        {(error || loadError) && <p role="alert" className="m-0 text-[var(--danger)]">{error || loadError}</p>}
      </div>
    </Modal>}
  </>;
}
