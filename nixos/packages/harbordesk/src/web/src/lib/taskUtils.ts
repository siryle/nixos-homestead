import { formatBytes } from './format';

export interface WorkspaceTask {
  id: string;
  source: string;
  type?: string;
  title: string;
  status: string;
  createdAt: string;
  finishedAt?: string;
  progress: number;
  doneBytes?: number;
  totalBytes?: number;
  speedBps?: number;
  output?: string;
  canCancel: boolean;
  paused?: boolean;
  canPause?: boolean;
  canRetry?: boolean;
  doneItems?: number;
  itemCount?: number;
}

export const isTaskActive = (status: string) =>
  status === 'queued' || status === 'running';

export function isTransferTask(task: WorkspaceTask): boolean {
  return (
    task.type === 'copy' ||
    task.type === 'move' ||
    task.type === 'extract' ||
    task.type === 'download' ||
    task.type === 'upload' ||
    (task.source === 'files' && (!task.type || (task.totalBytes ?? 0) > 0))
  );
}

export function formatTaskBytes(task: WorkspaceTask): string {
  const total = task.totalBytes ?? 0;
  const done = task.doneBytes ?? 0;
  if (total <= 0) return done > 0 ? formatBytes(done) : '';
  return `${formatBytes(Math.min(done, total))} / ${formatBytes(total)}`;
}

export function formatTaskSpeed(task: WorkspaceTask): string {
  if (task.paused) return '已暂停';
  const speed = task.speedBps ?? 0;
  if (speed <= 0 || !isTaskActive(task.status)) return '';
  const seconds = Math.ceil(((task.totalBytes ?? 0) - (task.doneBytes ?? 0)) / speed);
  const eta = seconds > 60 ? `${Math.ceil(seconds / 60)} 分钟` : `${seconds} 秒`;
  return `${formatBytes(speed)}/s` + (seconds > 0 ? ` · 约剩 ${eta}` : '');
}
