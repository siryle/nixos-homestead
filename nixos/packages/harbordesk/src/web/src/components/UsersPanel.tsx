import { useEffect, useRef, useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import { request } from '../api';
import { avatarUrl } from '../lib/avatar';
import { copyText as writeClipboard } from '../lib/clipboard';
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

  // TOTP 2FA state
  const [totpEnabled, setTotpEnabled] = useState(false);
  const [totpRemaining, setTotpRemaining] = useState(0);
  const [totpSetup, setTotpSetup] = useState<{ secret: string; otpauthUrl: string } | null>(null);
  const [totpDisableOpen, setTotpDisableOpen] = useState(false);
  const [totpRegenOpen, setTotpRegenOpen] = useState(false);
  const [totpPassword, setTotpPassword] = useState('');
  const [totpCode, setTotpCode] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [totpBusy, setTotpBusy] = useState(false);
  const [totpStatusError, setTotpStatusError] = useState('');
  const [qrFailed, setQrFailed] = useState(false);
  const [qrNonce, setQrNonce] = useState(0);
  const [webdavItems, setWebdavItems] = useState<Array<{ id: number; label: string; createdAt: string; lastUsedAt?: string }>>([]);
  const [webdavLoaded, setWebdavLoaded] = useState(false);
  const [webdavError, setWebdavError] = useState('');
  const [webdavLabel, setWebdavLabel] = useState('');
  const [webdavPw, setWebdavPw] = useState('');
  const [webdavNewOpen, setWebdavNewOpen] = useState(false);
  const [webdavNewPlain, setWebdavNewPlain] = useState('');
  const [copiedNote, setCopiedNote] = useState('');
  const copiedTimerRef = useRef<number | null>(null);
  const isAdmin = currentUser?.role === 'admin';
  const [adminUsers, setAdminUsers] = useState<Array<{ id: number; username: string; role: string; totpEnabled: boolean; createdAt?: string }>>([]);
  const [adminUsersLoading, setAdminUsersLoading] = useState(false);
  const [adminUsersError, setAdminUsersError] = useState('');
  const [adminResetTarget, setAdminResetTarget] = useState<{ id: number; username: string } | null>(null);
  const [webdavRevokeTarget, setWebdavRevokeTarget] = useState<{ id: number; label: string } | null>(null);
  const webdavAbortRef = useRef<AbortController | null>(null);
  const adminUsersAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    return () => {
      if (copiedTimerRef.current !== null) {
        window.clearTimeout(copiedTimerRef.current);
      }
      webdavAbortRef.current?.abort();
      adminUsersAbortRef.current?.abort();
    };
  }, []);

  const loadWebdavPasswords = () => {
    webdavAbortRef.current?.abort();
    const ac = new AbortController();
    webdavAbortRef.current = ac;
    void request<{ items: Array<{ id: number; label: string; createdAt: string; lastUsedAt?: string }> }>('/api/auth/webdav-passwords', { signal: ac.signal })
      .then((res) => {
        if (!ac.signal.aborted) {
          setWebdavItems(Array.isArray(res?.items) ? res.items : []);
          setWebdavError('');
        }
      })
      .catch((e) => {
        if (!ac.signal.aborted && (e as Error)?.name !== 'AbortError') {
          setWebdavError((e as Error).message || '读取 WebDAV 应用密码失败');
        }
      })
      .finally(() => {
        if (!ac.signal.aborted) setWebdavLoaded(true);
      });
  };

  const loadAdminUsers = () => {
    if (!isAdmin) return;
    adminUsersAbortRef.current?.abort();
    const ac = new AbortController();
    adminUsersAbortRef.current = ac;
    setAdminUsersLoading(true);
    void request<{ users: Array<{ id: number; username: string; role: string; totpEnabled: boolean; createdAt?: string }> }>('/api/admin/users', { signal: ac.signal })
      .then((res) => {
        if (!ac.signal.aborted) {
          setAdminUsers(Array.isArray(res?.users) ? res.users : []);
          setAdminUsersError('');
        }
      })
      .catch((e) => {
        if (!ac.signal.aborted && (e as Error)?.name !== 'AbortError') {
          setAdminUsersError((e as Error).message || '读取用户列表失败');
        }
      })
      .finally(() => {
        if (!ac.signal.aborted) setAdminUsersLoading(false);
      });
  };

  useEffect(() => {
    let active = true;
    setTotpStatusError('');
    void request<{ enabled: boolean; remainingRecoveryCodes: number }>('/api/auth/totp/status')
      .then((res) => {
        if (active && res && typeof res.enabled === 'boolean') {
          setTotpEnabled(res.enabled);
          setTotpRemaining(res.remainingRecoveryCodes ?? 0);
        }
      })
      .catch((e) => {
        if (active) setTotpStatusError((e as Error).message || '读取两步验证状态失败');
      });
    loadWebdavPasswords();
    if (isAdmin) loadAdminUsers();
    return () => {
      active = false;
    };
  }, [currentUser?.id, isAdmin]);

  async function copyText(text: string, label: string) {
    try {
      await writeClipboard(text);
      setCopiedNote(`已复制${label}`);
      if (copiedTimerRef.current !== null) {
        window.clearTimeout(copiedTimerRef.current);
      }
      copiedTimerRef.current = window.setTimeout(() => {
        setCopiedNote('');
        copiedTimerRef.current = null;
      }, 2000);
    } catch {
      setError(`复制${label}失败，请手动选中复制`);
    }
  }

  function downloadRecoveryCodes(codes: string[]) {
    const blob = new Blob([`HarborDesk 两步验证恢复码（每个仅可使用一次）\n\n${codes.join('\n')}\n`], {
      type: 'text/plain;charset=utf-8',
    });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'harbordesk-recovery-codes.txt';
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  async function confirmRegenRecovery() {
    const res = await request<{ recoveryCodes: string[] }>('/api/auth/totp/recovery/regenerate', {
      method: 'POST',
      body: JSON.stringify({ password: totpPassword, code: totpCode.trim() }),
    });
    setTotpRegenOpen(false);
    setTotpPassword('');
    setTotpCode('');
    setTotpRemaining(res.recoveryCodes?.length ?? 0);
    setRecoveryCodes(res.recoveryCodes ?? []);
  }

  async function createWebdavPassword() {
    const res = await request<{ password: string }>('/api/auth/webdav-passwords', {
      method: 'POST',
      body: JSON.stringify({ label: webdavLabel.trim(), password: webdavPw }),
    });
    setWebdavNewOpen(false);
    setWebdavLabel('');
    setWebdavPw('');
    setWebdavNewPlain(res.password || '');
    loadWebdavPasswords();
  }

  async function deleteWebdavPassword(id: number) {
    try {
      await request(`/api/auth/webdav-passwords/${id}`, { method: 'DELETE' });
      loadWebdavPasswords();
    } catch (e) {
      setError((e as Error).message);
    }
  }

  async function startTotpSetup() {
    if (totpBusy) return;
    setTotpBusy(true);
    setError('');
    setQrFailed(false);
    try {
      const res = await request<{ secret: string; otpauthUrl: string }>('/api/auth/totp/setup', {
        method: 'POST',
        body: '{}',
      });
      setTotpPassword('');
      setTotpCode('');
      setTotpSetup(res);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setTotpBusy(false);
    }
  }

  async function confirmTotpEnable() {
    if (!totpSetup) return;
    const res = await request<{ recoveryCodes: string[] }>('/api/auth/totp/enable', {
      method: 'POST',
      body: JSON.stringify({
        password: totpPassword,
        secret: totpSetup.secret,
        code: totpCode.trim(),
      }),
    });
    setTotpEnabled(true);
    setTotpRemaining(res.recoveryCodes?.length ?? 8);
    setRecoveryCodes(res.recoveryCodes ?? []);
    setTotpSetup(null);
    setTotpPassword('');
    setTotpCode('');
  }

  async function confirmTotpDisable() {
    await request('/api/auth/totp/disable', {
      method: 'POST',
      body: JSON.stringify({
        password: totpPassword,
        code: totpCode.trim(),
      }),
    });
    setTotpEnabled(false);
    setTotpRemaining(0);
    setTotpDisableOpen(false);
    setTotpPassword('');
    setTotpCode('');
  }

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
      if (res.status === 401) {
        window.dispatchEvent(new CustomEvent('harbordesk:session-expired'));
      }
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
            className="h-8 px-3 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors"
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
            disabled={totpBusy}
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            onClick={() => {
              if (totpEnabled) {
                setTotpPassword('');
                setTotpCode('');
                setTotpDisableOpen(true);
              } else {
                void startTotpSetup();
              }
            }}
          >
            <ShieldCheck className="w-3.5 h-3.5" />
            {totpEnabled ? `两步验证已启用（剩余 ${totpRemaining} 个恢复码）` : '开启两步验证'}
          </button>
          {totpEnabled && (
            <button
              type="button"
              className={`h-8 ${buttonClass}`}
              onClick={() => {
                setTotpPassword('');
                setTotpCode('');
                setTotpRegenOpen(true);
              }}
            >
              重置恢复码
            </button>
          )}
          <button
            type="button"
            className={`h-8 ${buttonClass}`}
            onClick={() => {
              setWebdavLabel('');
              setWebdavPw('');
              setWebdavNewOpen(true);
            }}
          >
            新建 WebDAV 应用密码
          </button>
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
      {totpStatusError && (
        <p role="alert" className="text-[var(--danger)] text-xs m-0">
          两步验证状态加载失败：{totpStatusError}
        </p>
      )}
      {copiedNote && (
        <p role="status" className="text-[var(--success)] text-xs m-0">
          {copiedNote}
        </p>
      )}
      {webdavNewPlain && (
        <section className="rounded-xl border border-[var(--warning)]/40 bg-[var(--warning-soft)] p-4 space-y-2 text-xs">
          <div className="font-semibold text-[var(--warning)]">
            已创建 WebDAV 应用密码（仅显示一次，请立即保存）：
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <code className="px-3 py-1.5 rounded-lg border border-[var(--border)] bg-[var(--surface-solid)] font-mono-num select-all">
              {webdavNewPlain}
            </code>
            <button type="button" className={`h-7 px-3 ${buttonClass}`} onClick={() => void copyText(webdavNewPlain, '应用密码')}>
              复制
            </button>
            <button type="button" className={`h-7 px-3 ${buttonClass}`} onClick={() => setWebdavNewPlain('')}>
              我已保存
            </button>
          </div>
        </section>
      )}
      {webdavError && (
        <p role="alert" className="text-[var(--danger)] text-xs m-0">
          {webdavError}
        </p>
      )}
      {totpEnabled && webdavLoaded && !webdavError && webdavItems.length === 0 && (
        <div
          role="status"
          className="rounded-xl border border-[var(--warning)]/35 bg-[var(--warning-soft)] px-4 py-2.5 text-xs text-[var(--warning)] flex flex-wrap items-center justify-between gap-2"
        >
          <span>已启用两步验证：WebDAV（/dav）仅接受应用密码，当前尚未创建任何应用密码。</span>
          <button
            type="button"
            className={`h-7 px-2.5 shrink-0 ${buttonClass}`}
            onClick={() => {
              setWebdavLabel('');
              setWebdavPw('');
              setWebdavNewOpen(true);
            }}
          >
            立即创建
          </button>
        </div>
      )}
      {webdavItems.length > 0 && (
        <section className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-4 space-y-2 text-xs">
          <div className="font-semibold text-[var(--fg)]">
            WebDAV 应用密码（开启两步验证后，/dav 仅接受应用密码）
          </div>
          <div className="divide-y divide-[var(--border)]">
            {webdavItems.map((it) => (
              <div key={it.id} className="flex items-center justify-between gap-3 py-2">
                <div>
                  <span className="font-medium text-[var(--fg)]">{it.label}</span>
                  {it.lastUsedAt && (
                    <span className="ml-2 text-[var(--fg-3)]">最近使用：{it.lastUsedAt.slice(0, 19).replace('T', ' ')}</span>
                  )}
                </div>
                <button
                  type="button"
                  className={`h-7 px-2.5 text-[var(--danger)] ${buttonClass}`}
                  onClick={() => setWebdavRevokeTarget({ id: it.id, label: it.label })}
                >
                  撤销
                </button>
              </div>
            ))}
          </div>
        </section>
      )}
      {recoveryCodes && recoveryCodes.length > 0 && (
        <section className="rounded-xl border border-[var(--warning)]/40 bg-[var(--warning-soft)] p-4 space-y-2.5 text-xs">
          <div className="font-semibold text-[var(--warning)]">
            请立即保存以下一次性恢复码（仅显示一次）：
          </div>
          <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 font-mono-num text-[var(--fg)]">
            {recoveryCodes.map((code) => (
              <code
                key={code}
                className="px-2.5 py-1.5 rounded-lg border border-[var(--border)] bg-[var(--surface-solid)] text-center"
              >
                {code}
              </code>
            ))}
          </div>
          <div className="flex flex-wrap justify-end gap-2">
            <button
              type="button"
              className={`h-7 px-3 ${buttonClass}`}
              onClick={() => void copyText(recoveryCodes.join('\n'), '恢复码')}
            >
              复制全部
            </button>
            <button
              type="button"
              className={`h-7 px-3 ${buttonClass}`}
              onClick={() => downloadRecoveryCodes(recoveryCodes)}
            >
              下载 .txt
            </button>
            <button
              type="button"
              className={`h-7 px-3 ${buttonClass}`}
              onClick={() => {
                if (window.confirm('关闭后无法再次查看这些恢复码，确认已妥善保存？')) {
                  setRecoveryCodes(null);
                }
              }}
            >
              我已妥善保存
            </button>
          </div>
        </section>
      )}
      {error && (
        <p role="alert" className="text-[var(--danger)]">
          {error}
        </p>
      )}
      {totpSetup && (
        <ActionDialog
          title="开启两步验证（TOTP）"
          label="验证并启用"
          onClose={() => setTotpSetup(null)}
          onSubmit={confirmTotpEnable}
        >
          <p className="text-xs text-[var(--fg-2)] m-0">
            在验证器应用（Google Authenticator / Bitwarden / 1Password）中扫码或手动添加密钥：
          </p>
          {!qrFailed ? (
            <div className="flex justify-center py-2">
              <img
                key={qrNonce}
                src={`/api/auth/totp/qr?t=${encodeURIComponent(totpSetup.secret.slice(0, 6))}&n=${qrNonce}`}
                alt="TOTP 二维码"
                className="w-40 h-40 rounded-lg border border-[var(--border)] bg-white p-2"
                onError={() => setQrFailed(true)}
              />
            </div>
          ) : (
            <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--warning)]/35 bg-[var(--warning-soft)] px-3 py-2 text-xs text-[var(--warning)]">
              <span>二维码加载失败，可使用下方密钥手动添加。</span>
              <button
                type="button"
                className={`h-7 px-2.5 shrink-0 ${buttonClass}`}
                onClick={() => {
                  setQrFailed(false);
                  setQrNonce((n) => n + 1);
                }}
              >
                重试二维码
              </button>
            </div>
          )}
          <div className="flex items-center gap-2">
            <div className="flex-1 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] p-2.5 font-mono-num text-xs break-all select-all">
              {totpSetup.secret}
            </div>
            <button type="button" className={`h-8 px-3 shrink-0 ${buttonClass}`} onClick={() => void copyText(totpSetup.secret, '密钥')}>
              复制
            </button>
          </div>
          <p className="text-[11px] text-[var(--fg-3)] break-all m-0">
            {totpSetup.otpauthUrl}
          </p>
          <label className="flex flex-col gap-1.5">
            <span>当前登录密码</span>
            <input
              required
              type="password"
              autoComplete="current-password"
              className={fieldClass}
              value={totpPassword}
              onChange={(e) => setTotpPassword(e.target.value)}
            />
          </label>
          <label className="flex flex-col gap-1.5">
            <span>6 位动态验证码</span>
            <input
              required
              type="text"
              inputMode="numeric"
              autoComplete="one-time-code"
              autoFocus
              placeholder="123456"
              className={`${fieldClass} font-mono-num`}
              value={totpCode}
              onChange={(e) => setTotpCode(e.target.value)}
            />
          </label>
        </ActionDialog>
      )}
      {totpRegenOpen && (
        <ActionDialog
          title="重置两步验证恢复码"
          label="生成新恢复码"
          onClose={() => setTotpRegenOpen(false)}
          onSubmit={confirmRegenRecovery}
        >
          <p className="text-xs text-[var(--fg-2)] m-0">重置后所有旧恢复码将立即失效。</p>
          <label className="flex flex-col gap-1.5">
            <span>当前登录密码</span>
            <input
              required
              type="password"
              autoComplete="current-password"
              className={fieldClass}
              value={totpPassword}
              onChange={(e) => setTotpPassword(e.target.value)}
            />
          </label>
          <label className="flex flex-col gap-1.5">
            <span>6 位动态验证码或旧恢复码</span>
            <input
              required
              type="text"
              inputMode="text"
              autoComplete="one-time-code"
              placeholder="123456 或 XXXX-XXXX"
              className={`${fieldClass} font-mono-num`}
              value={totpCode}
              onChange={(e) => setTotpCode(e.target.value)}
            />
          </label>
        </ActionDialog>
      )}
      {webdavNewOpen && (
        <ActionDialog
          title="新建 WebDAV 应用密码"
          label="生成密码"
          onClose={() => setWebdavNewOpen(false)}
          onSubmit={createWebdavPassword}
        >
          <label className="flex flex-col gap-1.5">
            <span>备注名称（例如 iPhone 文件 / 坚果云）</span>
            <input
              required
              type="text"
              maxLength={64}
              placeholder="例如 iPhone 文件"
              className={fieldClass}
              value={webdavLabel}
              onChange={(e) => setWebdavLabel(e.target.value)}
            />
          </label>
          <label className="flex flex-col gap-1.5">
            <span>当前登录密码</span>
            <input
              required
              type="password"
              autoComplete="current-password"
              className={fieldClass}
              value={webdavPw}
              onChange={(e) => setWebdavPw(e.target.value)}
            />
          </label>
        </ActionDialog>
      )}
      {totpDisableOpen && (
        <ActionDialog
          danger
          title="关闭两步验证"
          label="确认关闭"
          onClose={() => setTotpDisableOpen(false)}
          onSubmit={confirmTotpDisable}
        >
          <label className="flex flex-col gap-1.5">
            <span>当前登录密码</span>
            <input
              required
              type="password"
              autoComplete="current-password"
              className={fieldClass}
              value={totpPassword}
              onChange={(e) => setTotpPassword(e.target.value)}
            />
          </label>
          <label className="flex flex-col gap-1.5">
            <span>6 位动态验证码或恢复码</span>
            <input
              required
              type="text"
              inputMode="text"
              autoComplete="one-time-code"
              placeholder="123456 或 XXXX-XXXX"
              className={`${fieldClass} font-mono-num`}
              value={totpCode}
              onChange={(e) => setTotpCode(e.target.value)}
            />
          </label>
        </ActionDialog>
      )}
      {isAdmin && (
        <section className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-4 space-y-2.5 text-xs">
          <div className="flex items-center justify-between gap-2">
            <div className="font-semibold text-[var(--fg)]">账户列表与两步验证管理</div>
            <button type="button" className={`h-7 px-2.5 ${buttonClass}`} onClick={() => loadAdminUsers()}>
              刷新
            </button>
          </div>
          {adminUsersError && (
            <p role="alert" className="text-[var(--danger)] m-0">
              {adminUsersError}
            </p>
          )}
          {adminUsersLoading && adminUsers.length === 0 && (
            <p className="text-[var(--fg-3)] m-0">正在加载用户列表…</p>
          )}
          {!adminUsersLoading && !adminUsersError && adminUsers.length === 0 && (
            <p className="text-[var(--fg-3)] m-0">暂无用户记录</p>
          )}
          {adminUsers.length > 0 && (
            <div className="overflow-x-auto">
              <table className="w-full text-xs border-collapse">
                <thead className="text-[var(--fg-3)] border-b border-[var(--border)]">
                  <tr>
                    <th className="text-left py-2 pr-3 font-medium">用户名</th>
                    <th className="text-left py-2 px-3 font-medium">角色</th>
                    <th className="text-left py-2 px-3 font-medium">两步验证</th>
                    <th className="text-right py-2 pl-3 font-medium">操作</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border)]">
                  {adminUsers.map((u) => {
                    const isSelf = currentUser?.id === u.id;
                    return (
                      <tr key={u.id}>
                        <td className="py-2 pr-3 font-medium text-[var(--fg)]">
                          {u.username}
                          {isSelf && <span className="ml-1.5 text-[10.5px] text-[var(--fg-3)]">(当前)</span>}
                        </td>
                        <td className="py-2 px-3 text-[var(--fg-2)]">
                          {u.role === 'admin' ? '管理员' : '普通用户'}
                        </td>
                        <td className="py-2 px-3">
                          {u.totpEnabled ? (
                            <span className="inline-flex items-center px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--success-soft)] text-[var(--success)]">
                              已开启
                            </span>
                          ) : (
                            <span className="text-[var(--fg-3)]">未开启</span>
                          )}
                        </td>
                        <td className="py-2 pl-3 text-right">
                          {u.totpEnabled && !isSelf ? (
                            <button
                              type="button"
                              className={`h-7 px-2.5 text-[var(--warning)] ${buttonClass}`}
                              onClick={() => setAdminResetTarget({ id: u.id, username: u.username })}
                            >
                              重置两步验证
                            </button>
                          ) : (
                            <span className="text-[var(--fg-3)]">—</span>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      )}
      {webdavRevokeTarget && (
        <ActionDialog
          danger
          title="撤销 WebDAV 应用密码"
          label="确认撤销"
          message={`确认撤销应用密码「${webdavRevokeTarget.label}」？使用该密码的 WebDAV 客户端将立即断开。`}
          onClose={() => setWebdavRevokeTarget(null)}
          onSubmit={async () => {
            await deleteWebdavPassword(webdavRevokeTarget.id);
            setWebdavRevokeTarget(null);
          }}
        />
      )}
      {adminResetTarget && (
        <ActionDialog
          danger
          title={`重置两步验证 · ${adminResetTarget.username}`}
          label="确认重置"
          message={`确认清除用户「${adminResetTarget.username}」的两步验证密钥与全部恢复码？重置后该用户仅凭密码即可登录。`}
          onClose={() => setAdminResetTarget(null)}
          onSubmit={async () => {
            await request(`/api/admin/users/${adminResetTarget.id}/totp/reset`, {
              method: 'POST',
              body: '{}',
            });
            setAdminResetTarget(null);
            loadAdminUsers();
          }}
        />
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
