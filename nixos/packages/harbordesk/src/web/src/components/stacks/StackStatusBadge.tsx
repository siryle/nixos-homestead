import type { DemoStack } from '../../types';

export function StackStatusBadge({ status }: { status: DemoStack['status'] }) {
  if (status === 'partial') {
    return <span className="text-xs text-[var(--warning)]">部分运行</span>;
  }
  if (status === 'running') {
    return (
      <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium bg-[var(--success-soft)] text-[var(--success)]">
        <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)]" /> 运行中
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
      <span className="w-1.5 h-1.5 rounded-full bg-[var(--fg-3)]" />
      {status === 'stopped' ? '已停止' : '非活动'}
    </span>
  );
}
