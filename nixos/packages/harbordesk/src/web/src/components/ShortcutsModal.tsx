import { Keyboard } from 'lucide-react';
import { buttonClass } from './ManagementUI';
import { Modal } from './Modal';

export interface ShortcutItem {
  keys: string[];
  label: string;
  scope: string;
}

export const SHORTCUT_ITEMS: readonly ShortcutItem[] = [
  { keys: ['Ctrl+K', '⌘+K'], label: '命令面板与搜索', scope: '全局' },
  { keys: ['?'], label: '快捷键速查', scope: '全局' },
  { keys: ['Alt+Tab'], label: '切换窗口', scope: '桌面模式' },
  { keys: ['Alt+W'], label: '关闭当前窗口', scope: '桌面模式' },
  { keys: ['Ctrl+S'], label: '保存编辑器', scope: '代码 / 文本预览' },
  { keys: ['←', '→'], label: '快速预览切换', scope: '文件预览' },
  { keys: ['Esc'], label: '关闭弹窗', scope: '弹窗 / 菜单' },
];

export function ShortcutsModal({ onClose }: { onClose: () => void }) {
  return (
    <Modal
      title="快捷键速查"
      subtitle="HarborDesk 常用键盘快捷键列表"
      onClose={onClose}
      footer={
        <button type="button" className={buttonClass} onClick={onClose}>
          关闭
        </button>
      }
    >
      <div className="space-y-3 text-xs">
        <div className="flex items-center gap-2 text-[var(--fg-2)]">
          <Keyboard className="w-4 h-4 text-[var(--accent)] shrink-0" />
          <span>在输入框、代码编辑器或终端内按下单键快捷键不会触发全局操作。</span>
        </div>

        <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 divide-y divide-[var(--border)] overflow-hidden">
          {SHORTCUT_ITEMS.map((item) => (
            <div
              key={item.label}
              className="flex items-center justify-between gap-3 px-4 py-2.5"
            >
              <div className="min-w-0">
                <div className="font-medium text-[var(--fg)]">{item.label}</div>
                <div className="text-[11px] text-[var(--fg-3)] mt-0.5">{item.scope}</div>
              </div>
              <div className="flex flex-wrap items-center justify-end gap-1.5 shrink-0">
                {item.keys.map((k, idx) => (
                  <span key={k} className="inline-flex items-center gap-1">
                    {idx > 0 && (
                      <span className="text-[10.5px] text-[var(--fg-3)]">/</span>
                    )}
                    <kbd className="inline-flex items-center px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface)] text-[11px] font-mono-num text-[var(--fg)] shadow-[var(--shadow-sm)]">
                      {k}
                    </kbd>
                  </span>
                ))}
              </div>
            </div>
          ))}
        </div>
      </div>
    </Modal>
  );
}
