import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Eye,
  EyeOff,
  Layers,
  Maximize2,
  Moon,
  Sun,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { parseDxfBuffer, type DxfDocument } from '../lib/dxf';

interface DxfPreviewProps {
  url: string;
  name: string;
}

export function DxfPreview({ url, name }: DxfPreviewProps) {
  const [doc, setDoc] = useState<DxfDocument | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [darkCanvas, setDarkCanvas] = useState(true);
  const [layersOpen, setLayersOpen] = useState(false);
  const [hiddenLayers, setHiddenLayers] = useState<Set<string>>(() => new Set());
  const [view, setView] = useState({ scale: 1, tx: 0, ty: 0 });
  const [canvasSize, setCanvasSize] = useState({ width: 0, height: 0 });
  const containerRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const dragRef = useRef<{ x: number; y: number; tx: number; ty: number } | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    setDoc(null);
    setHiddenLayers(new Set());
    void fetch(url, { signal: controller.signal, credentials: 'same-origin' })
      .then(async (res) => {
        if (!res.ok) throw new Error(`读取图纸失败（HTTP ${res.status}）`);
        const limit = 32 * 1024 * 1024;
        if (Number(res.headers.get('Content-Length')) > limit) {
          throw new Error('图纸超过 32 MB，请下载后使用 CAD 打开');
        }
        if (!res.body) {
          const buf = await res.arrayBuffer();
          if (buf.byteLength > limit) {
            throw new Error('图纸超过 32 MB，请下载后使用 CAD 打开');
          }
          return buf;
        }
        const reader = res.body.getReader();
        const chunks: Uint8Array[] = [];
        let total = 0;
        for (;;) {
          const { done, value } = await reader.read();
          if (done) break;
          total += value.byteLength;
          if (total > limit) {
            await reader.cancel();
            throw new Error('图纸超过 32 MB，请下载后使用 CAD 打开');
          }
          chunks.push(value);
        }
        const merged = new Uint8Array(total);
        let offset = 0;
        for (const chunk of chunks) {
          merged.set(chunk, offset);
          offset += chunk.byteLength;
        }
        return merged.buffer;
      })
      .then((buf) => {
        if (controller.signal.aborted) return;
        const parsed = parseDxfBuffer(buf);
        setDoc(parsed);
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
  }, [url]);

  const fitToView = useMemo(
    () => (targetDoc: DxfDocument | null) => {
      const el = containerRef.current;
      if (!el || !targetDoc) return;
      const cw = el.clientWidth || 800;
      const ch = el.clientHeight || 520;
      const pad = 36;
      const dw = Math.max(1e-3, targetDoc.bounds.maxX - targetDoc.bounds.minX);
      const dh = Math.max(1e-3, targetDoc.bounds.maxY - targetDoc.bounds.minY);
      const scale = Math.min((cw - pad * 2) / dw, (ch - pad * 2) / dh);
      const cx = (targetDoc.bounds.minX + targetDoc.bounds.maxX) / 2;
      const cy = (targetDoc.bounds.minY + targetDoc.bounds.maxY) / 2;
      setView({
        scale,
        tx: cw / 2 - cx * scale,
        ty: ch / 2 + cy * scale,
      });
    },
    [],
  );

  useEffect(() => {
    if (doc) fitToView(doc);
  }, [doc, fitToView]);

  useEffect(() => {
    const el = containerRef.current;
    if (!el || !doc) return;
    const ro = new ResizeObserver(() => {
      setCanvasSize(current => current.width === el.clientWidth && current.height === el.clientHeight
        ? current : { width: el.clientWidth, height: el.clientHeight });
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [doc]);

  useEffect(() => {
    const el = containerRef.current;
    const canvas = canvasRef.current;
    if (!el || !canvas || !doc) return;
    const dpr = window.devicePixelRatio || 1;
    const cw = Math.max(1, el.clientWidth);
    const ch = Math.max(1, el.clientHeight);
    if (canvas.width !== Math.floor(cw * dpr) || canvas.height !== Math.floor(ch * dpr)) {
      canvas.width = Math.floor(cw * dpr);
      canvas.height = Math.floor(ch * dpr);
      canvas.style.width = `${cw}px`;
      canvas.style.height = `${ch}px`;
    }
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    ctx.save();
    ctx.scale(dpr, dpr);
    ctx.fillStyle = darkCanvas ? '#0f172a' : '#f8fafc';
    ctx.fillRect(0, 0, cw, ch);

    // Subtle origin crosshair
    const ox = view.tx;
    const oy = view.ty;
    if (ox >= 0 && ox <= cw) {
      ctx.strokeStyle = darkCanvas ? 'rgba(148,163,184,0.14)' : 'rgba(100,116,139,0.16)';
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(ox, 0);
      ctx.lineTo(ox, ch);
      ctx.stroke();
    }
    if (oy >= 0 && oy <= ch) {
      ctx.strokeStyle = darkCanvas ? 'rgba(148,163,184,0.14)' : 'rgba(100,116,139,0.16)';
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(0, oy);
      ctx.lineTo(cw, oy);
      ctx.stroke();
    }

    const adaptiveColor = (hex: string) => {
      if (hex.toLowerCase() === '#e2e8f0' || hex.toLowerCase() === '#ffffff' || hex.toLowerCase() === '#f1f5f9') {
        return darkCanvas ? '#e2e8f0' : '#0f172a';
      }
      if (hex.toLowerCase() === '#000000' || hex.toLowerCase() === '#0f172a') {
        return darkCanvas ? '#e2e8f0' : '#0f172a';
      }
      return hex;
    };

    const sx = (x: number) => view.tx + x * view.scale;
    const sy = (y: number) => view.ty - y * view.scale;

    ctx.lineWidth = 1.15;
    ctx.lineJoin = 'round';
    ctx.lineCap = 'round';

    for (const e of doc.entities) {
      if (hiddenLayers.has(e.layer)) continue;
      const col = adaptiveColor(e.color);
      ctx.strokeStyle = col;
      ctx.fillStyle = col;

      switch (e.type) {
        case 'line':
          ctx.beginPath();
          ctx.moveTo(sx(e.x1), sy(e.y1));
          ctx.lineTo(sx(e.x2), sy(e.y2));
          ctx.stroke();
          break;
        case 'polyline':
          if (e.points.length < 2) break;
          ctx.beginPath();
          ctx.moveTo(sx(e.points[0].x), sy(e.points[0].y));
          for (let i = 1; i < e.points.length; i++) {
            ctx.lineTo(sx(e.points[i].x), sy(e.points[i].y));
          }
          if (e.closed) ctx.closePath();
          ctx.stroke();
          break;
        case 'solid':
          if (e.points.length < 3) break;
          ctx.save();
          ctx.globalAlpha = 0.25;
          ctx.beginPath();
          ctx.moveTo(sx(e.points[0].x), sy(e.points[0].y));
          for (let i = 1; i < e.points.length; i++) {
            ctx.lineTo(sx(e.points[i].x), sy(e.points[i].y));
          }
          ctx.closePath();
          ctx.fill();
          ctx.restore();
          ctx.stroke();
          break;
        case 'circle':
          if (e.r * view.scale < 0.3) break;
          ctx.beginPath();
          ctx.arc(sx(e.cx), sy(e.cy), e.r * view.scale, 0, Math.PI * 2);
          ctx.stroke();
          break;
        case 'arc': {
          if (e.r * view.scale < 0.3) break;
          ctx.beginPath();
          // Y axis is flipped: negate angles and draw anticlockwise.
          ctx.arc(
            sx(e.cx),
            sy(e.cy),
            e.r * view.scale,
            -e.startAngle,
            -e.endAngle,
            true,
          );
          ctx.stroke();
          break;
        }
        case 'ellipse': {
          const rx = Math.hypot(e.majorX, e.majorY) * view.scale;
          const ry = rx * e.ratio;
          const rot = -Math.atan2(e.majorY, e.majorX);
          if (rx < 0.4 && ry < 0.4) break;
          ctx.beginPath();
          ctx.ellipse(
            sx(e.cx),
            sy(e.cy),
            rx,
            ry,
            rot,
            -e.startParam,
            -e.endParam,
            true,
          );
          ctx.stroke();
          break;
        }
        case 'point':
          ctx.beginPath();
          ctx.arc(sx(e.x), sy(e.y), 2, 0, Math.PI * 2);
          ctx.fill();
          break;
        case 'text': {
          const px = Math.max(8, Math.min(48, e.height * view.scale));
          if (e.height * view.scale < 3) break;
          ctx.save();
          ctx.translate(sx(e.x), sy(e.y));
          if (Math.abs(e.rotation) > 1e-4) ctx.rotate(-e.rotation);
          ctx.font = `${px.toFixed(1)}px "PingFang SC", "Microsoft YaHei", sans-serif`;
          ctx.textBaseline = 'bottom';
          const lines = e.text.split('\n');
          lines.forEach((line, idx) => {
            ctx.fillText(line, 0, idx * (px * 1.25));
          });
          ctx.restore();
          break;
        }
      }
    }

    ctx.restore();
  }, [doc, view, darkCanvas, hiddenLayers, canvasSize]);

  const zoomAt = (factor: number, clientX?: number, clientY?: number) => {
    const el = containerRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const px = clientX !== undefined ? clientX - rect.left : el.clientWidth / 2;
    const py = clientY !== undefined ? clientY - rect.top : el.clientHeight / 2;
    setView((prev) => {
      const nextScale = Math.max(1e-5, Math.min(1e4, prev.scale * factor));
      const ratio = nextScale / prev.scale;
      return {
        scale: nextScale,
        tx: px - (px - prev.tx) * ratio,
        ty: py - (py - prev.ty) * ratio,
      };
    });
  };

  if (loading) {
    return (
      <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
        正在解析 CAD 图纸…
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

  return (
    <div className="flex-1 min-h-0 flex flex-col rounded-[14px] border border-[var(--border)] overflow-hidden bg-[var(--surface)]">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 border-b border-[var(--border)] bg-[var(--surface-2)] text-xs shrink-0">
        <div className="flex items-center gap-2 min-w-0">
          <span className="font-medium text-[var(--fg)]">CAD 矢量预览</span>
          <span className="px-2 py-0.5 rounded-full text-[10.5px] font-mono-num bg-[var(--card-bg)] text-[var(--fg-2)] border border-[var(--border)]">
            {doc.entities.length} 图元 · {doc.layers.length} 图层
          </span>
          {doc.encoding === 'gb18030' && (
            <span className="px-2 py-0.5 rounded-full text-[10.5px] bg-[var(--accent-soft)] text-[var(--accent)]">
              GB18030
            </span>
          )}
        </div>
        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={() => zoomAt(0.8)}
            title="缩小"
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <ZoomOut className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            onClick={() => zoomAt(1.25)}
            title="放大"
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <ZoomIn className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            onClick={() => fitToView(doc)}
            title="适应窗口"
            className="inline-flex items-center gap-1 h-7 px-2 rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <Maximize2 className="w-3.5 h-3.5" /> 适配
          </button>
          <button
            type="button"
            onClick={() => setDarkCanvas((v) => !v)}
            title="切换画布底色"
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            {darkCanvas ? <Sun className="w-3.5 h-3.5" /> : <Moon className="w-3.5 h-3.5" />}
          </button>
          <button
            type="button"
            onClick={() => setLayersOpen((v) => !v)}
            className={`inline-flex items-center gap-1 h-7 px-2.5 rounded-lg cursor-pointer ${
              layersOpen
                ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-medium'
                : 'text-[var(--fg-2)] hover:bg-[var(--hover)]'
            }`}
          >
            <Layers className="w-3.5 h-3.5" /> 图层
          </button>
        </div>
      </div>

      {/* Canvas + optional layer drawer */}
      <div className="relative flex-1 min-h-0 flex overflow-hidden">
        <div
          ref={containerRef}
          className="flex-1 min-w-0 min-h-0 relative overflow-hidden cursor-grab active:cursor-grabbing select-none"
          onWheel={(e) => {
            e.preventDefault();
            zoomAt(e.deltaY < 0 ? 1.15 : 1 / 1.15, e.clientX, e.clientY);
          }}
          onPointerDown={(e) => {
            (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
            dragRef.current = { x: e.clientX, y: e.clientY, tx: view.tx, ty: view.ty };
          }}
          onPointerMove={(e) => {
            const d = dragRef.current;
            if (!d) return;
            setView((prev) => ({
              ...prev,
              tx: d.tx + (e.clientX - d.x),
              ty: d.ty + (e.clientY - d.y),
            }));
          }}
          onPointerUp={() => {
            dragRef.current = null;
          }}
          onDoubleClick={() => fitToView(doc)}
        >
          <canvas ref={canvasRef} className="block w-full h-full" />
        </div>

        {layersOpen && (
          <aside className="w-52 shrink-0 border-l border-[var(--border)] bg-[var(--surface)] overflow-y-auto p-2.5 space-y-1 text-xs">
            <div className="px-1.5 pb-1 text-[11px] font-medium text-[var(--fg-2)]">
              图层显隐（{doc.layers.length}）
            </div>
            {doc.layers.map((layer) => {
              const hidden = hiddenLayers.has(layer.name);
              return (
                <button
                  key={layer.name}
                  type="button"
                  onClick={() =>
                    setHiddenLayers((prev) => {
                      const next = new Set(prev);
                      if (next.has(layer.name)) next.delete(layer.name);
                      else next.add(layer.name);
                      return next;
                    })
                  }
                  className={`w-full flex items-center justify-between gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors ${
                    hidden
                      ? 'opacity-50 hover:bg-[var(--hover)]'
                      : 'hover:bg-[var(--hover)]'
                  }`}
                >
                  <span className="flex items-center gap-2 min-w-0">
                    <span
                      className="w-2.5 h-2.5 rounded-full shrink-0 border border-black/10"
                      style={{ background: layer.color }}
                    />
                    <span className="truncate">{layer.name}</span>
                  </span>
                  <span className="flex items-center gap-1 text-[10px] font-mono-num text-[var(--fg-3)] shrink-0">
                    {layer.count}
                    {hidden ? <EyeOff className="w-3 h-3" /> : <Eye className="w-3 h-3" />}
                  </span>
                </button>
              );
            })}
          </aside>
        )}
      </div>

      {doc.warnings.length > 0 && (
        <div className="px-3 py-1.5 border-t border-[var(--border)] bg-[var(--warning-soft)] text-[11px] text-[var(--warning)] shrink-0">
          {doc.warnings.join(' · ')}
        </div>
      )}
    </div>
  );
}
