import { useEffect, useId, useState } from 'react';
import { Link, Save } from 'lucide-react';
import { request } from '../api';
import { buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';

interface SharingSettings {
  baseUrl: string;
  domains?: string[];
  dropUrl?:string;
}

function ShareAddressDialog({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
  const formId = useId();
  const [baseUrl, setBaseUrl] = useState('');
  const [drop,setDrop]=useState('');
  const [domains,setDomains] = useState('');
  const [loading, setLoading] = useState(true);
  const [loaded, setLoaded] = useState(false);
  const [revision, setRevision] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setLoaded(false);
    setError('');
    void request<SharingSettings>('/api/harbordesk/settings/sharing', { signal: controller.signal })
      .then(settings => {
        if (controller.signal.aborted) return;
        if (typeof settings.baseUrl !== 'string') throw new Error('读取分享地址配置失败');
        setBaseUrl(settings.baseUrl);setDrop(settings.dropUrl||'');
        setDomains((settings.domains||[]).join('\n'));
        setLoaded(true);
      })
      .catch(e => { if (!controller.signal.aborted) setError((e as Error).message); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [revision]);

  async function save() {
    if (loading || !loaded || busy) return;
    setBusy(true);
    setError('');
    try {
      await request<SharingSettings>('/api/harbordesk/settings/sharing', {
        method: 'PUT', body: JSON.stringify({ baseUrl: baseUrl.trim(),dropUrl:drop.trim()||undefined,domains:domains.trim()?domains.split('\n').map(s=>s.trim()).filter(Boolean):undefined }),
      });
      window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
      onSaved();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return <Modal title="分享地址设置" onClose={() => { if (!busy) onClose(); }} footer={<>
    <button type="button" disabled={busy} className={buttonClass} onClick={onClose}>取消</button>
    <button type="submit" form={formId} disabled={loading || !loaded || busy} className={`${buttonClass} inline-flex items-center gap-1.5`}>
      <Save className="w-3.5 h-3.5" />{busy ? '正在保存…' : '保存地址'}
    </button>
  </>}>
    <form id={formId} onSubmit={e => { e.preventDefault(); void save(); }} className="flex flex-col gap-4 text-xs">
      <label className="flex flex-col gap-2">
        <span className="text-[12px] font-medium">外网分享地址</span>
        <input aria-label="外网分享地址" type="url" placeholder="https://share.example.com:8443"
          value={baseUrl} disabled={loading || !loaded || busy} onChange={e => setBaseUrl(e.target.value)}
          className={`${fieldClass} h-9 font-mono-num`} />
        <span className="text-[var(--fg-3)]">填写协议、域名及端口，不含路径；留空使用当前访问地址。</span>
      </label>
      <label className="grid gap-2">独立投递地址<input className={fieldClass} type="url" placeholder="留空沿用分享地址" value={drop} onChange={e=>setDrop(e.target.value)}/></label>
      <label className="grid gap-2">备用分享地址（每行一个）<textarea className={fieldClass} value={domains} onChange={e=>setDomains(e.target.value)}/></label>
      {loading ? <p role="status" className="m-0 text-[var(--fg-3)]">正在加载分享地址…</p> : loaded && <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)] p-3 flex flex-col gap-2">
        <span className="text-[var(--fg-3)]">链接预览</span>
        <span className="font-mono-num break-all">{baseUrl.trim().replace(/\/+$/, '') || window.location.origin}/s/…</span>
      </div>}
      <p className="m-0 text-[var(--fg-3)]">保存后，新建及已有分享的显示和复制地址同步更新，无需重启。</p>
      {error && <p role="alert" className="m-0 text-[var(--danger)]">{error}</p>}
      {!loading && !loaded && <button type="button" className={buttonClass} onClick={() => setRevision(n => n + 1)}>重新加载</button>}
    </form>
  </Modal>;
}

export function ShareAddressButton({ onToast }: { onToast: (message: string) => void }) {
  const [open, setOpen] = useState(false);
  return <>
    <button type="button" className={`${buttonClass} inline-flex items-center gap-1.5`} onClick={() => setOpen(true)}>
      <Link className="w-3.5 h-3.5" />分享地址设置
    </button>
    {open && <ShareAddressDialog onClose={() => setOpen(false)} onSaved={() => {
      setOpen(false);
      onToast('分享地址已保存');
    }} />}
  </>;
}
