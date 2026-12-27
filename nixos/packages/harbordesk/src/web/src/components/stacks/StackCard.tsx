import type { ReactNode } from 'react';
import { Layers } from 'lucide-react';
import type { DemoStack } from '../../types';
import { StackStatusBadge } from './StackStatusBadge';

export function StackCard({
  stack,
  actions,
}: {
  stack: DemoStack;
  actions: ReactNode;
}) {
  return (
    <div className="rounded-xl border border-[var(--border)] p-4 bg-[var(--surface)] space-y-3 hover:border-[var(--selected-border)] transition-colors">
      <div className="flex items-start justify-between gap-2">
        <div className="flex items-center gap-2.5 min-w-0">
          <Layers className="w-4 h-4 text-[var(--accent)] shrink-0" />
          <div className="min-w-0">
            <div className="font-semibold text-sm truncate">{stack.name}</div>
            <div className="text-xs text-[var(--fg-2)] truncate">
              {stack.desc}
            </div>
          </div>
        </div>
        <StackStatusBadge status={stack.status} />
      </div>
      <div className="text-xs font-mono-num text-[var(--fg-2)]">
        {stack.services} 服务 · {stack.cpu} / {stack.mem}
      </div>
      {actions}
    </div>
  );
}
