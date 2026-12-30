import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import {
  Clock,
  Download,
  Edit3,
  FileText,
  Play,
  Plus,
  RefreshCw,
  Square,
  TerminalSquare,
  Trash2,
  Zap,
} from 'lucide-react';
import { request } from '../api';
import { describeCron } from '../cron';
import { formatBytes, formatTime } from '../lib/format';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';
import { ScheduleField } from './ScheduleField';

const CodeEditor = lazy(() =>
  import('./CodeEditor').then((m) => ({ default: m.CodeEditor })),
);

export interface UserScriptItem {
  id: string;
  name: string;
  description: string;
  script: string;
  createdAt: string;
  updatedAt: string;
  lastRun?: string;
  lastStatus?: 'running' | 'success' | 'error' | 'canceled' | string;
  lastExitCode?: number;
  lastDurationMs?: number;
  lastTaskId?: string;
  schedule?: string;
  lastScheduledAt?: string;
  nextRun?: string;
  running: boolean;
  hasLog: boolean;
  logSize: number;
}

interface ScriptLogResponse {
  content: string;
  size: number;
  truncated: boolean;
  running: boolean;
  updatedAt?: string;
}

const SCRIPT_TEMPLATES = [
  {
    label: '空白脚本',
    content: '#!/usr/bin/env bash\nset -euo pipefail\n\necho "Hello from HarborDesk"\n',
  },
  {
    label: '系统与磁盘状态',
    content:
      '#!/usr/bin/env bash\nset -euo pipefail\n\necho "时间: $(date)"\nuname -a\necho ""\ndf -h\n',
  },
  {
    label: '清理 Docker 悬空资源',
    content:
      '#!/usr/bin/env bash\nset -euo pipefail\n\necho "清理前磁盘："\ndf -h /\ndocker image prune -f\ndocker builder prune -f\necho "清理完成"\n',
  },
] as const;

function formatDuration(ms?: number): string {
  if (!ms || ms <= 0) return '—';
  if (ms < 1000) return `${ms} ms`;
  const sec = ms / 1000;
  if (sec < 60) return `${sec.toFixed(sec < 10 ? 1 : 0)} s`;
  const min = Math.floor(sec / 60);
  const rem = Math.round(sec % 60);
  return `${min}m ${rem}s`;
}

function scheduleLabel(schedule?: string): string {
  const s = (schedule ?? '').trim();
  if (!s || s === 'off') return '';
  if (s === 'daily') return '每日';
  if (s === 'weekly') return '每周';
  return describeCron(s) || s;
}

function statusMeta(item: UserScriptItem): { label: string; cls: string } {
  if (item.running || item.lastStatus === 'running') {
    return {
      label: '运行中',
      cls: 'bg-[var(--accent-soft)] text-[var(--accent)]',
    };
  }
  if (item.lastStatus === 'success') {
    return {
      label: '成功',
      cls: 'bg-[var(--success-soft)] text-[var(--success)]',
    };
  }
  if (item.lastStatus === 'error') {
    return {
      label: '失败',
      cls: 'bg-[var(--danger-soft)] text-[var(--danger)]',
    };
  }
  if (item.lastStatus === 'canceled') {
    return {
      label: '已中止',
      cls: 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]',
    };
  }
  return {
    label: '未运行',
    cls: 'bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]',
  };
}

