import { useEffect, useRef, useState } from 'react';
import {
  FileText,
  FolderPlus,
  UploadCloud,
  X,
} from 'lucide-react';
import { request } from '../api';
import { formatBytes } from '../lib/format';
import type { DemoFile, DemoMount } from '../types';
import { buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';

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
  const [name, setName] = useState('');
  const [kind, setKind] = useState('mkdir');
  const [destination, setDestination] = useState(
    () =>
      mounts.find(
        (m) => m.id === mountId && m.access === 'rw' && m.type !== 'pan115',
      )?.id ??
      mounts.find((m) => m.access === 'rw' && m.type !== 'pan115')?.id ??
      '',
  );
  const [path, setPath] = useState('');
  const [move, setMove] = useState(initialMove);
  const [code, setCode] = useState('');
  const [hours, setHours] = useState(168);
  const [allowDownload, setAllowDownload] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [progress, setProgress] = useState('');
  const [progressPct, setProgressPct] = useState(0);
  const [shareUrl, setShareUrl] = useState('');
  const [pendingFiles, setPendingFiles] = useState<File[]>(() => initialFiles);
  const [dragOver, setDragOver] = useState(false);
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
        const groups = new Map<string, DemoFile[]>();
        for (const file of files)
          groups.set(file.mount, [...(groups.get(file.mount) ?? []), file]);
        for (const [srcMountId, items] of groups)
          await request(`/api/files/${move ? 'move' : 'copy'}`, {
            method: 'POST',
            body: JSON.stringify({
              srcMountId: Number(srcMountId),
              paths: items.map((f) => f.relPath),
              dstMountId: Number(destination),
              dstPath: path,
            }),
          });
      } else {
        const file = files[0];
        const result = await request<{ share: { token: string } }>(
          '/api/shares',
          {
            method: 'POST',
            body: JSON.stringify({
              mountId: Number(file.mount),
              path: file.relPath,
              password: code,
              expireHours: hours,
              allowDownload,
            }),
          },
        );
        setShareUrl(`${location.origin}/s/${result.share.token}`);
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
            const overall = Math.round(((fileIdx + fileRatio) / totalFiles) * 100);
            setProgressPct(overall);
            setProgress(
              `${file.name} · ${Math.round(fileRatio * 100)}%${
                totalFiles > 1 ? `（${fileIdx + 1}/${totalFiles}）` : ''
              }`,
            );
          }
          await request('/api/upload/complete', {
            method: 'POST',
            signal: controller.signal,
            body: JSON.stringify({ uploadId, mountId: Number(mountId) }),
          });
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
      setProgress('上传完成');
    } catch (e) {
      setPendingFiles(list.filter(file => !completed.has(file)));
      setError(controller.signal.aborted ? '已取消上传' : (e as Error).message);
      if (completed.size > 0) onDone();
    } finally {
      setBusy(false);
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
          ? '移动 / 复制'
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
              {mode === 'upload' && progress === '上传完成' ? '完成' : '取消'}
            </button>
          )}
          <button
            type="button"
            disabled={
              busy ||
              (mode === 'upload' && (!writable || pendingFiles.length === 0)) ||
              (mode === 'create' && !writable) ||
              (mode === 'transfer' && !destination)
            }
            onClick={() => void submit()}
            className="h-8 px-3.5 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors"
          >
            {busy
              ? mode === 'upload'
                ? '上传中…'
                : '正在处理…'
              : mode === 'upload'
                ? pendingFiles.length > 0
                  ? `开始上传（${pendingFiles.length}）`
                  : '开始上传'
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
                    ? 'bg-[var(--accent)] text-white'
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

            {/* Progress bar */}
            {(busy || progress) && (
              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2 text-[11px]">
                  <span
                    role="status"
                    className={
                      progress === '上传完成'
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
                        progress === '上传完成'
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
            <label className="block space-y-1">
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
              已选择 {files.length} 项。目标路径相对于目标挂载卷根目录。
            </p>
            <select
              aria-label="目标挂载卷"
              value={destination}
              onChange={(e) => setDestination(e.target.value)}
              className={input}
            >
              {mounts
                .filter((m) => m.access === 'rw' && m.type !== 'pan115')
                .map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name}
                  </option>
                ))}
            </select>
            <input
              aria-label="目标路径"
              placeholder="目标子目录，留空为根目录"
              value={path}
              onChange={(e) => setPath(e.target.value)}
              className={input}
            />
            <label className="inline-flex items-center gap-2 text-[var(--fg-2)] hover:text-[var(--fg)] cursor-pointer select-none">
              <input
                type="checkbox"
                disabled={files.some((file) => file.perm !== 'RW')}
                checked={move}
                onChange={(e) => setMove(e.target.checked)}
              />
              移动源文件（默认复制）
            </label>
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
            <label className="block space-y-1">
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
            <label className="inline-flex items-center gap-2 text-[var(--fg-2)] hover:text-[var(--fg)] cursor-pointer select-none">
              <input
                type="checkbox"
                checked={allowDownload}
                onChange={(e) => setAllowDownload(e.target.checked)}
              />
              允许下载
            </label>
            {shareUrl && (
              <div className="break-all rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/50 p-3">
                <a
                  href={shareUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="text-[var(--accent)]"
                >
                  {shareUrl}
                </a>
                <button
                  type="button"
                  className={`ml-2 h-8 ${buttonClass}`}
                  onClick={() => void navigator.clipboard.writeText(shareUrl)}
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
