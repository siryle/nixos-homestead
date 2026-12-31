import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeftRight,
  CheckCircle2,
  FolderOpen,
  FolderPlus,
  History,
  LogOut,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Trash2,
  Usb,
  AlertTriangle,
  FileText,
  ChevronLeft,
} from 'lucide-react';
import { request } from '../api';
import { formatBytes, formatDuration, formatTime } from '../lib/format';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';
import { TabErrorBoundary } from './TabErrorBoundary';

type UsbCopyTab = 'tasks' | 'editor' | 'devices' | 'history';
type SyncMode = 'sync' | 'copy';
type ConflictPolicy = 'overwrite' | 'newer' | 'skip';

interface UsbCopyStatus {
  rcloneReady: boolean;
  rcloneVersion?: string;
  taskCount: number;
  runningTaskIds: string[];
}

interface UsbCopyTask {
  id: string;
  name: string;
  sourcePath: string;
  targetPath: string;
  syncMode: SyncMode;
  conflictPolicy: ConflictPolicy;
  deleteExcluded: boolean;
  excludes: string[];
  running: boolean;
  sourceReady: boolean;
  targetReady: boolean;
  createdAt: string;
  updatedAt: string;
  lastRunAt?: string;
  lastSuccessAt?: string;
  lastStatus?: string;
  lastSummary?: string;
  lastError?: string;
  lastDurationMs?: number;
}

interface UsbCopyRunRecord {
  id: string;
  taskId: string;
  taskName: string;
  syncMode: SyncMode;
  conflictPolicy?: ConflictPolicy;
  deleteExcluded?: boolean;
  dryRun?: boolean;
  sourcePath: string;
  targetPath: string;
  startedAt: string;
  finishedAt: string;
  durationMs: number;
  status: string;
  summary?: string;
  error?: string;
  output?: string;
}

interface UsbCopySnapshot {
  status: UsbCopyStatus;
  tasks: UsbCopyTask[];
  history: UsbCopyRunRecord[];
}

interface MediaVolume {
  id: string;
  instance: string;
  disk: string;
  device: string;
  model: string;
  uuid: string;
  label: string;
  fs: string;
  size: number;
  external: boolean;
  speed?: string;
  mountPoint: string;
  name: string;
  auto: boolean;
  writable: boolean;
  readOnly: boolean;
  mounted: boolean;
  canTrust: boolean;
  offline?: boolean;
  reason?: string;
  warning?: string;
}

interface BrowseEntry {
  name: string;
  path: string;
  kind?: string;
  readOnly?: boolean;
}

interface BrowseResponse {
  path: string;
  parent: string;
  entries: BrowseEntry[];
}

interface TaskFormState {
  id?: string;
  name: string;
  sourcePath: string;
  targetPath: string;
  syncMode: SyncMode;
  conflictPolicy: ConflictPolicy;
  deleteExcluded: boolean;
  excludesText: string;
}

const EXCLUDE_PRESETS = [
  '.DS_Store',
  'Thumbs.db',
  '@eaDir/**',
  '*.tmp',
  '.fileshelf_trash/**',
  'System Volume Information/**',
  'node_modules/**',
  '*.part',
  '*.LRV',
  '*.THM',
] as const;

const CONFLICT_LABELS: Record<ConflictPolicy, string> = {
  overwrite: '覆盖变更文件',
  newer: '仅源端较新时覆盖',
  skip: '跳过已有同名文件',
};

function defaultForm(prefill?: Partial<TaskFormState>): TaskFormState {
  return {
    id: prefill?.id,
    name: prefill?.name ?? '',
    sourcePath: prefill?.sourcePath ?? '',
    targetPath: prefill?.targetPath ?? '',
    syncMode: prefill?.syncMode ?? 'sync',
    conflictPolicy: prefill?.conflictPolicy ?? 'overwrite',
    deleteExcluded: prefill?.deleteExcluded ?? false,
    excludesText:
      prefill?.excludesText ??
      '.DS_Store\nThumbs.db\n@eaDir/**\n*.tmp\n.fileshelf_trash/**',
  };
}

function parseExcludes(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const line of raw.split(/\r?\n/)) {
    const s = line.trim();
    if (!s || seen.has(s)) continue;
    seen.add(s);
    out.push(s);
  }
  return out;
}

