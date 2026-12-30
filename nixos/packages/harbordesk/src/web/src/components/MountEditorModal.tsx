import { useEffect, useRef, useState } from 'react';
import { request } from '../api';
import type { DemoMount } from '../types';
import { Modal } from './Modal';

export function MountEditorModal({
  mount,
  onSave,
  onClose,
}: {
  mount: DemoMount;
  onSave: (payload: Record<string, unknown>) => Promise<void>;
  onClose: () => void;
}) {
  const [draft, setDraft] = useState(mount);
  const [cookie, setCookie] = useState('');
  const [rootCid, setRootCid] = useState(mount.config115?.rootCid ?? '0');
  const [redirect, setRedirect] = useState(
    mount.config115?.redirect302 ?? true,
  );
  const [smb, setSmb] = useState(
    mount.configSmb ?? {
      host: '',
      port: 445,
      share: '',
      username: '',
      password: '',
      domain: '',
      basePath: '',
    },
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [qr, setQr] = useState<{
    sessionId: string;
    qrImageBase64: string;
  } | null>(null);
  const [dirs, setDirs] = useState<{ id: string; name: string }[]>([]);
  const [clientType, setClientType] = useState('alipaymini');
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  useEffect(() => {
    if (!qr) return;
    let stopped = false;
    const controller = new AbortController();
    let timer: number | undefined;
    async function poll() {
      try {
        const status = await request<{ status: string; cookie?: string }>(
          `/api/admin/115/qr/${qr!.sessionId}/status`,
          { signal: controller.signal },
        );
        if (stopped) return;
        const labels: Record<string, string> = {
          waiting: '等待扫码',
          scanned: '已扫码，请在手机上确认',
          authorized: '登录成功',
          expired: '二维码已过期，请重新生成',
          canceled: '已取消登录',
        };
        setMessage(labels[status.status] || status.status);
        if (status.status === 'authorized') {
          setCookie(status.cookie ?? '');
          setQr(null);
          return;
        }
        if (['expired', 'canceled'].includes(status.status)) {
          setQr(null);
          return;
        }
        timer = window.setTimeout(poll, 2000);
      } catch (e) {
        if (!stopped) {
          setError((e as Error).message);
          setQr(null);
        }
      }
    }
    void poll();
    return () => {
      stopped = true;
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [qr]);
  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError('');
    setMessage('');
    try {
      await fn();
    } catch (e) {
      if (alive.current) setError((e as Error).message);
    } finally {
      if (alive.current) setBusy(false);
    }
  }
  const input =
    'w-full rounded-lg px-3 py-2 border border-[var(--border)] bg-[var(--surface)] text-xs';
  const config115 = { cookie, rootCid, redirect302: redirect };
  return (
    <Modal
      title={mount.id ? '编辑挂载卷' : '添加挂载卷'}
      onClose={() => !busy && onClose()}
      footer={
        <button
          type="button"
          disabled={busy}
          className="rounded-lg px-4 py-2 text-xs bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white disabled:opacity-40"
          onClick={() =>
            void run(async () => {
              if (!draft.name.trim()) throw new Error('请输入显示名称');
              if (!mount.id && draft.type === 'pan115' && !cookie.trim())
                throw new Error('请扫码登录或填写 Cookie');
              await onSave({
                ...draft,
                path: draft.type === 'pan115' ? rootCid : draft.path,
                config115: draft.type === 'pan115' ? config115 : undefined,
                configSmb: draft.type === 'smb' ? smb : undefined,
              });
              onClose();
            })
          }
        >
          {busy ? '正在处理…' : '保存挂载'}
        </button>
      }
    >
      <div className="space-y-3 text-xs">
        <label className="flex flex-col gap-1.5">
          显示名称
          <input
            className={input}
            value={draft.name}
            onChange={(e) => setDraft({ ...draft, name: e.target.value })}
          />
        </label>
        <label className="flex flex-col gap-1.5">
          存储后端
          <select
            disabled={!!mount.id}
            className={input}
            value={draft.type}
            onChange={(e) =>
              setDraft({
                ...draft,
                type: e.target.value as DemoMount['type'],
                access: 'rw',
              })
            }
          >
            <option value="local">本地目录</option>
            <option value="pan115">115 网盘</option>
            <option value="smb">SMB 共享</option>
          </select>
        </label>
        {draft.type === 'local' && (
          <label className="flex flex-col gap-1.5">
            容器内目录路径
            <input
              className={input}
              value={draft.path}
              onChange={(e) => setDraft({ ...draft, path: e.target.value })}
              placeholder="/mnt/media"
            />
          </label>
        )}
        {draft.type === 'pan115' && (
          <>
            <div className="flex gap-2">
              <select
                aria-label="扫码客户端"
                className={input}
                value={clientType}
                onChange={(e) => setClientType(e.target.value)}
              >
                {[
                  'alipaymini',
                  'wechatmini',
                  '115android',
                  '115ios',
                  'web',
                  '115ipad',
                  'tv',
                ].map((v) => (
                  <option key={v}>{v}</option>
                ))}
              </select>
              <button
                type="button"
                disabled={busy}
                className="shrink-0"
                onClick={() => {
                  setQr(null);
                  void run(async () => {
                    const data = await request<{
                      sessionId: string;
                      qrImageBase64: string;
                    }>('/api/admin/115/qr/start', {
                      method: 'POST',
                      body: JSON.stringify({ clientType }),
                    });
                    if (alive.current) setQr(data);
                  });
                }}
              >
                扫码登录
              </button>
            </div>
            {qr && (
              <img
                alt="115 登录二维码"
                src={
                  qr.qrImageBase64.startsWith('data:')
                    ? qr.qrImageBase64
                    : `data:image/png;base64,${qr.qrImageBase64}`
                }
                className="w-48 h-48 mx-auto"
              />
            )}
            <label className="flex flex-col gap-1.5">
              Cookie（编辑时留空保留）
              <textarea
                className={input}
                value={cookie}
                onChange={(e) => setCookie(e.target.value)}
                autoComplete="off"
              />
            </label>
            <button
              type="button"
              disabled={busy || !cookie}
              onClick={() =>
                void run(async () => {
                  await request('/api/admin/115/verify', {
                    method: 'POST',
                    body: JSON.stringify({ cookie }),
                  });
                  setMessage('Cookie 验证成功');
                })
              }
            >
              验证 Cookie
            </button>
            <label className="flex flex-col gap-1.5">
              根目录 CID
              <input
                className={input}
                value={rootCid}
                onChange={(e) => setRootCid(e.target.value)}
              />
            </label>
            <button
              type="button"
              disabled={busy || !cookie}
              onClick={() =>
                void run(async () => {
                  const data = await request<{
                    dirs: { id: string; name: string }[];
                  }>('/api/admin/115/dirs', {
                    method: 'POST',
                    body: JSON.stringify({ cookie, cid: rootCid }),
                  });
                  setDirs(data.dirs ?? []);
                })
              }
            >
              浏览此 CID 的子目录
            </button>
            <div className="flex flex-wrap gap-2">
              {dirs.map((d) => (
                <button
                  type="button"
                  key={d.id}
                  className="border border-[var(--border)] rounded-lg p-2"
                  onClick={() => {
                    setRootCid(d.id);
                    setDirs([]);
                  }}
                >
                  {d.name}
                </button>
              ))}
            </div>
            <label className="inline-flex items-center gap-2 text-[var(--fg-2)] hover:text-[var(--fg)] cursor-pointer select-none">
              <input
                type="checkbox"
                checked={redirect}
                onChange={(e) => setRedirect(e.target.checked)}
              />
              优先使用 302 直链
            </label>
          </>
        )}
        {draft.type === 'smb' && (
          <>
            <div className="grid sm:grid-cols-2 gap-3">
              {(
                [
                  'host',
                  'port',
                  'share',
                  'username',
                  'password',
                  'domain',
                  'basePath',
                ] as const
              ).map((key, i) => (
                <label key={key} className="flex flex-col gap-1.5">
                  {
                    [
                      '服务器地址',
                      '端口',
                      '共享名称',
                      '用户名',
                      '密码（留空保留）',
                      '域',
                      '共享子目录',
                    ][i]
                  }
                  <input
                    className={input}
                    type={
                      key === 'password'
                        ? 'password'
                        : key === 'port'
                          ? 'number'
                          : 'text'
                    }
                    autoComplete="off"
                    value={smb[key] ?? ''}
                    onChange={(e) =>
                      setSmb({
                        ...smb,
                        [key]:
                          key === 'port'
                            ? Number(e.target.value)
                            : e.target.value,
                      })
                    }
                  />
                </label>
              ))}
            </div>
            <button
              type="button"
              disabled={busy}
              onClick={() =>
                void run(async () => {
                  await request('/api/admin/smb/test', {
                    method: 'POST',
                    body: JSON.stringify({
                      ...smb,
                      mountId: Number(mount.id) || undefined,
                    }),
                  });
                  setMessage('连接成功，共享目录可访问');
                })
              }
            >
              测试 SMB 连接
            </button>
          </>
        )}
        <label className="inline-flex items-center gap-2 text-[var(--fg-2)] hover:text-[var(--fg)] cursor-pointer select-none">
          <input
            type="checkbox"
            checked={draft.access === 'ro'}
            onChange={(e) =>
              setDraft({ ...draft, access: e.target.checked ? 'ro' : 'rw' })
            }
          />
          只读挂载
        </label>
        {message && <p role="status">{message}</p>}
        {error && (
          <p role="alert" className="text-[var(--danger)]">
            {error}
          </p>
        )}
      </div>
    </Modal>
  );
}
