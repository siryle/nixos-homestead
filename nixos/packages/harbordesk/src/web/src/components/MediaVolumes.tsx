import { useCallback, useEffect, useRef, useState } from 'react';
import { HardDrive, Usb, LogOut } from 'lucide-react';
import { request } from '../api';
import { fetchSMBStatus, saveSMBShare } from '../hostApi';
import { formatBytes } from '../lib/format';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';
import { useWindowVisible } from './desktop/WindowVisibilityContext';

interface Volume {
  id: string;
  instance: string;
  disk: string;
  device: string;
  model: string;
  uuid: string;
  label: string;
  fs: string;
  size: number;
  external: boolean;
  speed?: string;
  mountPoint: string;
  name: string;
  auto: boolean;
  writable: boolean;
  readOnly: boolean;
  mounted: boolean;
  canTrust: boolean;
  offline?: boolean;
  reason?: string;
  warning?: string;
}

const endpoint = '/api/host/disks/media';
const actions = { mount: '挂载已有分区', unmount: '卸载分区', eject: '安全弹出', forget: '移除挂载策略', share: '添加 SMB 共享' };
type Action = keyof typeof actions;

async function perform(v: Volume, action: Exclude<Action,'share'>, options = {}) {
  const next = await request<Volume[]>(endpoint, {
    method: 'POST',
    body: JSON.stringify({ action, id: v.id, instance: v.instance, ...options }),
  });
  window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
  window.dispatchEvent(new Event('harbordesk:media-refresh'));
  return next;
}

export function EjectMedia({ path, onToast }: { path: string; onToast: (msg:string) => void }) {
  const [pending, setPending] = useState<Volume>();
  async function select() {
    try {
      const list = await request<Volume[]>(endpoint);
      const v = Array.isArray(list)
        ? list.find(item => item.mountPoint === path && item.external && item.mounted)
        : undefined;
      if (!v) throw new Error('设备已离线，请刷新');
      setPending(v);
    } catch (err) { onToast((err as Error).message); }
  }
  return <>
    <button type="button" title="安全弹出整台设备" aria-label="安全弹出整台设备" onClick={() => void select()}
      className="p-1.5 rounded-lg hover:bg-[var(--hover)]"><LogOut size={14}/></button>
    {pending && <ActionDialog title="安全弹出" label="弹出" message={'将卸载 ' + pending.disk + ' 的所有已挂载分区。'}
      onClose={() => setPending(undefined)} onSubmit={async () => { await perform(pending, 'eject'); onToast('已安全卸载，可以拔出设备'); }}/>}
  </>;
}

