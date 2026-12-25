import { useEffect, useId, useRef, type ReactNode, type RefObject } from 'react';
import { createPortal } from 'react-dom';
import { X } from 'lucide-react';

const MODAL_DIALOG_SELECTOR = '[role=dialog][aria-modal="true"]';
const FOCUSABLE_SELECTOR =
  'button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), a[href], [tabindex]:not([tabindex="-1"])';

export function useDialogFocus(
  dialogRef: RefObject<HTMLElement | null>,
  onClose: () => void,
  options?: { restoreFocus?: boolean; trapTab?: boolean },
) {
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  const restoreFocus = options?.restoreFocus ?? true;
  const trapTab = options?.trapTab ?? true;

  useEffect(() => {
    const previous = document.activeElement;
    dialogRef.current?.focus({ preventScroll: true });
    return () => {
      if (restoreFocus && previous instanceof HTMLElement && previous.isConnected) {
        previous.focus({ preventScroll: true });
      }
    };
  }, [dialogRef, restoreFocus]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing) return;
      const dialogs = document.querySelectorAll(MODAL_DIALOG_SELECTOR);
      if (dialogs[dialogs.length - 1] !== dialogRef.current) return;
      if (e.key === 'Escape') {
        e.preventDefault();
        onCloseRef.current();
        return;
      }
      if (trapTab && e.key === 'Tab') {
        const focusable = dialogRef.current?.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR);
        if (!focusable?.length) {
          e.preventDefault();
          return;
        }
        const first = focusable[0];
        const last = focusable[focusable.length - 1];
        if (
          e.shiftKey &&
          (document.activeElement === first || document.activeElement === dialogRef.current)
        ) {
          e.preventDefault();
          last.focus();
        } else if (!e.shiftKey && document.activeElement === last) {
          e.preventDefault();
          first.focus();
        }
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [dialogRef, trapTab]);
}

interface ModalProps {
  title: string;
  subtitle?: string;
  wide?: boolean;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
}

export function Modal({
  title,
  subtitle,
  wide,
  onClose,
  children,
  footer,
}: ModalProps) {
  const dialogRef = useRef<HTMLDivElement>(null);
  const titleId = useId();
  useDialogFocus(dialogRef, onClose);

  const node = (
    <div
      className="fixed inset-0 z-[900] flex items-center justify-center p-3 sm:p-6 bg-slate-950/38 backdrop-blur-[6px]"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={dialogRef}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className={`w-full ${
          wide ? 'max-w-[820px]' : 'max-w-[520px]'
        } max-h-[calc(100dvh-24px)] sm:max-h-[calc(100dvh-48px)] flex flex-col rounded-[20px] hd-sidebar overflow-hidden`}
        style={{ background: 'var(--surface-solid)', boxShadow: '0 24px 64px -20px rgba(15,23,42,0.34), var(--specular)' }}
      >
        <div className="flex items-start justify-between gap-3 px-6 pt-5 pb-3.5 border-b border-[var(--border)] shrink-0">
          <div className="min-w-0">
            <h2 id={titleId} className="text-base font-semibold tracking-tight m-0 truncate">
              {title}
            </h2>
            {subtitle && (
              <p className="text-xs text-[var(--fg-2)] m-0 mt-0.5 truncate">
                {subtitle}
              </p>
            )}
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭窗口"
            className="w-8 h-8 rounded-lg hover:bg-[var(--hover)] text-[var(--fg-2)] grid place-items-center shrink-0 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="flex-1 min-h-0 overflow-auto p-6">{children}</div>

        {footer && (
          <div className="flex flex-wrap items-center justify-end gap-2 px-6 py-3.5 border-t border-[var(--border)] bg-[var(--surface-2)]/75 shrink-0">
            {footer}
          </div>
        )}
      </div>
    </div>
  );

  return typeof document !== 'undefined' ? createPortal(node, document.body) : node;
}