export function UsbCopyView({ onToast }: { onToast: (msg: string) => void }) {
  const visible = useWindowVisible();
  const [tab, setTab] = useState<UsbCopyTab>('tasks');
  const [status, setStatus] = useState<UsbCopyStatus | null>(null);
  const [tasks, setTasks] = useState<UsbCopyTask[]>([]);
  const [history, setHistory] = useState<UsbCopyRunRecord[]>([]);
  const [volumes, setVolumes] = useState<MediaVolume[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [form, setForm] = useState<TaskFormState>(() => defaultForm());
  const [saving, setSaving] = useState(false);
  const [busyTaskId, setBusyTaskId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<UsbCopyTask | null>(null);
  const [ejectTarget, setEjectTarget] = useState<MediaVolume | null>(null);
  const [runConfirmTarget, setRunConfirmTarget] = useState<UsbCopyTask | null>(null);
  const [logModal, setLogModal] = useState<{ title: string; summary?: string; error?: string; output: string } | null>(null);

  // Directory picker state
  const [pickerField, setPickerField] = useState<'sourcePath' | 'targetPath' | null>(null);
  const [pickerData, setPickerData] = useState<BrowseResponse>({ path: '', parent: '', entries: [] });
  const [pickerLoading, setPickerLoading] = useState(false);
  const [pickerError, setPickerError] = useState('');
  const [newFolderName, setNewFolderName] = useState('');
  const [creatingDir, setCreatingDir] = useState(false);

  const loadSeqRef = useRef(0);
  const loadAbortRef = useRef<AbortController | null>(null);
  const browseSeqRef = useRef(0);
  const browseAbortRef = useRef<AbortController | null>(null);

  const loadAll = useCallback(async (force = false) => {
    if (loadAbortRef.current && !force) return;
    loadAbortRef.current?.abort();
    const controller = new AbortController();
    loadAbortRef.current = controller;
    const seq = ++loadSeqRef.current;
    try {
      const [snap, media] = await Promise.all([
        request<UsbCopySnapshot>('/api/harbordesk/usb-copy', { signal: controller.signal }),
        request<MediaVolume[]>('/api/host/disks/media', { signal: controller.signal }).catch(
          () => [] as MediaVolume[],
        ),
      ]);
      if (controller.signal.aborted || seq !== loadSeqRef.current) return;
      setStatus(snap.status);
      setTasks(Array.isArray(snap.tasks) ? snap.tasks : []);
      setHistory(Array.isArray(snap.history) ? snap.history : []);
      setVolumes(Array.isArray(media) ? media.filter((v) => v.external && !v.offline) : []);
      setError('');
    } catch (e) {
      if (controller.signal.aborted || seq !== loadSeqRef.current) return;
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      if (seq === loadSeqRef.current) {
        setLoading(false);
        loadAbortRef.current = null;
      }
    }
  }, []);

  useEffect(() => {
    return () => {
      loadAbortRef.current?.abort();
      browseAbortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    if (!visible) return;
    void loadAll(true);
    const onRefresh = () => {
      void loadAll(true);
    };
    window.addEventListener('harbordesk:media-refresh', onRefresh);
    return () => {
      window.removeEventListener('harbordesk:media-refresh', onRefresh);
    };
  }, [loadAll, visible]);

  useVisibilityPoll(() => {
    void loadAll(false);
  }, 5000, visible);

  const mountedUsbVolumes = useMemo(
    () => volumes.filter((v) => v.mounted && !v.reason),
    [volumes],
  );

  // Deduplicated mounted USB physical disks for quick eject
  const mountedUsbDisks = useMemo(() => {
    const byDisk = new Map<string, MediaVolume>();
    for (const v of mountedUsbVolumes) {
      if (!byDisk.has(v.disk)) byDisk.set(v.disk, v);
    }
    return Array.from(byDisk.values());
  }, [mountedUsbVolumes]);

  const diskGroups = useMemo(() => {
    const map = new Map<string, MediaVolume[]>();
    for (const v of volumes) {
      const key = v.disk || v.id;
      map.set(key, [...(map.get(key) ?? []), v]);
    }
    return Array.from(map.entries());
  }, [volumes]);

  function openNewTask(prefill?: Partial<TaskFormState>) {
    const firstMounted = mountedUsbVolumes[0];
    setForm(
      defaultForm({
        targetPath: prefill?.targetPath ?? (firstMounted ? firstMounted.mountPoint : ''),
        ...prefill,
      }),
    );
    setTab('editor');
  }

  function openEditTask(t: UsbCopyTask) {
    setForm({
      id: t.id,
      name: t.name,
      sourcePath: t.sourcePath,
      targetPath: t.targetPath,
      syncMode: t.syncMode,
      conflictPolicy: t.conflictPolicy || 'overwrite',
      deleteExcluded: !!t.deleteExcluded,
      excludesText: (t.excludes ?? []).join('\n'),
    });
    setTab('editor');
  }

  async function saveTask(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    try {
      const payload = {
        name: form.name.trim(),
        sourcePath: form.sourcePath.trim(),
        targetPath: form.targetPath.trim(),
        syncMode: form.syncMode,
        conflictPolicy: form.syncMode === 'copy' ? form.conflictPolicy : 'overwrite',
        deleteExcluded: form.syncMode === 'sync' ? form.deleteExcluded : false,
        excludes: parseExcludes(form.excludesText),
      };
      if (form.id) {
        await request(`/api/harbordesk/usb-copy/tasks/${encodeURIComponent(form.id)}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        });
        onToast('已更新 USB 拷贝任务');
      } else {
        await request('/api/harbordesk/usb-copy/tasks', {
          method: 'POST',
          body: JSON.stringify(payload),
        });
        onToast('已创建 USB 拷贝任务');
      }
      setForm(defaultForm());
      setTab('tasks');
      await loadAll(true);
    } catch (err) {
      onToast(`保存失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setSaving(false);
    }
  }

  async function runTask(task: UsbCopyTask, dryRun: boolean) {
    setBusyTaskId(task.id);
    try {
      if (dryRun) {
        const rec = await request<UsbCopyRunRecord>(
          `/api/harbordesk/usb-copy/tasks/${encodeURIComponent(task.id)}/run`,
          {
            method: 'POST',
            body: JSON.stringify({ dryRun: true }),
          },
        );
        setLogModal({
          title: `演练预演：${task.name}`,
          summary: rec.summary,
          error: rec.error,
          output: rec.output || '（源目录与目标目录无差异，无需拷贝或删除）',
        });
        await loadAll(true);
      } else {
        const res = await request<{ taskId?: string }>(
          `/api/harbordesk/usb-copy/tasks/${encodeURIComponent(task.id)}/run?async=1`,
          {
            method: 'POST',
            body: JSON.stringify({ dryRun: false }),
          },
        );
        onToast(`已启动「${task.name}」，可在任务中心查看进度或取消`);
        if (res?.taskId) {
          window.dispatchEvent(new CustomEvent('harbordesk:task', { detail: { id: res.taskId } }));
        }
        await loadAll(true);
      }
    } catch (err) {
      onToast(`${dryRun ? '演练' : '执行'}失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusyTaskId(null);
    }
  }

  async function performEject(v: MediaVolume) {
    await request<MediaVolume[]>('/api/host/disks/media', {
      method: 'POST',
      body: JSON.stringify({ action: 'eject', id: v.id, instance: v.instance }),
    });
    window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
    window.dispatchEvent(new Event('harbordesk:media-refresh'));
    onToast(`已刷盘并安全弹出 ${v.model || v.name}（${v.disk}），现在可安全拔出`);
    await loadAll(true);
  }

  function handleHeaderEject() {
    if (mountedUsbDisks.length === 1) {
      setEjectTarget(mountedUsbDisks[0]);
    } else if (mountedUsbDisks.length > 1) {
      setTab('devices');
      onToast('检测到多台已挂载 USB 设备，请在「已连接 USB」中选择要弹出的设备');
    }
  }

  function toggleExcludePreset(preset: string) {
    const list = parseExcludes(form.excludesText);
    const idx = list.indexOf(preset);
    if (idx >= 0) {
      list.splice(idx, 1);
    } else {
      list.push(preset);
    }
    setForm((prev) => ({ ...prev, excludesText: list.join('\n') }));
  }

  async function openPicker(field: 'sourcePath' | 'targetPath') {
    setPickerField(field);
    setNewFolderName('');
    await loadBrowse(form[field].trim());
  }

  async function loadBrowse(targetPath: string) {
    browseAbortRef.current?.abort();
    const controller = new AbortController();
    browseAbortRef.current = controller;
    const seq = ++browseSeqRef.current;
    setPickerLoading(true);
    setPickerError('');
    try {
      const qs = targetPath ? `?path=${encodeURIComponent(targetPath)}` : '';
      const res = await request<BrowseResponse>(`/api/harbordesk/usb-copy/browse${qs}`, {
        signal: controller.signal,
      });
      if (!controller.signal.aborted && seq === browseSeqRef.current) {
        setPickerData(res);
      }
    } catch {
      if (controller.signal.aborted || seq !== browseSeqRef.current) return;
      // Fallback to root listing if initial typed path doesn't exist yet
      if (targetPath) {
        try {
          const rootRes = await request<BrowseResponse>('/api/harbordesk/usb-copy/browse', {
            signal: controller.signal,
          });
          if (!controller.signal.aborted && seq === browseSeqRef.current) {
            setPickerData(rootRes);
            setPickerError('');
          }
          return;
        } catch (err) {
          if (!controller.signal.aborted && seq === browseSeqRef.current) {
            setPickerError(err instanceof Error ? err.message : String(err));
          }
        }
      } else {
        setPickerError('无法列出可用目录');
      }
    } finally {
      if (seq === browseSeqRef.current) {
        setPickerLoading(false);
        browseAbortRef.current = null;
      }
    }
  }

  async function createSubfolderInPicker() {
    const folder = newFolderName.trim();
    if (!folder || !pickerData.path) return;
    if (folder.includes('/') || folder.includes('\\') || folder === '.' || folder === '..') {
      setPickerError('子目录名称不能包含斜杠或 ..');
      return;
    }
    setCreatingDir(true);
    setPickerError('');
    try {
      const fullPath = `${pickerData.path.replace(/\/+$/, '')}/${folder}`;
      await request('/api/harbordesk/usb-copy/mkdir', {
        method: 'POST',
        body: JSON.stringify({ path: fullPath }),
      });
      setNewFolderName('');
      await loadBrowse(fullPath);
    } catch (err) {
      setPickerError(err instanceof Error ? err.message : String(err));
    } finally {
      setCreatingDir(false);
    }
  }

  const activePresets = useMemo(() => new Set(parseExcludes(form.excludesText)), [form.excludesText]);

  const tabTitle: Record<UsbCopyTab, string> = {
    tasks: '拷贝任务',
    editor: form.id ? '编辑拷贝任务' : '新建拷贝任务',
    devices: '已连接 USB',
    history: '同步记录',
  };

  const primaryUsb = mountedUsbVolumes[0];

  const sidebarFooter = (
    <div className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-2.5 text-[11px] space-y-1.5">
      {primaryUsb ? (
        <>
          <div className="flex items-center gap-1.5 font-semibold text-[var(--success)]">
            <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)] shrink-0" />
            <span>已自动挂载{mountedUsbVolumes.length > 1 ? `（${mountedUsbVolumes.length} 卷）` : ''}</span>
          </div>
          <div className="font-semibold text-[var(--fg)] truncate" title={primaryUsb.model || primaryUsb.name}>
            {primaryUsb.name || primaryUsb.model || primaryUsb.disk}
          </div>
          <div className="font-mono text-[10px] text-[var(--fg-3)] truncate" title={primaryUsb.mountPoint}>
            {primaryUsb.mountPoint}
          </div>
          <div className="text-[10px] text-[var(--fg-3)]">
            {primaryUsb.fs.toUpperCase()} · {primaryUsb.writable ? '读写' : '只读'}
            {primaryUsb.size > 0 ? ` · ${formatBytes(primaryUsb.size)}` : ''}
          </div>
          <button
            type="button"
            onClick={handleHeaderEject}
            className="w-full h-7 rounded-lg border border-[var(--warning)]/40 bg-[var(--warning-soft)] text-[var(--warning)] font-semibold text-[11px] inline-flex items-center justify-center gap-1.5 hover:opacity-90 cursor-pointer"
          >
            <LogOut className="w-3.5 h-3.5" />
            安全弹出
          </button>
        </>
      ) : (
        <div className="flex items-center gap-1.5 font-medium text-[var(--fg-3)]">
          <Usb className="w-3.5 h-3.5" />
          <span>未连接 USB 设备</span>
        </div>
      )}
    </div>
  );

  return (
    <WindowSidebarLayout
      ariaLabel="USB 拷贝导航"
      activeId={tab}
      onSelect={(next) => {
        if (next === 'editor' && tab !== 'editor' && !form.id && !form.name && !form.sourcePath) {
          openNewTask();
          return;
        }
        setTab(next);
      }}
      footer={sidebarFooter}
      items={[
        { id: 'tasks', label: '拷贝任务', icon: ArrowLeftRight, count: tasks.length },
        { id: 'editor', label: form.id ? '编辑任务' : '新建任务', icon: Plus },
        { id: 'devices', label: '已连接 USB', icon: Usb, count: mountedUsbVolumes.length },
        { id: 'history', label: '同步记录', icon: History, count: history.length },
      ]}
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">{tabTitle[tab]}</h1>
          {mountedUsbVolumes.length > 0 ? (
            <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--success-soft)] text-[var(--success)]">
              <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)]" />
              USB 自动挂载就绪（{mountedUsbVolumes.length} 卷）
            </span>
          ) : (
            <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full text-[11px] font-medium bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]">
              未检测到已挂载 USB
            </span>
          )}
          {status && !status.rcloneReady && (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--danger-soft)] text-[var(--danger)]">
              <AlertTriangle className="w-3 h-3" />
              宿主机未安装 rclone
            </span>
          )}
        </div>

        <div className="flex items-center gap-2 flex-wrap">
          {mountedUsbDisks.length > 0 && (
            <button
              type="button"
              onClick={handleHeaderEject}
              className="h-8 px-3 rounded-lg border border-[var(--warning)]/40 bg-[var(--warning-soft)] text-[var(--warning)] text-xs font-semibold inline-flex items-center gap-1.5 hover:opacity-90 cursor-pointer"
            >
              <LogOut className="w-3.5 h-3.5" />
              安全弹出
            </button>
          )}
          <button
            type="button"
            onClick={() => void loadAll(true)}
            className={`${buttonClass} inline-flex items-center gap-1.5`}
          >
            <RefreshCw className="w-3.5 h-3.5" />
            刷新
          </button>
          <button
            type="button"
            onClick={() => openNewTask()}
            className="h-8 px-3 rounded-lg bg-[var(--accent)] text-white text-xs font-semibold inline-flex items-center gap-1.5 hover:opacity-90 cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" />
            新建任务
          </button>
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto [scrollbar-gutter:stable] p-5 space-y-4">
        {error && (
          <div role="alert" className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-4 py-3 text-xs text-[var(--danger)]">
            {error}
          </div>
        )}

        <TabErrorBoundary label="USB 拷贝">
          {/* TAB 1: Saved Tasks */}
          {tab === 'tasks' && (
            <div className="space-y-3">
              {loading && tasks.length === 0 ? (
                <div className="hd-card rounded-[14px] py-10 text-center text-xs text-[var(--fg-3)]">
                  正在加载 USB 拷贝任务…
                </div>
              ) : tasks.length === 0 ? (
                <div className="hd-card rounded-[14px] p-8 text-center space-y-3">
                  <div className="mx-auto w-11 h-11 rounded-2xl bg-[var(--accent-soft)] text-[var(--accent)] flex items-center justify-center">
                    <Usb className="w-5 h-5" />
                  </div>
                  <div className="space-y-1">
                    <h2 className="text-sm font-semibold">还没有配置 USB 拷贝任务</h2>
                  </div>
                  <div>
                    <button
                      type="button"
                      onClick={() => openNewTask()}
                      className="h-8 px-4 rounded-lg bg-[var(--accent)] text-white text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer"
                    >
                      <Plus className="w-3.5 h-3.5" />
                      新建第一个拷贝任务
                    </button>
                  </div>
                </div>
              ) : (
                tasks.map((t) => {
                  const ready = t.sourceReady && t.targetReady;
                  const isBusy = t.running || busyTaskId === t.id;
                  return (
                    <article key={t.id} className="hd-card rounded-[14px] p-4 space-y-3">
                      <div className="flex items-start justify-between gap-3 flex-wrap">
                        <div className="flex items-center gap-2 flex-wrap">
                          <h2 className="text-sm font-semibold">{t.name}</h2>
                          {t.syncMode === 'sync' ? (
                            <span className="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--warning-soft)] text-[var(--warning)]">
                              镜像同步 · 清理多余{t.deleteExcluded ? '（含忽略项）' : ''}
                            </span>
                          ) : (
                            <span className="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--accent-soft)] text-[var(--accent)]">
                              单向更新 · {CONFLICT_LABELS[t.conflictPolicy] ?? CONFLICT_LABELS.overwrite}
                            </span>
                          )}
                          {isBusy ? (
                            <span className="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--accent-soft)] text-[var(--accent)]">
                              执行中…
                            </span>
                          ) : !ready ? (
                            <span className="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--warning-soft)] text-[var(--warning)]">
                              {!t.sourceReady ? '源目录未就绪' : '等待目标 USB 插入'}
                            </span>
                          ) : t.lastStatus === 'ok' ? (
                            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--success-soft)] text-[var(--success)]">
                              <CheckCircle2 className="w-3 h-3" />
                              上次成功
                            </span>
                          ) : t.lastStatus === 'error' ? (
                            <span className="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--danger-soft)] text-[var(--danger)]">
                              上次失败
                            </span>
                          ) : t.lastStatus === 'canceled' ? (
                            <span className="px-2 py-0.5 rounded-full text-[11px] font-medium bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
                              已取消
                            </span>
                          ) : null}
                        </div>

                        <div className="flex items-center gap-1.5 flex-wrap">
                          <button
                            type="button"
                            disabled={isBusy || !ready}
                            onClick={() => {
                              if (t.syncMode === 'sync') {
                                setRunConfirmTarget(t);
                              } else {
                                void runTask(t, false);
                              }
                            }}
                            className="h-7 px-3 rounded-lg bg-[var(--accent)] text-white text-xs font-semibold inline-flex items-center gap-1.5 disabled:opacity-45 disabled:cursor-not-allowed cursor-pointer"
                          >
                            <Play className="w-3 h-3" />
                            立即同步
                          </button>
                          <button
                            type="button"
                            disabled={isBusy || !ready}
                            onClick={() => void runTask(t, true)}
                            className="h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium hover:bg-[var(--hover)] disabled:opacity-45 disabled:cursor-not-allowed cursor-pointer"
                          >
                            演练预演
                          </button>
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => openEditTask(t)}
                            className="h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium inline-flex items-center gap-1 hover:bg-[var(--hover)] disabled:opacity-45 cursor-pointer"
                          >
                            <Pencil className="w-3 h-3" />
                            编辑
                          </button>
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => setDeleteTarget(t)}
                            aria-label={`删除 ${t.name}`}
                            className="h-7 px-2 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:text-[var(--danger)] hover:border-[var(--danger)]/40 disabled:opacity-45 cursor-pointer"
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </div>
                      </div>

                      <div className="grid grid-cols-1 md:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-2.5 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] px-3 py-2.5 text-xs">
                        <div className="min-w-0">
                          <div className="text-[10px] text-[var(--fg-3)] flex items-center gap-1.5">
                            <span className={`w-1.5 h-1.5 rounded-full ${t.sourceReady ? 'bg-[var(--success)]' : 'bg-[var(--warning)]'}`} />
                            源目录
                          </div>
                          <div className="font-mono font-medium truncate mt-0.5" title={t.sourcePath}>
                            {t.sourcePath}
                          </div>
                        </div>
                        <span className={`px-2 py-0.5 rounded-md text-[10px] font-semibold whitespace-nowrap ${t.syncMode === 'sync' ? 'bg-[var(--warning-soft)] text-[var(--warning)]' : 'bg-[var(--accent-soft)] text-[var(--accent)]'}`}>
                          {t.syncMode === 'sync' ? '镜像同步 →' : '单向更新 →'}
                        </span>
                        <div className="min-w-0">
                          <div className="text-[10px] text-[var(--fg-3)] flex items-center gap-1.5">
                            <span className={`w-1.5 h-1.5 rounded-full ${t.targetReady ? 'bg-[var(--success)]' : 'bg-[var(--warning)]'}`} />
                            目标目录
                          </div>
                          <div className="font-mono font-medium truncate mt-0.5" title={t.targetPath}>
                            {t.targetPath}
                          </div>
                        </div>
                      </div>

                      {(t.excludes ?? []).length > 0 && (
                        <div className="flex items-center gap-1.5 flex-wrap text-[11px]">
                          <span className="text-[var(--fg-3)]">忽略规则：</span>
                          {t.excludes.map((ex) => (
                            <span
                              key={ex}
                              className="px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface-2)] font-mono text-[10.5px] text-[var(--fg-2)]"
                            >
                              {ex}
                            </span>
                          ))}
                        </div>
                      )}

                      <div className="flex items-center justify-between gap-2 flex-wrap text-[11px] text-[var(--fg-3)]">
                        <span>
                          {t.lastRunAt ? (
                            <>
                              上次运行：{formatTime(t.lastRunAt)}
                              {t.lastDurationMs ? ` · 耗时 ${formatDuration(t.lastDurationMs)}` : ''}
                              {t.lastSummary ? ` · ${t.lastSummary}` : ''}
                            </>
                          ) : (
                            '尚未执行过同步'
                          )}
                        </span>
                        {t.lastError && (
                          <span className="text-[var(--danger)] break-all">{t.lastError}</span>
                        )}
                      </div>
                    </article>
                  );
                })
              )}
            </div>
          )}

          {/* TAB 2: Create / Edit Task */}
          {tab === 'editor' && (
            <form onSubmit={(e) => void saveTask(e)} className="hd-card rounded-[14px] p-5 space-y-4">
              <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                <label className="flex flex-col gap-1.5 text-xs md:col-span-2">
                  <span className="font-semibold text-[var(--fg-2)]">任务名称</span>
                  <input
                    className={fieldClass}
                    required
                    maxLength={80}
                    placeholder="例如：家庭照片库镜像到移动硬盘"
                    value={form.name}
                    onChange={(e) => setForm((p) => ({ ...p, name: e.target.value }))}
                  />
                </label>

                <div className="flex flex-col gap-1.5 text-xs">
                  <span className="font-semibold text-[var(--fg-2)]">源目录（Source）</span>
                  <div className="flex gap-1.5">
                    <input
                      className={`${fieldClass} font-mono flex-1 min-w-0`}
                      required
                      placeholder="/srv/storage/Photos 或 /mnt/hd-.../DCIM"
                      value={form.sourcePath}
                      onChange={(e) => setForm((p) => ({ ...p, sourcePath: e.target.value }))}
                    />
                    <button
                      type="button"
                      onClick={() => void openPicker('sourcePath')}
                      className={`${buttonClass} shrink-0 inline-flex items-center gap-1`}
                    >
                      <FolderOpen className="w-3.5 h-3.5" />
                      浏览
                    </button>
                  </div>
                </div>

                <div className="flex flex-col gap-1.5 text-xs">
                  <div className="flex items-center justify-between">
                    <span className="font-semibold text-[var(--fg-2)]">目标目录（Target）</span>
                    <button
                      type="button"
                      onClick={() =>
                        setForm((p) => ({ ...p, sourcePath: p.targetPath, targetPath: p.sourcePath }))
                      }
                      className="text-[11px] text-[var(--accent)] hover:underline inline-flex items-center gap-1 cursor-pointer"
                    >
                      <ArrowLeftRight className="w-3 h-3" />
                      互换源与目标
                    </button>
                  </div>
                  <div className="flex gap-1.5">
                    <input
                      className={`${fieldClass} font-mono flex-1 min-w-0`}
                      required
                      placeholder="/mnt/hd-.../Photos-Mirror 或 /srv/storage/..."
                      value={form.targetPath}
                      onChange={(e) => setForm((p) => ({ ...p, targetPath: e.target.value }))}
                    />
                    <button
                      type="button"
                      onClick={() => void openPicker('targetPath')}
                      className={`${buttonClass} shrink-0 inline-flex items-center gap-1`}
                    >
                      <FolderOpen className="w-3.5 h-3.5" />
                      浏览
                    </button>
                  </div>
                </div>
              </div>

              {/* Sync mode two-option selector */}
              <div className="space-y-2">
                <span className="block text-xs font-semibold text-[var(--fg-2)]">同步模式</span>
                <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                  <button
                    type="button"
                    aria-pressed={form.syncMode === 'sync'}
                    onClick={() => setForm((p) => ({ ...p, syncMode: 'sync' }))}
                    className={`text-left rounded-xl border-2 p-3.5 space-y-1.5 transition-colors cursor-pointer ${
                      form.syncMode === 'sync'
                        ? 'border-[var(--warning)] bg-[var(--warning-soft)]'
                        : 'border-[var(--border)] bg-[var(--surface-2)] hover:border-[var(--fg-3)]'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs font-bold flex items-center gap-2">
                        <span
                          className={`w-3.5 h-3.5 rounded-full border-2 flex items-center justify-center ${
                            form.syncMode === 'sync' ? 'border-[var(--warning)]' : 'border-[var(--fg-3)]'
                          }`}
                        >
                          {form.syncMode === 'sync' && <span className="w-1.5 h-1.5 rounded-full bg-[var(--warning)]" />}
                        </span>
                        镜像同步
                      </span>
                      <span className="px-2 py-0.5 rounded-full text-[10.5px] font-semibold bg-[var(--surface)] text-[var(--warning)] border border-[var(--warning)]/30">
                        清理多余
                      </span>
                    </div>
                    <p className="text-[11.5px] text-[var(--fg-2)] leading-relaxed">
                      保持目标与源目录一致，删除目标中多余文件。
                    </p>
                  </button>

                  <button
                    type="button"
                    aria-pressed={form.syncMode === 'copy'}
                    onClick={() => setForm((p) => ({ ...p, syncMode: 'copy', deleteExcluded: false }))}
                    className={`text-left rounded-xl border-2 p-3.5 space-y-1.5 transition-colors cursor-pointer ${
                      form.syncMode === 'copy'
                        ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                        : 'border-[var(--border)] bg-[var(--surface-2)] hover:border-[var(--fg-3)]'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs font-bold flex items-center gap-2">
                        <span
                          className={`w-3.5 h-3.5 rounded-full border-2 flex items-center justify-center ${
                            form.syncMode === 'copy' ? 'border-[var(--accent)]' : 'border-[var(--fg-3)]'
                          }`}
                        >
                          {form.syncMode === 'copy' && <span className="w-1.5 h-1.5 rounded-full bg-[var(--accent)]" />}
                        </span>
                        单向更新
                      </span>
                      <span className="px-2 py-0.5 rounded-full text-[10.5px] font-semibold bg-[var(--surface)] text-[var(--accent)] border border-[var(--accent)]/30">
                        不删目标
                      </span>
                    </div>
                    <p className="text-[11.5px] text-[var(--fg-2)] leading-relaxed">
                      仅拷贝新增或变更文件，保留目标目录已有文件。
                    </p>
                  </button>
                </div>

                {form.syncMode === 'sync' ? (
                  <label className="inline-flex items-center gap-2 text-xs text-[var(--fg-2)] cursor-pointer pt-1">
                    <input
                      type="checkbox"
                      checked={form.deleteExcluded}
                      onChange={(e) => setForm((p) => ({ ...p, deleteExcluded: e.target.checked }))}
                    />
                    <span>同时删除目标目录中命中忽略规则的旧文件</span>
                  </label>
                ) : (
                  <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2 pt-1 text-xs">
                    <span className="font-semibold text-[var(--fg-2)]">同名文件策略</span>
                    <select
                      aria-label="同名文件覆盖策略"
                      className={`${fieldClass} sm:w-64`}
                      value={form.conflictPolicy}
                      onChange={(e) =>
                        setForm((p) => ({ ...p, conflictPolicy: e.target.value as ConflictPolicy }))
                      }
                    >
                      <option value="overwrite">覆盖变更文件（默认）</option>
                      <option value="newer">仅源端较新时覆盖</option>
                      <option value="skip">跳过已有同名文件</option>
                    </select>
                  </div>
                )}
              </div>

              {/* Ignore rules */}
              <div className="space-y-2">
                <label className="block text-xs font-semibold text-[var(--fg-2)]" htmlFor="usb-copy-excludes">
                  忽略规则（每行一条）
                </label>
                <div className="flex items-center gap-1.5 flex-wrap">
                  {EXCLUDE_PRESETS.map((preset) => {
                    const on = activePresets.has(preset);
                    return (
                      <button
                        key={preset}
                        type="button"
                        onClick={() => toggleExcludePreset(preset)}
                        className={`px-2.5 py-1 rounded-full text-[11px] font-mono border transition-colors cursor-pointer ${
                          on
                            ? 'bg-[var(--accent-soft)] border-[var(--accent)]/50 text-[var(--accent)] font-semibold'
                            : 'bg-[var(--surface-2)] border-[var(--border)] text-[var(--fg-2)] hover:text-[var(--fg)]'
                        }`}
                      >
                        {preset}
                      </button>
                    );
                  })}
                </div>
                <textarea
                  id="usb-copy-excludes"
                  rows={4}
                  className={`${fieldClass} font-mono text-xs`}
                  placeholder={'.DS_Store\nThumbs.db\n@eaDir/**\n*.tmp'}
                  value={form.excludesText}
                  onChange={(e) => setForm((p) => ({ ...p, excludesText: e.target.value }))}
                />
              </div>

              <div className="flex items-center justify-end gap-2 pt-2 border-t border-[var(--border)]">
                <button
                  type="button"
                  onClick={() => {
                    setForm(defaultForm());
                    setTab('tasks');
                  }}
                  className={buttonClass}
                >
                  取消
                </button>
                <button
                  type="submit"
                  disabled={saving}
                  className="h-8 px-4 rounded-lg bg-[var(--accent)] text-white text-xs font-semibold disabled:opacity-50 cursor-pointer"
                >
                  {saving ? '保存中…' : form.id ? '保存修改' : '创建任务'}
                </button>
              </div>
            </form>
          )}

          {/* TAB 3: Connected USB Devices */}
          {tab === 'devices' && (
            <div className="space-y-3">
              {diskGroups.length === 0 ? (
                <div className="hd-card rounded-[14px] py-10 text-center text-xs text-[var(--fg-3)]">
                  当前未检测到外接 USB 存储设备
                </div>
              ) : (
                diskGroups.map(([diskKey, parts]) => {
                  const first = parts[0];
                  const active = parts.find((p) => p.mounted && !p.reason);
                  return (
                    <article key={diskKey} className="hd-card rounded-[14px] overflow-hidden">
                      <header className="flex items-center gap-3 px-4 py-3 border-b border-[var(--border)]">
                        <Usb className="w-4 h-4 text-[var(--accent)] shrink-0" />
                        <div className="min-w-0 flex-1">
                          <h3 className="text-sm font-semibold truncate">{first.model || first.disk}</h3>
                          <div className="text-[11px] text-[var(--fg-3)]">
                            {first.disk} · {parts.length} 个分区{first.speed ? ` · USB ${first.speed} Mbps` : ''}
                          </div>
                        </div>
                        {active && (
                          <button
                            type="button"
                            onClick={() => setEjectTarget(active)}
                            className="h-8 px-3 rounded-lg border border-[var(--warning)]/40 bg-[var(--warning-soft)] text-[var(--warning)] text-xs font-semibold inline-flex items-center gap-1.5 hover:opacity-90 cursor-pointer"
                          >
                            <LogOut className="w-3.5 h-3.5" />
                            安全弹出
                          </button>
                        )}
                      </header>
                      <div className="divide-y divide-[var(--border)]">
                        {parts.map((v) => (
                          <div key={v.instance || v.id} className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs">
                            <div className="min-w-0 flex-1 space-y-1">
                              <div className="flex items-center gap-2 flex-wrap">
                                <span className="font-semibold break-all">{v.name || v.label || v.device}</span>
                                <span className="px-1.5 py-0.5 rounded bg-[var(--surface-2)] border border-[var(--border)] font-mono text-[10.5px]">
                                  {(v.fs || '未知').toUpperCase()}
                                </span>
                                {v.size > 0 && <span className="text-[var(--fg-2)]">{formatBytes(v.size)}</span>}
                                <span className={v.mounted ? 'text-[var(--success)] font-medium' : 'text-[var(--fg-3)]'}>
                                  {v.mounted ? (v.writable ? '已自动挂载 · 读写' : '已自动挂载 · 只读') : '未挂载'}
                                </span>
                              </div>
                              <div className="font-mono text-[11px] text-[var(--fg-3)] break-all">
                                {[v.device, v.mounted && v.mountPoint].filter(Boolean).join(' · ')}
                              </div>
                              {(v.reason || v.warning) && (
                                <p className="text-[11px] text-[var(--warning)]">{v.reason || v.warning}</p>
                              )}
                            </div>

                            {v.mounted && !v.reason && (
                              <div className="flex items-center gap-1.5 flex-wrap">
                                <button
                                  type="button"
                                  onClick={() =>
                                    openNewTask({
                                      name: `${v.name || 'USB'} 导入到 NAS`,
                                      sourcePath: v.mountPoint,
                                      targetPath: '/srv/storage',
                                      syncMode: 'copy',
                                    })
                                  }
                                  className={buttonClass}
                                >
                                  设为源目录
                                </button>
                                {v.writable && (
                                  <button
                                    type="button"
                                    onClick={() =>
                                      openNewTask({
                                        name: `同步到 ${v.name || 'USB'}`,
                                        sourcePath: '/srv/storage',
                                        targetPath: v.mountPoint,
                                        syncMode: 'sync',
                                      })
                                    }
                                    className="h-8 px-3 rounded-lg bg-[var(--accent)] text-white text-xs font-semibold cursor-pointer"
                                  >
                                    设为目标目录
                                  </button>
                                )}
                              </div>
                            )}
                          </div>
                        ))}
                      </div>
                    </article>
                  );
                })
              )}
            </div>
          )}

          {/* TAB 4: Sync History */}
          {tab === 'history' && (
            <div className="space-y-2.5">
              {history.length === 0 ? (
                <div className="hd-card rounded-[14px] py-10 text-center text-xs text-[var(--fg-3)]">
                  暂无同步执行记录
                </div>
              ) : (
                history.map((rec) => (
                  <article key={rec.id} className="hd-card rounded-[14px] px-4 py-3 flex items-start justify-between gap-3 flex-wrap">
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex items-center gap-2 flex-wrap">
                        <span className="text-xs font-semibold">{rec.taskName}</span>
                        {rec.dryRun && (
                          <span className="px-2 py-0.5 rounded-full text-[10.5px] font-semibold bg-[var(--accent-soft)] text-[var(--accent)]">
                            演练
                          </span>
                        )}
                        <span className={`px-2 py-0.5 rounded-full text-[10.5px] font-semibold ${rec.syncMode === 'sync' ? 'bg-[var(--warning-soft)] text-[var(--warning)]' : 'bg-[var(--accent-soft)] text-[var(--accent)]'}`}>
                          {rec.syncMode === 'sync' ? '镜像同步' : '单向更新'}
                        </span>
                        <span
                          className={`px-2 py-0.5 rounded-full text-[10.5px] font-semibold ${
                            rec.status === 'ok'
                              ? 'bg-[var(--success-soft)] text-[var(--success)]'
                              : rec.status === 'canceled'
                                ? 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]'
                                : 'bg-[var(--danger-soft)] text-[var(--danger)]'
                          }`}
                        >
                          {rec.status === 'ok' ? '成功' : rec.status === 'canceled' ? '已取消' : '失败'}
                        </span>
                      </div>
                      <div className="font-mono text-[11px] text-[var(--fg-3)] break-all">
                        {rec.sourcePath} → {rec.targetPath}
                      </div>
                      <div className="text-[11px] text-[var(--fg-2)]">
                        {formatTime(rec.finishedAt || rec.startedAt)} · 耗时 {formatDuration(rec.durationMs)}
                        {rec.summary ? ` · ${rec.summary}` : ''}
                        {rec.error ? <span className="text-[var(--danger)]"> · {rec.error}</span> : null}
                      </div>
                    </div>
                    {rec.output && (
                      <button
                        type="button"
                        onClick={() =>
                          setLogModal({
                            title: `${rec.taskName}${rec.dryRun ? '（演练）' : ''}`,
                            summary: rec.summary,
                            error: rec.error,
                            output: rec.output || '',
                          })
                        }
                        className={`${buttonClass} inline-flex items-center gap-1`}
                      >
                        <FileText className="w-3.5 h-3.5" />
                        查看日志
                      </button>
                    )}
                  </article>
                ))
              )}
            </div>
          )}
        </TabErrorBoundary>
      </div>

      {/* Delete task confirmation */}
      {deleteTarget && (
        <ActionDialog
          title="删除拷贝任务"
          label="确认删除"
          danger
          message={`将删除任务「${deleteTarget.name}」配置（不会删除源目录或目标目录中的任何文件）。`}
          onClose={() => setDeleteTarget(null)}
          onSubmit={async () => {
            const removedId = deleteTarget.id;
            await request(`/api/harbordesk/usb-copy/tasks/${encodeURIComponent(removedId)}`, {
              method: 'DELETE',
            });
            setDeleteTarget(null);
            if (form.id === removedId) setForm(defaultForm());
            onToast('已删除 USB 拷贝任务');
            await loadAll(true);
          }}
        />
      )}

      {/* Mirror-sync destructive confirmation */}
      {runConfirmTarget && (
        <ActionDialog
          title="确认执行镜像同步"
          label="开始镜像同步"
          danger
          message={`即将执行「${runConfirmTarget.name}」（${runConfirmTarget.sourcePath} → ${runConfirmTarget.targetPath}）。镜像同步会删除目标目录中源目录不存在的多余文件${runConfirmTarget.deleteExcluded ? '（且已开启同时清理被忽略的旧文件）' : ''}，请确认源与目标路径无误。`}
          onClose={() => setRunConfirmTarget(null)}
          onSubmit={async () => {
            const t = runConfirmTarget;
            setRunConfirmTarget(null);
            await runTask(t, false);
          }}
        />
      )}

      {/* Safe eject confirmation */}
      {ejectTarget && (
        <ActionDialog
          title="安全弹出 USB 设备"
          label="确认弹出"
          message={`将刷盘并卸载 ${ejectTarget.model || ejectTarget.name}（${ejectTarget.disk}）的全部分区。如有拷贝任务或 SMB 连接正在占用，系统会自动拦截提示。`}
          onClose={() => setEjectTarget(null)}
          onSubmit={async () => {
            await performEject(ejectTarget);
          }}
        />
      )}

      {/* Directory browser modal */}
      {pickerField && (
        <Modal
          title={pickerField === 'sourcePath' ? '选择源目录' : '选择目标目录'}
          onClose={() => setPickerField(null)}
        >
          <div className="space-y-3 text-xs">
            <div className="flex items-center gap-2">
              <button
                type="button"
                disabled={!pickerData.path || pickerLoading}
                onClick={() => void loadBrowse(pickerData.parent)}
                className={`${buttonClass} inline-flex items-center gap-1 disabled:opacity-45`}
              >
                <ChevronLeft className="w-3.5 h-3.5" />
                上一级
              </button>
              <div className="flex-1 min-w-0 px-2.5 py-1.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] font-mono truncate">
                {pickerData.path || '根目录（已挂载 USB 卷与 NAS 存储）'}
              </div>
            </div>

            {pickerError && <p className="text-[var(--danger)]">{pickerError}</p>}

            <div className="max-h-64 overflow-auto rounded-xl border border-[var(--border)] divide-y divide-[var(--border)]">
              {pickerLoading ? (
                <div className="py-8 text-center text-[var(--fg-3)]">正在读取目录…</div>
              ) : pickerData.entries.length === 0 ? (
                <div className="py-8 text-center text-[var(--fg-3)]">该目录下暂无子目录</div>
              ) : (
                pickerData.entries.map((entry) => (
                  <div
                    key={entry.path}
                    className="flex items-center justify-between gap-2 px-3 py-2 hover:bg-[var(--hover)]"
                  >
                    <button
                      type="button"
                      onClick={() => void loadBrowse(entry.path)}
                      className="flex items-center gap-2 min-w-0 flex-1 text-left cursor-pointer"
                    >
                      {entry.kind === 'usb' ? (
                        <Usb className="w-4 h-4 text-[var(--accent)] shrink-0" />
                      ) : (
                        <FolderOpen className="w-4 h-4 text-[var(--fg-2)] shrink-0" />
                      )}
                      <span className="truncate font-medium">{entry.name}</span>
                      {entry.readOnly && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-[var(--warning-soft)] text-[var(--warning)] shrink-0">
                          只读
                        </span>
                      )}
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setForm((p) => ({ ...p, [pickerField]: entry.path }));
                        setPickerField(null);
                      }}
                      className="px-2.5 py-1 rounded-md bg-[var(--accent-soft)] text-[var(--accent)] font-semibold text-[11px] shrink-0 cursor-pointer"
                    >
                      选择
                    </button>
                  </div>
                ))
              )}
            </div>

            {pickerField === 'targetPath' && pickerData.path && (
              <div className="flex items-center gap-2">
                <input
                  className={`${fieldClass} flex-1 min-w-0`}
                  placeholder="在当前目录下新建目标子目录名称"
                  value={newFolderName}
                  onChange={(e) => setNewFolderName(e.target.value)}
                />
                <button
                  type="button"
                  disabled={!newFolderName.trim() || creatingDir}
                  onClick={() => void createSubfolderInPicker()}
                  className={`${buttonClass} inline-flex items-center gap-1 disabled:opacity-45`}
                >
                  <FolderPlus className="w-3.5 h-3.5" />
                  新建目录
                </button>
              </div>
            )}

            <div className="flex items-center justify-end gap-2 pt-2 border-t border-[var(--border)]">
              <button type="button" onClick={() => setPickerField(null)} className={buttonClass}>
                取消
              </button>
              <button
                type="button"
                disabled={!pickerData.path}
                onClick={() => {
                  setForm((p) => ({ ...p, [pickerField]: pickerData.path }));
                  setPickerField(null);
                }}
                className="h-8 px-4 rounded-lg bg-[var(--accent)] text-white font-semibold disabled:opacity-45 cursor-pointer"
              >
                选择当前目录
              </button>
            </div>
          </div>
        </Modal>
      )}

      {/* Output / dry-run log modal */}
      {logModal && (
        <Modal title={logModal.title} onClose={() => setLogModal(null)}>
          <div className="space-y-3 text-xs">
            {logModal.summary && (
              <div className="rounded-lg bg-[var(--success-soft)] text-[var(--success)] px-3 py-2 font-medium">
                {logModal.summary}
              </div>
            )}
            {logModal.error && (
              <div className="rounded-lg bg-[var(--danger-soft)] text-[var(--danger)] px-3 py-2 font-medium">
                {logModal.error}
              </div>
            )}
            <pre className="max-h-80 overflow-auto rounded-xl border border-[var(--border)] bg-[var(--surface-2)] p-3 font-mono text-[11px] whitespace-pre-wrap break-all">
              {logModal.output}
            </pre>
            <div className="flex justify-end">
              <button type="button" onClick={() => setLogModal(null)} className={buttonClass}>
                关闭
              </button>
            </div>
          </div>
        </Modal>
      )}
    </WindowSidebarLayout>
  );
}
