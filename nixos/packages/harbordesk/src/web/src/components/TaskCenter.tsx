import { OpsPanel } from './OpsPanel';
import { useEffect, useRef, useState } from 'react';
import { FolderInput, Trash2, XCircle } from 'lucide-react';
import { request } from '../api';
import {
  formatTaskBytes,
  formatTaskSpeed,
  isTaskActive,
  isTransferTask,
  type WorkspaceTask,
} from '../lib/taskUtils';
import { ActionDialog, buttonClass } from './ManagementUI';
import { Modal } from './Modal';

export {
  formatTaskBytes,
  formatTaskSpeed,
  isTaskActive,
  isTransferTask,
  type WorkspaceTask,
};

const isActive = isTaskActive;

const STATUS_LABELS: Record<string, string> = {
  queued: '排队中',
  running: '执行中',
  success: '已完成',
  error: '失败',
  canceled: '已取消',
};

const SOURCE_LABELS: Record<string, string> = {
  files: '文件',
  containers: '容器',
  scripts: '脚本',
  backup: '备份',
  system: '工作台',
};

function statusBadgeClass(status: string): string {
  if (status === 'success') {
    return 'bg-[var(--success-soft)] text-[var(--success)]';
  }
  if (status === 'error') {
    return 'bg-[var(--danger-soft)] text-[var(--danger)]';
  }
  if (status === 'running' || status === 'queued') {
    return 'bg-[var(--accent-soft)] text-[var(--accent)]';
  }
  return 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]';
}

function formatTaskTime(raw: string): string {
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  return d.toLocaleString();
}