export function ScriptsView({ onToast }: { onToast: (msg: string) => void }) {
  const windowVisible = useWindowVisible();
  const [items, setItems] = useState<UserScriptItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [busyId, setBusyId] = useState<string | null>(null);

  const [editorTarget, setEditorTarget] = useState<UserScriptItem | 'new' | null>(
    null,
  );
  const [scheduleTarget, setScheduleTarget] = useState<UserScriptItem | null>(
    null,
  );
  const [runTarget, setRunTarget] = useState<UserScriptItem | null>(null);
  const [logTarget, setLogTarget] = useState<UserScriptItem | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<UserScriptItem | null>(null);
  const refreshTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (refreshTimerRef.current !== null) {
        window.clearTimeout(refreshTimerRef.current);
      }
    };
  }, []);

  const loadScripts = useCallback(async (quiet = false) => {
    if (!quiet) setLoading(true);
    try {
      const list = await request<UserScriptItem[]>('/api/harbordesk/scripts');
      setItems(Array.isArray(list) ? list : []);
      setError('');
    } catch (e) {
      setError((e as Error).message);
    } finally {
      if (!quiet) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadScripts();
  }, [loadScripts]);

  const anyRunning = items.some((s) => s.running);
  useVisibilityPoll(() => void loadScripts(true), 2000, anyRunning && windowVisible);

  const handleRunBackground = async (item: UserScriptItem) => {
    setBusyId(item.id);
    try {
      await request(
        `/api/harbordesk/scripts/${encodeURIComponent(item.id)}/run`,
        {
          method: 'POST',
          body: '{}',
        },
      );
      onToast(`已在后台启动「${item.name}」`);
      await loadScripts(true);
    } catch (e) {
      onToast(`启动失败：${(e as Error).message}`);
    } finally {
      setBusyId(null);
    }
  };

  const handleStop = async (item: UserScriptItem) => {
    setBusyId(item.id);
    try {
      await request(
        `/api/harbordesk/scripts/${encodeURIComponent(item.id)}/stop`,
        {
          method: 'POST',
          body: '{}',
        },
      );
      onToast(`已发送中止信号「${item.name}」`);
      await loadScripts(true);
    } catch (e) {
      onToast(`停止失败：${(e as Error).message}`);
    } finally {
      setBusyId(null);
    }
  };

  const handleRefreshQuiet = useCallback(() => {
    void loadScripts(true);
  }, [loadScripts]);

  const runningCount = items.filter((s) => s.running).length;
  const activeLogScript = logTarget
    ? (items.find((s) => s.id === logTarget.id) ?? logTarget)
    : null;

  return (
    <div className="flex flex-col h-full min-h-0">
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5">
          <h1 className="hd-page-title">用户脚本</h1>
          <span
            className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium font-mono-num ${
              runningCount > 0
                ? 'bg-[var(--accent-soft)] text-[var(--accent)]'
                : 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]'
            }`}
          >
            {runningCount > 0 && (
              <span className="w-1.5 h-1.5 rounded-full bg-[var(--accent)] animate-pulse" />
            )}
            {runningCount > 0 ? `${runningCount} 运行中` : `${items.length} 个脚本`}
          </span>
        </div>

        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => void loadScripts()}
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
          >
            <RefreshCw className="w-3.5 h-3.5" /> 刷新
          </button>
          <button
            type="button"
            onClick={() => setEditorTarget('new')}
            className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer transition-colors active:scale-[0.975]"
          >
            <Plus className="w-3.5 h-3.5" /> 新建脚本
          </button>
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto [scrollbar-gutter:stable] p-6">
        {error && (
          <div
            role="alert"
            className="mb-4 rounded-xl border border-[var(--danger)]/30 bg-[var(--danger-soft)] px-4 py-2.5 text-xs text-[var(--danger)]"
          >
            {error}
          </div>
        )}

        {loading && items.length === 0 ? (
          <div className="py-20 text-center text-xs text-[var(--fg-3)]">
            正在加载脚本列表…
          </div>
        ) : items.length === 0 ? (
          <div className="rounded-2xl border border-dashed border-[var(--border)] bg-[var(--surface)]/50 py-20 px-6 flex flex-col items-center justify-center text-center gap-3">
            <div className="w-11 h-11 rounded-2xl bg-[var(--accent-soft)] text-[var(--accent)] grid place-items-center">
              <TerminalSquare className="w-5 h-5" />
            </div>
            <div className="text-sm font-semibold">暂无用户脚本</div>
            <button
              type="button"
              onClick={() => setEditorTarget('new')}
              className="mt-1 inline-flex items-center gap-1 h-8 px-3 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer transition-colors"
            >
              <Plus className="w-3.5 h-3.5" /> 新建脚本
            </button>
          </div>
        ) : (
          <div className="rounded-[14px] hd-card overflow-hidden">
            <div className="overflow-x-auto">
              <table className="w-full text-left border-collapse text-xs">
                <thead>
                  <tr className="border-b border-[var(--border)] bg-[var(--surface-2)]/65 text-[11px] font-semibold text-[var(--fg-2)]">
                    <th className="py-2.5 px-4">脚本</th>
                    <th className="py-2.5 px-3 w-[160px]">定时计划</th>
                    <th className="py-2.5 px-3 w-[88px]">状态</th>
                    <th className="py-2.5 px-3 w-[170px]">最近运行</th>
                    <th className="py-2.5 px-3 w-[96px]">耗时 / 退出</th>
                    <th className="py-2.5 px-4 text-left w-px whitespace-nowrap">
                      操作
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border)]">
                  {items.map((item) => {
                    const meta = statusMeta(item);
                    const isBusy = busyId === item.id;
                    const sched = scheduleLabel(item.schedule);
                    return (
                      <tr
                        key={item.id}
                        className="hover:bg-[var(--hover)]/45 transition-colors"
                      >
                        <td className="py-3 px-4 min-w-[180px]">
                          <div className="font-semibold text-[13px] text-[var(--fg)] leading-snug">
                            {item.name}
                          </div>
                          {item.description && (
                            <div className="text-[11.5px] text-[var(--fg-3)] mt-0.5 line-clamp-1">
                              {item.description}
                            </div>
                          )}
                        </td>
                        <td className="py-3 px-3 whitespace-nowrap">
                          <button
                            type="button"
                            onClick={() => setScheduleTarget(item)}
                            title="设置定时运行"
                            className="inline-flex flex-col items-start text-left cursor-pointer group"
                          >
                            {sched ? (
                              <>
                                <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-medium bg-[var(--accent-soft)] text-[var(--accent)] group-hover:brightness-95">
                                  <Clock className="w-3 h-3" /> {sched}
                                </span>
                                {item.nextRun && (
                                  <span className="text-[10.5px] font-mono-num text-[var(--fg-3)] mt-0.5 pl-0.5 truncate max-w-[148px]">
                                    下次 {item.nextRun.replace(/ \(UTC.*\)$/, '')}
                                  </span>
                                )}
                              </>
                            ) : (
                              <span className="inline-flex items-center gap-1 text-[11px] text-[var(--fg-3)] group-hover:text-[var(--fg)]">
                                <Clock className="w-3 h-3" /> 未设置
                              </span>
                            )}
                          </button>
                        </td>
                        <td className="py-3 px-3 whitespace-nowrap">
                          <span
                            className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium ${meta.cls}`}
                          >
                            {item.running && (
                              <span className="w-1.5 h-1.5 rounded-full bg-[var(--accent)] animate-pulse" />
                            )}
                            {meta.label}
                          </span>
                        </td>
                        <td className="py-3 px-3 font-mono-num text-[11.5px] text-[var(--fg-2)] whitespace-nowrap">
                          {formatTime(item.lastRun)}
                        </td>
                        <td className="py-3 px-3 font-mono-num text-[11.5px] text-[var(--fg-2)] whitespace-nowrap">
                          {item.running
                            ? '运行中'
                            : item.lastRun
                              ? `${formatDuration(item.lastDurationMs)}${
                                  item.lastExitCode !== undefined
                                    ? ` · ${item.lastExitCode}`
                                    : ''
                                }`
                              : '—'}
                        </td>
                        <td className="py-3 px-4 text-left w-px whitespace-nowrap">
                          <div className="inline-flex items-center justify-start gap-1.5">
                            {item.running ? (
                              <button
                                type="button"
                                disabled={isBusy}
                                onClick={() => void handleStop(item)}
                                className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-[11.5px] font-medium hover:opacity-90 cursor-pointer disabled:opacity-40"
                              >
                                <Square className="w-3 h-3 fill-current" /> 停止
                              </button>
                            ) : (
                              <>
                                <button
                                  type="button"
                                  disabled={isBusy}
                                  title="在弹窗前台运行，关闭窗口即中断"
                                  onClick={() => setRunTarget(item)}
                                  className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-[11.5px] font-medium cursor-pointer disabled:opacity-40 transition-colors"
                                >
                                  <Zap className="w-3 h-3" /> 立即运行
                                </button>
                                <button
                                  type="button"
                                  disabled={isBusy}
                                  title="在后台运行并记入任务中心"
                                  onClick={() => void handleRunBackground(item)}
                                  className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg bg-[var(--accent-soft)] text-[var(--accent)] text-[11.5px] font-medium hover:brightness-95 cursor-pointer disabled:opacity-40"
                                >
                                  <Play className="w-3 h-3 fill-current" /> 后台
                                </button>
                              </>
                            )}

                            <button
                              type="button"
                              disabled={item.running}
                              title={item.running ? '运行中不可编辑' : '编辑脚本'}
                              onClick={() => setEditorTarget(item)}
                              className="inline-flex items-center justify-center w-7 h-7 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] cursor-pointer disabled:opacity-40"
                            >
                              <Edit3 className="w-3 h-3" />
                            </button>

                            <button
                              type="button"
                              title="查看日志"
                              onClick={() => setLogTarget(item)}
                              className="inline-flex items-center justify-center w-7 h-7 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] cursor-pointer"
                            >
                              <FileText className="w-3 h-3" />
                            </button>

                            {item.hasLog ? (
                              <a
                                href={`/api/harbordesk/scripts/${encodeURIComponent(item.id)}/log?download=1`}
                                download
                                title={`下载日志 (${formatBytes(item.logSize)})`}
                                className="inline-flex items-center justify-center w-7 h-7 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)]"
                              >
                                <Download className="w-3 h-3" />
                              </a>
                            ) : (
                              <span
                                title="暂无日志"
                                className="inline-flex items-center justify-center w-7 h-7 rounded-lg border border-[var(--border)]/60 text-[var(--fg-3)] opacity-40"
                              >
                                <Download className="w-3 h-3" />
                              </span>
                            )}

                            <button
                              type="button"
                              disabled={item.running}
                              title={item.running ? '运行中不可删除' : '删除脚本'}
                              onClick={() => setDeleteTarget(item)}
                              className="inline-flex items-center justify-center w-7 h-7 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)] hover:border-[var(--danger)]/30 cursor-pointer disabled:opacity-40"
                            >
                              <Trash2 className="w-3 h-3" />
                            </button>
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </div>
        )}
      </div>

      {editorTarget && (
        <ScriptEditorModal
          initial={editorTarget === 'new' ? null : editorTarget}
          onClose={() => setEditorTarget(null)}
          onSaved={async (msg) => {
            setEditorTarget(null);
            onToast(msg);
            await loadScripts(true);
          }}
        />
      )}

      {scheduleTarget && (
        <ScriptScheduleModal
          script={scheduleTarget}
          onClose={() => setScheduleTarget(null)}
          onSaved={async (msg) => {
            setScheduleTarget(null);
            onToast(msg);
            await loadScripts(true);
          }}
        />
      )}

      {runTarget && (
        <ScriptForegroundRunModal
          script={runTarget}
          onClose={() => {
            setRunTarget(null);
            if (refreshTimerRef.current !== null) {
              window.clearTimeout(refreshTimerRef.current);
            }
            refreshTimerRef.current = window.setTimeout(() => {
              refreshTimerRef.current = null;
              void loadScripts(true);
            }, 200);
          }}
        />
      )}

      {activeLogScript && (
        <ScriptLogModal
          script={activeLogScript}
          onClose={() => setLogTarget(null)}
          onChanged={handleRefreshQuiet}
          onToast={onToast}
        />
      )}

      {deleteTarget && (
        <ActionDialog
          title="删除用户脚本"
          danger
          label="删除"
          message={`确认删除脚本「${deleteTarget.name}」及其运行日志？此操作不可撤销。`}
          onClose={() => setDeleteTarget(null)}
          onSubmit={async () => {
            await request(
              `/api/harbordesk/scripts/${encodeURIComponent(deleteTarget.id)}`,
              { method: 'DELETE' },
            );
            onToast(`已删除脚本「${deleteTarget.name}」`);
            await loadScripts(true);
          }}
        />
      )}
    </div>
  );
}

