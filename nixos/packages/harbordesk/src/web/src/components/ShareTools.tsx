import { useEffect, useState } from 'react';
import type { DemoTrashItem, DemoShare } from '../types';
import { request } from '../api';
import { ActionDialog, buttonClass } from './ManagementUI';
import { Modal } from './Modal';
import { copyText } from '../lib/clipboard';

type Action = (type: string, payload?: Record<string, unknown>) => Promise<void>;
type SMB = { id: string; root: string; path: string; size: number; deleted: string; days?: number };
const post = (body: unknown) => ({ method: 'POST', body: JSON.stringify(body) });
const row =
  'flex flex-wrap gap-3 items-center border-b last:border-0 border-[var(--border)] p-3 text-xs';
const sub = 'text-xs text-[var(--fg-2)] break-all mt-1';
export function RecyclePanel({ trash, onAction }: { trash: DemoTrashItem[]; onAction: Action }) {
  const [smb, setSMB] = useState<SMB[]>([]),
    [error, setError] = useState(''),
    [revision, refresh] = useState(0);
  const [chosen, select] = useState<string[]>([]),
    [dir, setDir] = useState('');
  const [busy, setBusy] = useState(true);
  useEffect(() => {
    const c = new AbortController();
    setBusy(true);
    setError('');
    request<SMB[]>('/api/host/nas/recycle', { signal: c.signal })
      .then(setSMB)
      .catch((e) => {
        if (!c.signal.aborted) {
          setSMB([]);
          setError(e.message);
        }
      })
      .finally(() => {
        if (!c.signal.aborted) setBusy(false);
      });
    return () => c.abort();
  }, [revision]);
  type Entry = { key: string; path: string; size: number; time: string; smb?: SMB };
  const rows: Entry[] = [
    ...trash.map((t) => ({
      key: t.id,
      path: t.mount + ' / ' + (t.originalPath || t.name),
      size: t.bytes || 0,
      time: t.deleted,
    })),
    ...smb.map((t) => ({
      key: t.id + ':' + t.root + '/' + t.path,
      path: t.root + '/' + t.path,
      size: t.size,
      time: new Date(t.deleted).toLocaleString(),
      smb: t,
    })),
  ];
  const [dialog, show] = useState<{ items: Entry[]; action: 'restore' | 'purge' }>();
  const selected = rows.filter((t) => chosen.includes(t.key));
  return (
    <div className="flex flex-col flex-1 min-w-0 min-h-0">
      <header className="hd-topbar hd-page-header">
        <h1 className="hd-page-title">回收站</h1>
        <button className={buttonClass} onClick={() => refresh((v) => v + 1)}>
          刷新 SMB
        </button>
      </header>
      <section className="p-5 overflow-auto space-y-3">
        <div className={row}>
          <input
            type="checkbox"
            aria-label="全选"
            checked={!!rows.length && selected.length === rows.length}
            onChange={(e) => select(e.target.checked ? rows.map((t) => t.key) : [])}
          />
          <span className="mr-auto">
            {rows.length} 项 · 已记录 {(rows.reduce((n, t) => n + t.size, 0) / 1048576).toFixed(2)}{' '}
            MiB
          </span>
          <button
            className={buttonClass}
            disabled={!selected.length}
            onClick={() => show({ action: 'purge', items: selected })}
          >
            删除选中
          </button>
          <button
            className={buttonClass}
            disabled={busy || !!error || !rows.length}
            onClick={() => show({ action: 'purge', items: rows })}
          >
            清空回收站
          </button>
        </div>
        {busy && <p className={sub}>正在读取 SMB 回收站…</p>}
        {error && (
          <p role="alert" className={sub}>
            SMB · {error}
          </p>
        )}
        <div className="hd-card">
          {rows.map((t) => (
            <div key={t.key} className={row}>
              <input
                type="checkbox"
                aria-label={t.path}
                checked={chosen.includes(t.key)}
                onChange={(e) =>
                  select(e.target.checked ? [...chosen, t.key] : chosen.filter((k) => k !== t.key))
                }
              />
              <div className="flex-1 min-w-40 break-all">
                {t.path}
                <div className={sub}>
                  {t.smb ? 'SMB · 估计删除时间' : '文件空间'} · {t.time} ·{' '}
                  {(t.size / 1048576).toFixed(2)} MiB ·{' '}
                  {t.smb?.days != null ? '约 ' + t.smb.days + ' 天后清理' : '手动清理'}
                </div>
              </div>
              <button
                className={buttonClass}
                onClick={() => {
                  setDir('');
                  show({ items: [t], action: 'restore' });
                }}
              >
                还原
              </button>
              <button className={buttonClass} onClick={() => show({ items: [t], action: 'purge' })}>
                彻底删除
              </button>
            </div>
          ))}
          {!rows.length && !busy && !error && <p className="p-6 text-center text-sm">回收站为空</p>}
        </div>
      </section>
      {dialog && (
        <ActionDialog
          title={
            dialog.action === 'restore' ? '还原文件' : '永久删除 ' + dialog.items.length + ' 项'
          }
          danger={dialog.action === 'purge'}
          message={dialog.action === 'purge' ? '删除后无法恢复。' : dialog.items[0].path}
          onClose={() => show(undefined)}
          onSubmit={async () => {
            let completed = 0;
            try {
              while (completed < dialog.items.length) {
                const t = dialog.items[completed];
                if (t.smb && dialog.action === 'purge') {
                  const items = dialog.items
                    .slice(completed, completed + 100)
                    .map((it) => it.smb)
                    .filter(Boolean);
                  const reply = await request<{ completed: number; failure?: string }>(
                    '/api/host/nas/recycle',
                    post({ action: 'purge', items }),
                  );
                  completed += reply.completed;
                  if (reply.failure || !reply.completed)
                    throw Error(reply.failure || '批量清理失败');
                  continue;
                }
                if (t.smb)
                  await request(
                    '/api/host/nas/recycle',
                    post({ item: t.smb, action: dialog.action, dir }),
                  );
                else await onAction('trash.' + dialog.action, { id: t.key, dir });
                completed++;
              }
            } catch (e) {
              show({ ...dialog, items: dialog.items.slice(completed) });
              throw e;
            } finally {
              select([]);
              refresh((v) => v + 1);
            }
          }}
        >
          {dialog.action === 'restore' && (
            <label className="grid gap-2">
              目标目录（相对原共享或挂载卷）
              <input
                className={buttonClass}
                placeholder="留空恢复至原位置"
                value={dir}
                onChange={(e) => setDir(e.target.value)}
              />
            </label>
          )}
        </ActionDialog>
      )}
    </div>
  );
}

