import { useState, type ReactNode } from 'react';
import { Modal } from './Modal';

export const fieldBaseClass =
  'rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)]/70 px-3 py-2 text-xs outline-none transition-colors focus:border-[var(--accent)] focus:bg-[var(--surface-solid)]';
export const fieldClass = `w-full ${fieldBaseClass}`;
export const buttonClass =
  'inline-flex items-center justify-center rounded-[10px] border border-[var(--border)] bg-[var(--surface)] px-3 py-1 text-xs font-medium leading-none shadow-[var(--shadow-sm)] hover:bg-[var(--hover)] active:scale-[0.98] transition-all disabled:opacity-40 cursor-pointer';
export function ActionDialog({
  title,
  message,
  children,
  onClose,
  onSubmit,
  label = '确认执行',
  danger = false,
}: {
  title: string;
  message?: string;
  children?: ReactNode;
  onClose: () => void;
  onSubmit: () => Promise<void>;
  label?: string;
  danger?: boolean;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState('');
  return (
    <Modal title={title} onClose={() => !busy && onClose()}>
      <form
        className="space-y-4 text-xs"
        onSubmit={async (e) => {
          e.preventDefault();
          if (busy) return;
          setBusy(true);
          setError('');
          try {
            await onSubmit();
            onClose();
          } catch (e) {
            setError((e as Error).message);
          } finally {
            setBusy(false);
          }
        }}
      >
        {message && <p className="text-[var(--fg-2)]">{message}</p>}
        <fieldset disabled={busy} className="space-y-3">
          {children}
        </fieldset>
        {error && (
          <p role="alert" className="text-[var(--danger)]">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className={`h-8 ${buttonClass}`}
          >
            取消
          </button>
          <button
            disabled={busy}
            className={`inline-flex items-center justify-center h-8 rounded-[10px] px-4 text-xs leading-none text-white font-semibold cursor-pointer active:scale-[0.98] transition-all ${danger ? 'bg-[var(--danger-btn)] hover:bg-[var(--danger-btn-hover)]' : 'hd-btn-primary'}`}
          >
            {busy ? '正在处理…' : label}
          </button>
        </div>
      </form>
    </Modal>
  );
}