function ScriptScheduleModal({
  script,
  onClose,
  onSaved,
}: {
  script: UserScriptItem;
  onClose: () => void;
  onSaved: (msg: string) => Promise<void>;
}) {
  const [schedule, setSchedule] = useState(script.schedule || 'off');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const handleSave = async () => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await request(
        `/api/harbordesk/scripts/${encodeURIComponent(script.id)}/schedule`,
        {
          method: 'PUT',
          body: JSON.stringify({ schedule }),
        },
      );
      await onSaved(
        schedule === 'off'
          ? `已关闭「${script.name}」定时运行`
          : `已更新「${script.name}」定时计划`,
      );
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title={`定时运行 · ${script.name}`}
      onClose={() => !busy && onClose()}
      footer={
        <>
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className={buttonClass}
          >
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => void handleSave()}
            className="rounded-[10px] hd-btn-primary px-4 py-2 text-xs font-semibold cursor-pointer disabled:opacity-40"
          >
            {busy ? '保存中…' : '保存计划'}
          </button>
        </>
      }
    >
      <div className="space-y-3 text-xs">
        <ScheduleField value={schedule} onChange={setSchedule} />
        {script.nextRun && schedule === (script.schedule || 'off') && (
          <div className="text-[11px] text-[var(--fg-3)] font-mono-num">
            下次计划：{script.nextRun}
          </div>
        )}
        {error && (
          <p role="alert" className="text-[var(--danger)] m-0">
            {error}
          </p>
        )}
      </div>
    </Modal>
  );
}

