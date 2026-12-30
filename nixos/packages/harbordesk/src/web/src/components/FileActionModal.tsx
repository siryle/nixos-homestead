import { useEffect, useRef, useState } from 'react';
import {
  ArrowUp,
  ChevronRight,
  Edit3,
  FileText,
  Folder,
  FolderPlus,
  RotateCw,
  UploadCloud,
  X,
} from 'lucide-react';
import { request } from '../api';
import { copyText } from '../lib/clipboard';
import { formatBytes } from '../lib/format';
import { resolveShareURL } from '../lib/shareLinks';
import type { DemoFile, DemoMount } from '../types';
import { buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';

interface DirEntry {
  name: string;
  relPath: string;
}

function normalizeRelPath(value: string): string {
  return value
    .trim()
    .replace(/\\/g, '/')
    .replace(/\/+/g, '/')
    .replace(/^\/+|\/+$/g, '');
}

function parseTransferTarget(
  raw: string,
  currentMountId: string,
  writableMounts: DemoMount[],
): { mountId: string; dstPath: string } {
  const trimmed = raw.trim().replace(/\\/g, '/');
  const normalized = trimmed.replace(/\/+/g, '/').replace(/^\/+|\/+$/g, '');
  if (!normalized) {
    return { mountId: currentMountId, dstPath: '' };
  }
  const parts = normalized.split('/').filter(Boolean);
  if (trimmed.startsWith('/')) {
    const first = parts[0].toLowerCase();
    const matched = writableMounts.find(
      (m) =>
        m.name.toLowerCase() === first ||
        (m.slug && m.slug.toLowerCase() === first) ||
        m.id.toLowerCase() === first,
    );
    if (matched) {
      return { mountId: matched.id, dstPath: parts.slice(1).join('/') };
    }
  }
  return { mountId: currentMountId, dstPath: parts.join('/') };
}

export function FileActionModal({
  initialFiles = [],
  initialMove = false,
  mode,
  files,
  mounts,
  mountId,
  folder,
  onClose,
  onDone,
}: {
  initialFiles?: File[];
  initialMove?: boolean;
  mode: 'create' | 'upload' | 'transfer' | 'share';
  files: DemoFile[];
  mounts: DemoMount[];
  mountId: string;
  folder: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const writableMounts = mounts.filter(
    (m) => m.access === 'rw' && m.type !== 'pan115',
  );
  const initialDestination =
    writableMounts.find((m) => m.id === mountId)?.id ??
    writableMounts[0]?.id ??
    '';
  const [name, setName] = useState('');
  const [kind, setKind] = useState('mkdir');
  const [destination, setDestination] = useState(initialDestination);
  const [path, setPath] = useState(() =>
    initialDestination === mountId ? normalizeRelPath(folder) : '',
  );
  const [editingPath, setEditingPath] = useState(false);
  const [pathDraft, setPathDraft] = useState('');
  const pathInputRef = useRef<HTMLInputElement | null>(null);
  const breadcrumbNavRef = useRef<HTMLElement | null>(null);
  const skipBlurCommitRef = useRef(false);
  const [dirs, setDirs] = useState<DirEntry[]>([]);
  const [dirsLoading, setDirsLoading] = useState(false);
  const [dirsError, setDirsError] = useState('');
  const [dirRevision, setDirRevision] = useState(0);
  const move = initialMove;
  const [code, setCode] = useState('');
  const [shareName,setShareName]=useState(''), [collect,setCollect]=useState(false), [limit,setLimit]=useState(0);
  const [hours, setHours] = useState(168);
  const [allowDownload, setAllowDownload] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [progress, setProgress] = useState('');
  const [progressPct, setProgressPct] = useState(0);
  const [shareUrl, setShareUrl] = useState('');
  const [pendingFiles, setPendingFiles] = useState<File[]>(() => initialFiles);
  const [dragOver, setDragOver] = useState(false);
  type ConflictChoice = 'rename' | 'skip' | 'overwrite';
  const [conflict, setConflict] = useState<{
    file: string;
    choose: (choice: ConflictChoice, all: boolean) => void;
  } | null>(null);
  const [applyAll, setApplyAll] = useState(false);
  const uploadController = useRef<AbortController | null>(null);
  const uploadSessions = useRef(new Map<File, {
    uploadId: string;
    totalChunks: number;
    uploaded: Set<number>;
  }>());
  useEffect(() => () => {
    uploadController.current?.abort();
    for (const session of uploadSessions.current.values()) {
      void request(`/api/upload/${session.uploadId}`, { method: 'DELETE' }).catch(() => {});
    }
    uploadSessions.current.clear();
  }, []);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const mount = mounts.find((m) => m.id === mountId);
  const writable = mount?.access === 'rw' && mount.type !== 'pan115';
  const activeDstMount =
    writableMounts.find((m) => m.id === destination) ?? null;
  const pathSegments = path.split('/').filter(Boolean);
  const parentPath = pathSegments.slice(0, -1).join('/');
  const sourceDirKeys = new Set(
    files
      .filter((f) => f.kind === 'dir')
      .map((f) => `${f.mount}::${normalizeRelPath(f.relPath ?? f.name)}`),
  );

  useEffect(() => {
    if (!editingPath) return;
    const inputEl = pathInputRef.current;
    if (!inputEl) return;
    inputEl.focus();
    inputEl.select();
  }, [editingPath]);

  useEffect(() => {
    const nav = breadcrumbNavRef.current;
    if (nav) nav.scrollLeft = nav.scrollWidth;
  }, [destination, path, editingPath]);

  useEffect(() => {
    if (mode !== 'transfer' || !destination) {
      setDirs([]);
      setDirsError('');
      setDirsLoading(false);
      return;
    }
    const controller = new AbortController();
    setDirsLoading(true);
    setDirsError('');
    void (async () => {
      try {
        const next: DirEntry[] = [];
        let offset = 0;
        for (;;) {
          const query = new URLSearchParams({
            mountId: destination,
            path,
            offset: String(offset),
            limit: '200',
          });
          const data = await request<{
            items?: Array<{
              name?: string;
              relPath?: string;
              isDir?: boolean;
            }>;
            hasMore?: boolean;
            nextOffset?: number;
          }>(`/api/files?${query}`, { signal: controller.signal });
          for (const item of data.items ?? []) {
            if (!item.isDir) continue;
            const relPath = normalizeRelPath(
              String(item.relPath ?? item.name ?? ''),
            );
            const entryName = String(
              item.name ?? relPath.split('/').pop() ?? '',
            );
            if (relPath && entryName) next.push({ name: entryName, relPath });
          }
          if (!data.hasMore) break;
          if (typeof data.nextOffset !== 'number' || data.nextOffset <= offset) {
            throw new Error('目录列表分页无进展，请重试');
          }
          offset = data.nextOffset;
        }
        next.sort((a, b) =>
          a.name.localeCompare(b.name, 'zh-CN', {
            numeric: true,
            sensitivity: 'base',
          }),
        );
        if (!controller.signal.aborted) setDirs(next);
      } catch (e) {
        if (!controller.signal.aborted) {
          setDirs([]);
          setDirsError((e as Error).message || '加载目录失败');
        }
      } finally {
        if (!controller.signal.aborted) setDirsLoading(false);
      }
    })();
    return () => controller.abort();
  }, [mode, destination, path, dirRevision]);

  function beginEditPath() {
    if (!destination || busy) return;
    skipBlurCommitRef.current = false;
    const mountLabel = activeDstMount?.name ?? destination;
    setPathDraft(`/${mountLabel}${path ? '/' + path : ''}`);
    setEditingPath(true);
  }

  function commitEditPath() {
    const next = parseTransferTarget(pathDraft, destination, writableMounts);
    setEditingPath(false);
    setDestination(next.mountId);
    setPath(next.dstPath);
  }

  function cancelEditPath() {
    skipBlurCommitRef.current = true;
    setEditingPath(false);
  }

  function navigateDir(nextPath: string) {
    setEditingPath(false);
    setPath(normalizeRelPath(nextPath));
  }

  function addFiles(list: FileList | File[] | null) {
    if (!list?.length || !writable || busy) return;
    setError('');
    setProgress('');
    setProgressPct(0);
    setPendingFiles((prev) => {
      const next = [...prev];
      const seen = new Set(
        prev.map((f) => `${f.name}:${f.size}:${f.lastModified}`),
      );
      for (const file of Array.from(list)) {
        const key = `${file.name}:${file.size}:${file.lastModified}`;
        if (!seen.has(key)) {
          seen.add(key);
          next.push(file);
        }
      }
      return next;
    });
  }

  async function submit() {
    if (mode === 'upload') {
      await upload(pendingFiles);
      return;
    }
    setBusy(true);
    setError('');
    try {
      if (mode === 'create') {
        if (!name.trim() || /[/\\]/.test(name))
          throw new Error('请输入不含路径分隔符的名称');
        await request(`/api/files/${kind}`, {
          method: 'POST',
          body: JSON.stringify({
            mountId: Number(mountId),
            path: folder,
            name: name.trim(),
            content: '',
          }),
        });
      } else if (mode === 'transfer') {
        const target = editingPath
          ? parseTransferTarget(pathDraft, destination, writableMounts)
          : { mountId: destination, dstPath: normalizeRelPath(path) };
        if (editingPath) {
          setEditingPath(false);
          setDestination(target.mountId);
          setPath(target.dstPath);
        }
        const groups = new Map<string, DemoFile[]>();
        for (const file of files)
          groups.set(file.mount, [...(groups.get(file.mount) ?? []), file]);
        let firstTaskId = '';
        for (const [srcMountId, items] of groups) {
          const result = await request<{ task?: { id?: string } }>(
            `/api/files/${move ? 'move' : 'copy'}`,
            {
              method: 'POST',
              body: JSON.stringify({
                srcMountId: Number(srcMountId),
                paths: items.map((f) => f.relPath),
                dstMountId: Number(target.mountId),
                dstPath: target.dstPath,
              }),
            },
          );
          if (!firstTaskId && result?.task?.id) {
            firstTaskId = `task:${result.task.id}`;
          }
        }
        if (firstTaskId) {
          window.dispatchEvent(
            new CustomEvent('harbordesk:task', {
              detail: { id: firstTaskId },
            }),
          );
        }
      } else {
        const file = files[0];
        const result = await request<{ share: { token: string; url?: string } }>(
          '/api/shares',
          {
            method: 'POST',
            body: JSON.stringify({
              mountId: Number(file.mount),
              path: file.relPath,
              password: code,
              expireHours: hours, name:shareName, collect, maxDownloads:allowDownload&&!collect?limit:0,
              allowDownload,
            }),
          },
        );
        setShareUrl(resolveShareURL(result.share));
        onDone();
        return;
      }
      onDone();
      onClose();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function upload(list: File[]) {
    if (!list.length) return;
    const controller = new AbortController();
    uploadController.current = controller;
    setBusy(true);
    setError('');
    setProgressPct(0);
    const completed = new Set<File>();
    try {
      const totalFiles = list.length;
      const totalBytes = list.reduce((sum, file) => sum + file.size, 0);
      let processed = 0;
      let skipped = 0;
      let batchChoice: ConflictChoice | undefined;
      for (let fileIdx = 0; fileIdx < totalFiles; fileIdx++) {
        const file = list[fileIdx];
        let uploadId = '';
        try {
          const chunkSize = 4 * 1024 * 1024;
          let session = uploadSessions.current.get(file);
          if (!session) {
            const result = await request<{
              session: { uploadId: string; totalChunks: number };
              uploadedChunks: number[];
            }>('/api/upload/init', {
              method: 'POST',
              signal: controller.signal,
              body: JSON.stringify({
                mountId: Number(mountId),
                path: folder ? folder + '/' + file.name : file.name,
                totalSize: file.size,
                chunkSize,
              }),
            });
            session = {
              uploadId: result.session.uploadId,
              totalChunks: Math.max(1, result.session.totalChunks),
              uploaded: new Set(result.uploadedChunks ?? []),
            };
            uploadSessions.current.set(file, session);
          }
          uploadId = session.uploadId;
          const chunks = session.totalChunks;
          for (let i = 0; i < chunks; i++) {
            if (!session.uploaded.has(i)) {
              await request(`/api/upload/chunk/${uploadId}/${i}`, {
                method: 'PUT',
                headers: { 'Content-Type': 'application/octet-stream' },
                signal: controller.signal,
                body: file.slice(i * chunkSize, (i + 1) * chunkSize),
              });
              session.uploaded.add(i);
            }
            const fileRatio = (i + 1) / chunks;
            const bytes = processed + Math.min(file.size, (i + 1) * chunkSize);
            const overall = totalBytes ? Math.min(99, Math.floor(bytes * 100 / totalBytes)) : 0;
            setProgressPct(overall);
            setProgress(
              `${file.name} · ${Math.round(fileRatio * 100)}%${
                totalFiles > 1 ? `（${fileIdx + 1}/${totalFiles}）` : ''
              }`,
            );
          }
          const finish = (choice?: ConflictChoice) => request('/api/upload/complete', {
            method: 'POST',
            signal: controller.signal,
            body: JSON.stringify({ uploadId, mountId: Number(mountId), conflict: choice }),
          });
          setProgress(`${file.name} · 正在合并并保存…`);
          try {
            await finish();
          } catch (error) {
            if ((error as { status?: number }).status !== 409) throw error;
            setProgress('等待处理同名文件');
            const choice = batchChoice ?? await new Promise<ConflictChoice>((resolve, reject) => {
              const abort = () => reject(new Error('已取消上传'));
              if (controller.signal.aborted) return abort();
              controller.signal.addEventListener('abort', abort, { once: true });
              setApplyAll(false);
              setConflict({
                file: file.name,
                choose: (value, all) => {
                  controller.signal.removeEventListener('abort', abort);
                  if (all) batchChoice = value;
                  setConflict(null);
                  resolve(value);
                },
              });
            });
            if (choice === 'skip') {
              await request(`/api/upload/${uploadId}`, { method: 'DELETE' });
              skipped++;
            } else {
              setProgress(`${file.name} · 正在合并并保存…`);
              await finish(choice);
            }
          }
          processed += file.size;
          uploadSessions.current.delete(file);
          completed.add(file);
        } catch (e) {
          if (controller.signal.aborted && uploadId) {
            await request(`/api/upload/${uploadId}`, {
              method: 'DELETE',
            }).catch(() => {});
            uploadSessions.current.delete(file);
          }
          throw e;
        }
      }
      onDone();
      setPendingFiles([]);
      setProgressPct(100);
      setProgress(skipped ? `上传完成，已跳过 ${skipped} 个文件` : '上传完成');
    } catch (e) {
      setPendingFiles(list.filter(file => !completed.has(file)));
      setError(controller.signal.aborted ? '已取消上传' : (e as Error).message);
      if (completed.size > 0) onDone();
    } finally {
      setBusy(false);
      setConflict(null);
      uploadController.current = null;
    }
  }

  const input = `${fieldClass} h-9`;
  const title =
    mode === 'upload'
      ? '上传文件'
      : mode === 'create'
        ? '新建'
        : mode === 'transfer'
          ? move
            ? '移动'
            : '复制'
          : '创建外链分享';

  return (
    <Modal
      title={title}
      subtitle={
        mode === 'upload' || mode === 'create'
          ? `${mount?.name ?? ''} / ${folder || '根目录'}`
          : undefined
      }
      onClose={() => !busy && onClose()}
      footer={
        <>
          {busy && uploadController.current ? (
            <button
              type="button"
              onClick={() => uploadController.current?.abort()}
              className={`h-8 text-[var(--danger)] ${buttonClass}`}
            >
              取消上传
            </button>
          ) : (
            <button
              type="button"
              onClick={onClose}
              className={`h-8 ${buttonClass}`}
            >
              {mode === 'upload' && progress.startsWith('上传完成') ? '完成' : '取消'}
            </button>
          )}
          <button
            type="button"
            disabled={
              busy ||
              (mode === 'upload' && (!writable || pendingFiles.length === 0)) ||
              (mode === 'create' && !writable) ||
              (mode === 'transfer' &&
                (!destination ||
                  (move && files.some((file) => file.perm !== 'RW'))))
            }
            onClick={() => void submit()}
            className="h-8 px-3.5 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors"
          >
            {busy
              ? mode === 'upload'
                ? '上传中…'
                : '正在处理…'
              : mode === 'upload'
                ? pendingFiles.length > 0
                  ? `开始上传（${pendingFiles.length}）`
                  : '开始上传'
                : mode === 'transfer'
                  ? move
                    ? '确认移动'
                    : '确认复制'
                  : '确认'}
          </button>
        </>
      }
    >
      <div className="space-y-3.5 text-xs">
        {mode === 'upload' ? (
          <>
            {!writable && (
              <p className="rounded-xl border border-[var(--warning)]/30 bg-[var(--warning-soft)] px-3.5 py-2.5 text-[var(--warning)] m-0">
                当前挂载卷不支持上传，请选择可写的本地目录或 SMB。
              </p>
            )}

            {/* Drag & Drop Zone */}
            <div
              role="button"
              tabIndex={writable && !busy ? 0 : -1}
              onClick={() => writable && !busy && fileInputRef.current?.click()}
              onKeyDown={(e) => {
                if ((e.key === 'Enter' || e.key === ' ') && writable && !busy) {
                  e.preventDefault();
                  fileInputRef.current?.click();
                }
              }}
              onDragOver={(e) => {
                if (!writable || busy) return;
                e.preventDefault();
                e.stopPropagation();
                setDragOver(true);
              }}
              onDragLeave={(e) => {
                e.preventDefault();
                e.stopPropagation();
                setDragOver(false);
              }}
              onDrop={(e) => {
                e.preventDefault();
                e.stopPropagation();
                setDragOver(false);
                addFiles(e.dataTransfer.files);
              }}
              className={`rounded-2xl border-2 border-dashed px-6 py-8 flex flex-col items-center justify-center text-center gap-2 transition-colors select-none ${
                !writable || busy
                  ? 'border-[var(--border)] bg-[var(--surface-2)]/40 opacity-60 cursor-not-allowed'
                  : dragOver
                    ? 'border-[var(--accent)] bg-[var(--accent-soft)] cursor-copy'
                    : 'border-[var(--border-strong)] bg-[var(--surface-2)]/45 hover:border-[var(--accent)]/60 hover:bg-[var(--accent-soft)]/50 cursor-pointer'
              }`}
            >
              <div
                className={`w-11 h-11 rounded-2xl grid place-items-center transition-colors ${
                  dragOver
                    ? 'bg-[var(--accent-btn)] text-white'
                    : 'bg-[var(--accent-soft)] text-[var(--accent)]'
                }`}
              >
                <UploadCloud className="w-5 h-5" />
              </div>
              <div className="text-[13px] font-medium text-[var(--fg)]">
                {dragOver ? '松开即可添加到上传列表' : '拖拽文件到此处上传'}
              </div>
              <div className="text-[11px] text-[var(--fg-3)]">
                或点击此区域选择文件（支持多选）
              </div>
              <input
                ref={fileInputRef}
                type="file"
                multiple
                disabled={busy || !writable}
                className="hidden"
                onChange={(e) => {
                  addFiles(e.target.files);
                  e.target.value = '';
                }}
              />
            </div>

            {/* Queued files */}
            {pendingFiles.length > 0 && (
              <div className="rounded-xl border border-[var(--border)] bg-[var(--surface)] divide-y divide-[var(--border)] max-h-[180px] overflow-auto">
                {pendingFiles.map((file, idx) => (
                  <div
                    key={`${file.name}-${file.size}-${file.lastModified}`}
                    className="flex items-center justify-between gap-2.5 px-3.5 py-2"
                  >
                    <div className="min-w-0 flex items-center gap-2">
                      <span className="truncate font-medium text-[var(--fg)]">
                        {file.name}
                      </span>
                      <span className="text-[11px] font-mono-num text-[var(--fg-3)] shrink-0">
                        {formatBytes(file.size)}
                      </span>
                    </div>
                    {!busy && (
                      <button
                        type="button"
                        aria-label={`移除 ${file.name}`}
                        onClick={() => {
                          const session = uploadSessions.current.get(file);
                          if (session) {
                            void request(`/api/upload/${session.uploadId}`, { method: 'DELETE' }).catch(() => {});
                            uploadSessions.current.delete(file);
                          }
                          setPendingFiles((prev) =>
                            prev.filter((_, i) => i !== idx),
                          );
                        }}
                        className="w-6 h-6 rounded-md grid place-items-center text-[var(--fg-3)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)] cursor-pointer shrink-0"
                      >
                        <X className="w-3.5 h-3.5" />
                      </button>
                    )}
                  </div>
                ))}
              </div>
            )}

            {conflict && (
              <div role="group" aria-label="同名文件处理" className="rounded-lg border border-[var(--border)] p-3 space-y-3 text-xs">
                <p className="break-all">“{conflict.file}”已存在。覆盖将替换原文件。</p>
                <div className="flex items-center gap-2 flex-wrap">
                  <button type="button" className={buttonClass} onClick={() => conflict.choose('rename', applyAll)}>自动重命名</button>
                  <button type="button" className={buttonClass} onClick={() => conflict.choose('skip', applyAll)}>跳过</button>
                  <button type="button" className={buttonClass} style={{ color: 'var(--danger)' }} onClick={() => conflict.choose('overwrite', applyAll)}>覆盖</button>
                  {pendingFiles.length > 1 && <label className="flex items-center gap-2 ml-auto">
                    <input type="checkbox" checked={applyAll} onChange={e => setApplyAll(e.target.checked)} />
                    应用到后续同名文件
                  </label>}
                </div>
              </div>
            )}
            {/* Progress bar */}
            {(busy || progress) && (
              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2 text-[11px]">
                  <span
                    role="status"
                    className={
                      progress.startsWith('上传完成')
                        ? 'text-[var(--success)] font-medium'
                        : 'text-[var(--fg-2)] truncate'
                    }
                  >
                    {progress || '正在准备上传…'}
                  </span>
                  <span className="font-mono-num text-[var(--fg-3)] shrink-0">
                    {progressPct}%
                  </span>
                </div>
                <div className="h-1.5 rounded-full bg-[var(--hover)] overflow-hidden">
                  <div
                    className="h-full rounded-full transition-[width] duration-200"
                    style={{
                      width: `${progressPct}%`,
                      background:
                        progress.startsWith('上传完成')
                          ? 'var(--success)'
                          : 'var(--accent)',
                    }}
                  />
                </div>
              </div>
            )}
          </>
        ) : mode === 'create' ? (
          <>
            {!writable && (
              <p className="rounded-xl border border-[var(--warning)]/30 bg-[var(--warning-soft)] px-3.5 py-2.5 text-[var(--warning)] m-0">
                当前挂载卷不支持新建，请选择可写的本地目录或 SMB。
              </p>
            )}
            <div className="grid grid-cols-2 gap-2">
              {(
                [
                  ['mkdir', '文件夹', FolderPlus],
                  ['touch', '文本文件', FileText],
                ] as const
              ).map(([id, label, Icon]) => (
                <button
                  key={id}
                  type="button"
                  onClick={() => setKind(id)}
                  className={`flex items-center justify-center gap-1.5 h-9 rounded-xl border text-xs font-medium cursor-pointer transition-colors ${
                    kind === id
                      ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)] font-semibold'
                      : 'border-[var(--border)] bg-[var(--surface-2)]/50 text-[var(--fg-2)] hover:bg-[var(--hover)]'
                  }`}
                >
                  <Icon className="w-3.5 h-3.5" /> {label}
                </button>
              ))}
            </div>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">名称</span>
              <input
                aria-label="名称"
                placeholder={
                  kind === 'mkdir' ? '输入文件夹名称' : '例如 notes.txt'
                }
                value={name}
                onChange={(e) => setName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && writable && !busy) {
                    e.preventDefault();
                    void submit();
                  }
                }}
                autoFocus
                className={input}
              />
            </label>
          </>
        ) : mode === 'transfer' ? (
          <>
            <p className="m-0 text-[var(--fg-2)]">
              已选择 {files.length} 项。可点击子目录逐层选择，或点击地址栏直接输入路径。
            </p>
            {writableMounts.length === 0 ? (
              <p className="rounded-xl border border-[var(--warning)]/30 bg-[var(--warning-soft)] px-3.5 py-2.5 text-[var(--warning)] m-0">
                当前没有可写的目标挂载卷。
              </p>
            ) : (
              <>
                <select
                  aria-label="目标挂载卷"
                  value={destination}
                  onChange={(e) => {
                    setEditingPath(false);
                    setDestination(e.target.value);
                    setPath('');
                  }}
                  className={input}
                >
                  {writableMounts.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.name}
                    </option>
                  ))}
                </select>

                {/* Address bar mirroring FilesView */}
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    disabled={!path || busy}
                    onClick={() => navigateDir(parentPath)}
                    aria-label="上一级目录"
                    title="上一级目录"
                    className="h-8 w-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] disabled:text-[var(--fg-3)] disabled:opacity-45 disabled:hover:bg-[var(--surface-2)] disabled:cursor-not-allowed grid place-items-center shrink-0 cursor-pointer transition-colors"
                  >
                    <ArrowUp className="w-3.5 h-3.5" />
                  </button>
                  <button
                    type="button"
                    disabled={!destination || busy}
                    onClick={() => setDirRevision((n) => n + 1)}
                    aria-label="刷新目录"
                    title="刷新目录"
                    className="h-8 w-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] disabled:opacity-45 disabled:cursor-not-allowed grid place-items-center shrink-0 cursor-pointer transition-colors"
                  >
                    <RotateCw
                      className={`w-3.5 h-3.5 ${dirsLoading ? 'animate-spin' : ''}`}
                    />
                  </button>
                  <div
                    className={`flex-1 min-w-0 h-8 rounded-[10px] border bg-[var(--surface-solid)] px-2.5 flex items-center gap-1 transition-all ${
                      editingPath
                        ? 'border-[var(--accent)] ring-2 ring-[var(--accent-soft)]'
                        : 'border-[var(--border-strong)] hover:border-[var(--fg-3)]/50 cursor-text'
                    }`}
                    onClick={(e) => {
                      if (editingPath) return;
                      if (e.target === e.currentTarget) beginEditPath();
                    }}
                  >
                    {editingPath ? (
                      <input
                        ref={pathInputRef}
                        type="text"
                        aria-label="目标路径"
                        placeholder="例如 /storage/media 或子目录路径"
                        value={pathDraft}
                        onChange={(e) => setPathDraft(e.target.value)}
                        onBlur={() => {
                          if (skipBlurCommitRef.current) {
                            skipBlurCommitRef.current = false;
                            return;
                          }
                          commitEditPath();
                        }}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter') {
                            e.preventDefault();
                            commitEditPath();
                          } else if (e.key === 'Escape') {
                            e.preventDefault();
                            cancelEditPath();
                          }
                        }}
                        className="flex-1 min-w-0 h-full bg-transparent outline-none text-[13px] font-medium text-[var(--fg)] selection:bg-[var(--accent-soft)] selection:text-[var(--fg)]"
                      />
                    ) : (
                      <>
                        <nav
                          ref={breadcrumbNavRef}
                          aria-label="目标路径面包屑"
                          className="flex items-center gap-0.5 min-w-0 overflow-x-auto no-scrollbar"
                        >
                          <button
                            type="button"
                            onClick={() => navigateDir('')}
                            className={`px-1.5 py-0.5 rounded-[6px] text-[13px] font-medium whitespace-nowrap hover:bg-[var(--hover)] cursor-pointer transition-colors shrink-0 ${
                              path ? 'text-[var(--fg-2)]' : 'text-[var(--fg)]'
                            }`}
                          >
                            {activeDstMount?.name ?? '根目录'}
                          </button>
                          {pathSegments.map((part, i) => {
                            const targetPath = pathSegments
                              .slice(0, i + 1)
                              .join('/');
                            const isLast = i === pathSegments.length - 1;
                            return (
                              <div
                                key={targetPath}
                                className="flex items-center gap-0.5 shrink-0"
                              >
                                <ChevronRight
                                  className="w-3.5 h-3.5 text-[var(--fg-3)] shrink-0"
                                  aria-hidden="true"
                                />
                                <button
                                  type="button"
                                  onClick={() => navigateDir(targetPath)}
                                  className={`px-1.5 py-0.5 rounded-[6px] text-[13px] font-medium whitespace-nowrap truncate max-w-[140px] hover:bg-[var(--hover)] cursor-pointer transition-colors ${
                                    isLast
                                      ? 'text-[var(--fg)]'
                                      : 'text-[var(--fg-2)]'
                                  }`}
                                >
                                  {part}
                                </button>
                              </div>
                            );
                          })}
                        </nav>
                        <div
                          className="flex-1 h-full min-w-[20px] cursor-text"
                          title="点击编辑目标路径"
                          onClick={beginEditPath}
                        />
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            beginEditPath();
                          }}
                          aria-label="编辑目标路径"
                          title="编辑目标路径"
                          className="h-6 w-6 rounded-[6px] grid place-items-center text-[var(--fg-3)] hover:text-[var(--fg)] hover:bg-[var(--hover)] shrink-0 cursor-pointer transition-colors"
                        >
                          <Edit3 className="w-3.5 h-3.5" />
                        </button>
                      </>
                    )}
                  </div>
                </div>

                {/* Subdirectory selector */}
                <div
                  aria-label="选择目标目录"
                  className="rounded-xl border border-[var(--border)] bg-[var(--surface)] h-[212px] overflow-auto"
                >
                  {dirsLoading ? (
                    <div
                      role="status"
                      className="h-full flex items-center justify-center text-[var(--fg-3)]"
                    >
                      正在加载目录…
                    </div>
                  ) : dirsError ? (
                    <div
                      role="alert"
                      className="h-full flex flex-col items-center justify-center gap-2 px-4 text-center text-[var(--danger)]"
                    >
                      <span>{dirsError}</span>
                      <button
                        type="button"
                        onClick={() => setDirRevision((n) => n + 1)}
                        className={`h-7 ${buttonClass}`}
                      >
                        重试
                      </button>
                    </div>
                  ) : dirs.length === 0 ? (
                    <div className="h-full flex items-center justify-center px-4 text-center text-[var(--fg-3)]">
                      {path
                        ? '此目录下没有子文件夹，确认后将传输到当前目录'
                        : '当前挂载卷根目录下没有子文件夹，确认后将传输到根目录'}
                    </div>
                  ) : (
                    <div className="p-1.5 space-y-0.5">
                      {dirs.map((dir) => {
                        const isSelfDir =
                          move &&
                          sourceDirKeys.has(`${destination}::${dir.relPath}`);
                        return (
                          <button
                            key={dir.relPath}
                            type="button"
                            disabled={isSelfDir || busy}
                            onClick={() => navigateDir(dir.relPath)}
                            title={
                              isSelfDir
                                ? '不能移动到目录自身或其子目录'
                                : dir.name
                            }
                            className={`w-full flex items-center justify-between gap-2 px-2.5 py-2 rounded-lg text-left transition-colors ${
                              isSelfDir
                                ? 'text-[var(--fg-3)] opacity-55 cursor-not-allowed'
                                : 'text-[var(--fg)] hover:bg-[var(--hover)] cursor-pointer'
                            }`}
                          >
                            <span className="flex items-center gap-2 min-w-0">
                              <Folder
                                className={`w-4 h-4 shrink-0 ${
                                  isSelfDir
                                    ? 'text-[var(--fg-3)]'
                                    : 'text-[var(--accent)]'
                                }`}
                              />
                              <span className="truncate font-medium">
                                {dir.name}
                              </span>
                            </span>
                            {isSelfDir ? (
                              <span className="text-[11px] text-[var(--fg-3)] shrink-0">
                                不可移入自身
                              </span>
                            ) : (
                              <ChevronRight className="w-3.5 h-3.5 text-[var(--fg-3)] shrink-0" />
                            )}
                          </button>
                        );
                      })}
                    </div>
                  )}
                </div>
              </>
            )}
          </>
        ) : (
          <>
            <p className="m-0 font-medium">{files[0]?.name}</p>
            <input
              aria-label="提取码"
              placeholder="提取码，留空为公开分享"
              value={code}
              onChange={(e) => setCode(e.target.value)}
              className={input}
            />
            <label className="flex flex-col gap-1.5">
              <span className="text-[var(--fg-2)]">有效期</span>
              <select
                value={hours}
                onChange={(e) => setHours(Number(e.target.value))}
                className={input}
              >
                <option value={24}>1 天</option>
                <option value={168}>7 天</option>
                <option value={720}>30 天</option>
                <option value={0}>永久</option>
              </select>
            </label>
            <label className="grid gap-2">分享名称<input className={input} placeholder={files[0]?.name} value={shareName} onChange={e=>setShareName(e.target.value)}/></label>
            {files[0]?.kind==='dir'&&<label className="flex items-center gap-2"><input type="checkbox" checked={collect} onChange={e=>setCollect(e.target.checked)}/>仅收集上传（本地目录，需有效期和至少 6 位提取码）</label>}
            {!collect&&allowDownload&&<label className="grid gap-2">最多下载请求数（0 不限，设限后预览和分段读取也计次）<input className={input} type="number" min={0} value={limit} onChange={e=>setLimit(Number(e.target.value))}/></label>}
            <label className="inline-flex items-center gap-2 text-[var(--fg-2)] hover:text-[var(--fg)] cursor-pointer select-none">
              <input
                type="checkbox"
                disabled={collect}
                checked={!collect&&allowDownload}
                onChange={(e) => setAllowDownload(e.target.checked)}
              />
              允许下载
            </label>
            {shareUrl && (
              <div className="break-all rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/50 p-3">
                <a
                  href={shareUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-[var(--accent)]"
                >
                  {shareUrl}
                </a>
                <button
                  type="button"
                  className={`ml-2 h-8 ${buttonClass}`}
                  onClick={() => void copyText(shareUrl).catch(() => setError('复制失败，请手动复制链接'))}
                >
                  复制链接
                </button>
              </div>
            )}
          </>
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
