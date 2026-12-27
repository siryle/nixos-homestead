import type { ReactNode } from 'react';
import { Layers } from 'lucide-react';
import type { DemoStack } from '../../types';
import { StackStatusBadge } from './StackStatusBadge';

export function StackCard({
  stack,
  actions,
  onOpen,
}: {
  stack: DemoStack;
  actions: ReactNode;
  onOpen?: () => void;
}) {
  return (
    <div className="rounded-xl border border-[var(--border)] p-4 bg-[var(--surface)] space-y-3 hover:border-[var(--selected-border)] transition-colors">
      <div className="flex items-start justify-between gap-2">
        <div className="flex items-center gap-2.5 min-w-0">
          <Layers className="w-4 h-4 text-[var(--accent)] shrink-0" />
          <div className="min-w-0">
            {onOpen ? (
              <button
                type="button"
                onClick={onOpen}
                className="block max-w-full font-semibold text-sm truncate text-left hover:text-[var(--accent)] cursor-pointer transition-colors"
              >
                {stack.name}
              </button>
            ) : (
              <div className="font-semibold text-sm truncate">{stack.name}</div>
            )}
            <div className="text-xs text-[var(--fg-2)] truncate">
              {stack.desc}
            </div>
          </div>
        </div>
        <StackStatusBadge status={stack.status} />
      </div>
      {(stack.hasUpdate || stack.blacklisted) && (
        <div className="flex flex-wrap items-center gap-1.5">
          {stack.hasUpdate && (
            <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--warning-soft)] text-[var(--warning)]">
              有更新
            </span>
          )}
          {stack.blacklisted && (
            <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--accent-soft)] text-[var(--accent)]">
              已排除自动更新
            </span>
          )}
        </div>
      )}
      <div className="text-xs font-mono-num text-[var(--fg-2)]">
        {stack.services} 服务 · {stack.cpu} / {stack.mem}
      </div>
      {actions}
    </div>
  );
}