function ScriptForegroundRunModal({
  script,
  onClose,
}: {
  script: UserScriptItem;
  onClose: () => void;
}) {
  const [output, setOutput] = useState('');
  const [status, setStatus] = useState<
    'running' | 'success' | 'error' | 'canceled'
  >('running');
  const [exitCode, setExitCode] = useState<number | undefined>(undefined);
  const [durationMs, setDurationMs] = useState<number | undefined>(undefined);
  const [error, setError] = useState('');
  const abortRef = useRef<AbortController | null>(null);
  const preRef = useRef<HTMLPreElement>(null);

  useEffect(() => {
    const controller = new AbortController();
    abortRef.current = controller;
    let finished = false;

    const run = async () => {
      try {
        const res = await fetch(
          `/api/harbordesk/scripts/${encodeURIComponent(script.id)}/run-stream`,
          {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: '{}',
            signal: controller.signal,
          },
        );
        if (!res.ok) {
          const text = await res.text();
          let msg = `HTTP ${res.status}`;
          try {
            const parsed = JSON.parse(text) as { error?: string };
            if (parsed.error) msg = parsed.error;
          } catch {
            if (text) msg = text;
          }
          setError(msg);
          setStatus('error');
          finished = true;
          return;
        }
        if (!res.body) {
          setError('浏览器不支持流式输出');
          setStatus('error');
          finished = true;
          return;
        }

        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let buffer = '';

        while (true) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n');
          const frames = buffer.split('\n\n');
          buffer = frames.pop() ?? '';
          for (const frame of frames) {
            if (!frame.trim()) continue;
            let eventName = 'message';
            const dataLines: string[] = [];
            for (const line of frame.split('\n')) {
              if (line.startsWith('event:')) {
                eventName = line.slice(6).trim();
              } else if (line.startsWith('data:')) {
                const raw = line.slice(5);
                dataLines.push(raw.startsWith(' ') ? raw.slice(1) : raw);
              }
            }
            const rawData = dataLines.join('\n');
            if (!rawData) continue;
            try {
              const payload = JSON.parse(rawData) as Record<string, unknown>;
              if (eventName === 'output' && typeof payload.chunk === 'string') {
                setOutput((prev) => prev + payload.chunk);
              } else if (eventName === 'done') {
                finished = true;
                const st = String(payload.status ?? 'success');
                setStatus(
                  st === 'error' || st === 'canceled' || st === 'success'
                    ? st
                    : 'success',
                );
                if (typeof payload.exitCode === 'number') {
                  setExitCode(payload.exitCode);
                }
                if (typeof payload.durationMs === 'number') {
                  setDurationMs(payload.durationMs);
                }
              }
            } catch {
              // ignore malformed chunk
            }
          }
        }
        if (!finished && !controller.signal.aborted) {
          setStatus('canceled');
        }
      } catch (e) {
        if (controller.signal.aborted) {
          setStatus('canceled');
          return;
        }
        setError((e as Error).message);
        setStatus('error');
      }
    };

    void run();
    return () => {
      controller.abort();
      abortRef.current = null;
    };
  }, [script.id]);

  useEffect(() => {
    if (preRef.current) {
      preRef.current.scrollTop = preRef.current.scrollHeight;
    }
  }, [output]);

  const handleClose = () => {
    abortRef.current?.abort();
    onClose();
  };

  const badge =
    status === 'running'
      ? { label: '前台运行中 · 关闭窗口即中断', cls: 'text-[var(--accent)]' }
      : status === 'success'
        ? {
            label: `执行成功${exitCode !== undefined ? ` · 退出码 ${exitCode}` : ''}${durationMs ? ` · ${formatDuration(durationMs)}` : ''}`,
            cls: 'text-[var(--success)]',
          }
        : status === 'canceled'
          ? {
              label: `已中断${durationMs ? ` · ${formatDuration(durationMs)}` : ''}`,
              cls: 'text-[var(--fg-2)]',
            }
          : {
              label: `执行失败${exitCode !== undefined ? ` · 退出码 ${exitCode}` : ''}${durationMs ? ` · ${formatDuration(durationMs)}` : ''}`,
              cls: 'text-[var(--danger)]',
            };

  return (
    <Modal
      wide
      title={`立即运行 · ${script.name}`}
      subtitle={badge.label}
      onClose={handleClose}
      footer={
        <>
          {status !== 'running' && (
            <a
              href={`/api/harbordesk/scripts/${encodeURIComponent(script.id)}/log?download=1`}
              download
              className={`inline-flex items-center gap-1.5 ${buttonClass}`}
            >
              <Download className="w-3.5 h-3.5" /> 下载日志
            </a>
          )}
          <button
            type="button"
            onClick={handleClose}
            className={`inline-flex items-center gap-1.5 rounded-[10px] px-4 py-2 text-xs font-semibold cursor-pointer ${
              status === 'running'
                ? 'bg-[var(--danger-btn)] hover:bg-[var(--danger-btn-hover)] text-white'
                : 'hd-btn-primary'
            }`}
          >
            {status === 'running' ? (
              <>
                <Square className="w-3 h-3 fill-current" /> 中断并关闭
              </>
            ) : (
              '关闭'
            )}
          </button>
        </>
      }
    >
      <div className="space-y-2">
        {error && (
          <p role="alert" className="text-xs text-[var(--danger)] m-0">
            {error}
          </p>
        )}
        <pre
          ref={preRef}
          className="h-[420px] overflow-auto rounded-2xl border border-slate-800 bg-slate-950 p-4 text-xs font-mono-num leading-relaxed text-slate-200 whitespace-pre-wrap break-words m-0"
        >
          {output || (status === 'running' ? '正在启动脚本…' : '无输出')}
        </pre>
      </div>
    </Modal>
  );
}

