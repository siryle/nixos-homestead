import { useCallback, useEffect, useMemo, useState, type CSSProperties } from 'react';
import {
  Copy,
  File as FileIcon,
  Folder,
  FolderOpen,
  HardDrive,
  RefreshCw,
} from 'lucide-react';
import { request } from '../api';
import { formatBytes, formatTime } from '../lib/format';
import type { DemoMount } from '../types';
import { buttonClass } from './ManagementUI';

export interface StorageKindStat {
  kind: string;
  count: number;
  bytes: number;
}

export interface StorageDirStat {
  mountId: number;
  relPath: string;
  bytes: number;
  fileCount: number;
}

export interface StorageFileStat {
  mountId: number;
  relPath: string;
  name: string;
  kind: string;
  size: number;
  mtime: number;
}

export interface StorageDuplicateFile {
  mountId: number;
  relPath: string;
  name: string;
}

export interface StorageDuplicateCandidate {
  size: number;
  count: number;
  reclaimableBytes: number;
  files: StorageDuplicateFile[];
}

export interface StorageAnalyzeResponse {
  mountId: number;
  indexedFiles: number;
  indexedDirs: number;
  totalBytes: number;
  byKind: StorageKindStat[];
  topDirs: StorageDirStat[];
  largestFiles: StorageFileStat[];
  duplicateCandidates: StorageDuplicateCandidate[];
}

interface StorageAnalyzerPanelProps {
  mounts: DemoMount[];
  onNavigate?: (mountId: string, folderPath: string) => void;
  onToast?: (msg: string) => void;
}

import {CapacityPanel,VerifyFiles} from './StorageExtras';
type AnalyzerTab = 'dirs' | 'files' | 'dups';

type KindBucketKey = 'video' | 'image' | 'audio' | 'archive' | 'doc' | 'other';

const KIND_BUCKETS: ReadonlyArray<{
  key: KindBucketKey;
  label: string;
  color: string;
}> = [
  { key: 'video', label: '视频', color: '#3b82f6' },
  { key: 'image', label: '图片', color: '#10b981' },
  { key: 'audio', label: '音频', color: '#8b5cf6' },
  { key: 'archive', label: '压缩包', color: '#f59e0b' },
  { key: 'doc', label: '文档/代码', color: '#06b6d4' },
  { key: 'other', label: '其他', color: '#64748b' },
];

const compactFilterBaseClass =
  'h-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)]/70 px-2.5 py-0 text-xs leading-none outline-none transition-colors focus:border-[var(--accent)] focus:bg-[var(--surface-solid)]';

function normalizeKindBucket(raw: string): KindBucketKey {
  const k = raw.trim().toLowerCase();
  if (k === 'vid' || k === 'video' || k === 'videos' || k === '视频') return 'video';
  if (k === 'img' || k === 'image' || k === 'images' || k === 'photo' || k === '图片') {
    return 'image';
  }
  if (k === 'audio' || k === 'music' || k === '音频') return 'audio';
  if (k === 'archive' || k === 'zip' || k === 'compressed' || k === '压缩包') return 'archive';
  if (
    k === 'doc' ||
    k === 'docs' ||
    k === 'document' ||
    k === 'documents' ||
    k === 'code' ||
    k === 'text' ||
    k === 'pdf' ||
    k === 'md' ||
    k === 'json' ||
    k === 'yaml' ||
    k === 'env' ||
    k === '文档/代码' ||
    k === '文档' ||
    k === '代码'
  ) {
    return 'doc';
  }
  return 'other';
}

function cleanRelPath(relPath: string): string {
  return relPath.replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
}

function parentFolderPath(relPath: string): string {
  const cleaned = cleanRelPath(relPath);
  const idx = cleaned.lastIndexOf('/');
  return idx >= 0 ? cleaned.slice(0, idx) : '';
}

