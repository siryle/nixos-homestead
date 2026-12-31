import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  AlertTriangle,
  Archive,
  ChevronLeft,
  ChevronRight,
  Code2,
  Download,
  Edit3,
  ExternalLink,
  FileCode2,
  FileText,
  Film,
  Folder,
  Image,
  Info,
  Loader2,
  MoreHorizontal,
  PanelRight,
  Share2,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { request } from '../api';
import { copyText } from '../lib/clipboard';
import { formatBytes, formatTime } from '../lib/format';
import { liveFileQuery } from '../liveAdapter';
import {
  detectCodeLanguageLabel,
  fileTypeLabel,
  formatFileTimestamp,
  MONO_META_KEYS,
} from '../lib/fileMeta';
import { renderMarkdownSafe } from '../lib/markdown';
import type { DemoFile, DemoMount } from '../types';
import { FileGlyph, PhotoThumb, VideoThumb } from './FileIcons';
import { ActionDialog } from './ManagementUI';
import { useDialogFocus } from './Modal';

const CodeEditor = lazy(() =>
  import('./CodeEditor').then((m) => ({ default: m.CodeEditor })),
);
const DxfPreview = lazy(() =>
  import('./DxfPreview').then((m) => ({ default: m.DxfPreview })),
);
const VsdxPreview = lazy(() =>
  import('./VsdxPreview').then((m) => ({ default: m.VsdxPreview })),
);
const DocxPreview = lazy(() =>
  import('./DocxPreview').then((m) => ({ default: m.DocxPreview })),
);
const XlsxPreview = lazy(() =>
  import('./XlsxPreview').then((m) => ({ default: m.XlsxPreview })),
);
const PptxPreview = lazy(() =>
  import('./PptxPreview').then((m) => ({ default: m.PptxPreview })),
);
const AudioPlayer = lazy(() =>
  import('./AudioPlayer').then((m) => ({ default: m.AudioPlayer })),
);
const VideoPlayer = lazy(() =>
  import('./VideoPlayer').then((m) => ({ default: m.VideoPlayer })),
);

interface ArchiveEntry {
  name: string;
  size?: number;
  isDir?: boolean;
  modTime?: string;
}

interface ArchiveListResponse {
  entries?: ArchiveEntry[];
  items?: ArchiveEntry[];
  truncated?: boolean;
  totalEntries?: number;
  total?: number;
}

function isPreviewableArchive(name: string): boolean {
  return /\.(zip|tar\.gz|tgz|tar|rar)$/i.test(name);
}

const TEXT_ENCODING_OPTIONS: readonly (readonly [string, string])[] = [
  ['auto', '自动'],
  ['utf-8', 'UTF-8'],
  ['utf-8-bom', 'UTF-8 BOM'],
  ['gb18030', 'GB18030'],
  ['big5', 'Big5'],
  ['shift_jis', 'Shift_JIS'],
  ['euc-kr', 'EUC-KR'],
  ['utf-16le', 'UTF-16LE'],
  ['utf-16be', 'UTF-16BE'],
  ['windows-1252', 'Windows-1252'],
];

interface QuickLookModalProps {
  item: DemoFile;
  mounts?: DemoMount[];
  onShare?: () => void;
  onMore?: () => void;
  siblings: DemoFile[];
  onClose: () => void;
  onSelect: (next: DemoFile) => void;
  onSave: (id: string, content: string, encoding?: string) => Promise<void>;
  onOpenStackEditor: (stackName: string, compose?: string) => void;
  onToast: (msg: string) => void;
}