export function TasksView({
  admin,
  tasks,
  connected,
  initialTaskId,
  onClearInitialTask,
}: {
  admin: boolean;
  tasks: WorkspaceTask[];
  connected: boolean;
  initialTaskId: string | null;
  onClearInitialTask: () => void;
}) {
  const [selectedId, setSelectedId] = useState<string | null>(initialTaskId);
  const [detail, setDetail] = useState<WorkspaceTask | null>(null);
  const [statusFilter, setStatusFilter] = useState('all');
  const [sourceFilter, setSourceFilter] = useState('all');
  const [error, setError] = useState('');
  const [limits, setLimits] = useState<{ concurrent: number; rate: number } | null>(null);
  const selectedSummary = tasks.find((t) => t.id === selectedId) ?? null;
  async function control(task: WorkspaceTask, action: string) {
    try {
      const next = await request<{ id: string }>(
        `/api/harbordesk/tasks/${encodeURIComponent(task.id)}/${action}`,
        { method: 'POST', body: '{}' },
      );
      setSelectedId(next.id);
      setError('');
    } catch (e) {
      setError((e as Error).message);
    }
  }
  const [cancelTarget, setCancelTarget] = useState<WorkspaceTask | null>(null);

  useEffect(() => {
    if (initialTaskId) {
      setSelectedId(initialTaskId);
      setDetail(null);
      setError('');
      onClearInitialTask();
    }
  }, [initialTaskId, onClearInitialTask]);

  useEffect(() => {
    if (!selectedId && tasks.length > 0) {
      setSelectedId(tasks[0].id);
    }
  }, [selectedId, tasks]);

  useEffect(() => {
    let alive = true;
    setDetail(null);
    setError('');
    if (!selectedId) {
      return;
    }
    const stream = new EventSource(
      `/api/harbordesk/tasks/${encodeURIComponent(selectedId)}/stream`,
    );
    stream.addEventListener('task', (event) => {
      if (!alive) return;
      let task: WorkspaceTask;
      try {
        task = JSON.parse((event as MessageEvent).data) as WorkspaceTask;
      } catch {
        return;
      }
      if (task.id !== selectedId) return;
      setDetail(task);
      setError('');
      if (!isActive(task.status)) stream.close();
    });
    stream.onerror = () => {
      if (!alive) return;
      if (stream.readyState === EventSource.CLOSED) {
        setError('任务日志流已关闭');
        return;
      }
      // Verify whether the task still exists so deleted/cleared tasks (404) do not loop forever.
      void request<WorkspaceTask>(`/api/harbordesk/tasks/${encodeURIComponent(selectedId)}`)
        .then((task) => {
          if (!alive) return;
          setDetail(task);
          if (!isActive(task.status)) {
            stream.close();
            setError('');
          } else {
            setError('任务日志连接中断，正在重连…');
          }
        })
        .catch(() => {
          if (!alive) return;
          stream.close();
          setError('任务不存在或已清理');
        });
    };
    return () => { alive = false; stream.close(); };
  }, [selectedId]);

  const visible = tasks.filter(
    (t) =>
      (statusFilter === 'all' || t.status === statusFilter) &&
      (sourceFilter === 'all' || t.source === sourceFilter),
  );
  const runningCount = tasks.filter((t) => isActive(t.status)).length;
  const activeTask =
    detail && detail.id === selectedId ? detail : selectedSummary;

  return (
    <div className="flex flex-col h-full min-h-0">
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5">
          <h1 className="hd-page-title">任务中心</h1>
          <span
            className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium ${
              connected
                ? 'bg-[var(--success-soft)] text-[var(--success)]'
                : 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]'
            }`}
          >
            <span
              className={`w-1.5 h-1.5 rounded-full ${
                connected ? 'bg-[var(--success)]' : 'bg-[var(--fg-3)]'
              }`}
            />
            {connected ? (runningCount > 0 ? `${runningCount} 项执行中` : '实时同步') : '连接中'}
          </span>
        </div>
        {admin && (
          <button
            type="button"
            className={buttonClass}
            onClick={() =>
              void request<{ concurrent: number; rate: number }>('/api/harbordesk/tasks/limits')
                .then(setLimits)
                .catch((e) => setError(e.message))
            }
          >
            传输设置
          </button>
        )}
        <button
          type="button"
          className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
          onClick={() =>
            void request('/api/harbordesk/tasks/finished', {
              method: 'DELETE',
            })
              .then(() => {
                if (selectedSummary && !isActive(selectedSummary.status)) {
                  setSelectedId(null);
                  setDetail(null);
                }
                setError('');
              })
              .catch((e) => setError((e as Error).message))
          }
        >
          <Trash2 className="w-3.5 h-3.5" /> 清除已完成
        </button>
      </header>
      {admin && <details className="px-6 py-2 text-xs max-h-64 overflow-auto shrink-0"><summary className="cursor-pointer">维护窗口与告警</summary><OpsPanel view="schedule"/></details>}
      {limits && (
        <form
          className="flex flex-wrap items-center gap-4 px-6 py-2 text-xs"
          onSubmit={(e) => {
            e.preventDefault();
            void request('/api/harbordesk/tasks/limits', {
              method: 'POST',
              body: JSON.stringify(limits),
            })
              .then(() => setLimits(null))
              .catch((e) => setError(e.message));
          }}
        >
          <label>
            后台队列并发{' '}
            <input
              type="number"
              min={1}
              max={4}
              required
              className="w-14 ml-2"
              value={limits.concurrent}
              onChange={(e) => setLimits({ ...limits, concurrent: Number(e.target.value) })}
            />
          </label>
          <label>
            复制、移动、解压单任务限速（MiB/s）
            <input
              type="number"
              min={0}
              max={1024}
              required
              className="w-20 ml-2"
              value={limits.rate}
              onChange={(e) => setLimits({ ...limits, rate: Number(e.target.value) })}
            />
          </label>
          <span>0 不限速 · 重启后恢复默认</span>
          <button className={buttonClass}>应用</button>
          <button type="button" className={buttonClass} onClick={() => setLimits(null)}>
            关闭
          </button>
        </form>
      )}

      <div className="flex flex-wrap items-center justify-between gap-2 px-6 py-2 min-h-[48px] border-b border-[var(--border)] shrink-0">
        <div className="flex flex-wrap items-center gap-1">
          {(
            [
              ['all', '全部'],
              ['running', '执行中'],
              ['queued', '排队中'],
              ['success', '已完成'],
              ['error', '失败'],
              ['canceled', '已取消'],
            ] as const
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              onClick={() => setStatusFilter(id)}
              className={`px-3 py-1.5 rounded-full text-xs font-medium cursor-pointer transition-colors ${
                statusFilter === id
                  ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-semibold'
                  : 'text-[var(--fg-2)] hover:bg-[var(--hover)]'
              }`}
            >
              {label}
            </button>
          ))}
        </div>

        {admin && (
          <div className="inline-flex h-[30px] items-center p-0.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] text-xs">
            {(
              [
                ['all', '全部来源'],
                ['files', '文件'],
                ['containers', '容器'],
                ['scripts', '脚本'],
                ['backup', '备份'],
                ['system', '工作台'],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                onClick={() => setSourceFilter(id)}
                className={`h-full px-2.5 rounded-md cursor-pointer leading-none ${
                  sourceFilter === id
                    ? 'bg-[var(--surface)] text-[var(--accent)] font-semibold shadow-xs'
                    : 'text-[var(--fg-2)]'
                }`}
              >
                {label}
              </button>
            ))}
          </div>
        )}
      </div>

      <div className="flex-1 min-h-0 grid grid-cols-1 lg:grid-cols-[340px_1fr] overflow-hidden">
        {/* Left: Task list */}
        <aside className="min-h-0 overflow-auto [scrollbar-gutter:stable] border-b lg:border-b-0 lg:border-r border-[var(--border)] p-4 space-y-2">
          {visible.map((task) => {
            const selected = selectedId === task.id;
            return (
              <button
                key={task.id}
                type="button"
                onClick={() => {
                  setSelectedId(task.id);
                  setDetail(null);
                  setError('');
                }}
                className={`block w-full text-left p-3.5 rounded-xl border transition-colors cursor-pointer ${
                  selected
                    ? 'bg-[var(--selected)] border-[var(--selected-border)]'
                    : 'bg-[var(--surface)] border-[var(--border)] hover:bg-[var(--hover)]/65'
                }`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="text-[13px] font-semibold leading-snug break-words min-w-0">
                    {task.title}
                  </div>
                  <span
                    className={`px-2 py-0.5 rounded-full text-[10.5px] font-medium shrink-0 ${statusBadgeClass(task.status)}`}
                  >
                    {task.paused ? '已暂停' : (STATUS_LABELS[task.status] ?? task.status)}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-2 mt-2 text-[11px] text-[var(--fg-3)] font-mono-num">
                  <span>{SOURCE_LABELS[task.source] ?? task.source}</span>
                  <span>{formatTaskTime(task.createdAt)}</span>
                </div>
                {isActive(task.status) && (task.progress > 0 || isTransferTask(task)) && (
                  <div className="mt-2 space-y-1">
                    <div className="h-1.5 rounded-full bg-[var(--hover)] overflow-hidden">
                      <div
                        className={`h-full rounded-full bg-gradient-to-r from-blue-600 to-sky-400 transition-[width] duration-300 ${
                          task.progress > 0 ? '' : 'hd-progress-indeterminate'
                        }`}
                        style={
                          task.progress > 0
                            ? { width: `${Math.min(100, task.progress)}%` }
                            : undefined
                        }
                      />
                    </div>
                    {(task.progress > 0 || (task.totalBytes ?? 0) > 0) && (
                      <div className="flex items-center justify-between gap-2 text-[10.5px] font-mono-num text-[var(--fg-3)]">
                        <span>
                          {formatTaskBytes(task) ||
                            (task.status === 'queued' ? '等待开始' : '处理中')}
                          {formatTaskSpeed(task) ? ` · ${formatTaskSpeed(task)}` : ''}
                        </span>
                        <span>{Math.min(100, Math.round(task.progress))}%</span>
                      </div>
                    )}
                  </div>
                )}
              </button>
            );
          })}
          {!visible.length && (
            <div className="py-16 text-center text-xs text-[var(--fg-3)]">暂无符合条件的任务</div>
          )}
        </aside>

        {/* Right: Log console */}
        <section className="flex flex-col min-h-0 p-5 gap-3 overflow-hidden">
          {error && (
            <p
              role="alert"
              className="m-0 rounded-xl border border-[var(--danger)]/30 bg-[var(--danger-soft)] px-3.5 py-2 text-xs text-[var(--danger)] shrink-0"
            >
              {error}
            </p>
          )}
          <div className="flex flex-wrap items-center justify-between gap-2 shrink-0">
            <div className="min-w-0">
              <div className="text-sm font-semibold truncate">
                {activeTask ? activeTask.title : '任务日志'}
              </div>
              {activeTask && (
                <div className="text-[11px] text-[var(--fg-3)] font-mono-num mt-0.5">
                  {SOURCE_LABELS[activeTask.source] ?? activeTask.source} ·{' '}
                  {STATUS_LABELS[activeTask.status] ?? activeTask.status}
                  {isActive(activeTask.status) && activeTask.progress > 0
                    ? ` · ${activeTask.progress.toFixed(0)}%`
                    : ''}
                  {activeTask.finishedAt
                    ? ` · 结束于 ${formatTaskTime(activeTask.finishedAt)}`
                    : ''}
                </div>
              )}
            </div>
            {!!activeTask?.itemCount && (
              <span className="text-xs">
                {activeTask.doneItems ?? 0} / {activeTask.itemCount} 项
              </span>
            )}
            {activeTask?.canPause && (
              <button
                type="button"
                className={buttonClass}
                onClick={() => void control(activeTask, activeTask.paused ? 'resume' : 'pause')}
              >
                {activeTask.paused ? '继续' : '暂停'}
              </button>
            )}
            {activeTask?.canRetry && selectedSummary?.canRetry && (
              <button
                type="button"
                className={buttonClass}
                onClick={() => void control(activeTask, 'retry')}
              >
                重试未完成项
              </button>
            )}
            {activeTask?.canCancel && (
              <button
                type="button"
                onClick={() => setCancelTarget(activeTask)}
                className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs font-medium cursor-pointer"
              >
                <XCircle className="w-3.5 h-3.5" /> 取消任务
              </button>
            )}
          </div>
          <pre className="flex-1 min-h-0 overflow-auto rounded-2xl border border-slate-800 bg-slate-950 p-5 text-xs font-mono-num leading-relaxed text-slate-200 whitespace-pre-wrap break-words m-0">
            {detail && detail.id === selectedId
              ? detail.output || '（无日志输出）'
              : selectedId
                ? '正在等待任务日志…'
                : '从左侧选择任务以查看实时日志'}
          </pre>
        </section>
      </div>

      {cancelTarget && (
        <ActionDialog
          title="终止任务"
          danger
          message="将取消排队任务或中止执行中的操作，请在终止后核对实际资源状态。"
          onClose={() => setCancelTarget(null)}
          onSubmit={async () => {
            await request(`/api/harbordesk/tasks/${encodeURIComponent(cancelTarget.id)}/cancel`, {
              method: 'POST',
              body: '{}',
            });
          }}
        />
      )}
    </div>
  );
}

export function TaskDialog({
  taskId,
  onClose,
  onOpenTaskCenter,
}: {
  taskId: string;
  onClose: () => void;
  onOpenTaskCenter?: () => void;
}) {
  const [task, setTask] = useState<WorkspaceTask | null>(null);
  const [error, setError] = useState('');
  const [confirmCancel, setConfirmCancel] = useState(false);
  const preRef = useRef<HTMLPreElement>(null);

  useEffect(() => {
    let alive = true;
    let timer: number | undefined;
    let source: EventSource | null = null;
    const encoded = encodeURIComponent(taskId);
    setTask(null);
    setError('');
    setConfirmCancel(false);

    const handleTask = (next: WorkspaceTask) => {
      if (!alive || next.id !== taskId) return;
      setTask(next);
      setError('');
      if (!isActive(next.status)) {
        source?.close();
        source = null;
        window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
      }
    };

    const poll = async () => {
      try {
        const next = await request<WorkspaceTask>(
          `/api/harbordesk/tasks/${encoded}`,
        );
        handleTask(next);
        if (alive && isActive(next.status)) {
          timer = window.setTimeout(() => void poll(), 800);
        }
      } catch (e) {
        if (alive) {
          const msg = e instanceof Error ? e.message : String(e);
          setError(msg);
          if (!/404|403|401|不存在|未登录/.test(msg)) {
            timer = window.setTimeout(() => void poll(), 3000);
          }
        }
      }
    };

    if (typeof EventSource !== 'undefined') {
      source = new EventSource(`/api/harbordesk/tasks/${encoded}/stream`);
      source.addEventListener('task', (event) => {
        try {
          handleTask(
            JSON.parse((event as MessageEvent).data) as WorkspaceTask,
          );
        } catch {
          /* ignore malformed event */
        }
      });
      source.onerror = () => {
        source?.close();
        source = null;
        if (alive) void poll();
      };
    } else {
      void poll();
    }

    return () => {
      alive = false;
      window.clearTimeout(timer);
      source?.close();
    };
  }, [taskId]);

  useEffect(() => {
    if (preRef.current) {
      preRef.current.scrollTop = preRef.current.scrollHeight;
    }
  }, [task?.output]);

  const active = !task || isActive(task.status);
  const transfer = Boolean(task && isTransferTask(task));
  const pct = task
    ? task.status === 'success'
      ? 100
      : Math.max(0, Math.min(100, Math.round(task.progress || 0)))
    : 0;
  const bytesText = task ? formatTaskBytes(task) : '';
  const speedText = task ? formatTaskSpeed(task) : '';
  const statusText =
    task?.status === 'success'
      ? '操作已完成'
      : task?.status === 'error'
        ? '操作失败，请检查输出'
        : task?.status === 'canceled'
          ? '任务已取消'
          : task?.status === 'queued'
            ? '已加入队列，等待执行…'
            : '正在执行操作…';

  return (
    <>
      <Modal
        title={task?.title || '任务详情'}
        subtitle={
          active
            ? '你可以点击「在后台继续」或关闭窗口，进度会保留在桌面顶端显示。'
            : '任务已结束。'
        }
        wide={!transfer}
        onClose={onClose}
        footer={
          <>
            {onOpenTaskCenter && (
              <button
                type="button"
                onClick={onOpenTaskCenter}
                className={`${buttonClass} mr-auto`}
              >
                前往任务中心
              </button>
            )}
            {task && isActive(task.status) && task.canCancel && (
              <button
                type="button"
                onClick={() => setConfirmCancel(true)}
                className="inline-flex items-center gap-1.5 rounded-[10px] border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-3.5 py-2 text-xs font-medium text-[var(--danger)] hover:brightness-95 cursor-pointer"
              >
                <XCircle className="w-3.5 h-3.5" /> 终止任务
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              className="rounded-[10px] bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] px-4 py-2 text-xs font-semibold text-white cursor-pointer transition-colors"
            >
              {active ? '在后台继续' : '完成'}
            </button>
          </>
        }
      >
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-xs">
              <span
                className={`inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full text-[11px] font-medium ${statusBadgeClass(
                  task?.status ?? 'running',
                )}`}
              >
                {active && (
                  <span className="w-1.5 h-1.5 rounded-full bg-current animate-pulse" />
                )}
                {STATUS_LABELS[task?.status ?? 'running'] ?? task?.status}
              </span>
              <span className="font-medium text-[var(--fg)]">{statusText}</span>
            </div>
            {task?.createdAt && (
              <time className="text-[11px] font-mono-num text-[var(--fg-3)]">
                {formatTaskTime(task.createdAt)}
              </time>
            )}
          </div>
          {error && (
            <p role="alert" className="m-0 text-xs text-[var(--danger)]">
              {error}
            </p>
          )}
          {transfer && task ? (
            <div className="rounded-[14px] border border-[var(--border)] bg-[var(--surface-2)]/55 p-4 space-y-3">
              <div className="flex items-start justify-between gap-3">
                <div className="flex items-start gap-2 min-w-0 text-xs text-[var(--fg-2)]">
                  <FolderInput className="w-4 h-4 text-[var(--accent)] shrink-0 mt-0.5" />
                  <div className="min-w-0 font-medium text-[var(--fg)] whitespace-pre-wrap break-all leading-relaxed">
                    {task.output || task.title}
                  </div>
                </div>
                <span className="text-sm font-semibold font-mono-num text-[var(--fg)] shrink-0">
                  {active && pct === 0 ? '准备中' : `${pct}%`}
                </span>
              </div>
              <div
                role="progressbar"
                aria-label="传输进度"
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={active && pct === 0 ? undefined : pct}
                className="h-2.5 rounded-full bg-[var(--hover)] overflow-hidden"
              >
                <div
                  className={`h-full rounded-full transition-[width] duration-300 ${
                    task.status === 'success'
                      ? 'bg-[var(--success)]'
                      : task.status === 'error'
                        ? 'bg-[var(--danger)]'
                        : task.status === 'canceled'
                          ? 'bg-[var(--fg-3)]'
                          : active && pct === 0
                            ? 'bg-gradient-to-r from-blue-600 to-sky-400 hd-progress-indeterminate'
                            : 'bg-gradient-to-r from-blue-600 to-sky-400'
                  }`}
                  style={
                    active && pct === 0 ? undefined : { width: `${pct}%` }
                  }
                />
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] font-mono-num text-[var(--fg-2)]">
                <span>
                  {bytesText ||
                    (task.status === 'success'
                      ? '已完成'
                      : task.status === 'queued'
                        ? '正在排队等待处理…'
                        : '正在计算或执行文件操作…')}
                </span>
                {speedText && (
                  <span className="text-[var(--accent)] font-medium">
                    {speedText}
                  </span>
                )}
              </div>
              {task.status === 'error' && task.output && (
                <pre
                  role="alert"
                  className="m-0 rounded-xl border border-[var(--danger)]/30 bg-[var(--danger-soft)] p-3 text-xs font-mono-num text-[var(--danger)] whitespace-pre-wrap break-words"
                >
                  {task.output}
                </pre>
              )}
            </div>
          ) : (
            <pre
              ref={preRef}
              tabIndex={0}
              className="min-h-[260px] max-h-[56vh] overflow-auto rounded-[14px] border border-[var(--border)] bg-[var(--code-bg)] p-4 text-xs font-mono-num leading-relaxed text-slate-200 whitespace-pre-wrap break-words m-0"
            >
              {task?.output || '正在连接任务输出…'}
              {task?.status === 'running' && (
                <span className="inline-block w-1.5 h-3.5 ml-1 align-middle bg-[var(--accent)] animate-pulse" />
              )}
            </pre>
          )}
        </div>
      </Modal>
      {confirmCancel && task && (
        <ActionDialog
          title={`终止任务「${task.title}」？`}
          danger
          message={
            task.status === 'queued'
              ? '将把该任务移出等待队列并标记为已终止。'
              : '将立即中止正在执行的任务及底层 Docker 命令，请确认当前状态。'
          }
          label="确认终止"
          onClose={() => setConfirmCancel(false)}
          onSubmit={async () => {
            await request(
              `/api/harbordesk/tasks/${encodeURIComponent(task.id)}/cancel`,
              { method: 'POST', body: '{}' },
            );
          }}
        />
      )}
    </>
  );
}