function normalizeAnalyzeResponse(
  raw: Partial<StorageAnalyzeResponse> | null | undefined,
): StorageAnalyzeResponse {
  return {
    mountId: typeof raw?.mountId === 'number' ? raw.mountId : 0,
    indexedFiles: typeof raw?.indexedFiles === 'number' ? raw.indexedFiles : 0,
    indexedDirs: typeof raw?.indexedDirs === 'number' ? raw.indexedDirs : 0,
    totalBytes: typeof raw?.totalBytes === 'number' ? raw.totalBytes : 0,
    byKind: Array.isArray(raw?.byKind) ? raw.byKind : [],
    topDirs: Array.isArray(raw?.topDirs) ? raw.topDirs : [],
    largestFiles: Array.isArray(raw?.largestFiles) ? raw.largestFiles : [],
    duplicateCandidates: Array.isArray(raw?.duplicateCandidates)
      ? raw.duplicateCandidates
      : [],
  };
}

export function StorageAnalyzerPanel({
  mounts,
  onNavigate,
  onToast,
}: StorageAnalyzerPanelProps) {
  const [selectedMountId, setSelectedMountId] = useState<string>('0');
  const [tab, setTab] = useState<AnalyzerTab>('dirs');
  const [data, setData] = useState<StorageAnalyzeResponse | null>(null);
  const [loading, setLoading] = useState<boolean>(true);
  const [error, setError] = useState<string>('');
  const [refreshTick, setRefreshTick] = useState<number>(0);

  const mountNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const m of mounts) {
      map.set(String(m.id), m.name);
    }
    return map;
  }, [mounts]);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    const qs = `?mountId=${encodeURIComponent(selectedMountId || '0')}`;
    void request<StorageAnalyzeResponse>(`/api/files/storage/analyze${qs}`, {
      signal: controller.signal,
    })
      .then((res) => {
        if (controller.signal.aborted) return;
        setData(normalizeAnalyzeResponse(res));
      })
      .catch((e: unknown) => {
        if (controller.signal.aborted) return;
        const msg = (e as Error)?.message || '加载空间分析失败';
        setError(msg);
        onToast?.(msg);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [selectedMountId, refreshTick, onToast]);

  const bucketStats = useMemo(() => {
    const acc: Record<KindBucketKey, { count: number; bytes: number }> = {
      video: { count: 0, bytes: 0 },
      image: { count: 0, bytes: 0 },
      audio: { count: 0, bytes: 0 },
      archive: { count: 0, bytes: 0 },
      doc: { count: 0, bytes: 0 },
      other: { count: 0, bytes: 0 },
    };
    for (const item of data?.byKind ?? []) {
      const bucket = normalizeKindBucket(item.kind || '');
      acc[bucket].count += item.count || 0;
      acc[bucket].bytes += Math.max(0, item.bytes || 0);
    }
    const total = KIND_BUCKETS.reduce((sum, b) => sum + acc[b.key].bytes, 0);
    return KIND_BUCKETS.map((b) => ({
      ...b,
      count: acc[b.key].count,
      bytes: acc[b.key].bytes,
      pct: total > 0 ? (acc[b.key].bytes / total) * 100 : 0,
    }));
  }, [data]);

  const reclaimableBytes = useMemo(
    () =>
      (data?.duplicateCandidates ?? []).reduce(
        (sum, c) => sum + Math.max(0, c.reclaimableBytes || 0),
        0,
      ),
    [data],
  );

  const maxDirBytes = useMemo(
    () =>
      (data?.topDirs ?? []).reduce(
        (max, d) => (d.bytes > max ? d.bytes : max),
        0,
      ),
    [data],
  );

  const handleNavigateDir = useCallback(
    (mountId: number, relPath: string) => {
      onNavigate?.(String(mountId), cleanRelPath(relPath));
    },
    [onNavigate],
  );

  const handleNavigateFile = useCallback(
    (mountId: number, relPath: string) => {
      onNavigate?.(String(mountId), parentFolderPath(relPath));
    },
    [onNavigate],
  );

  const mountLabel = (mountId: number) =>
    mountNameById.get(String(mountId)) ?? `卷 #${mountId}`;

  return (
    <div className="space-y-4">
      {/* Compact filter header */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2 min-w-0">
          <HardDrive className="w-4 h-4 text-[var(--accent)] shrink-0" />
          <select
            aria-label="筛选挂载卷"
            value={selectedMountId}
            onChange={(e) => setSelectedMountId(e.target.value)}
            style={{ fieldSizing: 'content' } as CSSProperties}
            className={`${compactFilterBaseClass} shrink-0 w-auto max-w-[200px] pr-6 cursor-pointer`}
          >
            <option value="0">全部挂载卷</option>
            {mounts.map((m) => (
              <option key={m.id} value={m.id}>
                {m.name}
              </option>
            ))}
          </select>
          <span className="text-xs text-[var(--fg-3)]">
            基于文件索引实时统计容量分布与重复候选
          </span>
        </div>
        <button
          type="button"
          disabled={loading}
          onClick={() => setRefreshTick((n) => n + 1)}
          className={`inline-flex items-center gap-1.5 h-8 px-3 ${buttonClass}`}
        >
          <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
          刷新
        </button>
      </div>

      <CapacityPanel key={selectedMountId} mount={selectedMountId} navigate={handleNavigateDir}/>
      {error && (
        <div
          role="alert"
          className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-4 py-3 text-xs text-[var(--danger)] flex items-center justify-between gap-3"
        >
          <span className="break-words">{error}</span>
          <button
            type="button"
            onClick={() => setRefreshTick((n) => n + 1)}
            className="shrink-0 underline cursor-pointer font-medium"
          >
            重试
          </button>
        </div>
      )}

      {/* 4 Summary Metric Cards */}
      <div className="grid grid-cols-2 xl:grid-cols-4 gap-3">
        <div className="rounded-[14px] hd-card px-4 py-3 min-w-0">
          <div className="text-[11px] text-[var(--fg-3)]">已索引文件</div>
          <div className="text-lg font-semibold font-mono-num tabular-nums mt-1 truncate">
            {data ? data.indexedFiles.toLocaleString() : '—'}
          </div>
        </div>
        <div className="rounded-[14px] hd-card px-4 py-3 min-w-0">
          <div className="text-[11px] text-[var(--fg-3)]">已索引目录</div>
          <div className="text-lg font-semibold font-mono-num tabular-nums mt-1 truncate">
            {data ? data.indexedDirs.toLocaleString() : '—'}
          </div>
        </div>
        <div className="rounded-[14px] hd-card px-4 py-3 min-w-0">
          <div className="text-[11px] text-[var(--fg-3)]">总占用容量</div>
          <div className="text-lg font-semibold font-mono-num tabular-nums mt-1 truncate">
            {data ? formatBytes(data.totalBytes) : '—'}
          </div>
        </div>
        <div className="rounded-[14px] hd-card px-4 py-3 min-w-0">
          <div className="text-[11px] text-[var(--fg-3)]">潜在重复可省</div>
          <div className="text-lg font-semibold font-mono-num tabular-nums mt-1 truncate text-[var(--warning)]">
            {data ? formatBytes(reclaimableBytes) : '—'}
          </div>
        </div>
      </div>

      {/* Category stacked bar + legend pills */}
      <section className="rounded-[14px] hd-card p-4 space-y-3">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-sm font-semibold m-0">文件类型占比</h2>
          <span className="text-[11px] text-[var(--fg-3)] font-mono-num tabular-nums">
            {data ? formatBytes(data.totalBytes) : '—'}
          </span>
        </div>
        <div
          className="h-3 w-full rounded-full overflow-hidden bg-[var(--surface-2)] border border-[var(--border)] flex"
          role="img"
          aria-label="文件类型容量分布条"
        >
          {bucketStats.map((b) =>
            b.pct > 0 ? (
              <div
                key={b.key}
                style={{
                  width: `${Math.max(b.pct, 0.8)}%`,
                  backgroundColor: b.color,
                }}
                title={`${b.label}: ${formatBytes(b.bytes)} (${b.pct.toFixed(1)}%)`}
                className="h-full transition-all duration-300"
              />
            ) : null,
          )}
        </div>
        <div className="flex flex-wrap gap-2">
          {bucketStats.map((b) => (
            <span
              key={b.key}
              className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11px] border border-[var(--border)] bg-[var(--surface-2)]/60"
            >
              <span
                className="w-2 h-2 rounded-full shrink-0"
                style={{ backgroundColor: b.color }}
              />
              <span className="text-[var(--fg)] font-medium">{b.label}</span>
              <span className="text-[var(--fg-2)] font-mono-num tabular-nums">
                {formatBytes(b.bytes)}
              </span>
              <span className="text-[var(--fg-3)] font-mono-num tabular-nums">
                ({b.pct.toFixed(1)}%)
              </span>
            </span>
          ))}
        </div>
      </section>

      {/* Inner Tabs */}
      <section className="rounded-[14px] hd-card overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 border-b border-[var(--border)]">
          <div
            role="tablist"
            aria-label="空间分析视图"
            className="inline-flex p-0.5 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)]"
          >
            {(
              [
                ['dirs', '目录 Top 20'],
                ['files', '大文件 Top 50'],
                ['dups', '重复文件候选'],
              ] as const
            ).map(([id, label]) => {
              const active = tab === id;
              return (
                <button
                  key={id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setTab(id)}
                  className={`h-7 px-3 rounded-[8px] text-xs font-medium cursor-pointer transition-colors whitespace-nowrap ${
                    active
                      ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs'
                      : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
                  }`}
                >
                  {label}
                </button>
              );
            })}
          </div>
          {loading && (
            <span className="text-[11px] text-[var(--fg-3)]" role="status">
              正在分析…
            </span>
          )}
        </div>

        <div className="divide-y divide-[var(--border)]">
          {!loading && !data && !error && (
            <div className="py-12 text-center text-xs text-[var(--fg-2)]">
              暂无空间分析数据
            </div>
          )}

          {loading && !data && (
            <div className="py-12 text-center text-xs text-[var(--fg-2)]" role="status">
              正在加载空间分析数据…
            </div>
          )}

          {data && tab === 'dirs' && (
            data.topDirs.length === 0 ? (
              <div className="py-12 text-center text-xs text-[var(--fg-2)]">
                暂无目录统计数据，请先确认已完成文件索引
              </div>
            ) : (
              data.topDirs.map((dir) => {
                const ratio = maxDirBytes > 0 ? Math.min(100, (dir.bytes / maxDirBytes) * 100) : 0;
                const displayPath = cleanRelPath(dir.relPath) || '/';
                return (
                  <button
                    key={`${dir.mountId}::${dir.relPath}`}
                    type="button"
                    onClick={() => handleNavigateDir(dir.mountId, dir.relPath)}
                    className="w-full text-left px-4 py-3 hover:bg-[var(--hover)]/65 transition-colors cursor-pointer flex flex-col gap-1.5"
                  >
                    <div className="flex items-center justify-between gap-3 min-w-0">
                      <span className="flex items-center gap-2 min-w-0">
                        <Folder className="w-4 h-4 text-[var(--accent)] shrink-0" />
                        <span className="text-xs font-medium text-[var(--fg)] truncate">
                          {displayPath}
                        </span>
                        <span className="px-1.5 py-0.5 rounded bg-[var(--surface-2)] border border-[var(--border)] text-[10px] text-[var(--fg-3)] shrink-0">
                          {mountLabel(dir.mountId)}
                        </span>
                      </span>
                      <span className="flex items-center gap-3 shrink-0 text-xs font-mono-num tabular-nums">
                        <span className="text-[var(--fg-3)]">
                          {dir.fileCount.toLocaleString()} 文件
                        </span>
                        <span className="font-semibold text-[var(--fg)] w-20 text-right">
                          {formatBytes(dir.bytes)}
                        </span>
                      </span>
                    </div>
                    <div className="h-1.5 w-full rounded-full bg-[var(--surface-2)] overflow-hidden">
                      <div
                        className="h-full rounded-full bg-[var(--accent)]/80"
                        style={{ width: `${Math.max(ratio, 1)}%` }}
                      />
                    </div>
                  </button>
                );
              })
            )
          )}

          {data && tab === 'files' && (
            data.largestFiles.length === 0 ? (
              <div className="py-12 text-center text-xs text-[var(--fg-2)]">
                暂无大文件记录
              </div>
            ) : (
              data.largestFiles.map((file) => {
                const folder = parentFolderPath(file.relPath);
                return (
                  <button
                    key={`${file.mountId}::${file.relPath}`}
                    type="button"
                    onClick={() => handleNavigateFile(file.mountId, file.relPath)}
                    className="w-full text-left px-4 py-2.5 hover:bg-[var(--hover)]/65 transition-colors cursor-pointer flex flex-wrap items-center justify-between gap-2"
                  >
                    <span className="flex items-center gap-2 min-w-0 flex-1">
                      <FileIcon className="w-4 h-4 text-[var(--fg-2)] shrink-0" />
                      <span className="min-w-0">
                        <span className="block text-xs font-medium text-[var(--fg)] truncate">
                          {file.name}
                        </span>
                        <span className="block text-[11px] text-[var(--fg-3)] truncate">
                          {mountLabel(file.mountId)}
                          {folder ? ` / ${folder}` : ' / 根目录'}
                        </span>
                      </span>
                    </span>
                    <span className="flex items-center gap-3 shrink-0 text-xs font-mono-num tabular-nums">
                      <span className="text-[11px] text-[var(--fg-3)] hidden sm:inline">
                        {formatTime(file.mtime)}
                      </span>
                      <span className="font-semibold text-[var(--fg)] w-20 text-right">
                        {formatBytes(file.size)}
                      </span>
                    </span>
                  </button>
                );
              })
            )
          )}

          {data && tab === 'dups' && (
            data.duplicateCandidates.length === 0 ? (
              <div className="py-12 text-center text-xs text-[var(--fg-2)]">
                暂未发现重复文件候选
              </div>
            ) : (
              data.duplicateCandidates.map((group, idx) => (
                <div key={`${group.size}-${group.count}-${idx}`} className="px-4 py-3 space-y-2">
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                    <span className="inline-flex items-center gap-1.5 font-medium text-[var(--fg)]">
                      <Copy className="w-3.5 h-3.5 text-[var(--warning)] shrink-0" />
                      <span>单文件 {formatBytes(group.size)}</span>
                      <span className="text-[var(--fg-3)]">· {group.count} 份</span>
                    </span>
                    <span className="px-2 py-0.5 rounded-full bg-[var(--warning-soft)] text-[var(--warning)] text-[11px] font-mono-num tabular-nums font-medium">
                      候选上限 {formatBytes(group.reclaimableBytes)}
                    </span>
                  </div>
                  <VerifyFiles files={group.files} key={JSON.stringify(group.files)}/>
                  <div className="space-y-1 pl-5">
                    {group.files.map((f) => {
                      const folder = parentFolderPath(f.relPath);
                      return (
                        <button
                          key={`${f.mountId}::${f.relPath}`}
                          type="button"
                          onClick={() => handleNavigateFile(f.mountId, f.relPath)}
                          className="w-full text-left px-2.5 py-1.5 rounded-lg hover:bg-[var(--hover)]/75 transition-colors cursor-pointer flex items-center justify-between gap-2 text-xs"
                        >
                          <span className="flex items-center gap-2 min-w-0">
                            <FolderOpen className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
                            <span className="truncate text-[var(--fg)]">{f.name}</span>
                            <span className="text-[11px] text-[var(--fg-3)] truncate">
                              {mountLabel(f.mountId)}
                              {folder ? ` / ${folder}` : ''}
                            </span>
                          </span>
                          <span className="text-[11px] text-[var(--accent)] shrink-0">
                            前往目录
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              ))
            )
          )}
        </div>
      </section>
    </div>
  );
}
