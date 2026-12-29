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
}

export const isTaskActive = (status: string) =>
  status === 'queued' || status === 'running';

export function isTransferTask(task: WorkspaceTask): boolean {
  return (
    task.type === 'copy' ||
    task.type === 'move' ||
    task.type === 'extract' ||
    (task.source === 'files' && (!task.type || (task.totalBytes ?? 0) > 0))
  );
}

export function formatTaskBytes(task: WorkspaceTask): string {
  const total = task.totalBytes ?? 0;
  const done = task.doneBytes ?? 0;
  if (total <= 0) return '';
  return `${formatBytes(Math.min(done, total))} / ${formatBytes(total)}`;
}

export function formatTaskSpeed(task: WorkspaceTask): string {
  const speed = task.speedBps ?? 0;
  if (speed <= 0 || !isTaskActive(task.status)) return '';
  return `${formatBytes(speed)}/s`;
}
