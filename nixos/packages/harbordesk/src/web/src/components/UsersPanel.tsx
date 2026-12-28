import { useRef, useState } from 'react';
import { request } from '../api';
import { avatarUrl } from '../lib/avatar';
import type { AuthUser } from '../types';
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

export function UsersPanel({
  currentUser,
  onPasswordChanged,
}: {
  currentUser: AuthUser | null;
  onPasswordChanged?: () => void | Promise<void>;
}) {
  const [error, setError] = useState('');
  const [passwordOpen, setPasswordOpen] = useState(false);
  const [oldPassword, setOldPassword] = useState('');
  const [password, setPassword] = useState('');

  async function submitPassword() {
    await request('/api/auth/password', {
      method: 'POST',
      body: JSON.stringify({ oldPassword, newPassword: password }),
    });
    if (onPasswordChanged) {
      await onPasswordChanged();
    } else {
      location.reload();
    }
  }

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
                src={avatarUrl(avatarVer)}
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
            onClick={() => {
              setOldPassword('');
              setPassword('');
              setPasswordOpen(true);
            }}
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
      {passwordOpen && (
        <ActionDialog
          title="修改我的密码"
          onClose={() => setPasswordOpen(false)}
          onSubmit={submitPassword}
        >
          <label className="flex flex-col gap-1.5">
            <span>原密码</span>
            <input
              required
              type="password"
              autoComplete="current-password"
              className={fieldClass}
              value={oldPassword}
              onChange={(e) => setOldPassword(e.target.value)}
            />
          </label>
          <label className="flex flex-col gap-1.5">
            <span>新密码</span>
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
        </ActionDialog>
      )}
    </div>
  );
}