export function ShareTools({
  shares,
  onAction,
  onToast,
}: {
  shares: DemoShare[];
  onAction: Action;
  onToast: (msg: string) => void;
}) {
  const [chosen, select] = useState<string[]>([]),
    [deleting, remove] = useState<string[]>([]);
  const [detail, show] = useState<{
    title: string;
    qr?: string;
    events?: { at: string; ip: string; action: string }[];
  }>();
  const warn = (e: Error) => onToast(e.message);
  return (
    <>
      <div className={row}>
        <button disabled={!chosen.length} className={buttonClass} onClick={() => remove(chosen)}>
          取消选中分享
        </button>
      </div>
      {shares.map((s) => {
        const left = s.expiresAt
          ? Math.ceil((Date.parse(s.expiresAt) - Date.now()) / 86400000)
          : Infinity;
        return (
          <div className={row} key={s.id}>
            <input
              aria-label={s.name}
              type="checkbox"
              checked={chosen.includes(s.id)}
              onChange={(e) =>
                select(e.target.checked ? [...chosen, s.id] : chosen.filter((id) => id !== s.id))
              }
            />
            <div className="flex-1 min-w-48 break-all">
              <b>{s.name}</b> · {s.paused ? '已暂停' : s.mode}{' '}
              {left <= 3 && (
                <span className="text-[var(--danger)]">{left <= 0 ? '已过期' : '即将到期'}</span>
              )}
              <div className={sub}>{s.url}</div>
              <div className={sub}>
                {s.code} · {s.expiry} · 访问 {s.views} · 下载 {s.downloads}
                {s.maxDownloads ? ' / ' + s.maxDownloads : ''}
              </div>
            </div>
            <div className="flex flex-wrap gap-1">
              <button
                className={buttonClass}
                onClick={() =>
                  void copyText(s.url)
                    .then(() => onToast('已复制分享链接'))
                    .catch(warn)
                }
              >
                复制
              </button>
              <button
                className={buttonClass}
                onClick={() =>
                  void request<string>(
                    '/api/host/nas/qr',
                    post({ url: new URL(s.url, location.href).href }),
                  )
                    .then((qr) => show({ title: s.name, qr }))
                    .catch(warn)
                }
              >
                二维码
              </button>
              <button
                className={buttonClass}
                onClick={() =>
                  void request<NonNullable<typeof detail>['events']>(
                    '/api/shares/' + s.id + '/events',
                  )
                    .then((events) => show({ title: '访问记录', events }))
                    .catch(warn)
                }
              >
                记录
              </button>
              <button
                className={buttonClass}
                onClick={() =>
                  void onAction('share.pause', { id: s.id, paused: !s.paused }).catch(warn)
                }
              >
                {s.paused ? '恢复' : '暂停'}
              </button>
              <button className={buttonClass} onClick={() => remove([s.id])}>
                取消分享
              </button>
            </div>
          </div>
        );
      })}
      {!shares.length && <p className="p-6 text-center text-sm">暂无外链分享</p>}
      {deleting.length > 0 && (
        <ActionDialog
          danger
          title={'取消 ' + deleting.length + ' 个分享'}
          message="原链接将失效，源文件将保留。"
          onClose={() => remove([])}
          onSubmit={async () => {
            for (const id of deleting) {
              await onAction('share.delete', { id });
              remove((v) => v.filter((k) => k !== id));
            }
            select([]);
          }}
        />
      )}
      {detail && (
        <Modal title={detail.title} onClose={() => show(undefined)}>
          {detail.qr ? (
            <img
              className="mx-auto max-w-full"
              alt="分享二维码"
              src={'data:image/png;base64,' + detail.qr}
            />
          ) : (
            <div className="max-h-96 overflow-auto">
              {detail.events?.length
                ? detail.events.map((e, i) => (
                    <div key={i} className={row}>
                      {e.at} · {e.ip} · {e.action}
                    </div>
                  ))
                : '暂无记录'}
            </div>
          )}
        </Modal>
      )}
    </>
  );
}
