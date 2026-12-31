import { useEffect, useRef, useState } from 'react';
import { Image as ImageIcon, Layers, Maximize2, ZoomIn, ZoomOut } from 'lucide-react';
import { request } from '../api';
import { isSafeDataImageUrl } from '../lib/officeFetch';

interface VsdxPath {
  d: string;
  noFill?: boolean;
  noLine?: boolean;
}

interface VsdxShape {
  id: string;
  paths?: VsdxPath[];
  text?: string;
  textX?: number;
  textY?: number;
  textW?: number;
  textH?: number;
  fontSize?: number;
  textColor?: string;
  fill?: string;
  stroke?: string;
  strokeW?: number;
  dash?: string;
  beginArrow?: boolean;
  endArrow?: boolean;
  transform?: string;
}

interface VsdxPage {
  id: string;
  name: string;
  width: number;
  height: number;
  shapes: VsdxShape[];
}

interface VsdxDocument {
  pages: VsdxPage[];
  thumbnailDataUrl?: string;
  warnings?: string[];
}

interface VsdxPreviewProps {
  query: string;
  name: string;
}

export function VsdxPreview({ query, name }: VsdxPreviewProps) {
  const [doc, setDoc] = useState<VsdxDocument | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [pageIdx, setPageIdx] = useState(0);
  const [mode, setMode] = useState<'vector' | 'thumb'>('vector');
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const dragRef = useRef<{ x: number; y: number; px: number; py: number } | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    setDoc(null);
    setPageIdx(0);
    setZoom(1);
    setPan({ x: 0, y: 0 });
    void request<VsdxDocument>('/api/files/vsdx?' + query, {
      signal: controller.signal,
    })
      .then((data) => {
        if (controller.signal.aborted) return;
        setDoc(data);
        const hasSafeThumb =
          typeof data.thumbnailDataUrl === 'string' &&
          isSafeDataImageUrl(data.thumbnailDataUrl);
        if (data.pages.length === 0 && hasSafeThumb) {
          setMode('thumb');
        } else {
          setMode('vector');
        }
      })
      .catch((e) => {
        if (!controller.signal.aborted) {
          setError(e instanceof Error ? e.message : String(e));
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [query]);

  if (loading) {
    return (
      <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
        正在解析 Visio 图纸…
      </div>
    );
  }
  if (error || !doc) {
    return (
      <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] p-6 text-center text-xs text-[var(--danger)]">
        {error || `无法预览 ${name}`}
      </div>
    );
  }

  const safeThumbnailUrl =
    doc.thumbnailDataUrl && isSafeDataImageUrl(doc.thumbnailDataUrl)
      ? doc.thumbnailDataUrl
      : undefined;
  const activePage = doc.pages[pageIdx] ?? doc.pages[0];

  const resetView = () => {
    setZoom(1);
    setPan({ x: 0, y: 0 });
  };

  return (
    <div className="flex-1 min-h-0 flex flex-col rounded-[14px] border border-[var(--border)] overflow-hidden bg-[var(--surface)]">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 border-b border-[var(--border)] bg-[var(--surface-2)] text-xs shrink-0">
        <div className="flex flex-wrap items-center gap-1 min-w-0">
          {mode === 'vector' &&
            doc.pages.map((p, i) => (
              <button
                key={p.id || i}
                type="button"
                onClick={() => {
                  setPageIdx(i);
                  resetView();
                }}
                className={`px-2.5 py-1 rounded-full text-xs cursor-pointer transition-colors ${
                  i === pageIdx
                    ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-semibold'
                    : 'text-[var(--fg-2)] hover:bg-[var(--hover)]'
                }`}
              >
                {p.name}
              </button>
            ))}
          {mode === 'thumb' && (
            <span className="font-medium text-[var(--fg)] px-1">内嵌缩略图预览</span>
          )}
        </div>

        <div className="flex items-center gap-1 shrink-0">
          {safeThumbnailUrl && doc.pages.length > 0 && (
            <button
              type="button"
              onClick={() => setMode((m) => (m === 'vector' ? 'thumb' : 'vector'))}
              className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
            >
              {mode === 'vector' ? (
                <>
                  <ImageIcon className="w-3.5 h-3.5" /> 缩略图
                </>
              ) : (
                <>
                  <Layers className="w-3.5 h-3.5" /> 矢量页
                </>
              )}
            </button>
          )}
          <button
            type="button"
            onClick={() => setZoom((z) => Math.max(0.25, +(z / 1.2).toFixed(2)))}
            title="缩小"
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <ZoomOut className="w-3.5 h-3.5" />
          </button>
          <span className="text-[11px] font-mono-num text-[var(--fg-2)] w-11 text-center">
            {Math.round(zoom * 100)}%
          </span>
          <button
            type="button"
            onClick={() => setZoom((z) => Math.min(4, +(z * 1.2).toFixed(2)))}
            title="放大"
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <ZoomIn className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            onClick={resetView}
            title="重置视图"
            className="inline-flex items-center gap-1 h-7 px-2 rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <Maximize2 className="w-3.5 h-3.5" /> 适配
          </button>
        </div>
      </div>

      {/* Viewport */}
      <div
        className="flex-1 min-h-0 flex overflow-hidden p-4 bg-[var(--surface-2)]/60 cursor-grab active:cursor-grabbing select-none"
        onWheel={(e) => {
          e.preventDefault();
          const f = e.deltaY < 0 ? 1.12 : 1 / 1.12;
          setZoom((z) => Math.max(0.25, Math.min(4, +(z * f).toFixed(3))));
        }}
        onPointerDown={(e) => {
          (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
          dragRef.current = { x: e.clientX, y: e.clientY, px: pan.x, py: pan.y };
        }}
        onPointerMove={(e) => {
          const d = dragRef.current;
          if (!d) return;
          setPan({ x: d.px + (e.clientX - d.x), y: d.py + (e.clientY - d.y) });
        }}
        onPointerUp={() => {
          dragRef.current = null;
        }}
        onDoubleClick={resetView}
      >
        <div
          className="m-auto transition-transform duration-75"
          style={{
            transform: `translate(${pan.x}px, ${pan.y}px) scale(${zoom})`,
          }}
        >
          {mode === 'thumb' && safeThumbnailUrl ? (
            <img
              src={safeThumbnailUrl}
              alt={name}
              className="max-w-[78vw] max-h-[68vh] rounded-xl border border-[var(--border)] bg-white shadow-sm object-contain"
              draggable={false}
            />
          ) : activePage ? (
            <svg
              viewBox={`0 0 ${activePage.width} ${activePage.height}`}
              className="max-w-[78vw] max-h-[68vh] rounded-xl border border-[var(--border)] bg-white shadow-sm"
              style={{ width: activePage.width, height: 'auto' }}
            >
              <defs>
                <marker
                  id="vsdx-arrow-end"
                  markerWidth="10"
                  markerHeight="10"
                  refX="8"
                  refY="3"
                  orient="auto"
                >
                  <path d="M0,0 L0,6 L9,3 z" fill="context-stroke" />
                </marker>
                <marker
                  id="vsdx-arrow-start"
                  markerWidth="10"
                  markerHeight="10"
                  refX="1"
                  refY="3"
                  orient="auto"
                >
                  <path d="M9,0 L9,6 L0,3 z" fill="context-stroke" />
                </marker>
              </defs>
              <rect
                x={0}
                y={0}
                width={activePage.width}
                height={activePage.height}
                fill="#ffffff"
              />
              {activePage.shapes.map((s, idx) => (
                <g key={s.id || idx} transform={s.transform || undefined}>
                  {s.paths?.map((p, pi) => (
                    <path
                      key={pi}
                      d={p.d}
                      fill={p.noFill ? 'none' : s.fill || '#ffffff'}
                      stroke={p.noLine ? 'none' : s.stroke || '#334155'}
                      strokeWidth={p.noLine ? 0 : s.strokeW || 1}
                      strokeDasharray={s.dash || undefined}
                      markerStart={s.beginArrow ? 'url(#vsdx-arrow-start)' : undefined}
                      markerEnd={s.endArrow ? 'url(#vsdx-arrow-end)' : undefined}
                      strokeLinejoin="round"
                      strokeLinecap="round"
                    />
                  ))}
                  {s.text && (
                    <text
                      x={s.textX ?? 0}
                      y={s.textY ?? 0}
                      textAnchor="middle"
                      dominantBaseline="central"
                      fontSize={s.fontSize ?? 12}
                      fill={s.textColor ?? '#1e293b'}
                      fontFamily='"PingFang SC", "Microsoft YaHei", sans-serif'
                    >
                      {s.text.split('\n').map((line, li, arr) => (
                        <tspan
                          key={li}
                          x={s.textX ?? 0}
                          dy={
                            li === 0
                              ? `${-((arr.length - 1) * 0.6)}em`
                              : '1.25em'
                          }
                        >
                          {line}
                        </tspan>
                      ))}
                    </text>
                  )}
                </g>
              ))}
            </svg>
          ) : (
            <div className="text-xs text-[var(--fg-2)]">此页面暂无可渲染图形</div>
          )}
        </div>
      </div>

      {doc.warnings && doc.warnings.length > 0 && (
        <div className="px-3 py-1.5 border-t border-[var(--border)] bg-[var(--warning-soft)] text-[11px] text-[var(--warning)] shrink-0">
          {doc.warnings.join(' · ')}
        </div>
      )}
    </div>
  );
}