function ScriptEditorModal({
  initial,
  onClose,
  onSaved,
}: {
  initial: UserScriptItem | null;
  onClose: () => void;
  onSaved: (msg: string) => Promise<void>;
}) {
  const [name, setName] = useState(initial?.name ?? '');
  const [description, setDescription] = useState(initial?.description ?? '');
  const [schedule, setSchedule] = useState(initial?.schedule || 'off');
  const [script, setScript] = useState(
    initial?.script ?? SCRIPT_TEMPLATES[0].content,
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const handleSave = async () => {
    if (busy) return;
    if (!name.trim()) {
      setError('请填写脚本名称');
      return;
    }
    if (!script.trim()) {
      setError('请填写脚本内容');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const payload = JSON.stringify({
        name: name.trim(),
        description: description.trim(),
        schedule,
        script,
      });
      if (initial) {
        await request(
          `/api/harbordesk/scripts/${encodeURIComponent(initial.id)}`,
          { method: 'PUT', body: payload },
        );
        await onSaved(`已保存脚本「${name.trim()}」`);
      } else {
        await request('/api/harbordesk/scripts', {
          method: 'POST',
          body: payload,
        });
        await onSaved(`已创建脚本「${name.trim()}」`);
      }
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      wide
      title={initial ? '编辑用户脚本' : '新建用户脚本'}
      onClose={() => !busy && onClose()}
      footer={
        <>
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className={buttonClass}
          >
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => void handleSave()}
            className="rounded-[10px] hd-btn-primary px-4 py-2 text-xs font-semibold cursor-pointer disabled:opacity-40"
          >
            {busy ? '保存中…' : '保存脚本'}
          </button>
        </>
      }
    >
      <div className="space-y-4 text-xs">
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">名称</span>
            <input
              type="text"
              value={name}
              maxLength={80}
              onChange={(e) => setName(e.target.value)}
              placeholder="例如：清理临时缓存"
              className={fieldClass}
            />
          </label>
          <label className="flex flex-col gap-1.5">
            <span className="font-medium text-[var(--fg-2)]">备注（可选）</span>
            <input
              type="text"
              value={description}
              maxLength={200}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="简短用途说明"
              className={fieldClass}
            />
          </label>
        </div>

        <div className="space-y-1.5">
          <span className="font-medium text-[var(--fg-2)] block">定时运行</span>
          <ScheduleField value={schedule} onChange={setSchedule} />
        </div>

        <div className="space-y-1.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-medium text-[var(--fg-2)]">脚本内容</span>
            <div className="flex flex-wrap items-center gap-1.5">
              {SCRIPT_TEMPLATES.map((tpl) => (
                <button
                  key={tpl.label}
                  type="button"
                  onClick={() => setScript(tpl.content)}
                  className="px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface-2)] text-[11px] text-[var(--fg-2)] hover:text-[var(--fg)] hover:bg-[var(--hover)] cursor-pointer"
                >
                  {tpl.label}
                </button>
              ))}
            </div>
          </div>
          <div className="h-[320px] rounded-xl border border-slate-800 overflow-hidden bg-[#101827]">
            <Suspense
              fallback={
                <div className="h-full grid place-items-center text-slate-400">
                  正在加载编辑器…
                </div>
              }
            >
              <CodeEditor
                name={`${initial?.id ?? 'new-script'}.sh`}
                value={script}
                onChange={setScript}
                fontSize={13}
              />
            </Suspense>
          </div>
        </div>

        {error && (
          <p role="alert" className="text-[var(--danger)] m-0">
            {error}
          </p>
        )}
      </div>
    </Modal>
  );
}

function ScriptLogModal({
  script,
  onClose,
  onChanged,
  onToast,
}: {
  script: UserScriptItem;
  onClose: () => void;
  onChanged: () => void;
  onToast: (msg: string) => void;
}) {
  const [log, setLog] = useState<ScriptLogResponse | null>(null);
  const [error, setError] = useState('');
  const [clearing, setClearing] = useState(false);
  const preRef = useRef<HTMLPreElement>(null);

  const loadLog = useCallback(async () => {
    try {
      const res = await request<ScriptLogResponse>(
        `/api/harbordesk/scripts/${encodeURIComponent(script.id)}/log`,
      );
      setLog(res);
      setError('');
    } catch (e) {
      setError((e as Error).message);
    }
  }, [script.id]);

  useEffect(() => {
    void loadLog();
  }, [loadLog]);

  const active = script.running || Boolean(log?.running);
  useVisibilityPoll(() => {
    void loadLog();
    onChanged();
  }, 1500, active);

  useEffect(() => {
    if (preRef.current && active) {
      preRef.current.scrollTop = preRef.current.scrollHeight;
    }
  }, [log?.content, active]);

  const handleClear = async () => {
    if (clearing) return;
    setClearing(true);
    try {
      await request(
        `/api/harbordesk/scripts/${encodeURIComponent(script.id)}/log`,
        { method: 'DELETE' },
      );
      onToast(`已清空「${script.name}」日志`);
      await loadLog();
      onChanged();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setClearing(false);
    }
  };

  const hasContent = Boolean(log && log.size > 0);

  return (
    <Modal
      wide
      title={`运行日志 · ${script.name}`}
      subtitle={
        log
          ? `${active ? '实时刷新中 · ' : ''}${formatBytes(log.size)}${
              log.truncated ? '（仅显示末尾 512 KB）' : ''
            }`
          : undefined
      }
      onClose={onClose}
      footer={
        <>
          <button
            type="button"
            onClick={() => void loadLog()}
            className={`inline-flex items-center gap-1.5 ${buttonClass}`}
          >
            <RefreshCw className="w-3.5 h-3.5" /> 刷新
          </button>
          <button
            type="button"
            disabled={active || clearing || !hasContent}
            onClick={() => void handleClear()}
            className={`inline-flex items-center gap-1.5 ${buttonClass}`}
          >
            <Trash2 className="w-3.5 h-3.5" /> 清空日志
          </button>
          {hasContent && (
            <a
              href={`/api/harbordesk/scripts/${encodeURIComponent(script.id)}/log?download=1`}
              download
              className="inline-flex items-center gap-1.5 rounded-[10px] hd-btn-primary px-3.5 py-2 text-xs font-semibold"
            >
              <Download className="w-3.5 h-3.5" /> 下载日志
            </a>
          )}
        </>
      }
    >
      <div className="space-y-2">
        {error && (
          <p role="alert" className="text-xs text-[var(--danger)] m-0">
            {error}
          </p>
        )}
        <pre
          ref={preRef}
          className="h-[400px] overflow-auto rounded-2xl border border-slate-800 bg-slate-950 p-4 text-xs font-mono-num leading-relaxed text-slate-200 whitespace-pre-wrap break-words m-0"
        >
          {log ? log.content || '暂无日志输出' : '正在加载日志…'}
        </pre>
      </div>
    </Modal>
  );
}
