import { useEffect, useRef, useState } from 'react';
import { request } from '../api';
import type { AuthUser, DemoMount } from '../types';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';

async function prepareAvatarBlob(file: File): Promise<Blob> {
  if (typeof createImageBitmap !== 'function') return file;
  try {
    const bmp = await createImageBitmap(file);
    const size = 256;
    const side = Math.min(bmp.width, bmp.height);
    const sx = (bmp.width - side) / 2;
    const sy = (bmp.height - side) / 2;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (!ctx) {
      bmp.close();
      return file;
    }
    ctx.drawImage(bmp, sx, sy, side, side, 0, 0, size, size);
    bmp.close();
    const blob = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, 'image/webp', 0.88),
    );
    return blob ?? file;
  } catch {
    return file;
  }
}

type Permission = {
  id: number;
  userId: number;
  mountId: number;
  subPath: string;
  level: string;
};
export function UsersPanel({
  admin,
  currentUser,
  mounts,
}: {
  admin: boolean;
  currentUser: AuthUser | null;
  mounts: DemoMount[];
}) {
  const [users, setUsers] = useState<AuthUser[]>([]),
    [permissions, setPermissions] = useState<Permission[]>([]);
  const [error, setError] = useState('');
  const [dialog, setDialog] = useState<{
    kind: 'create' | 'reset' | 'delete' | 'grant' | 'revoke' | 'password';
    id?: number;
  } | null>(null);
  const [username, setUsername] = useState(''),
    [password, setPassword] = useState(''),
    [oldPassword, setOldPassword] = useState(''),
    [role, setRole] = useState('user');
  const [userId, setUserId] = useState(''),
    [mountId, setMountId] = useState(''),
    [subPath, setSubPath] = useState(''),
    [level, setLevel] = useState('ro');
  async function refresh(signal?: AbortSignal) {
    try {
      const [u, p] = await Promise.all([
        request<{ users: AuthUser[] }>('/api/admin/users', { signal }),
        request<{ permissions: Permission[] }>('/api/admin/permissions', {
          signal,
        }),
      ]);
      if (!signal?.aborted) {
        setUsers(u.users ?? []);
        setPermissions(p.permissions ?? []);
        setError('');
      }
    } catch (e) {
      if (!signal?.aborted) setError((e as Error).message);
    }
  }
  useEffect(() => {
    if (!admin) return;
    const controller = new AbortController();
    void refresh(controller.signal);
    return () => controller.abort();
  }, [admin]);
  function open(kind: NonNullable<typeof dialog>['kind'], id?: number) {
    setPassword('');
    setOldPassword('');
    setUsername('');
    setRole('user');
    setUserId(
      users.find((u) => u.role !== 'admin')?.id.toString() ??
        users[0]?.id.toString() ??
        '',
    );
    setMountId(mounts[0]?.id ?? '');
    setSubPath('');
    setLevel('ro');
    setDialog({ kind, id });
  }
  async function submit() {
    if (!dialog) return;
    const body = (value: unknown) => ({
      method: 'POST',
      body: JSON.stringify(value),
    });
    if (dialog.kind === 'create')
      await request('/api/admin/users', body({ username, password, role }));
    if (dialog.kind === 'reset')
      await request(`/api/admin/users/${dialog.id}/password`, {
        ...body({ password }),
        method: 'PUT',
      });
    if (dialog.kind === 'delete')
      await request(`/api/admin/users/${dialog.id}`, { method: 'DELETE' });
    if (dialog.kind === 'grant')
      await request(
        '/api/admin/permissions',
        body({
          userId: Number(userId),
          mountId: Number(mountId),
          subPath,
          level,
        }),
      );
    if (dialog.kind === 'revoke')
      await request(`/api/admin/permissions/${dialog.id}`, {
        method: 'DELETE',
      });
    if (dialog.kind === 'password') {
      await request(
        '/api/auth/password',
        body({ oldPassword, newPassword: password }),
      );
      location.reload();
      return;
    }
    if (dialog.kind === 'reset' && dialog.id === currentUser?.id) {
      location.reload();
      return;
    }
    await refresh();
    window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
  }
  const titles = {
    create: '创建用户',
    reset: '重置用户密码',
    delete: '删除用户',
    grant: '设置目录权限',
    revoke: '删除权限规则',
    password: '修改我的密码',
  };
  const fileRef = useRef<HTMLInputElement>(null);
  const [avatarVer, setAvatarVer] = useState(() => Date.now());
  const [avatarMissing, setAvatarMissing] = useState(false);
  const [avatarBusy, setAvatarBusy] = useState(false);
  const [avatarMsg, setAvatarMsg] = useState('');

  async function handleAvatarChange(file: File | undefined) {
    if (!file || avatarBusy) return;
    if (!/^image\/(png|jpeg|webp|gif)$/i.test(file.type)) {
      setError('仅支持 PNG / JPEG / WebP / GIF 图片');
      return;
    }
    setAvatarBusy(true);
    setError('');
    setAvatarMsg('');
    try {
      const blob = await prepareAvatarBlob(file);
      if (blob.size > 2 * 1024 * 1024) {
        throw new Error('头像图片不能超过 2 MB');
      }
      const fd = new FormData();
      fd.append('file', blob, blob.type === 'image/webp' ? 'avatar.webp' : file.name);
      const res = await fetch('/api/harbordesk/avatar', {
        method: 'POST',
        credentials: 'same-origin',
        body: fd,
      });
      const data = (await res.json().catch(() => ({}))) as { error?: string; updatedAt?: string };
      if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
      const ver = Date.now();
      setAvatarVer(ver);
      setAvatarMissing(false);
      setAvatarMsg('头像已更新');
      window.dispatchEvent(new CustomEvent('harbordesk:avatar-updated', { detail: { ver } }));
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setAvatarBusy(false);
      if (fileRef.current) fileRef.current.value = '';
    }
  }

  async function handleAvatarReset() {
    if (avatarBusy) return;
    setAvatarBusy(true);
    setError('');
    setAvatarMsg('');
    try {
      await request('/api/harbordesk/avatar', { method: 'DELETE' });
      const ver = Date.now();
      setAvatarVer(ver);
      setAvatarMissing(true);
      setAvatarMsg('已恢复默认头像');
      window.dispatchEvent(new CustomEvent('harbordesk:avatar-updated', { detail: { ver } }));
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setAvatarBusy(false);
    }
  }

  return (
    <div className="space-y-5 text-xs">
      <section className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-5 flex flex-wrap items-center justify-between gap-4">
        <div className="flex items-center gap-3.5 min-w-0">
          <button
            type="button"
            onClick={() => fileRef.current?.click()}
            disabled={avatarBusy}
            title="点击上传头像"
            className="w-12 h-12 rounded-full bg-[var(--accent-soft)] text-[var(--accent)] text-base font-bold grid place-items-center shrink-0 overflow-hidden cursor-pointer ring-1 ring-[var(--border)] hover:ring-[var(--accent)]/60 transition-all"
          >
            {!avatarMissing && currentUser ? (
              <img
                src={`/api/harbordesk/avatar?v=${avatarVer}`}
                alt={currentUser.username}
                className="w-full h-full object-cover"
                onError={() => setAvatarMissing(true)}
              />
            ) : (
              (currentUser?.username ?? 'A').slice(0, 1).toUpperCase()
            )}
          </button>
          <div className="min-w-0">
            <h2 className="font-semibold text-sm m-0 truncate">
              当前账号 · {currentUser?.username}
            </h2>
            {avatarMsg && (
              <p className="text-[11px] text-[var(--success)] m-0 mt-0.5">
                {avatarMsg}
              </p>
            )}
          </div>
          <input
            ref={fileRef}
            type="file"
            accept="image/png,image/jpeg,image/webp,image/gif"
            className="hidden"
            onChange={(e) => void handleAvatarChange(e.target.files?.[0])}
          />
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            disabled={avatarBusy}
            onClick={() => fileRef.current?.click()}
            className="h-8 px-3 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors"
          >
            {avatarBusy ? '上传中…' : '上传头像'}
          </button>
          {!avatarMissing && (
            <button
              type="button"
              disabled={avatarBusy}
              onClick={() => void handleAvatarReset()}
              className={`h-8 ${buttonClass}`}
            >
              恢复默认
            </button>
          )}
          <button
            type="button"
            className={`h-8 ${buttonClass}`}
            onClick={() => open('password')}
          >
            修改我的密码
          </button>
        </div>
      </section>
      {error && (
        <p role="alert" className="text-[var(--danger)]">
          {error}
        </p>
      )}
      {admin && (
        <>
          <section className="rounded-xl border border-[var(--border)] bg-[var(--surface)] overflow-hidden">
            <div className="p-4 flex justify-between">
              <h2 className="font-semibold text-sm">用户管理</h2>
              <div className="flex gap-2">
                <button className={buttonClass} onClick={() => void refresh()}>
                  刷新
                </button>
                <button className={buttonClass} onClick={() => open('create')}>
                  创建用户
                </button>
              </div>
            </div>
            <div className="overflow-auto">
              <table className="w-full text-left">
                <thead className="bg-[var(--surface-2)] text-[11px] text-[var(--fg-2)]">
                  <tr>
                    <th className="p-3 font-medium">用户名</th>
                    <th className="p-3 font-medium">角色</th>
                    <th className="p-3 font-medium text-left w-px whitespace-nowrap">
                      操作
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {users.map((u) => (
                    <tr key={u.id} className="border-t border-[var(--border)]">
                      <td className="p-3">
                        {u.username}
                        {u.id === currentUser?.id ? '（当前）' : ''}
                      </td>
                      <td className="p-3">
                        {u.role === 'admin' ? '管理员' : '普通用户'}
                      </td>
                      <td className="p-3 w-px whitespace-nowrap text-left">
                        <div className="flex justify-start gap-2 whitespace-nowrap">
                          <button
                            className={buttonClass}
                            onClick={() => open('reset', u.id)}
                          >
                            重置密码
                          </button>
                          <button
                            disabled={u.id === currentUser?.id}
                            className={buttonClass + ' text-[var(--danger)]'}
                            onClick={() => open('delete', u.id)}
                          >
                            删除
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
          <section className="rounded-xl border border-[var(--border)] bg-[var(--surface)] overflow-hidden">
            <div className="p-4 flex justify-between">
              <div>
                <h2 className="font-semibold text-sm">挂载卷与目录权限</h2>
                <p className="text-[var(--fg-2)] mt-1">
                  普通用户默认无权访问挂载卷；更具体的子目录规则优先。
                </p>
              </div>
              <button
                className={buttonClass}
                disabled={!users.length || !mounts.length}
                onClick={() => open('grant')}
              >
                添加规则
              </button>
            </div>
            <div className="overflow-auto">
              <table className="w-full text-left">
                <thead className="bg-[var(--surface-2)] text-[11px] text-[var(--fg-2)]">
                  <tr>
                    {['用户', '挂载卷', '子目录', '权限', '操作'].map((t) => (
                      <th
                        key={t}
                        className={
                          'p-3 font-medium ' +
                          (t === '操作'
                            ? 'text-left w-px whitespace-nowrap'
                            : '')
                        }
                      >
                        {t}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {permissions.map((p) => (
                    <tr key={p.id} className="border-t border-[var(--border)]">
                      <td className="p-3">
                        {users.find((u) => u.id === p.userId)?.username ??
                          p.userId}
                      </td>
                      <td className="p-3">
                        {mounts.find((m) => m.id === String(p.mountId))?.name ??
                          p.mountId}
                      </td>
                      <td className="p-3">/{p.subPath}</td>
                      <td className="p-3">
                        {p.level === 'rw'
                          ? '读写'
                          : p.level === 'ro'
                            ? '只读'
                            : '禁止访问'}
                      </td>
                      <td className="p-3 w-px whitespace-nowrap text-left">
                        <button
                          className={buttonClass}
                          onClick={() => open('revoke', p.id)}
                        >
                          删除规则
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {!permissions.length && (
                <p className="p-8 text-center text-[var(--fg-2)]">暂无规则</p>
              )}
            </div>
          </section>
        </>
      )}
      {dialog && (
        <ActionDialog
          key={dialog.kind + String(dialog.id)}
          title={titles[dialog.kind]}
          onClose={() => setDialog(null)}
          onSubmit={submit}
          danger={['delete', 'revoke'].includes(dialog.kind)}
          message={
            ['delete', 'revoke'].includes(dialog.kind)
              ? '确认执行？此操作会立即改变用户的访问权限。'
              : dialog.kind === 'reset'
                ? '重置后该用户的已有登录会话立即失效。'
                : undefined
          }
        >
          {dialog.kind === 'create' && (
            <>
              <label className="block">
                用户名
                <input
                  required
                  minLength={2}
                  className={fieldClass}
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                />
              </label>
              <label className="block">
                角色
                <select
                  className={fieldClass}
                  value={role}
                  onChange={(e) => setRole(e.target.value)}
                >
                  <option value="user">普通用户（仅文件空间）</option>
                  <option value="admin">管理员（全部模块）</option>
                </select>
              </label>
            </>
          )}
          {dialog.kind === 'password' && (
            <label className="block">
              原密码
              <input
                required
                type="password"
                autoComplete="current-password"
                className={fieldClass}
                value={oldPassword}
                onChange={(e) => setOldPassword(e.target.value)}
              />
            </label>
          )}
          {['create', 'reset', 'password'].includes(dialog.kind) && (
            <label className="block">
              {dialog.kind === 'create' ? '初始密码' : '新密码'}
              <input
                required
                minLength={6}
                type="password"
                autoComplete="new-password"
                className={fieldClass}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </label>
          )}
          {dialog.kind === 'grant' && (
            <>
              <label className="block">
                用户
                <select
                  required
                  className={fieldClass}
                  value={userId}
                  onChange={(e) => setUserId(e.target.value)}
                >
                  {users.map((u) => (
                    <option key={u.id} value={u.id}>
                      {u.username}
                    </option>
                  ))}
                </select>
              </label>
              <label className="block">
                挂载卷
                <select
                  required
                  className={fieldClass}
                  value={mountId}
                  onChange={(e) => setMountId(e.target.value)}
                >
                  {mounts.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.name}
                    </option>
                  ))}
                </select>
              </label>
              <label className="block">
                子目录（相对于挂载卷，留空为根目录）
                <input
                  className={fieldClass}
                  value={subPath}
                  onChange={(e) => setSubPath(e.target.value)}
                />
              </label>
              <label className="block">
                权限
                <select
                  className={fieldClass}
                  value={level}
                  onChange={(e) => setLevel(e.target.value)}
                >
                  <option value="ro">只读</option>
                  <option value="rw">读写</option>
                  <option value="none">禁止访问</option>
                </select>
              </label>
            </>
          )}
        </ActionDialog>
      )}
    </div>
  );
}
