import { useEffect, useRef, useState } from 'react';
import { FileText, Loader2, Maximize2, ZoomIn, ZoomOut } from 'lucide-react';
import { renderAsync } from 'docx-preview';
import {
  fetchOfficeArrayBuffer,
  sanitizeRenderedDocxContainer,
} from '../lib/officeFetch';

interface DocxPreviewProps {
  url: string;
  name: string;
}

export function DocxPreview({ url, name }: DocxPreviewProps) {
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [zoom, setZoom] = useState(100);
  const [breakPages, setBreakPages] = useState(true);
  const [buffer, setBuffer] = useState<ArrayBuffer | null>(null);
  const [contentSize, setContentSize] = useState({ width: 0, height: 0 });
  const bodyRef = useRef<HTMLDivElement>(null);
  const styleRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    setBuffer(null);
    setZoom(100);
    setContentSize({ width: 0, height: 0 });
    void fetchOfficeArrayBuffer(url, controller.signal)
      .then(async (buf) => {
        const { inspectOfficePackage } = await import('../lib/officePackage');
        await inspectOfficePackage(buf,controller.signal);
        if (controller.signal.aborted) return;
        setBuffer(buf);
      })
      .catch((e) => {
        if (!controller.signal.aborted) {
          setError(e instanceof Error ? e.message : String(e));
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [url]);

  useEffect(() => {
    const bodyEl = bodyRef.current;
    if (!bodyEl) return;
    const measure = () => {
      const w = bodyEl.scrollWidth || bodyEl.offsetWidth;
      const h = bodyEl.scrollHeight || bodyEl.offsetHeight;
      if (w > 0 && h > 0) {
        setContentSize((cur) =>
          Math.abs(cur.width - w) < 2 && Math.abs(cur.height - h) < 2
            ? cur
            : { width: w, height: h },
        );
      }
    };
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(measure);
    ro.observe(bodyEl);
    return () => ro.disconnect();
  }, [buffer, breakPages]);

  useEffect(() => {
    const bodyEl = bodyRef.current;
    const styleEl = styleRef.current;
    if (!buffer || !bodyEl || !styleEl) return;
    let cancelled = false;
    setLoading(true);
    setError('');

    const tmpBody = document.createElement('div');
    const tmpStyle = document.createElement('div');

    void renderAsync(buffer.slice(0), tmpBody, tmpStyle, {
      className: 'hd-docx',
      inWrapper: true,
      ignoreWidth: false,
      ignoreHeight: false,
      ignoreFonts: false,
      breakPages,
      ignoreLastRenderedPageBreak: true,
      experimental: false,
      trimXmlDeclaration: true,
      useBase64URL: true,
      renderHeaders: true,
      renderFooters: true,
      renderFootnotes: true,
      renderEndnotes: true,
      renderChanges: false,
      renderComments: false,
      renderAltChunks: false,
    })
      .then(() => {
        if (cancelled) return;
        sanitizeRenderedDocxContainer(tmpBody, tmpStyle);
        styleEl.replaceChildren(...Array.from(tmpStyle.childNodes));
        bodyEl.replaceChildren(...Array.from(tmpBody.childNodes));
        requestAnimationFrame(() => {
          if (cancelled) return;
          const w = bodyEl.scrollWidth || bodyEl.offsetWidth;
          const h = bodyEl.scrollHeight || bodyEl.offsetHeight;
          if (w > 0 && h > 0) {
            setContentSize({ width: w, height: h });
          }
        });
      })
      .catch((e) => {
        if (!cancelled) {
          setError(
            e instanceof Error
              ? `Word 文档解析失败：${e.message}`
              : 'Word 文档解析失败',
          );
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [buffer, breakPages]);

  const scale = zoom / 100;
  const scaledWidth =
    zoom !== 100 && contentSize.width > 0 ? Math.ceil(contentSize.width * scale) : undefined;
  const scaledHeight =
    zoom !== 100 && contentSize.height > 0 ? Math.ceil(contentSize.height * scale) : undefined;

  return (
    <div className="flex-1 min-h-0 flex flex-col rounded-[14px] border border-[var(--border)] overflow-hidden bg-[var(--surface)]">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 border-b border-[var(--border)] bg-[var(--surface-2)] text-xs shrink-0">
        <div className="flex items-center gap-2 min-w-0">
          <FileText className="w-4 h-4 text-[#2563EB] shrink-0" />
          <span className="font-medium text-[var(--fg)]">Word 预览</span>
          <span className="px-2 py-0.5 rounded-full text-[10.5px] bg-[var(--surface)] border border-[var(--border)] text-[var(--fg-3)]">
            只读
          </span>
        </div>

        <div className="flex items-center gap-1 shrink-0">
          <button
            type="button"
            onClick={() => setBreakPages((v) => !v)}
            className={`h-7 px-2.5 rounded-lg text-xs cursor-pointer transition-colors ${
              breakPages
                ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-medium'
                : 'text-[var(--fg-2)] hover:bg-[var(--hover)]'
            }`}
          >
            分页视图
          </button>
          <button
            type="button"
            aria-label="缩小文档"
            disabled={zoom <= 50}
            onClick={() => setZoom((z) => Math.max(50, z - 15))}
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
          >
            <ZoomOut className="w-3.5 h-3.5" />
          </button>
          <span className="text-[11px] font-mono-num text-[var(--fg-2)] w-11 text-center">
            {zoom}%
          </span>
          <button
            type="button"
            aria-label="放大文档"
            disabled={zoom >= 175}
            onClick={() => setZoom((z) => Math.min(175, z + 15))}
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
          >
            <ZoomIn className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            onClick={() => setZoom(100)}
            title="重置缩放"
            className="inline-flex items-center gap-1 h-7 px-2 rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <Maximize2 className="w-3.5 h-3.5" /> 重置
          </button>
        </div>
      </div>

      {/* Scrollable paper canvas + viewport-locked status overlays */}
      <div className="relative flex-1 min-h-0 flex flex-col">
        <div className="flex-1 min-h-0 overflow-auto bg-[#e5e7eb] dark:bg-slate-900">
          <style>{`
            .hd-docx-stage .hd-docx-wrapper {
              background: transparent !important;
              padding: 20px 16px !important;
              display: flex !important;
              flex-direction: column !important;
              align-items: center !important;
              gap: 18px !important;
              width: max-content !important;
              min-width: 100% !important;
              box-sizing: border-box !important;
            }
            .hd-docx-stage .hd-docx-wrapper > section.hd-docx {
              background: #ffffff !important;
              color: #111827 !important;
              box-shadow: 0 4px 18px rgba(15, 23, 42, 0.14) !important;
              border-radius: 4px !important;
              margin-bottom: 0 !important;
              max-width: none !important;
            }
            .hd-docx-stage img {
              max-width: 100%;
              height: auto;
            }
          `}</style>
          <div ref={styleRef} className="hidden" aria-hidden="true" />
          <div
            className="mx-auto"
            style={
              zoom === 100
                ? undefined
                : {
                    width: scaledWidth ? `${scaledWidth}px` : undefined,
                    height: scaledHeight ? `${scaledHeight}px` : undefined,
                    overflow: 'hidden',
                  }
            }
          >
            <div
              className="hd-docx-stage origin-top-left"
              style={
                zoom === 100
                  ? undefined
                  : {
                      transform: `scale(${scale})`,
                      width: contentSize.width ? `${contentSize.width}px` : '100%',
                    }
              }
            >
              <div ref={bodyRef} className="w-max min-w-full" />
            </div>
          </div>
        </div>

        {loading && (
          <div
            role="status"
            className="absolute inset-0 z-10 grid place-items-center bg-[var(--surface)]/85 text-xs text-[var(--fg-2)]"
          >
            <span className="inline-flex items-center gap-2">
              <Loader2 className="w-4 h-4 animate-spin text-[var(--accent)]" />
              正在解析 Word 文档…
            </span>
          </div>
        )}

        {error && !loading && (
          <div
            role="alert"
            className="absolute inset-0 z-10 grid place-items-center bg-[var(--surface)] p-6 text-center text-xs text-[var(--danger)]"
          >
            {error || `无法预览 ${name}`}
          </div>
        )}
      </div>
    </div>
  );
}
