import { useState } from 'react';
import { Lock, UserPlus } from 'lucide-react';
import { authLogin, authSetup } from '../api';
import { BrandLogo } from './BrandLogo';
import type { AuthUser } from '../types';

interface AuthGateProps {
  needsSetup: boolean;
  onAuthenticated: (user: AuthUser) => void;
}

export function AuthGate({ needsSetup, onAuthenticated }: AuthGateProps) {
  const [username, setUsername] = useState(needsSetup ? 'admin' : '');
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [totpCode, setTotpCode] = useState('');
  const [totpRequired, setTotpRequired] = useState(false);
  const [useRecovery, setUseRecovery] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError('');
    if (username.trim().length < 2) {
      setError('用户名至少 2 位字符');
      return;
    }
    if (password.length < 6) {
      setError('密码至少 6 位字符');
      return;
    }
    if (needsSetup && password !== confirm) {
      setError('两次输入的密码不一致');
      return;
    }
    if (!needsSetup && totpRequired && !totpCode.trim()) {
      setError('请输入两步验证码或恢复码');
      return;
    }
    setBusy(true);
    try {
      const res = needsSetup
        ? await authSetup(username.trim(), password)
        : await authLogin(username.trim(), password, totpCode.trim() || undefined);
      onAuthenticated(res.user);
    } catch (err) {
      const e2 = err as Error & { totpRequired?: boolean };
      if (e2.totpRequired) {
        setTotpRequired(true);
      }
      setError(e2.message || '认证失败');
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="hd-shell h-full min-h-screen w-full flex items-center justify-center p-4 text-[var(--fg)]">
      <form
        onSubmit={submit}
        className="relative z-10 w-full max-w-[396px] rounded-[22px] hd-sidebar p-7 space-y-5"
        style={{ boxShadow: 'var(--shadow-md), var(--specular)' }}
      >
        <div className="flex items-center gap-3">
          <BrandLogo className="w-10 h-10 rounded-[12px]" />
          <div>
            <h1 className="text-[17px] font-semibold tracking-tight leading-tight m-0">HarborDesk</h1>
            <p className="text-xs text-[var(--fg-2)] m-0 mt-0.5">
              {needsSetup
                ? '首次启动：创建管理员账户（统一控制文件与容器）'
                : '登录 NAS 统一工作台'}
            </p>
          </div>
        </div>

        <div className="space-y-3 text-xs">
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">用户名</span>
            <input
              autoFocus
              autoComplete="username"
              aria-invalid={Boolean(error)}
              aria-describedby={error ? 'auth-error' : undefined}
              value={username}
              onChange={(e) => {
                setUsername(e.target.value);
                setError('');
                if (totpRequired) {
                  setTotpRequired(false);
                  setTotpCode('');
                  setUseRecovery(false);
                }
              }}
              className="w-full h-10 px-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] outline-none focus:border-[var(--accent)]"
            />
          </label>
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">密码</span>
            <input
              type="password"
              autoComplete={needsSetup ? 'new-password' : 'current-password'}
              aria-invalid={Boolean(error)}
              aria-describedby={error ? 'auth-error' : undefined}
              value={password}
              onChange={(e) => {
                setPassword(e.target.value);
                setError('');
              }}
              className="w-full h-10 px-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] outline-none focus:border-[var(--accent)]"
            />
          </label>
          {needsSetup && (
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">确认密码</span>
              <input
                type="password"
                autoComplete="new-password"
                value={confirm}
                onChange={(e) => {
                  setConfirm(e.target.value);
                  setError('');
                }}
                className="w-full h-10 px-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] outline-none focus:border-[var(--accent)]"
              />
            </label>
          )}
          {!needsSetup && totpRequired && (
            <div className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between gap-2">
                <label htmlFor="auth-totp" className="font-medium text-[var(--fg-2)]">
                  {useRecovery ? '恢复码' : '两步验证码'}
                </label>
                <button
                  type="button"
                  onClick={() => {
                    setUseRecovery((v) => !v);
                    setTotpCode('');
                    setError('');
                  }}
                  className="text-[11px] text-[var(--accent)] hover:underline cursor-pointer"
                >
                  {useRecovery ? '改用 6 位动态码' : '改用恢复码'}
                </button>
              </div>
              <input
                id="auth-totp"
                type="text"
                inputMode={useRecovery ? 'text' : 'numeric'}
                autoComplete="one-time-code"
                autoFocus
                aria-invalid={Boolean(error)}
                aria-describedby={error ? 'auth-error' : undefined}
                placeholder={useRecovery ? 'XXXX-XXXX 恢复码' : '6 位动态码'}
                value={totpCode}
                onChange={(e) => {
                  setTotpCode(e.target.value);
                  setError('');
                }}
                className="w-full h-10 px-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] font-mono-num outline-none focus:border-[var(--accent)]"
              />
            </div>
          )}
        </div>

        {error && (
          <p
            id="auth-error"
            role="alert"
            className="m-0 rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-3 py-2 text-xs text-[var(--danger)]"
          >
            {error}
          </p>
        )}

        <button
          type="submit"
          disabled={busy}
          className="w-full inline-flex items-center justify-center gap-2 h-10 rounded-[10px] bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-sm font-semibold disabled:opacity-50 cursor-pointer transition-colors"
        >
          {needsSetup ? <UserPlus className="w-4 h-4" /> : <Lock className="w-4 h-4" />}
          {busy ? '正在提交…' : needsSetup ? '创建管理员并进入' : '登录'}
        </button>
      </form>
    </div>
  );
}