export function MediaVolumes({ external, onToast }: { external: boolean; onToast: (msg:string) => void }) {
  const visible = useWindowVisible();
  const [volumes, setVolumes] = useState<Volume[]>();
  const [error, setError] = useState('');
  const [dialog, setDialog] = useState<{volume: Volume; action: Action}>();
  const [name, setName] = useState('');
  const [auto, setAuto] = useState(false);
  const [writable, setWritable] = useState(false);
  const [users, setUsers] = useState<string[]>([]);
  const [user, setUser] = useState('');
  const abortRef = useRef<AbortController | null>(null);
  const inFlightRef = useRef(false);
  const load = useCallback(async (force = false) => {
    if (inFlightRef.current && !force) return;
    if (force) abortRef.current?.abort();
    const ac = new AbortController();
    abortRef.current = ac;
    inFlightRef.current = true;
    try {
      const list = await request<Volume[]>(endpoint, { signal: ac.signal });
      if (!ac.signal.aborted) {
        setVolumes(Array.isArray(list) ? list : []);
        setError('');
      }
    } catch (e) {
      if (!ac.signal.aborted && (e as Error)?.name !== 'AbortError') {
        setError((e as Error).message);
      }
    } finally {
      if (abortRef.current === ac) {
        inFlightRef.current = false;
      }
    }
  }, []);
  useEffect(() => {
    if (!visible) return;
    void load(true);
    const onRefresh = () => { void load(true); };
    window.addEventListener('harbordesk:media-refresh', onRefresh);
    return () => {
      window.removeEventListener('harbordesk:media-refresh', onRefresh);
      abortRef.current?.abort();
      inFlightRef.current = false;
    };
  }, [load, visible]);
  useVisibilityPoll(() => { void load(false); }, 5000, visible);

  async function open(volume:Volume, action:Action) {
    setName(volume.name);
    setWritable(action === 'mount' && !!volume.writable && !volume.readOnly);
    setAuto(!!volume.auto && volume.canTrust);
    if (action === 'share') {
      try {
        const status = await fetchSMBStatus();
        if (status.config.shares.some(sh => sh.path === volume.mountPoint)) { onToast('此卷已共享，可在文件共享中管理'); return; }
        const valid = (status.users ?? []).filter(u => u.enabled).map(u => u.username);
        if (!valid.length) { onToast('请先在文件共享中启用 SMB 账号'); return; }
        setUsers(valid); setUser(valid[0]);
        setName('disk-' + volume.id.slice(0, 8));
      } catch (e) { onToast((e as Error).message); return; }
    }
    setDialog({volume,action});
  }

  async function submit() {
    if (!dialog) return;
    const {volume:v, action} = dialog;
    if (action === 'share') {
      const status = await fetchSMBStatus();
      if (status.config.shares.some(sh => sh.name.toLowerCase() === name.trim().toLowerCase())) throw new Error('共享名已存在，请换一个名称');
      await saveSMBShare({name:name.trim(), path:v.mountPoint, validUsers:[user], readOnly:!writable, browseable:true, createMask:'0660',directoryMask:'0770'});
      onToast('已添加 SMB 共享');
      return;
    }
    const next = await perform(v,action,action === 'mount' ? { name:name.trim(), auto, writable } : {});
    setVolumes(Array.isArray(next) ? next : []);
    onToast(action === 'eject' ? '已安全卸载，可以拔出设备' : actions[action] + '成功');
  }

  const groups = new Map<string,Volume[]>();
  for (const v of volumes ?? []) {
    if (v.external !== external) continue;
    const key = v.disk || 'offline';
    groups.set(key, [...(groups.get(key) ?? []),v]);
  }
  const Icon = external ? Usb : HardDrive;
  const current = dialog?.volume;
  return <section className="space-y-3">
    {!external && <h2 className="text-sm font-semibold">已有分区</h2>}
    {error && <p role="alert" className="text-xs text-[var(--danger)]">{error}</p>}
    {!error && !groups.size && <div className="hd-card rounded-[14px] py-8 text-center text-xs text-[var(--fg-3)]">
      {!volumes ? '正在检测设备…' : external ? '未检测到外接存储设备' : '暂无可导入的分区'}
    </div>}
    {Array.from(groups, ([key,parts]) => {
      const first = parts[0], active = parts.find(p => p.mounted && !p.reason);
      return <article key={key} className="hd-card rounded-[14px] overflow-hidden">
        <header className="flex items-center gap-3 px-4 py-3 border-b border-[var(--border)]">
          <Icon size={17} className="text-[var(--accent)]" />
          <div className="min-w-0 flex-1">
            <h3 className="text-sm font-semibold truncate">{first.offline ? '已记住的离线卷' : first.model || first.disk}</h3>
            {!first.offline && <div className="mt-1 text-[11px] text-[var(--fg-3)]">{first.disk} · {parts.length} 个分区{first.speed && ' · USB ' + first.speed + ' Mbps'}</div>}
          </div>
          {external && active && <button className={buttonClass} onClick={() => void open(active,'eject')}>安全弹出</button>}
        </header>
        <div className="divide-y divide-[var(--border)]">
          {parts.map(v => <div key={v.instance || v.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
            <div className="min-w-0 flex-1 space-y-1 text-xs">
              <div className="flex flex-wrap gap-2 items-center">
                <b className="break-all">{v.mounted || v.offline ? v.name : v.label || v.device}</b>
                <span className="text-[var(--fg-2)]">{v.fs.toUpperCase() || '未知格式'}{v.size > 0 && ' · ' + formatBytes(v.size)}</span>
                <span className={v.mounted ? 'text-[var(--success)]' : 'text-[var(--fg-3)]'}>{v.offline ? '离线' : v.mounted ? (v.writable ? '已挂载 · 读写' : '已挂载 · 只读') : '未挂载'}</span>
                {v.auto && <span className="text-[var(--accent)]">自动挂载</span>}
              </div>
              <div className="break-all text-[11px] text-[var(--fg-3)]">{[v.device, v.uuid && 'UUID ' + v.uuid, v.mounted && v.mountPoint].filter(Boolean).join(' · ')}</div>
              {(v.reason || v.warning) && <p className="text-[var(--warning)]">{v.reason || v.warning}</p>}
            </div>
            {v.offline ? <button className={buttonClass} onClick={() => void open(v,'forget')}>移除策略</button> :
              !v.reason && (v.mounted ? <>
                <button className={buttonClass} onClick={() => void open(v,'share')}>共享</button>
                <button className={buttonClass} onClick={() => void open(v,'unmount')}>卸载</button>
              </> : <button className={buttonClass} onClick={() => void open(v,'mount')}>挂载</button>)}
          </div>)}
        </div>
      </article>;
    })}
    {dialog && current && <ActionDialog title={actions[dialog.action]} label={actions[dialog.action]}
      onClose={() => setDialog(undefined)} onSubmit={submit}>
      <p className="break-all text-[var(--fg-2)]">{dialog.action === 'eject' ? '将同步并卸载 ' + current.disk + ' 的全部分区。' :
        dialog.action === 'forget' ? '将移除 ' + current.name + ' 的自动挂载设置，磁盘文件保留。' :
        current.device + ' · ' + current.fs.toUpperCase() + ' · ' + formatBytes(current.size)}</p>
      {(dialog.action === 'mount' || dialog.action === 'share') && <>
        <label className="flex flex-col gap-1.5"><span>{dialog.action === 'share' ? '共享名称' : '卷名称'}</span>
          <input className={fieldClass} value={name} maxLength={48} required onChange={e => setName(e.target.value)}/></label>
        {dialog.action === 'share' && <label className="flex flex-col gap-1.5"><span>SMB 用户</span>
          <select className={fieldClass} value={user} onChange={e=>setUser(e.target.value)}>{users.map(u=><option key={u}>{u}</option>)}</select></label>}
        <label className="flex flex-col gap-1.5"><span>访问模式</span>
          <select className={fieldClass} value={writable ? 'rw' : 'ro'} onChange={e=>setWritable(e.target.value==='rw')}>
            <option value="ro">只读</option>
            <option value="rw" disabled={current.readOnly || (dialog.action==='share' && !current.writable)}>读写</option>
          </select></label>
        {dialog.action === 'mount' && <>
          <label className="flex items-center gap-2"><input type="checkbox" checked={auto} disabled={!current.canTrust} onChange={e=>setAuto(e.target.checked)}/>
            {current.canTrust ? '信任此卷，开机或重新接入时自动挂载' : '缺少稳定的设备标识，仅支持手动挂载'}</label>
          <p className="text-[var(--fg-3)] break-all">保留现有数据，挂载至 {current.mountPoint}</p>
        </>}
      </>}
    </ActionDialog>}
  </section>;
}