export function QuickLookModal({
  item,
  mounts,
  onShare,
  onMore,
  siblings,
  onClose,
  onSelect,
  onSave,
  onOpenStackEditor,
  onToast,
}: QuickLookModalProps) {
  const [content, setContent] = useState(item.content ?? '');
  const [textEncoding, setTextEncoding] = useState('utf-8');
  const [textEncodingLabel, setTextEncodingLabel] = useState('UTF-8');
  const [encState, setEncState] = useState<{ itemId: string; encoding: string }>({
    itemId: item.id,
    encoding: 'auto',
  });
  const forcedEncoding = encState.itemId === item.id ? encState.encoding : 'auto';
  const setForcedEncoding = (encoding: string) =>
    setEncState({ itemId: item.id, encoding });
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [editing, setEditing] = useState(false);
  const [mdSourceMode, setMdSourceMode] = useState(false);
  const [draft, setDraft] = useState(content);
  const [saving, setSaving] = useState(false);
  const [position, setPosition] = useState({ line: 1, column: 1 });
  const [fontSize, setFontSize] = useState(14);
  const [wrap, setWrap] = useState(false);
  const [zoom, setZoom] = useState(100);
  const [infoOpen, setInfoOpen] = useState(() =>
    typeof window !== 'undefined'
      ? window.matchMedia('(min-width: 1024px)').matches
      : true,
  );
  const [confirmDiscardOpen, setConfirmDiscardOpen] = useState(false);
  const [archiveEntries, setArchiveEntries] = useState<ArchiveEntry[]>([]);
  const [archiveTruncated, setArchiveTruncated] = useState(false);
  const [archiveTotal, setArchiveTotal] = useState<number | null>(null);
  const [archiveLoading, setArchiveLoading] = useState(false);
  const [archiveError, setArchiveError] = useState('');
  const dialogRef = useRef<HTMLDivElement>(null);

  const isMarkdown = /\.(md|markdown|mdx)$/i.test(item.name);
  const isArchive = isPreviewableArchive(item.name);
  const isText =
    item.kind === 'yaml' ||
    item.kind === 'json' ||
    item.kind === 'md' ||
    item.kind === 'env' ||
    item.kind === 'text';
  const dirty = editing && draft !== content;
  useEffect(() => {
    const initial = item.content ?? '';
    setContent(initial);
    setDraft(initial);
    setLoadError('');
    setLoading(false);
    setEditing(false);
    setMdSourceMode(false);
    setTextEncoding('utf-8');
    setTextEncodingLabel('UTF-8');
    setZoom(100);
    setConfirmDiscardOpen(false);
    setArchiveEntries([]);
    setArchiveTruncated(false);
    setArchiveTotal(null);
    setArchiveLoading(false);
    setArchiveError('');
  }, [item.id]);

  useEffect(() => {
    if (!editing) {
      setDraft(content);
    }
  }, [content, editing]);

  useEffect(() => {
    if (!item.rawUrl || !isText) return;
    const controller = new AbortController();
    setLoading(true);
    setLoadError('');
    const encodingParam =
      forcedEncoding !== 'auto'
        ? '&encoding=' + encodeURIComponent(forcedEncoding)
        : '';
    void request<{
      content: string;
      encoding?: string;
      encodingLabel?: string;
    }>('/api/files/content?' + liveFileQuery(item) + encodingParam, {
      signal: controller.signal,
    })
      .then((data) => {
        if (controller.signal.aborted) return;
        setContent(data.content);
        const enc = data.encoding || 'utf-8';
        setTextEncoding(enc);
        setTextEncodingLabel(data.encodingLabel || enc.toUpperCase());
      })
      .catch((e) => {
        if (!controller.signal.aborted) setLoadError(e.message);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [item.id, item.rawUrl, isText, forcedEncoding]);

  useEffect(() => {
    if (!item.rawUrl || !isArchive) return;
    const controller = new AbortController();
    setArchiveLoading(true);
    setArchiveError('');
    void request<ArchiveListResponse>(
      '/api/files/archive/list?' + liveFileQuery(item),
      { signal: controller.signal },
    )
      .then((data) => {
        if (controller.signal.aborted) return;
        const list = Array.isArray(data.entries)
          ? data.entries
          : Array.isArray(data.items)
            ? data.items
            : [];
        setArchiveEntries(list);
        setArchiveTruncated(Boolean(data.truncated));
        setArchiveTotal(
          typeof data.totalEntries === 'number'
            ? data.totalEntries
            : typeof data.total === 'number'
              ? data.total
              : list.length,
        );
      })
      .catch((e) => {
        if (!controller.signal.aborted) {
          setArchiveError((e as Error).message || '读取压缩包目录失败');
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setArchiveLoading(false);
      });
    return () => controller.abort();
  }, [item.id, item.rawUrl, isArchive]);

  const renderedHtml = useMemo(() => {
    if (!isMarkdown) return '';
    return renderMarkdownSafe(content);
  }, [isMarkdown, content]);

  const previewables = siblings.filter((s) => s.kind !== 'dir');
  const idx = previewables.findIndex((s) => s.id === item.id);
  const prev = idx > 0 ? previewables[idx - 1] : undefined;
  const next =
    idx >= 0 && idx < previewables.length - 1
      ? previewables[idx + 1]
      : undefined;

  const requestClose = useCallback(() => {
    if (saving) return;
    if (dirty) {
      setConfirmDiscardOpen(true);
      return;
    }
    onClose();
  }, [saving, dirty, onClose]);

  const save = useCallback(async () => {
    setSaving(true);
    try {
      await onSave(item.id, draft, textEncoding);
      setContent(draft);
      setEditing(false);
    } catch (e) {
      setLoadError((e as Error).message);
    } finally {
      setSaving(false);
    }
  }, [onSave, item.id, draft, textEncoding]);

  useDialogFocus(dialogRef, requestClose);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing || e.defaultPrevented) return;
      const dialogs = document.querySelectorAll('[role=dialog][aria-modal="true"]');
      if (dialogs[dialogs.length - 1] !== dialogRef.current) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's' && editing) {
        e.preventDefault();
        void save();
        return;
      }
      if (
        e.target instanceof Element &&
        e.target.closest('.cm-editor,video,audio,input,textarea,select,[data-pptx-viewer]')
      )
        return;
      if (editing || e.ctrlKey || e.metaKey || e.altKey) return;
      if (
        (e.key === 'ArrowLeft' || e.key === 'ArrowRight') &&
        ((item.kind === 'pptx' && document.querySelector('[data-pptx-viewer]')) ||
          (item.kind === 'audio' && document.querySelector('[data-audio-player]')) ||
          (item.kind === 'vid' && document.querySelector('[data-video-player]')))
      ) {
        return;
      }
      if (e.key === 'ArrowLeft' && prev) onSelect(prev);
      if (e.key === 'ArrowRight' && next) onSelect(next);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [editing, save, prev, next, onSelect, item.kind]);

  const Icon =
    item.kind === 'img'
      ? Image
      : item.kind === 'vid'
        ? Film
        : isText
          ? FileCode2
          : FileText;
  const extLabel = (item.name.split('.').pop() || item.kind).toUpperCase();
  const lines = (editing ? draft : content).split(/\r\n|\r|\n/);

  const modalNode = (
    <>
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label={`预览 ${item.name}`}
        tabIndex={-1}
        className="fixed inset-0 z-[900] flex flex-col bg-[var(--bg)] outline-none"
      >
      {loading && (
        <p role="status" className="p-3 text-xs">
          正在读取文件…
        </p>
      )}
      {loadError && (
        <p role="alert" className="p-3 text-xs text-[var(--danger)]">
          {loadError}
        </p>
      )}
      {/* FileShelf-style QuickLook Window Header */}
      <header className="flex items-center justify-between gap-2 px-3 sm:px-5 h-14 border-b border-[var(--border)] bg-[var(--surface)] shrink-0">
        <div className="flex items-center gap-2.5 min-w-0">
          <span className="w-8 h-8 rounded-lg bg-[var(--accent-soft)] text-[var(--accent)] grid place-items-center shrink-0">
            <Icon className="w-4 h-4" />
          </span>
          <div className="min-w-0">
            <div className="text-sm font-semibold truncate">{item.name}</div>
            <div className="text-[11px] text-[var(--fg-2)] font-mono-num">
              {extLabel} · {item.size}
            </div>
          </div>
        </div>

        <div className="flex items-center gap-1 sm:gap-1.5 shrink-0">
          {previewables.length > 1 && (
            <div className="hidden sm:flex items-center gap-0.5 mr-1">
              <button
                type="button"
                disabled={!prev || editing}
                onClick={() => prev && onSelect(prev)}
                className="inline-flex items-center gap-0.5 h-8 px-2 rounded-lg text-xs text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
              >
                <ChevronLeft className="w-4 h-4" /> 上一个
              </button>
              <span className="px-1.5 text-xs font-mono-num text-[var(--fg-2)]">
                {idx + 1} / {previewables.length}
              </span>
              <button
                type="button"
                disabled={!next || editing}
                onClick={() => next && onSelect(next)}
                className="inline-flex items-center gap-0.5 h-8 px-2 rounded-lg text-xs text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
              >
                下一个 <ChevronRight className="w-4 h-4" />
              </button>
            </div>
          )}

          <button
            type="button"
            onClick={() =>
              onShare ? onShare() : onToast('演示模式不创建真实分享')
            }
            className="hidden sm:inline-flex items-center gap-1 h-8 px-2.5 rounded-lg text-xs text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <Share2 className="w-3.5 h-3.5" /> 分享
          </button>
          <button
            type="button"
            onClick={() => {
              if (item.downloadUrl) {
                const a = document.createElement('a');
                a.href = item.downloadUrl;
                a.download = item.name;
                a.click();
              } else onToast('演示模式不下载真实文件');
            }}
            className="hidden sm:inline-flex items-center gap-1 h-8 px-2.5 rounded-lg text-xs text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <Download className="w-3.5 h-3.5" /> 下载
          </button>
          {onMore && (
            <button
              type="button"
              onClick={onMore}
              title="文件操作"
              aria-label="文件操作"
              className={`${
                infoOpen ? 'inline-flex sm:hidden' : 'inline-flex'
              } items-center gap-1 h-8 px-2 sm:px-2.5 rounded-lg text-xs text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer`}
            >
              <MoreHorizontal className="w-4 h-4 sm:w-3.5 sm:h-3.5" />
              <span className="hidden sm:inline">文件操作</span>
            </button>
          )}
          <button
            type="button"
            onClick={() => setInfoOpen((v) => !v)}
            aria-label="切换文件信息面板"
            className={`w-8 h-8 rounded-lg grid place-items-center cursor-pointer ${
              infoOpen
                ? 'bg-[var(--accent-soft)] text-[var(--accent)]'
                : 'text-[var(--fg-2)] hover:bg-[var(--hover)]'
            }`}
          >
            <PanelRight className="w-4 h-4" />
          </button>
          <button
            type="button"
            onClick={requestClose}
            aria-label="关闭预览"
            className="w-8 h-8 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>
      </header>

      {/* Window Body */}
      <div className="relative flex flex-1 min-h-0 overflow-hidden bg-[var(--surface-2)]">
        {/* Main Preview Canvas */}
        <div className="flex-1 min-w-0 flex flex-col p-3 sm:p-4 overflow-hidden">
          {isMarkdown && !editing && !mdSourceMode ? (
            <div className="flex flex-1 min-h-0 min-w-0 flex-col rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--surface)] text-[var(--fg)]">
              <div className="flex flex-wrap items-center gap-1.5 border-b border-[var(--border)] bg-[var(--surface-2)] px-4 py-2 text-xs shrink-0">
                <span className="mr-auto flex items-center gap-2 text-[var(--fg-2)]">
                  <FileText size={14} className="text-[var(--accent)]" />
                  <span className="font-medium text-[var(--fg)]">
                    Markdown 预览
                  </span>
                </span>
                <button
                  type="button"
                  onClick={() => setMdSourceMode(true)}
                  title="查看源码与行号"
                  className="inline-flex items-center gap-1.5 h-8 px-2.5 rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] text-xs font-medium cursor-pointer"
                >
                  <Code2 size={14} /> 源码
                </button>
                <button
                  type="button"
                  disabled={
                    loading ||
                    !!loadError ||
                    (Boolean(item.rawUrl) && item.perm !== 'RW')
                  }
                  onClick={() => setEditing(true)}
                  className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold cursor-pointer"
                >
                  <Edit3 size={14} /> 在线编辑
                </button>
              </div>
              <div className="min-h-0 flex-1 overflow-y-auto px-5 py-7 sm:px-10 sm:py-9">
                <article
                  className="markdown-body"
                  dangerouslySetInnerHTML={{ __html: renderedHtml }}
                />
              </div>
            </div>
          ) : isText ? (
            <div className="flex-1 min-h-0 flex flex-col rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--code-bg)] text-[var(--code-fg)]">
              <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 border-b border-white/10 bg-white/5 text-xs shrink-0">
                <div className="flex items-center gap-2">
                  <span
                    className={`w-2 h-2 rounded-full ${
                      editing
                        ? dirty
                          ? 'bg-amber-400'
                          : 'bg-blue-400'
                        : 'bg-blue-300'
                    }`}
                  />
                  <span>
                    {editing
                      ? dirty
                        ? '已修改 · 未保存'
                        : '在线编辑中'
                      : '只读预览'}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  {isMarkdown && !editing && (
                    <button
                      type="button"
                      onClick={() => setMdSourceMode(false)}
                      className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg bg-white/10 hover:bg-white/15 text-slate-100 cursor-pointer"
                    >
                      <FileText size={13} /> 预览
                    </button>
                  )}
                  <button
                    type="button"
                    aria-label="减小字号"
                    onClick={() => setFontSize((n) => Math.max(11, n - 1))}
                    className="h-7 px-2 rounded-lg text-slate-300 hover:bg-white/10 cursor-pointer"
                  >
                    −
                  </button>
                  <span className="font-mono-num text-xs w-6 text-center">
                    {fontSize}
                  </span>
                  <button
                    type="button"
                    aria-label="增大字号"
                    onClick={() => setFontSize((n) => Math.min(20, n + 1))}
                    className="h-7 px-2 rounded-lg text-slate-300 hover:bg-white/10 cursor-pointer"
                  >
                    +
                  </button>
                  <button
                    type="button"
                    onClick={() => setWrap((w) => !w)}
                    className={`h-7 px-2.5 rounded-lg cursor-pointer ${
                      wrap
                        ? 'bg-blue-400/20 text-blue-300'
                        : 'text-slate-300 hover:bg-white/10'
                    }`}
                  >
                    自动换行
                  </button>
                  {item.kind === 'yaml' && !loading && !loadError && (
                    <button
                      type="button"
                      onClick={() => {
                        onClose();
                        onOpenStackEditor(
                          item.rawUrl ? 'new' : (item.stackRef ?? 'immich'),
                          item.rawUrl ? content : undefined,
                        );
                      }}
                      className="h-7 px-3 rounded-lg bg-white/10 hover:bg-white/15 text-slate-100 font-medium cursor-pointer"
                    >
                      部署为应用栈
                    </button>
                  )}
                  {editing ? (
                    <>
                      <button
                        type="button"
                        onClick={() => {
                          setEditing(false);
                          setDraft(content);
                        }}
                        className="h-7 px-2.5 rounded-lg text-slate-300 hover:bg-white/10 cursor-pointer"
                      >
                        取消
                      </button>
                      <button
                        type="button"
                        disabled={saving}
                        onClick={() => void save()}
                        className="h-7 px-3 rounded-[10px] bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white font-semibold cursor-pointer transition-colors"
                      >
                        {saving ? '保存中…' : '保存更改'}
                      </button>
                    </>
                  ) : (
                    <button
                      type="button"
                      disabled={
                        loading ||
                        !!loadError ||
                        (Boolean(item.rawUrl) && item.perm !== 'RW')
                      }
                      onClick={() => setEditing(true)}
                      className="h-7 px-3 rounded-[10px] bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white font-semibold cursor-pointer transition-colors"
                    >
                      在线编辑
                    </button>
                  )}
                </div>
              </div>

              <div className="flex-1 min-h-0">
                <Suspense
                  fallback={<p className="p-4 text-xs">正在加载编辑器…</p>}
                >
                  <CodeEditor
                    name={item.name}
                    value={editing ? draft : content}
                    onChange={setDraft}
                    readOnly={!editing || saving || loading || !!loadError}
                    wrap={wrap}
                    fontSize={fontSize}
                    onPosition={setPosition}
                  />
                </Suspense>
              </div>

              <div className="flex items-center justify-between px-4 py-1.5 border-t border-white/10 bg-white/5 text-[11px] font-mono-num text-slate-400 shrink-0">
                <span>
                  行 {position.line}, 列 {position.column} · {lines.length} 行
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <span>
                    {detectCodeLanguageLabel(item.name) ?? extLabel} ·{' '}
                    {content.includes('\r\n') ? 'CRLF' : 'LF'} ·
                  </span>
                  {item.rawUrl ? (
                    <select
                      aria-label="文本编码"
                      disabled={editing || saving || loading}
                      value={forcedEncoding}
                      onChange={(e) => setForcedEncoding(e.target.value)}
                      className="bg-transparent text-slate-300 border border-white/15 rounded px-1.5 py-0.5 text-[11px] outline-none cursor-pointer disabled:opacity-60 hover:bg-white/10"
                    >
                      {TEXT_ENCODING_OPTIONS.map(([id, label]) => (
                        <option key={id} value={id} className="bg-slate-900 text-slate-100">
                          {id === 'auto' ? `自动 (${textEncodingLabel})` : label}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <span>{textEncodingLabel}</span>
                  )}
                </span>
              </div>
            </div>
          ) : item.kind === 'dxf' && item.rawUrl ? (
            <Suspense
              fallback={
                <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
                  正在加载 CAD 预览器…
                </div>
              }
            >
              <DxfPreview url={item.rawUrl} name={item.name} />
            </Suspense>
          ) : item.kind === 'vsdx' && item.rawUrl ? (
            <Suspense
              fallback={
                <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
                  正在加载 Visio 预览器…
                </div>
              }
            >
              <VsdxPreview query={liveFileQuery(item)} name={item.name} />
            </Suspense>
          ) : item.kind === 'docx' && item.rawUrl ? (
            <Suspense
              fallback={
                <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
                  正在加载 Word 预览器…
                </div>
              }
            >
              <DocxPreview url={item.rawUrl} name={item.name} />
            </Suspense>
          ) : item.kind === 'xlsx' && item.rawUrl ? (
            <Suspense
              fallback={
                <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
                  正在加载 Excel 预览器…
                </div>
              }
            >
              <XlsxPreview url={item.rawUrl} name={item.name} />
            </Suspense>
          ) : item.kind === 'pptx' && item.rawUrl ? (
            <Suspense
              fallback={
                <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
                  正在加载 PowerPoint 预览器…
                </div>
              }
            >
              <PptxPreview url={item.rawUrl} name={item.name} />
            </Suspense>
          ) : item.kind === 'pdf' && item.rawUrl ? (
            <div className="flex-1 min-h-0 flex flex-col rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--surface)]">
              <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 border-b border-[var(--border)] bg-[var(--surface-2)] text-xs shrink-0">
                <div className="flex flex-wrap items-center gap-2 min-w-0">
                  <FileText className="w-4 h-4 text-[var(--accent)] shrink-0" />
                  <span className="font-medium text-[var(--fg)]">PDF 预览</span>
                  <span className="text-[11px] text-[var(--fg-3)]">
                    如手机浏览器仅显示第 1 页，请点击“在新窗口打开”查看完整 PDF
                  </span>
                </div>
                <a
                  href={item.rawUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--fg)] hover:bg-[var(--hover)] font-medium shrink-0 transition-colors"
                >
                  <ExternalLink className="w-3.5 h-3.5" /> 在新窗口打开
                </a>
              </div>
              <iframe
                src={item.rawUrl}
                title={item.name}
                className="flex-1 w-full h-full bg-white border-0 block"
              />
            </div>
          ) : isArchive && item.rawUrl ? (
            <div className="flex-1 min-h-0 flex flex-col rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--surface)]">
              <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 border-b border-[var(--border)] bg-[var(--surface-2)] text-xs shrink-0">
                <div className="flex items-center gap-2 min-w-0">
                  <Archive className="w-4 h-4 text-[var(--accent)] shrink-0" />
                  <span className="font-medium text-[var(--fg)]">压缩包内容预览</span>
                  {!archiveLoading && !archiveError && (
                    <span className="px-2 py-0.5 rounded-full text-[10.5px] font-mono-num bg-[var(--surface)] border border-[var(--border)] text-[var(--fg-2)]">
                      {archiveTruncated && archiveTotal && archiveTotal > archiveEntries.length
                        ? `${archiveEntries.length} / ${archiveTotal} 项`
                        : `${archiveEntries.length} 项`}
                    </span>
                  )}
                </div>
                <span className="px-2 py-0.5 rounded-full text-[10.5px] bg-[var(--surface)] border border-[var(--border)] text-[var(--fg-3)]">
                  只读
                </span>
              </div>
              {archiveTruncated && (
                <div
                  role="status"
                  className="flex items-center gap-2 px-4 py-2 border-b border-[var(--warning)]/30 bg-[var(--warning-soft)] text-[var(--warning)] text-xs shrink-0"
                >
                  <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
                  <span>
                    压缩包条目超过 500 项，已截断显示前 {archiveEntries.length} 项，请下载或解压后查看全部内容。
                  </span>
                </div>
              )}
              <div className="flex-1 min-h-0 overflow-auto">
                {archiveLoading ? (
                  <div className="h-full grid place-items-center p-8 text-xs text-[var(--fg-2)]">
                    <span className="inline-flex items-center gap-2">
                      <Loader2 className="w-4 h-4 animate-spin text-[var(--accent)]" />
                      正在读取压缩包目录…
                    </span>
                  </div>
                ) : archiveError ? (
                  <div
                    role="alert"
                    className="h-full grid place-items-center p-8 text-xs text-[var(--danger)] text-center"
                  >
                    读取压缩包内容失败：{archiveError}
                  </div>
                ) : archiveEntries.length === 0 ? (
                  <div className="h-full grid place-items-center p-8 text-xs text-[var(--fg-3)]">
                    此压缩包为空
                  </div>
                ) : (
                  <table className="w-full text-xs border-collapse text-left">
                    <thead className="sticky top-0 bg-[var(--surface-2)]/95 text-[var(--fg-3)] border-b border-[var(--border)]">
                      <tr>
                        <th className="py-2 pl-4 pr-3 font-medium">名称</th>
                        <th className="py-2 px-3 font-medium whitespace-nowrap w-28">大小</th>
                        <th className="py-2 pl-3 pr-4 font-medium whitespace-nowrap w-40">修改时间</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[var(--border)]">
                      {archiveEntries.map((entry, entryIdx) => (
                        <tr
                          key={`${entry.name}-${entryIdx}`}
                          className="hover:bg-[var(--hover)]/50"
                        >
                          <td className="py-2 pl-4 pr-3 min-w-[200px]">
                            <div className="flex items-center gap-2 min-w-0">
                              {entry.isDir ? (
                                <Folder className="w-4 h-4 text-[var(--accent)] shrink-0" />
                              ) : (
                                <FileText className="w-4 h-4 text-[var(--fg-3)] shrink-0" />
                              )}
                              <span
                                className="truncate font-mono text-[11.5px] text-[var(--fg)]"
                                title={entry.name}
                              >
                                {entry.name}
                              </span>
                              {entry.isDir && (
                                <span className="px-1.5 py-0.5 rounded text-[10px] font-medium bg-[var(--accent-soft)] text-[var(--accent)] shrink-0">
                                  目录
                                </span>
                              )}
                            </div>
                          </td>
                          <td className="py-2 px-3 font-mono-num text-[var(--fg-2)] whitespace-nowrap">
                            {entry.isDir ? '—' : formatBytes(entry.size)}
                          </td>
                          <td className="py-2 pl-3 pr-4 font-mono-num text-[var(--fg-2)] whitespace-nowrap">
                            {formatTime(entry.modTime)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </div>
            </div>
          ) : item.kind === 'audio' && item.rawUrl ? (
            <Suspense
              fallback={
                <div className="flex-1 grid place-items-center text-xs text-[var(--fg-2)]">
                  正在加载音频播放器…
                </div>
              }
            >
              <AudioPlayer
                item={item}
                srcUrl={item.rawUrl}
                siblings={siblings}
                onSelectSibling={onSelect}
              />
            </Suspense>
          ) : item.kind === 'img' ? (
            <div className="flex-1 min-h-0 flex flex-col">
              <div className="flex-1 min-h-0 flex overflow-auto p-4">
                {item.rawUrl ? (
                  <img
                    src={item.rawUrl}
                    alt={item.name}
                    onError={() => setLoadError('图片加载失败')}
                    style={
                      zoom === 100
                        ? undefined
                        : { width: `${zoom}%`, maxWidth: 'none' }
                    }
                    className={
                      zoom === 100
                        ? 'm-auto max-w-[82vw] max-h-[75vh] object-contain block'
                        : 'm-auto h-auto max-w-none shrink-0 block'
                    }
                  />
                ) : (
                  <div
                    style={
                      zoom === 100
                        ? undefined
                        : { width: `${zoom}%`, maxWidth: 'none' }
                    }
                    className="m-auto shrink-0 flex justify-center"
                  >
                    <PhotoThumb
                      className={
                        zoom === 100
                          ? 'w-[420px] max-w-[82vw] h-[300px]'
                          : 'w-full aspect-[4/3] max-w-none'
                      }
                    />
                  </div>
                )}
              </div>
              <div className="mx-auto mt-2 flex items-center gap-1 rounded-xl border border-[var(--border)] bg-[var(--surface)] p-1 shadow-sm">
                <button
                  type="button"
                  aria-label="缩小图片"
                  disabled={zoom <= 25}
                  onClick={() => setZoom((z) => z - 25)}
                  className="h-8 w-8 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
                >
                  <ZoomOut className="w-4 h-4" />
                </button>
                <button
                  type="button"
                  onClick={() => setZoom(100)}
                  className="h-8 px-3 rounded-lg font-mono-num text-xs hover:bg-[var(--hover)] cursor-pointer"
                >
                  {zoom}%
                </button>
                <button
                  type="button"
                  aria-label="放大图片"
                  disabled={zoom >= 250}
                  onClick={() => setZoom((z) => z + 25)}
                  className="h-8 w-8 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
                >
                  <ZoomIn className="w-4 h-4" />
                </button>
              </div>
            </div>
          ) : item.rawUrl && item.kind === 'vid' ? (
            <Suspense
              fallback={
                <div className="flex-1 grid place-items-center rounded-xl bg-[#07090e] text-xs text-slate-300">
                  正在加载视频播放器…
                </div>
              }
            >
              <VideoPlayer
                item={item}
                srcUrl={item.rawUrl}
                siblings={siblings}
                onSelectSibling={onSelect}
                onToast={onToast}
              />
            </Suspense>
          ) : (
            <div className="flex-1 min-h-0 flex flex-col items-center justify-center gap-3 rounded-xl border border-[var(--border)] bg-[var(--surface)]">
              {item.kind === 'vid' ? (
                <VideoThumb className="w-44 h-32" />
              ) : (
                <div className="w-28 h-28 flex items-center justify-center">
                  <FileGlyph kind={item.kind} name={item.name} />
                </div>
              )}
              <div className="text-sm font-medium">{item.name}</div>
              <div className="text-xs text-[var(--fg-2)]">
                {item.rawUrl
                  ? '此格式请下载后打开'
                  : item.kind === 'vid'
                    ? '演示媒体预览'
                    : '暂不支持在线预览此格式'}
              </div>
            </div>
          )}
        </div>

        {/* Collapsible Right File Info Panel (slide-over on mobile, docked on sm+) */}
        {infoOpen && (
          <>
            <div
              aria-hidden="true"
              onClick={() => setInfoOpen(false)}
              className="sm:hidden absolute inset-0 z-10 bg-black/35"
            />
            <aside className="absolute inset-y-0 right-0 z-20 flex w-72 max-w-[85vw] shrink-0 flex-col border-l border-[var(--border)] bg-[var(--surface)] p-4 gap-4 overflow-auto shadow-xl sm:static sm:max-w-none sm:shadow-none">
            <div className="flex items-center justify-between pb-3 border-b border-[var(--border)]">
              <span className="inline-flex items-center gap-1.5 text-xs font-semibold">
                <Info className="w-4 h-4 text-[var(--accent)]" /> 文件信息
              </span>
              <button
                type="button"
                aria-label="关闭文件信息"
                onClick={() => setInfoOpen(false)}
                className="w-6 h-6 rounded-md hover:bg-[var(--hover)] grid place-items-center cursor-pointer"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            </div>

            <div className="space-y-3 text-xs">
              {[
                ['文件名', item.name],
                ['文件类型', fileTypeLabel(item)],
                ['大小', item.size],
                [
                  '位置',
                  `${mounts?.find((m) => m.id === item.mount)?.name ?? item.mount}/${item.folder ? item.folder + '/' : ''}${item.name}`,
                ],
                ['修改时间', formatFileTimestamp(item.modifiedAt, item.mtime) || '—'],
                ['创建日期', formatFileTimestamp(item.createdAt) || '—'],
                ['最近访问时间', formatFileTimestamp(item.accessAt) || '—'],
                ['权限', item.mode || item.perm],
                ['拥有者', item.owner || '—'],
                ['群组', item.group || '—'],
              ].map(([k, v]) => (
                <div key={k} className="flex justify-between gap-3">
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

            {isText && (
              <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)] p-3 text-xs space-y-1 text-[var(--fg-2)]">
                <div className="font-semibold text-[var(--fg)]">文本编辑器</div>
                <div>制表宽度为 2 个空格</div>
                <div>Ctrl / ⌘ + S 保存更改</div>
              </div>
            )}

            <div className="mt-auto pt-3 border-t border-[var(--border)] space-y-2 shrink-0">
              {onMore && (
                <button
                  type="button"
                  onClick={onMore}
                  className="w-full inline-flex items-center justify-center gap-1.5 h-8 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium text-[var(--fg)] hover:bg-[var(--hover)] cursor-pointer transition-colors"
                >
                  <MoreHorizontal className="w-3.5 h-3.5" /> 文件操作
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  const folderSegs = (item.folder ?? '')
                    .split('/')
                    .filter(Boolean)
                    .map(encodeURIComponent);
                  const fallbackWebdav = `/dav/${encodeURIComponent(item.mount)}/${folderSegs.length ? `${folderSegs.join('/')}/` : ''}${encodeURIComponent(item.name)}`;
                  void copyText(
                    location.origin + (item.webdavUrl ?? fallbackWebdav),
                  )
                    .then(() => onToast('已复制 WebDAV 地址'))
                    .catch(() => onToast('复制失败，请手动复制'));
                }}
                className="w-full inline-flex items-center justify-center gap-1.5 h-8 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium text-[var(--fg)] hover:bg-[var(--hover)] cursor-pointer transition-colors"
              >
                <ExternalLink className="w-3.5 h-3.5" /> 复制 WebDAV 地址
              </button>
            </div>
            </aside>
          </>
        )}
      </div>
      </div>
      {confirmDiscardOpen && (
        <ActionDialog
          title="放弃未保存的更改？"
          message="文件尚未保存，确定放弃更改并关闭预览窗口？"
          label="放弃并关闭"
          danger
          onClose={() => setConfirmDiscardOpen(false)}
          onSubmit={async () => {
            onClose();
          }}
        />
      )}
    </>
  );

  return typeof document !== 'undefined' ? createPortal(modalNode, document.body) : modalNode;
}
