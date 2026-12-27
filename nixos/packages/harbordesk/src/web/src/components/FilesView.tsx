import { useEffect, useRef, useState } from 'react';
import {
  Archive,
  Check,
  ChevronLeft,
  ChevronRight,
  Cloud,
  Copy,
  Download,
  Edit3,
  ExternalLink,
  Eye,
  EyeOff,
  Folder,
  FolderInput,
  Grid2x2,
  HardDrive,
  List,
  MoreVertical,
  PanelRight,
  Plus,
  RotateCcw,
  RotateCw,
  Search,
  Server,
  Share2,
  Star,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import type {
  DemoFile,
  DemoMount,
  DemoShare,
  DemoTrashItem,
  MountId,
  PageId,
} from '../types';
import { request } from '../api';
import { loadLiveFiles, liveFileQuery } from '../liveAdapter';
import {
  loadFileViewPreferences,
  saveFileViewPreferences,
  type FileSort,
} from '../lib/fileViewPreferences';
import {
  fileTypeLabel,
  formatFileTimestamp,
  MONO_META_KEYS,
} from '../lib/fileMeta';
import { FileActionModal } from './FileActionModal';
import { ActionDialog } from './ManagementUI';
import { FileContextModal } from './FileContextModal';
import { FileGlyph } from './FileIcons';
import { QuickLookModal } from './QuickLookModal';
import { ShareAddressButton } from './ShareAddressButton';

interface FilesViewProps {
  live?: boolean;
  initialFolder?: string;
  onNavigateToFolder?: (mount: string, path: string) => void;
  onPageChange?: (page: PageId) => void;
  page: PageId;
  mount: MountId;
  mounts: DemoMount[];
  onMountChange: (m: MountId) => void;
  files: DemoFile[];
  shares: DemoShare[];
  trash: DemoTrashItem[];
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
  onToast: (msg: string) => void;
  onOpenStackEditor: (stackName: string, compose?: string) => void;
}

function formatListDate(f: DemoFile): string {
  return formatFileTimestamp(f.modifiedAt, f.mtime);
}

type ListColumnKey =
  | 'size'
  | 'type'
  | 'mtime'
  | 'ctime'
  | 'atime'
  | 'perm'
  | 'owner'
  | 'group';
type ListColumns = Record<ListColumnKey, boolean>;
const DEFAULT_LIST_COLUMNS: ListColumns = {
  size: true,
  type: true,
  mtime: true,
  ctime: false,
  atime: false,
  perm: false,
  owner: false,
  group: false,
};
const LIST_COLUMNS_KEY = 'harbordesk-file-columns';

function loadListColumns(): ListColumns {
  try {
    const raw = window.localStorage.getItem(LIST_COLUMNS_KEY);
    if (!raw) return DEFAULT_LIST_COLUMNS;
    const parsed = JSON.parse(raw) as Partial<ListColumns>;
    return {
      size: typeof parsed.size === 'boolean' ? parsed.size : true,
      type: typeof parsed.type === 'boolean' ? parsed.type : true,
      mtime: typeof parsed.mtime === 'boolean' ? parsed.mtime : true,
      ctime: typeof parsed.ctime === 'boolean' ? parsed.ctime : false,
      atime: typeof parsed.atime === 'boolean' ? parsed.atime : false,
      perm: typeof parsed.perm === 'boolean' ? parsed.perm : false,
      owner: typeof parsed.owner === 'boolean' ? parsed.owner : false,
      group: typeof parsed.group === 'boolean' ? parsed.group : false,
    };
  } catch {
    return DEFAULT_LIST_COLUMNS;
  }
}

export function FilesView({
  live = false,
  initialFolder = '',
  onNavigateToFolder,
  onPageChange,
  page: pageProp,
  mount,
  mounts,
  onMountChange,
  files: demoFiles,
  shares,
  trash,
  onAction,
  onToast,
  onOpenStackEditor,
}: FilesViewProps) {
  const [localPage, setLocalPage] = useState<PageId>(pageProp);
  useEffect(() => {
    setLocalPage(pageProp);
  }, [pageProp]);
  const page = localPage;
  const switchSection = (next: PageId) => {
    setLocalPage(next);
    setQuickLookId(null);
    setChecked([]);
    setMultiMode(false);
    if (next === 'files') {
      setSubFolder('');
    }
    onPageChange?.(next);
  };
  const [subFolder, setSubFolder] = useState(initialFolder);
  const [navHistory, setNavHistory] = useState<
    Array<{ mount: MountId; folder: string }>
  >(() => [{ mount, folder: initialFolder }]);
  const [navIdx, setNavIdx] = useState(0);
  const navIdxRef = useRef(0);
  navIdxRef.current = navIdx;
  const pendingFolderRef = useRef<string | null>(null);
  const historyNavRef = useRef(false);
  const [editingPath, setEditingPath] = useState(false);
  const [pathDraft, setPathDraft] = useState('');
  const pathInputRef = useRef<HTMLInputElement | null>(null);
  const [starredPaths, setStarredPaths] = useState<Set<string>>(
    () => new Set(),
  );
  const [starBusy, setStarBusy] = useState(false);
  const [preferences, setPreferences] = useState(loadFileViewPreferences);
  const { viewMode, sort, sortDir, showHidden, inspectorOpen } = preferences;
  const [query, setQuery] = useState('');
  const [visibleCols, setVisibleCols] = useState<ListColumns>(loadListColumns);
  const [colMenuPos, setColMenuPos] = useState<{
    top: number;
    right: number;
  } | null>(null);

  useEffect(() => {
    saveFileViewPreferences(preferences);
  }, [preferences]);

  useEffect(() => {
    try {
      window.localStorage.setItem(LIST_COLUMNS_KEY, JSON.stringify(visibleCols));
    } catch {
      /* ignore storage quota/privacy errors */
    }
  }, [visibleCols]);

  useEffect(() => {
    if (!colMenuPos) return;
    const close = () => setColMenuPos(null);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    window.addEventListener('click', close);
    window.addEventListener('resize', close);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('click', close);
      window.removeEventListener('resize', close);
      window.removeEventListener('keydown', onKey);
    };
  }, [colMenuPos]);
  const [contextFile, setContextFile] = useState<DemoFile | null>(null);
  const [contextMenu, setContextMenu] = useState<{
    x: number;
    y: number;
    item: DemoFile;
  } | null>(null);
  const [itemDialog, setItemDialog] = useState<{
    kind: 'rename' | 'extract' | 'trash';
    item: DemoFile;
    name: string;
  } | null>(null);
  const [trashConfirm, setTrashConfirm] = useState<string | null>(null);
  const [multiMode, setMultiMode] = useState(false);
  const [checked, setChecked] = useState<string[]>([]);
  const [deleteSelection, setDeleteSelection] = useState<DemoFile[] | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [quickLookId, setQuickLookId] = useState<string | null>(null);

  const [liveFiles, setLiveFiles] = useState<DemoFile[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [revision, setRevision] = useState(0);
  const [action, setAction] = useState<{
    mode: 'create' | 'upload' | 'transfer' | 'share';
    files: DemoFile[];
    uploads?: File[];
    move?: boolean;
  } | null>(null);
  const files = live ? liveFiles : demoFiles;
  const permanentDelete = (file: DemoFile) => {
    const type = mounts.find(m => m.id === file.mount)?.type;
    return type === 'smb' || type === 'pan115';
  };
  const activeMountObj = mounts.find((m) => m.id === mount) ?? mounts[0];
  const currentFolderKey = `${mount}::${subFolder}`;
  const isCurrentFolderStarred =
    Boolean(subFolder) && starredPaths.has(currentFolderKey);

  function pushNavHistory(nextMount: MountId, nextFolder: string) {
    const idx = navIdxRef.current;
    setNavHistory((prev) => {
      const base = prev.slice(0, idx + 1);
      const last = base[base.length - 1];
      if (last && last.mount === nextMount && last.folder === nextFolder) {
        return prev;
      }
      const next = [...base, { mount: nextMount, folder: nextFolder }];
      navIdxRef.current = next.length - 1;
      queueMicrotask(() => setNavIdx(next.length - 1));
      return next;
    });
  }

  function navigateLocation(nextMount: MountId, nextFolder: string) {
    const cleanFolder = nextFolder.replace(/^\/+|\/+$/g, '');
    setEditingPath(false);
    setQuickLookId(null);
    setSelectedId(null);
    setChecked([]);
    pushNavHistory(nextMount, cleanFolder);
    if (nextMount !== mount) {
      pendingFolderRef.current = cleanFolder;
      onMountChange(nextMount);
    }
    setSubFolder(cleanFolder);
  }

  function goHistory(delta: -1 | 1) {
    const targetIdx = navIdx + delta;
    const target = navHistory[targetIdx];
    if (!target) return;
    historyNavRef.current = true;
    setEditingPath(false);
    setQuickLookId(null);
    setSelectedId(null);
    setChecked([]);
    setNavIdx(targetIdx);
    if (target.mount !== mount) {
      pendingFolderRef.current = target.folder;
      onMountChange(target.mount);
    }
    setSubFolder(target.folder);
  }

  function beginEditPath() {
    const mountLabel = activeMountObj?.name ?? mount;
    const fullPath = `/${mountLabel}${subFolder ? '/' + subFolder : ''}`;
    setPathDraft(fullPath);
    setEditingPath(true);
  }

  function commitEditPath() {
    const normalized = pathDraft
      .trim()
      .replace(/\\/g, '/')
      .replace(/\/+/g, '/')
      .replace(/^\/+|\/+$/g, '');
    setEditingPath(false);
    if (!normalized) {
      navigateLocation(mount, '');
      return;
    }
    const parts = normalized.split('/').filter(Boolean);
    const first = parts[0].toLowerCase();
    const matchedMount = mounts.find(
      (m) =>
        m.name.toLowerCase() === first ||
        (m.slug && m.slug.toLowerCase() === first) ||
        m.id.toLowerCase() === first,
    );
    if (matchedMount) {
      navigateLocation(matchedMount.id, parts.slice(1).join('/'));
      return;
    }
    navigateLocation(mount, parts.join('/'));
  }

  async function toggleCurrentFolderStar() {
    if (!live) {
      onToast('演示模式暂不支持收藏目录');
      return;
    }
    if (!subFolder || starBusy) return;
    setStarBusy(true);
    try {
      const data = await request<{ starred?: boolean }>(
        '/api/favorites/toggle',
        {
          method: 'POST',
          body: JSON.stringify({ mountId: Number(mount), path: subFolder }),
        },
      );
      setStarredPaths((prev) => {
        const next = new Set(prev);
        if (data?.starred ?? !prev.has(currentFolderKey)) {
          next.add(currentFolderKey);
        } else {
          next.delete(currentFolderKey);
        }
        return next;
      });
      onToast(
        (data?.starred ?? !isCurrentFolderStarred)
          ? '已收藏当前目录'
          : '已取消收藏当前目录',
      );
    } catch (e) {
      onToast((e as Error).message || '更新收藏失败');
    } finally {
      setStarBusy(false);
    }
  }

  useEffect(() => {
    if (!editingPath) return;
    const input = pathInputRef.current;
    if (!input) return;
    input.focus();
    input.select();
  }, [editingPath]);

  useEffect(() => {
    if (!live) return;
    const controller = new AbortController();
    void request<{
      items?: Array<{ mountId?: number | string; relPath?: string }>;
    }>('/api/favorites', { signal: controller.signal })
      .then((data) => {
        if (controller.signal.aborted) return;
        const next = new Set<string>();
        for (const it of data.items ?? []) {
          if (it.mountId != null && it.relPath) {
            next.add(`${String(it.mountId)}::${String(it.relPath)}`);
          }
        }
        setStarredPaths(next);
      })
      .catch(() => {
        /* ignore background favorites sync errors */
      });
    return () => controller.abort();
  }, [live, revision]);

  useEffect(() => {
    const nextFolder = pendingFolderRef.current ?? initialFolder;
    pendingFolderRef.current = null;
    setSubFolder(nextFolder);
    setEditingPath(false);
    setQuickLookId(null);
    setSelectedId(null);
    setChecked([]);
    if (historyNavRef.current) {
      historyNavRef.current = false;
      return;
    }
    pushNavHistory(mount, nextFolder);
  }, [mount, page, initialFolder]);
  useEffect(() => {
    const refresh = () => setRevision((n) => n + 1);
    window.addEventListener('harbordesk:files-refresh', refresh);
    return () =>
      window.removeEventListener('harbordesk:files-refresh', refresh);
  }, []);
  useEffect(() => {
    if (!live || !['files', 'starred', 'recent'].includes(page)) return;
    const controller = new AbortController();
    setLoading(true);
    setLoadError('');
    void loadLiveFiles(
      mounts,
      mount,
      subFolder,
      page,
      controller.signal,
      showHidden,
    )
      .then((data) => {
        if (!controller.signal.aborted) setLiveFiles(data);
      })
      .catch((e) => {
        if (!controller.signal.aborted) setLoadError(e.message);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [live, mounts, mount, subFolder, page, revision, showHidden]);
  useEffect(() => {
    if (!contextMenu) return;
    const close = () => setContextMenu(null);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    window.addEventListener('click', close);
    window.addEventListener('resize', close);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('click', close);
      window.removeEventListener('resize', close);
      window.removeEventListener('keydown', onKey);
    };
  }, [contextMenu]);

  async function downloadZipPaths(mountId: string, paths: string[]) {
    try {
      const response = await fetch('/api/files/zip', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ mountId: Number(mountId), paths }),
      });
      if (!response.ok)
        throw new Error((await response.json()).error || '打包下载失败');
      const url = URL.createObjectURL(await response.blob());
      const a = document.createElement('a');
      a.href = url;
      a.download = 'archive.zip';
      a.click();
      window.setTimeout(() => URL.revokeObjectURL(url), 60000);
    } catch (e) {
      onToast((e as Error).message);
    }
  }

  async function zipSelected() {
    try {
      const selected = files.filter((f) => checked.includes(f.id));
      if (selected.length === 0) return;
      if (new Set(selected.map((f) => f.mount)).size !== 1)
        throw new Error('打包下载请在同一挂载卷中选择文件');
      await downloadZipPaths(
        selected[0].mount,
        selected.map((f) => f.relPath ?? f.name),
      );
    } catch (e) {
      onToast((e as Error).message);
    }
  }

  const filesSidebar = (
    <nav aria-label="文件空间导航" className="hd-win-sidebar no-scrollbar">
      <div className="hd-win-sidebar-lbl">文件空间</div>
      <button
        type="button"
        onClick={() => switchSection('files')}
        aria-current={page === 'files' ? 'page' : undefined}
        className={`hd-win-nav-item ${page === 'files' ? 'is-active' : ''}`}
      >
        <span className="flex items-center gap-2.5 min-w-0">
          <Folder className="w-4 h-4 shrink-0" />
          <span className="truncate">全部文件</span>
        </span>
      </button>
      <button
        type="button"
        onClick={() => switchSection('starred')}
        aria-current={page === 'starred' ? 'page' : undefined}
        className={`hd-win-nav-item ${page === 'starred' ? 'is-active' : ''}`}
      >
        <span className="flex items-center gap-2.5 min-w-0">
          <Star className="w-4 h-4 shrink-0" />
          <span className="truncate">星标收藏</span>
        </span>
      </button>
      <button
        type="button"
        onClick={() => switchSection('shares')}
        aria-current={page === 'shares' ? 'page' : undefined}
        className={`hd-win-nav-item ${page === 'shares' ? 'is-active' : ''}`}
      >
        <span className="flex items-center gap-2.5 min-w-0">
          <Share2 className="w-4 h-4 shrink-0" />
          <span className="truncate">外链分享</span>
        </span>
        {shares.length > 0 && (
          <>
            {' '}
            <span className="hd-win-nav-count font-mono-num">{shares.length}</span>
          </>
        )}
      </button>
      <button
        type="button"
        onClick={() => switchSection('trash')}
        aria-current={page === 'trash' ? 'page' : undefined}
        className={`hd-win-nav-item ${page === 'trash' ? 'is-active' : ''}`}
      >
        <span className="flex items-center gap-2.5 min-w-0">
          <Trash2 className="w-4 h-4 shrink-0" />
          <span className="truncate">回收站</span>
        </span>
        {trash.length > 0 && (
          <>
            {' '}
            <span className="hd-win-nav-count font-mono-num">{trash.length}</span>
          </>
        )}
      </button>

      {mounts.length > 0 && (
        <>
          <div className="hd-win-sidebar-sep" aria-hidden="true" />
          <div className="hd-win-sidebar-lbl">挂载卷</div>
          {mounts.map((m) => {
            const active = page === 'files' && mount === m.id;
            const Icon = m.type === 'pan115' ? Cloud : m.type === 'smb' ? Server : HardDrive;
            return (
              <button
                key={m.id}
                type="button"
                onClick={() => {
                  setLocalPage('files');
                  onPageChange?.('files');
                  navigateLocation(m.id, '');
                }}
                aria-current={active ? 'page' : undefined}
                className={`hd-win-nav-item ${active ? 'is-active' : ''}`}
              >
                <span className="flex items-center gap-2.5 min-w-0">
                  <Icon className="w-4 h-4 shrink-0" />
                  <span className="truncate">{m.name}</span>
                </span>
              </button>
            );
          })}
        </>
      )}
    </nav>
  );

  if (page === 'shares') {
    return (
      <div className="hd-win-body-layout">
        {filesSidebar}
        <div className="flex flex-col flex-1 min-w-0 min-h-0 overflow-hidden">
          <header className="hd-topbar hd-page-header">
            <div className="flex items-center gap-2.5">
              <h1 className="hd-page-title">外链分享</h1>
              <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium font-mono-num bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
                {shares.length} 个分享
              </span>
            </div>
            <div className="flex items-center gap-3">
              <span className="text-xs text-[var(--fg-2)]">
                支持提取码 · 有效期 · 仅预览 · 115 直链
              </span>
              {live && <ShareAddressButton onToast={onToast} />}
            </div>
          </header>
          <div className="p-6 overflow-auto">
            <div className="rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--surface)]">
              {shares.length === 0 ? (
                <div className="py-14 text-center text-sm text-[var(--fg-2)]">
                  暂无外链分享
                </div>
              ) : (
                shares.map((s) => (
                  <div
                    key={s.id}
                    className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 border-b last:border-b-0 border-[var(--border)] hover:bg-[var(--hover)]/60"
                  >
                    <div className="min-w-0">
                      <div className="font-medium text-sm">{s.name}</div>
                      <div className="text-xs text-[var(--fg-2)] font-mono-num mt-0.5">
                        {s.url} · 提取码 {s.code} · {s.expiry} · {s.mode}
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        onClick={() =>
                          void navigator.clipboard
                            .writeText(s.url)
                            .then(() => onToast('已复制分享链接'))
                            .catch(() => onToast('复制失败，请手动复制链接'))
                        }
                        className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg border border-[var(--border)] text-xs hover:bg-[var(--hover)] cursor-pointer"
                      >
                        <Copy className="w-3.5 h-3.5" /> 复制
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          void onAction('share.delete', { id: s.id }).catch(
                            () => {},
                          )
                        }
                        className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg border border-[var(--danger)]/30 bg-[var(--danger-soft)] text-[var(--danger)] text-xs cursor-pointer"
                      >
                        取消分享
                      </button>
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>
        </div>
      </div>
    );
  }

  if (page === 'trash') {
    return (
      <div className="hd-win-body-layout">
        {filesSidebar}
        <div className="flex flex-col flex-1 min-w-0 min-h-0 overflow-hidden">
          <header className="hd-topbar hd-page-header">
            <h1 className="hd-page-title">回收站</h1>
            <button
              type="button"
              disabled={trash.length === 0}
              onClick={() => setTrashConfirm('*')}
              className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs font-medium hover:brightness-95 disabled:opacity-40 cursor-pointer transition-all"
            >
              <Trash2 className="w-3.5 h-3.5" /> 清空回收站
            </button>
          </header>
          <div className="p-6 overflow-auto space-y-3">
            <p className="text-xs text-[var(--fg-2)]">
              按挂载卷隔离的安全回收站，还原时恢复至原路径。
            </p>
            <div className="rounded-[14px] overflow-hidden hd-card">
              {trash.length === 0 ? (
                <div className="py-14 text-center text-sm text-[var(--fg-2)]">
                  回收站为空
                </div>
              ) : (
                trash.map((t) => (
                  <div
                    key={t.id}
                    className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 border-b last:border-b-0 border-[var(--border)]"
                  >
                    <div className="min-w-0">
                      <div className="font-medium text-sm truncate">{t.name}</div>
                      <div className="text-xs text-[var(--fg-2)] font-mono-num">
                        {t.mount} · {t.size} · {t.deleted}
                      </div>
                    </div>
                    <div className="flex items-center gap-2 shrink-0">
                      <button
                        type="button"
                        onClick={() => setTrashConfirm(t.id)}
                        className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs font-medium hover:brightness-95 cursor-pointer transition-all"
                      >
                        <Trash2 className="w-3.5 h-3.5" /> 彻底删除
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          void onAction('trash.restore', { id: t.id }).catch(
                            () => {},
                          )
                        }
                        className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] border border-[var(--border)] bg-[var(--surface)] text-xs font-medium hover:bg-[var(--hover)] cursor-pointer transition-colors"
                      >
                        <RotateCcw className="w-3.5 h-3.5" /> 还原
                      </button>
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>
          {trashConfirm && (
            <ActionDialog
              title={trashConfirm === '*' ? '清空回收站' : '彻底删除文件'}
              danger
              message="操作将永久删除回收站中的数据，无法还原。"
              onClose={() => setTrashConfirm(null)}
              onSubmit={() =>
                onAction(trashConfirm === '*' ? 'trash.empty' : 'trash.purge', {
                  id: trashConfirm,
                })
              }
            />
          )}
        </div>
      </div>
    );
  }

  const visibleFiles = files
    .filter((f) => {
      if (page === 'starred') {
        if (!f.starred) return false;
      } else if (page === 'recent') {
        // show all as recent sample
      } else {
        if (f.mount !== mount) return false;
        if (f.folder !== subFolder) return false;
      }
      if (
        query.trim() &&
        !f.name.toLowerCase().includes(query.trim().toLowerCase())
      )
        return false;
      return true;
    })
    .sort((a, b) => {
      if ((a.kind === 'dir') !== (b.kind === 'dir'))
        return a.kind === 'dir' ? -1 : 1;
      const mul = sortDir === 'asc' ? 1 : -1;
      if (sort === 'size')
        return ((a.sizeBytes ?? 0) - (b.sizeBytes ?? 0)) * mul;
      if (sort === 'time') {
        const ta = Date.parse(a.modifiedAt ?? '');
        const tb = Date.parse(b.modifiedAt ?? '');
        return ((Number.isNaN(ta) ? 0 : ta) - (Number.isNaN(tb) ? 0 : tb)) * mul;
      }
      if (sort === 'ctime') {
        const ta = Date.parse(a.createdAt ?? '');
        const tb = Date.parse(b.createdAt ?? '');
        return ((Number.isNaN(ta) ? 0 : ta) - (Number.isNaN(tb) ? 0 : tb)) * mul;
      }
      if (sort === 'atime') {
        const ta = Date.parse(a.accessAt ?? '');
        const tb = Date.parse(b.accessAt ?? '');
        return ((Number.isNaN(ta) ? 0 : ta) - (Number.isNaN(tb) ? 0 : tb)) * mul;
      }
      return a.name.localeCompare(b.name, undefined, { numeric: true }) * mul;
    });

  function toggleColumnSort(col: FileSort) {
    setPreferences((current) => ({
      ...current,
      sort: col,
      sortDir: current.sort === col
        ? current.sortDir === 'asc' ? 'desc' : 'asc'
        : col === 'name' ? 'asc' : 'desc',
    }));
  }

  function sortIndicator(col: 'name' | 'size' | 'time' | 'ctime' | 'atime') {
    if (sort !== col) return null;
    return (
      <span
        className="ml-1 text-[9px] text-[var(--fg-3)] inline-block align-middle"
        aria-hidden="true"
      >
        {sortDir === 'asc' ? '▲' : '▼'}
      </span>
    );
  }

  const selectedFile =
    files.find((f) => f.id === (quickLookId ?? selectedId)) ??
    visibleFiles[0] ??
    null;
  const quickLookFile = quickLookId
    ? (files.find((f) => f.id === quickLookId) ?? null)
    : null;

  const title =
    page === 'starred'
      ? '星标收藏'
      : page === 'recent'
        ? '最近访问'
        : (activeMountObj?.name ?? '全部文件');

  function toggleCheck(id: string) {
    setChecked((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    );
  }

  function openItem(f: DemoFile) {
    if (multiMode) {
      toggleCheck(f.id);
      return;
    }
    setSelectedId(f.id);
    if (f.kind === 'dir') {
      if (page !== 'files') {
        const nextFolder = f.relPath ?? f.folder + '/' + f.name;
        setLocalPage('files');
        onPageChange?.('files');
        if (onNavigateToFolder) {
          onNavigateToFolder(f.mount, nextFolder);
        } else {
          navigateLocation(f.mount, nextFolder);
        }
        return;
      }
      navigateLocation(
        mount,
        f.relPath ?? (subFolder ? subFolder + '/' + f.name : f.name),
      );
      return;
    }
    if (
      f.kind === 'yaml' ||
      f.kind === 'json' ||
      f.kind === 'md' ||
      f.kind === 'env' ||
      f.kind === 'img' ||
      f.kind === 'vid' ||
      f.kind === 'text' ||
      f.kind === 'audio' ||
      f.kind === 'pdf' ||
      f.kind === 'dxf' ||
      f.kind === 'vsdx' ||
      f.kind === 'archive' ||
      f.kind === 'file'
    ) {
      setQuickLookId(f.id);
    } else {
      onToast(`QuickLook 预览：${f.name}`);
    }
  }

  const viewControls = (
    <div className="flex items-center gap-2 text-xs text-[var(--fg-3)] shrink-0">
      {page === 'files' && (
        <button
          type="button"
          onClick={() => setPreferences((current) => ({ ...current, showHidden: !current.showHidden }))}
          title={showHidden ? '隐藏点文件' : '显示隐藏文件'}
          aria-label={showHidden ? '隐藏点文件' : '显示隐藏文件'}
          aria-pressed={showHidden}
          className="h-8 w-8 rounded-[9px] grid place-items-center hover:bg-[var(--hover)] cursor-pointer transition-colors"
        >
          {showHidden ? (
            <Eye className="w-3.5 h-3.5 text-[var(--accent)]" />
          ) : (
            <EyeOff className="w-3.5 h-3.5" />
          )}
        </button>
      )}
      <select
        aria-label="文件排序"
        className="h-8 bg-[var(--surface)] border border-[var(--border)] rounded-[9px] px-2.5 text-xs text-[var(--fg-2)] shadow-[var(--shadow-sm)] outline-none cursor-pointer"
        value={sort}
        onChange={(e) => {
          const nextSort = e.target.value as FileSort;
          setPreferences((current) => ({ ...current, sort: nextSort }));
        }}
      >
        <option value="name">按名称</option>
        <option value="time">按时间</option>
        <option value="size">按大小</option>
        <option value="ctime">按创建日期</option>
        <option value="atime">按最近访问时间</option>
      </select>
      {page === 'files' && (
        <span
          className="w-px h-4 bg-[var(--border-strong)] mx-0.5 shrink-0"
          aria-hidden="true"
        />
      )}
      <div className="inline-flex p-0.5 rounded-[9px] border border-[var(--border)] bg-[var(--surface-2)] h-8 items-center">
        <button
          type="button"
          onClick={() => setPreferences((current) => ({ ...current, viewMode: 'grid' }))}
          aria-label="网格视图"
          aria-pressed={viewMode === 'grid'}
          className={`h-7 w-7 rounded-[7px] grid place-items-center cursor-pointer transition-colors ${
            viewMode === 'grid'
              ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs'
              : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
          }`}
        >
          <Grid2x2 className="w-3.5 h-3.5" />
        </button>
        <button
          type="button"
          onClick={() => setPreferences((current) => ({ ...current, viewMode: 'list' }))}
          aria-label="列表视图"
          aria-pressed={viewMode === 'list'}
          className={`h-7 w-7 rounded-[7px] grid place-items-center cursor-pointer transition-colors ${
            viewMode === 'list'
              ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs'
              : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
          }`}
        >
          <List className="w-3.5 h-3.5" />
        </button>
      </div>
      <button
        type="button"
        onClick={() => setPreferences((current) => ({ ...current, inspectorOpen: !current.inspectorOpen }))}
        aria-label="文件信息面板"
        aria-pressed={inspectorOpen}
        title="文件信息面板"
        className={`h-8 w-8 rounded-[9px] border grid place-items-center cursor-pointer transition-colors ${
          inspectorOpen
            ? 'bg-[var(--accent-soft)] text-[var(--accent)] border-[var(--selected-border)]'
            : 'border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--hover)]'
        }`}
      >
        <PanelRight className="w-4 h-4" />
      </button>
    </div>
  );

  return (
    <div
      className="flex flex-col h-full min-h-0"
      onDragOver={(e) => {
        if (live && page === 'files' && e.dataTransfer.types.includes('Files'))
          e.preventDefault();
      }}
      onDrop={(e) => {
        if (!live || page !== 'files' || !e.dataTransfer.files.length) return;
        e.preventDefault();
        if (document.querySelector('[role=dialog][aria-modal="true"]')) return;
        setAction({
          mode: 'upload',
          files: [],
          uploads: Array.from(e.dataTransfer.files),
        });
      }}
    >
      {/* FileShelf Main Body: unified DSM left sidebar + right file pane */}
      <div className="hd-win-body-layout flex-1">
        {filesSidebar}
        <div className="flex flex-col flex-1 min-w-0 min-h-0 overflow-hidden">
      {/* FileShelf Top Header */}
      <header className="hd-topbar hd-page-header">
        <div className="flex flex-wrap items-center gap-2.5 min-w-0">
          <h1 className="hd-page-title">
            <button
              type="button"
              onClick={() => {
                setSubFolder('');
                setQuickLookId(null);
              }}
              className="rounded-md hover:bg-[var(--hover)] cursor-pointer"
            >
              {page === 'files' ? (mounts.find((m) => m.id === mount)?.name ?? '文件空间') : title}
            </button>
          </h1>
          <span className="inline-flex items-center px-2 py-0.5 rounded-full text-[11px] font-medium font-mono-num bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)] shrink-0">
            {visibleFiles.length} 项
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-2 shrink-0">
          <label className="flex items-center gap-1.5 h-8 px-2.5 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)] w-52 sm:w-56 transition-colors focus-within:border-[var(--accent)] focus-within:bg-[var(--surface-solid)]">
            <Search className="w-3.5 h-3.5 shrink-0" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="秒搜文件…"
              className="w-full min-w-0 bg-transparent outline-none text-xs text-[var(--fg)]"
            />
            <button
              type="button"
              title={live ? '打开全局搜索' : '快捷键搜索'}
              onClick={(e) => {
                if (!live) return;
                e.preventDefault();
                window.dispatchEvent(new Event('harbordesk:search'));
              }}
              className="text-[10px] font-mono-num px-1.5 py-0.5 rounded-[5px] border border-[var(--border)] bg-[var(--card-bg)] text-[var(--fg-2)] whitespace-nowrap shrink-0 hover:border-[var(--accent)] hover:text-[var(--accent)] cursor-pointer transition-colors"
            >
              {typeof navigator !== 'undefined' &&
              /Mac|iPhone|iPad/i.test(navigator.platform || '')
                ? '⌘K'
                : 'Ctrl K'}
            </button>
          </label>
          <span
            className="w-px h-4 bg-[var(--border-strong)] mx-0.5 shrink-0 hidden sm:block"
            aria-hidden="true"
          />
          {page === 'files' ? (
            <>
              <button
                type="button"
                onClick={() =>
                  live
                    ? setAction({ mode: 'upload', files: [] })
                    : onToast('演示模式不上传真实文件')
                }
                className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer transition-colors active:scale-[0.975]"
              >
                <Upload className="w-3.5 h-3.5" /> 上传
              </button>
              <button
                type="button"
                onClick={() =>
                  live
                    ? setAction({ mode: 'create', files: [] })
                    : onToast('演示模式不支持新建真实文件')
                }
                className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] border border-[var(--border)] bg-[var(--surface)] shadow-[var(--shadow-sm)] text-xs font-medium hover:bg-[var(--hover)] cursor-pointer transition-colors whitespace-nowrap shrink-0"
              >
                <Plus className="w-3.5 h-3.5" /> 新建
              </button>
            </>
          ) : (
            <>
              {viewControls}
              <span
                className="w-px h-4 bg-[var(--border-strong)] mx-0.5 shrink-0 hidden sm:block"
                aria-hidden="true"
              />
            </>
          )}
          <button
            type="button"
            onClick={() => {
              setMultiMode((v) => !v);
              setChecked([]);
            }}
            className={`h-8 px-3 rounded-[10px] border text-xs font-medium cursor-pointer transition-colors whitespace-nowrap shrink-0 ${
              multiMode
                ? 'bg-[var(--accent-soft)] border-[var(--selected-border)] text-[var(--accent)]'
                : 'border-[var(--border)] bg-[var(--surface)] shadow-[var(--shadow-sm)] hover:bg-[var(--hover)]'
            }`}
          >
            多选
          </button>
        </div>
      </header>

      {/* Merged Navigation & View Toolbar / Multi-select bar */}
      {multiMode ? (
        <div
          className="flex flex-wrap items-center justify-between gap-2 px-6 py-2 border-b border-[var(--border)] shrink-0"
          style={{ background: 'var(--accent-soft)' }}
        >
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() =>
                setChecked(
                  checked.length === visibleFiles.length
                    ? []
                    : visibleFiles.map((f) => f.id),
                )
              }
              className="h-7 px-2.5 rounded-lg bg-[var(--surface)] border border-[var(--border)] text-xs font-medium cursor-pointer"
            >
              全选
            </button>
            <span className="text-xs font-semibold text-[var(--accent)]">
              已选 {checked.length} 项
            </span>
            <button
              type="button"
              disabled={!checked.length}
              onClick={() =>
                live ? void zipSelected() : onToast('演示模式不下载真实文件')
              }
              className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg bg-[var(--surface)] border border-[var(--border)] text-xs disabled:opacity-40 cursor-pointer"
            >
              <Download className="w-3.5 h-3.5" /> 打包下载
            </button>
            <button
              type="button"
              disabled={!checked.length}
              onClick={() =>
                live
                  ? setAction({
                      mode: 'transfer',
                      files: files.filter((f) => checked.includes(f.id)),
                      move: false,
                    })
                  : onToast('演示模式不复制真实文件')
              }
              className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg bg-[var(--surface)] border border-[var(--border)] text-xs disabled:opacity-40 cursor-pointer"
            >
              <Copy className="w-3.5 h-3.5" /> 复制
            </button>
            <button
              type="button"
              disabled={
                !checked.length ||
                files.some((f) => checked.includes(f.id) && f.perm !== 'RW')
              }
              onClick={() =>
                live
                  ? setAction({
                      mode: 'transfer',
                      files: files.filter((f) => checked.includes(f.id)),
                      move: true,
                    })
                  : onToast('演示模式不移动真实文件')
              }
              className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg bg-[var(--surface)] border border-[var(--border)] text-xs disabled:opacity-40 cursor-pointer"
            >
              <FolderInput className="w-3.5 h-3.5" /> 移动
            </button>
            <button
              type="button"
              disabled={!checked.length}
              onClick={() => {
                setDeleteSelection(files.filter(f => checked.includes(f.id)));
              }}
              className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs disabled:opacity-40 cursor-pointer"
            >
              <Trash2 className="w-3.5 h-3.5" /> {files.some(f => checked.includes(f.id) && permanentDelete(f)) ? '删除' : '移入回收站'}
            </button>
          </div>
          <button
            type="button"
            onClick={() => {
              setMultiMode(false);
              setChecked([]);
            }}
            className="text-xs font-medium text-[var(--accent)] cursor-pointer"
          >
            退出多选
          </button>
        </div>
      ) : page === 'files' ? (
        <div
          aria-label="路径导航栏"
          className="flex flex-wrap items-center justify-between gap-2 px-6 py-2 border-b border-[var(--border)] bg-[var(--surface)]/60 shrink-0"
        >
          <div className="flex items-center gap-2 flex-1 min-w-[240px]">
              <div className="inline-flex items-center h-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)] overflow-hidden shrink-0">
                <button
                  type="button"
                  disabled={navIdx <= 0}
                  onClick={() => goHistory(-1)}
                  aria-label="后退"
                  title="后退"
                  className="w-8 h-full grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] disabled:text-[var(--fg-3)] disabled:opacity-45 disabled:hover:bg-transparent disabled:cursor-not-allowed cursor-pointer transition-colors"
                >
                  <ChevronLeft className="w-4 h-4" />
                </button>
                <span
                  className="w-px h-4 bg-[var(--border-strong)] shrink-0"
                  aria-hidden="true"
                />
                <button
                  type="button"
                  disabled={navIdx >= navHistory.length - 1}
                  onClick={() => goHistory(1)}
                  aria-label="前进"
                  title="前进"
                  className="w-8 h-full grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] disabled:text-[var(--fg-3)] disabled:opacity-45 disabled:hover:bg-transparent disabled:cursor-not-allowed cursor-pointer transition-colors"
                >
                  <ChevronRight className="w-4 h-4" />
                </button>
              </div>

              <button
                type="button"
                onClick={() => setRevision((n) => n + 1)}
                aria-label="刷新目录"
                title="刷新目录"
                className="h-8 w-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] grid place-items-center shrink-0 cursor-pointer transition-colors"
              >
                <RotateCw
                  className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`}
                />
              </button>

              <div
                className={`flex-1 min-w-[160px] h-8 rounded-[10px] border bg-[var(--surface-solid)] px-2.5 flex items-center gap-1 transition-all ${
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
                    aria-label="编辑路径"
                    value={pathDraft}
                    onChange={(e) => setPathDraft(e.target.value)}
                    onBlur={() => setEditingPath(false)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        commitEditPath();
                      } else if (e.key === 'Escape') {
                        e.preventDefault();
                        setEditingPath(false);
                      }
                    }}
                    className="flex-1 min-w-0 h-full bg-transparent outline-none text-[13px] font-medium text-[var(--fg)] selection:bg-[var(--accent-soft)] selection:text-[var(--fg)]"
                  />
                ) : (
                  <>
                    <nav
                      aria-label="面包屑路径"
                      className="flex items-center gap-0.5 min-w-0 overflow-x-auto no-scrollbar"
                    >
                      <button
                        type="button"
                        onClick={() => navigateLocation(mount, '')}
                        className={`px-1.5 py-0.5 rounded-[6px] text-[13px] font-medium whitespace-nowrap hover:bg-[var(--hover)] cursor-pointer transition-colors shrink-0 ${
                          subFolder ? 'text-[var(--fg-2)]' : 'text-[var(--fg)]'
                        }`}
                      >
                        {activeMountObj?.name ?? '根目录'}
                      </button>
                      {subFolder
                        .split('/')
                        .filter(Boolean)
                        .map((part, i, parts) => {
                          const targetPath = parts.slice(0, i + 1).join('/');
                          const isLast = i === parts.length - 1;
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
                                onClick={() => navigateLocation(mount, targetPath)}
                                className={`px-1.5 py-0.5 rounded-[6px] text-[13px] font-medium whitespace-nowrap truncate max-w-[180px] hover:bg-[var(--hover)] cursor-pointer transition-colors ${
                                  isLast ? 'text-[var(--fg)]' : 'text-[var(--fg-2)]'
                                }`}
                              >
                                {part}
                              </button>
                            </div>
                          );
                        })}
                    </nav>
                    <div
                      className="flex-1 h-full min-w-[24px] cursor-text"
                      title="点击编辑路径"
                      onClick={beginEditPath}
                    />
                  </>
                )}

                <button
                  type="button"
                  disabled={!live || !subFolder || starBusy}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={(e) => {
                    e.stopPropagation();
                    void toggleCurrentFolderStar();
                  }}
                  aria-label={isCurrentFolderStarred ? '取消收藏目录' : '收藏当前目录'}
                  title={
                    !live
                      ? '演示模式暂不支持收藏目录'
                      : !subFolder
                        ? '进入子目录后可收藏'
                        : isCurrentFolderStarred
                          ? '取消收藏当前目录'
                          : '收藏当前目录'
                  }
                  className={`h-6 w-6 rounded-[6px] grid place-items-center shrink-0 transition-colors ${
                    isCurrentFolderStarred
                      ? 'text-amber-400 hover:bg-amber-400/10 cursor-pointer'
                      : !live || !subFolder
                        ? 'text-[var(--fg-3)] opacity-45 cursor-not-allowed'
                        : 'text-[var(--fg-3)] hover:text-amber-500 hover:bg-[var(--hover)] cursor-pointer'
                  }`}
                >
                  <Star
                    className="w-4 h-4"
                    fill="currentColor"
                    strokeWidth={isCurrentFolderStarred ? 1.5 : 1}
                  />
                </button>
              </div>
            </div>

          {viewControls}
        </div>
      ) : null}

      {loading && (
        <p role="status" className="px-6 py-3 text-xs">
          正在加载目录…
        </p>
      )}
      {loadError && (
        <div role="alert" className="px-6 py-3 text-xs text-[var(--danger)]">
          {loadError}
          <button className="ml-3" onClick={() => setRevision((n) => n + 1)}>
            重试
          </button>
        </div>
      )}

      {/* Workspace + Optional Right Inspector */}
      <div className="flex-1 min-h-0 flex overflow-hidden">
        <div className="flex-1 min-w-0 overflow-auto p-6 space-y-5">
          {/* File Grid / List */}
          {visibleFiles.length === 0 ? (
            <div className="py-16 text-center text-sm text-[var(--fg-2)]">
              没有匹配的文件或目录
            </div>
          ) : viewMode === 'grid' ? (
            <div className="grid grid-cols-2 sm:grid-cols-4 md:grid-cols-[repeat(auto-fill,minmax(140px,1fr))] gap-x-2.5 gap-y-3">
              {visibleFiles.map((f) => {
                const isChecked = checked.includes(f.id);
                const isSelected = multiMode ? isChecked : selectedId === f.id;
                const shortMtime = /^\d{4}-(\d{2}-\d{2} \d{2}:\d{2})/.exec(
                  f.mtime,
                )?.[1] ?? f.mtime;
                return (
                  <button
                    key={f.id}
                    onContextMenu={(e) => {
                      e.preventDefault();
                      setSelectedId(f.id);
                      setContextMenu({ x: e.clientX, y: e.clientY, item: f });
                    }}
                    type="button"
                    onClick={() => openItem(f)}
                    title={f.name}
                    className={`relative min-w-0 rounded-xl px-2 py-2 border transition-colors cursor-pointer select-none flex flex-col gap-1.5 ${
                      isSelected
                        ? 'bg-[var(--selected)] border-[var(--selected-border)]'
                        : 'bg-transparent border-transparent hover:bg-[var(--hover)]/65'
                    }`}
                  >
                    <div className="relative mx-auto w-full max-w-[116px]">
                      {multiMode && (
                        <span
                          className="glass-check absolute -top-0.5 -left-0.5 z-10 size-[22px]"
                          aria-checked={isChecked}
                        >
                          {isChecked && (
                            <Check className="w-3.5 h-3.5 stroke-[2.75]" />
                          )}
                        </span>
                      )}
                      {!multiMode && f.starred && (
                        <Star className="absolute top-0 right-0 z-10 w-3.5 h-3.5 fill-amber-400 text-amber-400 drop-shadow-xs" />
                      )}
                      <FileGlyph
                        kind={f.kind}
                        name={f.name}
                        thumbUrl={f.thumbUrl}
                      />
                    </div>
                    <div className="w-full text-center px-0.5 leading-tight">
                      <div className="text-[12.5px] font-medium text-[var(--fg)] truncate">
                        {f.name}
                      </div>
                      <div className="text-[10.5px] font-mono-num text-[var(--fg-3)] mt-0.5 truncate">
                        {f.kind === 'dir'
                          ? shortMtime
                          : f.size && f.size !== '—'
                            ? f.size
                            : shortMtime}
                      </div>
                    </div>
                  </button>
                );
              })}
            </div>
          ) : (
            <div className="rounded-[14px] overflow-x-auto hd-card">
              <table className="w-full table-auto border-collapse text-left">
                <thead>
                  <tr className="border-b border-[var(--border)] bg-[var(--surface-2)]/75 text-[12px] text-[var(--fg-2)] select-none">
                    <th className="py-2.5 pl-4 pr-3 w-full min-w-[200px] font-medium border-r border-[var(--border)] whitespace-nowrap">
                      <button
                        type="button"
                        onClick={() => toggleColumnSort('name')}
                        className="inline-flex items-center hover:text-[var(--fg)] cursor-pointer"
                      >
                        名称{sortIndicator('name')}
                      </button>
                    </th>
                    {visibleCols.size && (
                      <th className="py-2.5 px-3 w-px font-medium border-r border-[var(--border)] whitespace-nowrap">
                        <button
                          type="button"
                          onClick={() => toggleColumnSort('size')}
                          className="inline-flex items-center hover:text-[var(--fg)] cursor-pointer"
                        >
                          大小{sortIndicator('size')}
                        </button>
                      </th>
                    )}
                    {visibleCols.type && (
                      <th className="py-2.5 px-3 w-px font-medium border-r border-[var(--border)] whitespace-nowrap">
                        文件类型
                      </th>
                    )}
                    {visibleCols.mtime && (
                      <th className="py-2.5 px-3 w-px font-medium border-r border-[var(--border)] whitespace-nowrap">
                        <button
                          type="button"
                          onClick={() => toggleColumnSort('time')}
                          className="inline-flex items-center hover:text-[var(--fg)] cursor-pointer"
                        >
                          修改日期{sortIndicator('time')}
                        </button>
                      </th>
                    )}
                    {visibleCols.ctime && (
                      <th className="py-2.5 px-3 w-px font-medium border-r border-[var(--border)] whitespace-nowrap">
                        <button
                          type="button"
                          onClick={() => toggleColumnSort('ctime')}
                          className="inline-flex items-center hover:text-[var(--fg)] cursor-pointer"
                        >
                          创建日期{sortIndicator('ctime')}
                        </button>
                      </th>
                    )}
                    {visibleCols.atime && (
                      <th className="py-2.5 px-3 w-px font-medium border-r border-[var(--border)] whitespace-nowrap">
                        <button
                          type="button"
                          onClick={() => toggleColumnSort('atime')}
                          className="inline-flex items-center hover:text-[var(--fg)] cursor-pointer"
                        >
                          最近访问时间{sortIndicator('atime')}
                        </button>
                      </th>
                    )}
                    {visibleCols.perm && (
                      <th className="py-2.5 px-3 w-px font-medium border-r border-[var(--border)] whitespace-nowrap">
                        权限
                      </th>
                    )}
                    {visibleCols.owner && (
                      <th className="py-2.5 px-3 w-px font-medium border-r border-[var(--border)] whitespace-nowrap">
                        拥有者
                      </th>
                    )}
                    {visibleCols.group && (
                      <th className="py-2.5 px-3 w-px font-medium border-r border-[var(--border)] whitespace-nowrap">
                        群组
                      </th>
                    )}
                    <th className="py-2 px-1.5 w-px text-center font-normal whitespace-nowrap">
                      <button
                        type="button"
                        title="自定义显示列"
                        aria-label="自定义显示列"
                        aria-expanded={Boolean(colMenuPos)}
                        onClick={(e) => {
                          e.stopPropagation();
                          if (colMenuPos) {
                            setColMenuPos(null);
                            return;
                          }
                          const rect = e.currentTarget.getBoundingClientRect();
                          setColMenuPos({
                            top: rect.bottom + 6,
                            right: Math.max(
                              8,
                              window.innerWidth - rect.right,
                            ),
                          });
                        }}
                        className={`w-6 h-6 rounded-md inline-grid place-items-center cursor-pointer transition-colors ${
                          colMenuPos
                            ? 'text-[var(--accent)] bg-[var(--accent-soft)]'
                            : 'text-[var(--fg-2)] hover:text-[var(--fg)] hover:bg-[var(--hover)]'
                        }`}
                      >
                        <MoreVertical className="w-3.5 h-3.5" />
                      </button>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {visibleFiles.map((f) => {
                    const isChecked = checked.includes(f.id);
                    const isSelected = multiMode
                      ? isChecked
                      : selectedId === f.id;
                    return (
                      <tr
                        key={f.id}
                        onClick={() => openItem(f)}
                        onContextMenu={(e) => {
                          e.preventDefault();
                          setSelectedId(f.id);
                          setContextMenu({
                            x: e.clientX,
                            y: e.clientY,
                            item: f,
                          });
                        }}
                        className={`border-b last:border-b-0 border-[var(--border)] text-[13px] cursor-pointer transition-colors ${
                          isSelected
                            ? 'bg-[var(--selected)]'
                            : 'hover:bg-[var(--hover)]/60'
                        }`}
                      >
                        <td className="py-2 pl-4 pr-3 w-full min-w-[200px] max-w-0">
                          <div className="flex items-center gap-2.5 min-w-0">
                            {multiMode && (
                              <span
                                className="glass-check w-5 h-5 shrink-0"
                                aria-checked={isChecked}
                              >
                                {isChecked && (
                                  <Check className="w-3 h-3 stroke-[3]" />
                                )}
                              </span>
                            )}
                            <span className="w-5 h-5 grid place-items-center shrink-0">
                              <FileGlyph
                                kind={f.kind}
                                name={f.name}
                                thumbUrl={f.thumbUrl}
                                size="sm"
                              />
                            </span>
                            <span
                              className="truncate text-[var(--fg)]"
                              title={f.name}
                            >
                              {f.name}
                            </span>
                            {!multiMode && f.starred && (
                              <Star className="w-3.5 h-3.5 fill-amber-400 text-amber-400 shrink-0" />
                            )}
                          </div>
                        </td>
                        {visibleCols.size && (
                          <td className="py-2 px-3 w-px text-[12.5px] font-mono-num text-[var(--fg-2)] whitespace-nowrap">
                            {f.kind === 'dir'
                              ? ''
                              : f.size && f.size !== '—'
                                ? f.size
                                : ''}
                          </td>
                        )}
                        {visibleCols.type && (
                          <td className="py-2 px-3 w-px text-[12.5px] text-[var(--fg-2)] whitespace-nowrap">
                            {fileTypeLabel(f)}
                          </td>
                        )}
                        {visibleCols.mtime && (
                          <td className="py-2 px-3 w-px text-[12.5px] font-mono-num text-[var(--fg-2)] whitespace-nowrap">
                            {formatListDate(f)}
                          </td>
                        )}
                        {visibleCols.ctime && (
                          <td className="py-2 px-3 w-px text-[12.5px] font-mono-num text-[var(--fg-2)] whitespace-nowrap">
                            {formatFileTimestamp(f.createdAt) || '—'}
                          </td>
                        )}
                        {visibleCols.atime && (
                          <td className="py-2 px-3 w-px text-[12.5px] font-mono-num text-[var(--fg-2)] whitespace-nowrap">
                            {formatFileTimestamp(f.accessAt) || '—'}
                          </td>
                        )}
                        {visibleCols.perm && (
                          <td className="py-2 px-3 w-px text-[12px] font-mono-num text-[var(--fg-2)] whitespace-nowrap">
                            {f.mode || f.perm || ''}
                          </td>
                        )}
                        {visibleCols.owner && (
                          <td className="py-2 px-3 w-px text-[12.5px] text-[var(--fg-2)] whitespace-nowrap">
                            {f.owner || '—'}
                          </td>
                        )}
                        {visibleCols.group && (
                          <td className="py-2 px-3 w-px text-[12.5px] text-[var(--fg-2)] whitespace-nowrap">
                            {f.group || '—'}
                          </td>
                        )}
                        <td className="py-2 px-1.5 w-px whitespace-nowrap" />
                      </tr>
                    );
                  })}
                </tbody>
              </table>
              {colMenuPos && (
                <div
                  role="menu"
                  aria-label="显示列设置"
                  onClick={(e) => e.stopPropagation()}
                  style={{ top: colMenuPos.top, right: colMenuPos.right }}
                  className="fixed z-50 min-w-[148px] rounded-[12px] border border-[var(--border)] bg-[var(--surface-solid)] py-1.5 shadow-[var(--shadow-md)]"
                >
                  <label className="flex items-center gap-2.5 px-3.5 py-2 text-[12.5px] text-[var(--fg-2)] select-none opacity-75">
                    <input type="checkbox" checked disabled />
                    <span>名称</span>
                  </label>
                  {(
                    [
                      ['size', '大小'],
                      ['type', '文件类型'],
                      ['mtime', '修改日期'],
                      ['ctime', '创建日期'],
                      ['atime', '最近访问时间'],
                      ['perm', '权限'],
                      ['owner', '拥有者'],
                      ['group', '群组'],
                    ] as const
                  ).map(([key, label]) => (
                    <label
                      key={key}
                      className="flex items-center gap-2.5 px-3.5 py-2 text-[12.5px] text-[var(--fg)] hover:bg-[var(--hover)] cursor-pointer select-none transition-colors"
                    >
                      <input
                        type="checkbox"
                        checked={visibleCols[key]}
                        onChange={() =>
                          setVisibleCols((prev) => ({
                            ...prev,
                            [key]: !prev[key],
                          }))
                        }
                      />
                      <span>{label}</span>
                    </label>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>

        {/* Collapsible Right File Inspector */}
        {inspectorOpen && selectedFile && (
          <aside className="w-60 shrink-0 border-l border-[var(--border)] bg-[var(--surface-2)] p-4 flex flex-col gap-3 overflow-auto">
            <div className="flex items-center justify-between pb-2.5 border-b border-[var(--border)]">
              <span className="text-xs font-semibold">文件信息</span>
              <button
                type="button"
                onClick={() => setPreferences((current) => ({ ...current, inspectorOpen: false }))}
                aria-label="关闭文件信息面板"
                className="w-6 h-6 rounded-md hover:bg-[var(--hover)] grid place-items-center cursor-pointer"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            </div>
            <div className="space-y-2.5 text-xs">
              {[
                ['文件名', selectedFile.name],
                ['文件类型', fileTypeLabel(selectedFile)],
                ['大小', selectedFile.size],
                [
                  '位置',
                  `${mounts.find((m) => m.id === selectedFile.mount)?.name ?? selectedFile.mount}/${selectedFile.folder ? selectedFile.folder + '/' : ''}${selectedFile.name}`,
                ],
                ['修改时间', formatFileTimestamp(selectedFile.modifiedAt, selectedFile.mtime) || '—'],
                ['创建日期', formatFileTimestamp(selectedFile.createdAt) || '—'],
                ['最近访问时间', formatFileTimestamp(selectedFile.accessAt) || '—'],
                ['权限', selectedFile.mode || selectedFile.perm],
                ['拥有者', selectedFile.owner || '—'],
                ['群组', selectedFile.group || '—'],
              ].map(([k, v]) => (
                <div key={k} className="flex justify-between gap-2">
                  <span className="text-[var(--fg-2)] shrink-0">{k}</span>
                  <span
                    className={`font-medium text-right break-all ${
                      MONO_META_KEYS.has(k) ? 'font-mono-num' : ''
                    }`}
                  >
                    {v}
                  </span>
                </div>
              ))}
            </div>
            <div className="mt-auto pt-3 space-y-2">
              {live && (
                <button
                  className="w-full h-8 rounded-lg border border-[var(--border)] text-xs"
                  onClick={() => setContextFile(selectedFile)}
                >
                  文件操作
                </button>
              )}
              {live && (
                <button
                  className="w-full h-8 rounded-lg border border-[var(--border)] text-xs"
                  onClick={() =>
                    void onAction('file.star', { id: selectedFile.id }).catch(
                      () => {},
                    )
                  }
                >
                  {selectedFile.starred ? '取消星标' : '添加星标'}
                </button>
              )}
              {selectedFile.kind === 'yaml' && (
                <button
                  type="button"
                  onClick={() => {
                    if (live)
                      void request<{ content: string }>(
                        '/api/files/content?' + liveFileQuery(selectedFile),
                      )
                        .then((d) => onOpenStackEditor('new', d.content))
                        .catch((e) => onToast(e.message));
                    else onOpenStackEditor(selectedFile.stackRef ?? 'immich');
                  }}
                  className="w-full h-8 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-medium cursor-pointer"
                >
                  部署 / 编辑应用栈
                </button>
              )}
              <button
                type="button"
                onClick={() =>
                  void navigator.clipboard
                    .writeText(
                      location.origin +
                        (selectedFile.webdavUrl ??
                          '/dav/' +
                            selectedFile.mount +
                            '/' +
                            selectedFile.name),
                    )
                    .then(() => onToast('已复制 WebDAV 地址'))
                    .catch(() => onToast('复制失败，请手动复制'))
                }
                className="w-full inline-flex items-center justify-center gap-1.5 h-8 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs hover:bg-[var(--hover)] cursor-pointer"
              >
                <ExternalLink className="w-3.5 h-3.5" /> 复制 WebDAV 路径
              </button>
            </div>
          </aside>
        )}
      </div>

      {/* FileShelf-style Full-Screen QuickLook Modal */}
      {quickLookFile && (
        <QuickLookModal
          key={quickLookFile.id}
          item={quickLookFile}
          mounts={mounts}
          onMore={live ? () => setContextFile(quickLookFile) : undefined}
          onShare={
            live
              ? () => setAction({ mode: 'share', files: [quickLookFile] })
              : undefined
          }
          siblings={visibleFiles}
          onClose={() => setQuickLookId(null)}
          onSelect={(next) => {
            setSelectedId(next.id);
            setQuickLookId(next.id);
          }}
          onSave={async (id, content) => {
            await onAction('file.save', { id, content });
            setLiveFiles((current) =>
              current.map((f) => (f.id === id ? { ...f, content } : f)),
            );
          }}
          onOpenStackEditor={onOpenStackEditor}
          onToast={onToast}
        />
      )}
      {/* Floating Context Menu aligned with FileShelf */}
      {contextMenu && (() => {
        const item = contextMenu.item;
        const itemMount = mounts.find((m) => m.id === item.mount);
        const canWrite = item.perm === 'RW';
        const canExtract =
          live &&
          canWrite &&
          item.kind === 'archive' &&
          itemMount?.type !== 'pan115';
        const isLocal = !itemMount || itemMount.type === 'local';
        const menuBtn =
          'w-full px-3 py-1.5 rounded-lg hover:bg-[var(--hover)] text-left flex items-center gap-2 cursor-pointer transition-colors';
        return (
          <div
            role="menu"
            aria-label={`${item.name} 操作菜单`}
            onClick={(e) => e.stopPropagation()}
            style={{
              left: Math.max(8, Math.min(contextMenu.x, window.innerWidth - 188)),
              top: Math.max(8, Math.min(contextMenu.y, window.innerHeight - 360)),
            }}
            className="fixed z-50 w-44 max-h-[92dvh] overflow-y-auto rounded-xl hd-sidebar p-1.5 text-xs shadow-[var(--shadow-md)]"
          >
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setContextMenu(null);
                openItem(item);
              }}
              className={menuBtn}
            >
              <Eye className="w-3.5 h-3.5" />
              {item.kind === 'dir' ? '打开目录' : '在线预览'}
            </button>
            {!multiMode && (
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  setSelectedId(item.id);
                  setPreferences((current) => ({ ...current, inspectorOpen: true }));
                  setContextMenu(null);
                }}
                className={menuBtn}
              >
                <PanelRight className="w-3.5 h-3.5" /> 文件详情
              </button>
            )}
            {item.kind !== 'dir' ? (
              item.downloadUrl ? (
                <a
                  role="menuitem"
                  href={item.downloadUrl}
                  onClick={() => setContextMenu(null)}
                  className={menuBtn}
                >
                  <Download className="w-3.5 h-3.5" /> 下载文件
                </a>
              ) : (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setContextMenu(null);
                    onToast('演示模式不下载真实文件');
                  }}
                  className={menuBtn}
                >
                  <Download className="w-3.5 h-3.5" /> 下载文件
                </button>
              )
            ) : (
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  setContextMenu(null);
                  if (live)
                    void downloadZipPaths(item.mount, [
                      item.relPath ?? item.name,
                    ]);
                  else onToast('演示模式不下载真实文件');
                }}
                className={menuBtn}
              >
                <Download className="w-3.5 h-3.5" /> 打包下载 ZIP
              </button>
            )}
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setContextMenu(null);
                if (live) setAction({ mode: 'share', files: [item] });
                else onToast('演示模式不创建真实分享');
              }}
              className={menuBtn}
            >
              <Share2 className="w-3.5 h-3.5" /> 外链分享
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setContextMenu(null);
                if (live)
                  void onAction('file.star', { id: item.id }).catch(() => {});
                else onToast(item.starred ? '演示：已取消星标' : '演示：已添加星标');
              }}
              className={menuBtn}
            >
              <Star className="w-3.5 h-3.5" />
              {item.starred ? '取消星标' : '星标收藏'}
            </button>
            {canWrite && (
              <>
                <div className="my-1 border-t border-[var(--border)]" />
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setContextMenu(null);
                    if (live)
                      setItemDialog({
                        kind: 'rename',
                        item,
                        name: item.name,
                      });
                    else onToast('演示模式不重命名真实文件');
                  }}
                  className={menuBtn}
                >
                  <Edit3 className="w-3.5 h-3.5" /> 重命名
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setContextMenu(null);
                    if (live)
                      setAction({ mode: 'transfer', files: [item], move: false });
                    else onToast('演示模式不复制真实文件');
                  }}
                  className={menuBtn}
                >
                  <Copy className="w-3.5 h-3.5" /> 复制到...
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setContextMenu(null);
                    if (live)
                      setAction({ mode: 'transfer', files: [item], move: true });
                    else onToast('演示模式不移动真实文件');
                  }}
                  className={menuBtn}
                >
                  <FolderInput className="w-3.5 h-3.5" /> 移动到...
                </button>
                {canExtract && (
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      setContextMenu(null);
                      setItemDialog({
                        kind: 'extract',
                        item,
                        name: item.name,
                      });
                    }}
                    className={menuBtn}
                  >
                    <Archive className="w-3.5 h-3.5" /> 在线解压
                  </button>
                )}
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setContextMenu(null);
                    if (live)
                      setItemDialog({
                        kind: 'trash',
                        item,
                        name: item.name,
                      });
                    else
                      void onAction('file.trash', { ids: [item.id] }).catch(
                        () => {},
                      );
                  }}
                  className="w-full px-3 py-1.5 rounded-lg hover:bg-[var(--danger-soft)] text-[var(--danger)] text-left flex items-center gap-2 cursor-pointer transition-colors"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                  {isLocal ? '移入回收站' : '删除'}
                </button>
              </>
            )}
          </div>
        );
      })()}
      {itemDialog && (
        <ActionDialog
          title={
            itemDialog.kind === 'rename'
              ? '重命名'
              : itemDialog.kind === 'extract'
                ? '在线解压'
                : permanentDelete(itemDialog.item) ? '永久删除' : '移入回收站'
          }
          danger={itemDialog.kind === 'trash'}
          message={
            itemDialog.kind === 'extract'
              ? '解压到同级的新文件夹，重名时自动编号。'
              : itemDialog.kind === 'trash'
                ? permanentDelete(itemDialog.item) ? '此远程挂载不支持工作台回收站，文件将永久删除，无法从工作台还原。' : '文件将移入所属挂载卷的回收站。'
                : undefined
          }
          onClose={() => setItemDialog(null)}
          onSubmit={async () => {
            if (itemDialog.kind === 'rename')
              await onAction('file.rename', {
                mountId: Number(itemDialog.item.mount),
                path: itemDialog.item.relPath,
                newName: itemDialog.name.trim(),
              });
            else if (itemDialog.kind === 'extract')
              await onAction('file.extract', {
                mountId: Number(itemDialog.item.mount),
                path: itemDialog.item.relPath,
              });
            else
              await onAction('file.trash', { ids: [itemDialog.item.id], permanentIds: permanentDelete(itemDialog.item) ? [itemDialog.item.id] : [] });
          }}
        >
          {itemDialog.kind === 'rename' && (
            <input
              required
              pattern="[^/\\]+"
              aria-label="新名称"
              className="w-full rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)]/70 px-3 py-2 text-xs outline-none focus:border-[var(--accent)]"
              value={itemDialog.name}
              onChange={(e) =>
                setItemDialog({ ...itemDialog, name: e.target.value })
              }
            />
          )}
        </ActionDialog>
      )}
      {contextFile && (
        <FileContextModal
          item={contextFile}
          permanentDelete={permanentDelete(contextFile)}
          onClose={() => setContextFile(null)}
          onAction={onAction}
          onTransfer={(move = false) => {
            setAction({ mode: 'transfer', files: [contextFile], move });
            setContextFile(null);
          }}
          onShare={() => {
            setAction({ mode: 'share', files: [contextFile] });
            setContextFile(null);
          }}
        />
      )}
      {deleteSelection && (
        <ActionDialog
          title={`删除 ${deleteSelection.length} 项`}
          danger
          message={deleteSelection.some(permanentDelete)
            ? '远程挂载不支持工作台回收站：其中的远程文件将永久删除，无法从工作台还原；本地文件将移入回收站。'
            : '所选文件将移入所属挂载卷的回收站。'}
          onClose={() => setDeleteSelection(null)}
          onSubmit={async () => {
            await onAction('file.trash', { ids: deleteSelection.map(f => f.id), permanentIds: deleteSelection.filter(permanentDelete).map(f => f.id) });
            setChecked([]);
            setMultiMode(false);
          }}
        />
      )}
      {action && (
        <FileActionModal
          key={`${action.mode}-${action.move ? 'move' : 'copy'}`}
          initialFiles={action.uploads}
          initialMove={action.move}
          mode={action.mode}
          files={action.files}
          mounts={mounts}
          mountId={mount}
          folder={subFolder}
          onClose={() => setAction(null)}
          onDone={() => {
            setRevision((n) => n + 1);
            window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
          }}
        />
      )}
        </div>
      </div>
    </div>
  );
}
