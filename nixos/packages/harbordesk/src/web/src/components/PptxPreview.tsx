import { SlideChart } from './SlideChart';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import {
  BarChart3,
  ChevronLeft,
  ChevronRight,
  Loader2,
  Maximize2,
  MessageSquareText,
  PanelLeft,
  Presentation,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import type {
  BaseElement,
  Chart,
  Diagram,
  Element as PptxElement,
  Fill,
  Group,
  Image as PptxImage,
  Math as PptxMath,
  Shape,
  Slide,
  Table,
  Text as PptxText,
} from 'pptxtojson';
import {
  fetchOfficeArrayBuffer,
  isSafeDataImageUrl,
  isSafeHref,
  sanitizeOfficeHtml,
} from '../lib/officeFetch';

interface PptxPreviewProps {
  url: string;
  name: string;
}

interface ParsedDeck {
  slides: Slide[];
  size: { width: number; height: number };
}

// pptxtojson emits all layout coordinates, insets, borders, shadows, and inline HTML text sizes in CSS pt (1/72 in).
const PT_TO_PX = 96 / 72;

const pt = (value: number): string => `${value}pt`;

function isSafeCssColor(color?: string | null): boolean {
  if (!color) return false;
  const trimmed = color.trim();
  if (!trimmed) return false;
  if (/url\s*\(|;|['"\\<>{}]|expression\s*\(|javascript:|vbscript:/i.test(trimmed)) {
    return false;
  }
  return /^(?:#[0-9a-f]{3,8}|rgba?\([\d.,%\s/]+\)|hsla?\([\d.,%\s/a-z]+\)|[a-z]+)$/i.test(
    trimmed,
  );
}

const METAFILE_DATA_URL_RE =
  /^data:image\/(?:x-)?(?:wmf|emf|wmz|emz);base64,([A-Za-z0-9+/=\s]+)$/i;

function decodeBase64ToArrayBuffer(b64: string): ArrayBuffer {
  const clean = b64.replace(/\s+/g, '');
  const binary = atob(clean);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }
  return bytes.buffer;
}

function isMetafileDataUrl(url?: string | null): boolean {
  return Boolean(url && METAFILE_DATA_URL_RE.test(url.trim()));
}

function collectMetafileRefs(slides: Slide[]): string[] {
  const urls = new Set<string>();
  const visitFill = (fill?: Fill) => {
    if (fill?.type === 'image' && isMetafileDataUrl(fill.value?.base64)) {
      urls.add(fill.value.base64);
    }
  };
  const visitBase = (el: BaseElement) => {
    if (el.type === 'image' && isMetafileDataUrl(el.base64)) {
      urls.add(el.base64);
    } else if (el.type === 'text' || el.type === 'shape') {
      visitFill(el.fill);
    } else if (el.type === 'diagram') {
      for (const child of el.elements) visitFill(child.fill);
    }
  };
  const visitList = (list?: PptxElement[]) => {
    for (const el of list ?? []) {
      if (el.type === 'group') {
        visitList((el as Group).elements);
      } else {
        visitBase(el);
      }
    }
  };
  for (const slide of slides) {
    visitFill(slide.fill);
    visitList(slide.layoutElements);
    visitList(slide.elements);
  }
  return Array.from(urls);
}

async function convertMetafilesInSlides(
  slides: Slide[],
  signal?: AbortSignal,
): Promise<Slide[]> {
  const refs = collectMetafileRefs(slides);
  if (refs.length === 0) return slides;

  const { convertMetafileToDataUrl } = await import('emf-converter/lite');
  if (signal?.aborted) return slides;

  const converted = new Map<string, string>();
  for (let i=0; i<refs.length; i+=2) {
    if (signal?.aborted) return slides;
    await Promise.all(refs.slice(i,i+2).map(async (rawUrl) => {
      if (signal?.aborted) return;
      const match = METAFILE_DATA_URL_RE.exec(rawUrl.trim());
      if (!match) return;
      try {
        const ab = decodeBase64ToArrayBuffer(match[1]);
        const pngUrl = await convertMetafileToDataUrl(ab);
        if (pngUrl && isSafeDataImageUrl(pngUrl)) {
          converted.set(rawUrl, pngUrl);
        }
      } catch {
        // Leave unconvertible metafile skipped cleanly.
      }
    }));
  }
  if (signal?.aborted || converted.size === 0) return slides;

  const replaceFill = (fill?: Fill) => {
    if (fill?.type === 'image' && fill.value?.base64) {
      const next = converted.get(fill.value.base64);
      if (next) fill.value.base64 = next;
    }
  };
  const replaceBase = (el: BaseElement) => {
    if (el.type === 'image' && el.base64) {
      const next = converted.get(el.base64);
      if (next) el.base64 = next;
    } else if (el.type === 'text' || el.type === 'shape') {
      replaceFill(el.fill);
    } else if (el.type === 'diagram') {
      for (const child of el.elements) replaceFill(child.fill);
    }
  };
  const replaceList = (list?: PptxElement[]) => {
    for (const el of list ?? []) {
      if (el.type === 'group') {
        replaceList((el as Group).elements);
      } else {
        replaceBase(el);
      }
    }
  };
  for (const slide of slides) {
    replaceFill(slide.fill);
    replaceList(slide.layoutElements);
    replaceList(slide.elements);
  }
  return slides;
}

function sanitizeBaseElementHtml(el: BaseElement): void {
  if (el.type === 'text' || el.type === 'shape') {
    if (el.content) el.content = sanitizeOfficeHtml(el.content);
  } else if (el.type === 'table') {
    for (const row of el.data) {
      for (const cell of row) {
        if (cell.text) cell.text = sanitizeOfficeHtml(cell.text);
      }
    }
  } else if (el.type === 'diagram') {
    for (const child of el.elements) {
      if (child.content) child.content = sanitizeOfficeHtml(child.content);
    }
  }
}

function sanitizeDeckList(list?: PptxElement[]): void {
  if (!list) return;
  for (const el of list) {
    if (el.type === 'group') {
      sanitizeDeckList((el as Group).elements);
    } else {
      sanitizeBaseElementHtml(el);
    }
  }
}

function sanitizeDeckSlides(slides: Slide[]): Slide[] {
  for (const slide of slides) {
    sanitizeDeckList(slide.layoutElements);
    sanitizeDeckList(slide.elements);
  }
  return slides;
}

function fillToCss(fill?: Fill): React.CSSProperties {
  if (!fill) return {};
  if (fill.type === 'color' && isSafeCssColor(fill.value)) {
    return { backgroundColor: fill.value.trim() };
  }
  if (fill.type === 'gradient' && fill.value?.colors?.length) {
    const stops = fill.value.colors
      .filter((c) => isSafeCssColor(c.color))
      .map((c) => {
        const pos = c.pos && /^[\d.%\spx-]+$/.test(c.pos.trim()) ? c.pos.trim() : '';
        return `${c.color.trim()} ${pos}`.trim();
      })
      .join(', ');
    if (!stops) return {};
    if (fill.value.path === 'circle' || fill.value.path === 'rect') {
      return { backgroundImage: `radial-gradient(${stops})` };
    }
    const deg = Number.isFinite(fill.value.rot) ? fill.value.rot : 90;
    return { backgroundImage: `linear-gradient(${deg}deg, ${stops})` };
  }
  if (fill.type === 'image' && fill.value?.base64 && isSafeDataImageUrl(fill.value.base64)) {
    const safeUrl = fill.value.base64.trim().replace(/\s+/g, '');
    return {
      backgroundImage: `url("${safeUrl}")`,
      backgroundSize: 'cover',
      backgroundPosition: 'center',
      opacity: typeof fill.value.opacity === 'number' ? fill.value.opacity : 1,
    };
  }
  return {};
}

function elementTransform(rotate = 0, flipH = false, flipV = false): string | undefined {
  const parts: string[] = [];
  if (rotate) parts.push(`rotate(${rotate}deg)`);
  if (flipH) parts.push('scaleX(-1)');
  if (flipV) parts.push('scaleY(-1)');
  return parts.length > 0 ? parts.join(' ') : undefined;
}

function vAlignToJustify(vAlign?: string): React.CSSProperties['justifyContent'] {
  if (vAlign === 'mid' || vAlign === 'middle' || vAlign === 'center') return 'center';
  if (vAlign === 'down' || vAlign === 'bottom') return 'flex-end';
  return 'flex-start';
}

function renderBorderCss(
  width?: number,
  type?: 'solid' | 'dashed' | 'dotted',
  color?: string,
): string | undefined {
  if (!width || !color || color === 'none' || !isSafeCssColor(color)) return undefined;
  return `${width}pt ${type || 'solid'} ${color.trim()}`;
}

function renderTextNode(
  el: PptxText | Shape,
  key: string,
  scaleFactor = 1,
) {
  const cleanHtml = el.content ?? '';
  const hasVisibleText = Boolean(cleanHtml.replace(/<[^>]+>|&nbsp;|\s+/gi, ''));
  const padL = (el.textInset?.l ?? 4) * scaleFactor;
  const padR = (el.textInset?.r ?? 4) * scaleFactor;
  const padT = (el.textInset?.t ?? 2) * scaleFactor;
  const padB = (el.textInset?.b ?? 2) * scaleFactor;
  const isNoWrap = el.wrap === false;
  const content = hasVisibleText ? (
    <div
      className={`hd-pptx-text w-full h-full flex flex-col overflow-visible ${
        isNoWrap ? 'whitespace-nowrap' : 'break-words'
      }`}
      style={{
        justifyContent: vAlignToJustify(el.vAlign),
        padding: `${padT}pt ${padR}pt ${padB}pt ${padL}pt`,
        lineHeight: 1.2,
      }}
      dangerouslySetInnerHTML={{ __html: cleanHtml }}
    />
  ) : null;

  const isSvgShape = el.type === 'shape' && Boolean(el.path);
  const baseStyle: React.CSSProperties = {
    position: 'absolute',
    left: pt(el.left),
    top: pt(el.top),
    width: pt(el.width),
    height: pt(el.height),
    transform: elementTransform(el.rotate, el.isFlipH, el.isFlipV),
    boxShadow:
      el.shadow && isSafeCssColor(el.shadow.color)
        ? `${el.shadow.h}pt ${el.shadow.v}pt ${el.shadow.blur}pt ${el.shadow.color.trim()}`
        : undefined,
  };

  if (isSvgShape) {
    const s = el as Shape;
    const vb = s.pathViewBox ?? {
      x: 0,
      y: 0,
      width: s.width,
      height: s.height,
    };
    const strokeW = s.borderWidth || 0;
    const fillColor =
      s.strokeOnly
        ? 'none'
        : s.fill?.type === 'color' && isSafeCssColor(s.fill.value)
          ? s.fill.value.trim()
          : 'none';
    const strokeColor = isSafeCssColor(s.borderColor) ? s.borderColor.trim() : 'none';
    const isDegenerate =
      vb.width < 0.5 || vb.height < 0.5 || s.width < 0.5 || s.height < 0.5;
    if (isDegenerate && (strokeW > 0 || s.shapType === 'line')) {
      const pad = Math.max(strokeW, 2);
      const lineW = Math.max(s.width, vb.width, 0) + pad * 2;
      const lineH = Math.max(s.height, vb.height, 0) + pad * 2;
      return (
        <div key={key} style={{ ...baseStyle, overflow: 'visible', pointerEvents: 'none' }}>
          <svg
            style={{
              position: 'absolute',
              left: pt(-pad),
              top: pt(-pad),
              width: pt(lineW),
              height: pt(lineH),
              overflow: 'visible',
              pointerEvents: 'none',
            }}
            viewBox={`${vb.x - pad} ${vb.y - pad} ${lineW} ${lineH}`}
          >
            <path
              d={s.path}
              fill="none"
              stroke={strokeColor}
              strokeWidth={strokeW || 1}
              strokeLinecap="round"
              strokeDasharray={s.borderStrokeDasharray || undefined}
            />
          </svg>
        </div>
      );
    }
    const safeVbW = Math.max(0.001, vb.width);
    const safeVbH = Math.max(0.001, vb.height);
    return (
      <div key={key} style={baseStyle}>
        <svg
          width="100%"
          height="100%"
          viewBox={`${vb.x} ${vb.y} ${safeVbW} ${safeVbH}`}
          preserveAspectRatio="none"
          className="absolute inset-0 overflow-visible pointer-events-none"
        >
          <path
            d={s.path}
            fill={fillColor}
            stroke={strokeColor}
            strokeWidth={strokeW * PT_TO_PX}
            vectorEffect="non-scaling-stroke"
            strokeDasharray={s.borderStrokeDasharray || undefined}
          />
        </svg>
        {content && <div className="relative w-full h-full">{content}</div>}
      </div>
    );
  }

  const boxStyle: React.CSSProperties = {
    ...fillToCss(el.fill),
    border: renderBorderCss(el.borderWidth, el.borderType, el.borderColor),
  };

  if (el.link && isSafeHref(el.link)) {
    return (
      <a
        key={key}
        href={el.link}
        target="_blank"
        rel="noopener noreferrer"
        style={{
          ...baseStyle,
          ...boxStyle,
          display: 'block',
          textDecoration: 'none',
          color: 'inherit',
        }}
      >
        {content}
      </a>
    );
  }
  return (
    <div key={key} style={{ ...baseStyle, ...boxStyle }}>
      {content}
    </div>
  );
}

function renderImageNode(el: PptxImage, key: string) {
  if (!el.base64 || !isSafeDataImageUrl(el.base64)) return null;
  return (
    <div
      key={key}
      style={{
        position: 'absolute',
        left: pt(el.left),
        top: pt(el.top),
        width: pt(el.width),
        height: pt(el.height),
        opacity: typeof el.opacity === 'number' ? el.opacity : 1,
        transform: elementTransform(el.rotate, el.isFlipH, el.isFlipV),
        border: renderBorderCss(el.borderWidth, el.borderType, el.borderColor),
        overflow: 'hidden',
      }}
    >
      <img
        src={el.base64}
        alt=""
        draggable={false}
        className="w-full h-full object-fill block"
      />
    </div>
  );
}

function renderTableNode(el: Table, key: string) {
  return (
    <div
      key={key}
      style={{
        position: 'absolute',
        left: pt(el.left),
        top: pt(el.top),
        width: pt(el.width),
        height: pt(el.height),
        overflow: 'hidden',
      }}
    >
      <table className="w-full h-full border-collapse table-fixed">
        <colgroup>
          {el.colWidths.map((w, ci) => (
            <col key={ci} style={{ width: pt(w) }} />
          ))}
        </colgroup>
        <tbody>
          {el.data.map((row, ri) => (
            <tr
              key={ri}
              style={{
                height: el.rowHeights[ri] ? pt(el.rowHeights[ri]) : undefined,
              }}
            >
              {row.map((cell, ci) => {
                if (cell.hMerge === 0 || cell.vMerge === 0) return null;
                const clean = cell.text ?? '';
                return (
                  <td
                    key={ci}
                    rowSpan={cell.rowSpan}
                    colSpan={cell.colSpan}
                    style={{
                      backgroundColor: isSafeCssColor(cell.fillColor) ? cell.fillColor!.trim() : 'transparent',
                      color: isSafeCssColor(cell.fontColor) ? cell.fontColor!.trim() : '#1e293b',
                      fontWeight: cell.fontBold ? 700 : 400,
                      verticalAlign:
                        cell.vAlign === 'mid' || cell.vAlign === 'middle'
                          ? 'middle'
                          : cell.vAlign === 'down' || cell.vAlign === 'bottom'
                            ? 'bottom'
                            : 'top',
                      borderTop: renderBorderCss(
                        cell.borders?.top?.borderWidth,
                        cell.borders?.top?.borderType,
                        cell.borders?.top?.borderColor,
                      ),
                      borderBottom: renderBorderCss(
                        cell.borders?.bottom?.borderWidth,
                        cell.borders?.bottom?.borderType,
                        cell.borders?.bottom?.borderColor,
                      ),
                      borderLeft: renderBorderCss(
                        cell.borders?.left?.borderWidth,
                        cell.borders?.left?.borderType,
                        cell.borders?.left?.borderColor,
                      ),
                      borderRight: renderBorderCss(
                        cell.borders?.right?.borderWidth,
                        cell.borders?.right?.borderType,
                        cell.borders?.right?.borderColor,
                      ),
                      padding: `${cell.margins?.t ?? 4}pt ${cell.margins?.r ?? 6}pt ${cell.margins?.b ?? 4}pt ${cell.margins?.l ?? 6}pt`,
                    }}
                  >
                    <div
                      className="break-words overflow-hidden"
                      dangerouslySetInnerHTML={{ __html: clean }}
                    />
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function renderChartPlaceholder(el: Chart, key: string) {
  const seriesNames =
    el.chartType === 'comboChart'
      ? el.groups.flatMap((g) => g.data.map((s) => ('key' in s ? s.key : '')))
      : el.data.map((s) => ('key' in s ? s.key : ''));
  return (
    <div
      key={key}
      style={{
        position: 'absolute',
        left: pt(el.left),
        top: pt(el.top),
        width: pt(el.width),
        height: pt(el.height),
      }}
      className="flex flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-slate-300 bg-slate-50/90 text-slate-600 p-3 text-center"
    >
      <BarChart3 className="w-6 h-6 text-slate-400" />
      <div className="text-xs font-medium">内嵌图表（{el.chartType}）</div>
      {seriesNames.filter(Boolean).length > 0 && (
        <div className="text-[11px] text-slate-500 max-w-full truncate">
          系列：{seriesNames.filter(Boolean).slice(0, 5).join('、')}
        </div>
      )}
    </div>
  );
}

function renderBaseElement(el: BaseElement, key: string) {
  switch (el.type) {
    case 'text':
    case 'shape':
      return renderTextNode(el, key);
    case 'image':
      return renderImageNode(el, key);
    case 'table':
      return renderTableNode(el, key);
    case 'chart':
      if (/^(line|bar|pie|area|doughnut)/.test(el.chartType)) {
        return <SlideChart key={key} chart={el} fallback={renderChartPlaceholder(el, `${key}-fb`)} />;
      }
      return renderChartPlaceholder(el, key);
    case 'math': {
      const m = el as PptxMath;
      if (m.picBase64 && isSafeDataImageUrl(m.picBase64)) {
        return (
          <img
            key={key}
            src={m.picBase64}
            alt={m.text || m.latex || 'formula'}
            style={{
              position: 'absolute',
              left: pt(m.left),
              top: pt(m.top),
              width: pt(m.width),
              height: pt(m.height),
              objectFit: 'contain',
            }}
          />
        );
      }
      return (
        <div
          key={key}
          style={{
            position: 'absolute',
            left: pt(m.left),
            top: pt(m.top),
            width: pt(m.width),
            height: pt(m.height),
          }}
          className="flex items-center justify-center font-mono text-xs text-slate-700"
        >
          {m.text || m.latex}
        </div>
      );
    }
    case 'diagram': {
      const d = el as Diagram;
      return (
        <div
          key={key}
          style={{
            position: 'absolute',
            left: pt(d.left),
            top: pt(d.top),
            width: pt(d.width),
            height: pt(d.height),
          }}
        >
          {d.elements.map((child, idx) => renderTextNode(child, `${key}-d-${idx}`))}
        </div>
      );
    }
    case 'video':
    case 'audio':
      return (
        <div
          key={key}
          style={{
            position: 'absolute',
            left: pt(el.left),
            top: pt(el.top),
            width: pt(el.width),
            height: pt(el.height),
          }}
          className="grid place-items-center rounded border border-dashed border-slate-300 bg-slate-100/80 text-[11px] text-slate-500"
        >
          {el.blob && isSafeDataImageUrl(el.blob) && <img src={el.blob} alt="" className="absolute inset-0 w-full h-full object-contain" />}
          <span className="relative rounded bg-black/65 px-2 py-1 text-white">{el.type === 'video' ? '内嵌视频' : '内嵌音频'} · 请下载播放</span>
        </div>
      );
    default:
      return null;
  }
}

function renderElement(el: PptxElement, key: string) {
  if (el.type === 'group') {
    const g = el as Group;
    return (
      <div
        key={key}
        style={{
          position: 'absolute',
          left: pt(g.left),
          top: pt(g.top),
          width: pt(g.width),
          height: pt(g.height),
          transform: elementTransform(g.rotate, g.isFlipH, g.isFlipV),
        }}
      >
        {g.elements.map((child, idx) => renderElement(child as PptxElement, `${key}-g-${idx}`))}
      </div>
    );
  }
  return renderBaseElement(el, key);
}

const SlideCanvas = memo(function SlideCanvas({
  slide,
  width,
  height,
  scale,
}: {
  slide: Slide;
  width: number;
  height: number;
  scale: number;
}) {
  const layoutEls = useMemo(
    () => [...(slide.layoutElements ?? [])].sort((a, b) => (a.order ?? 0) - (b.order ?? 0)),
    [slide.layoutElements],
  );
  const els = useMemo(
    () => [...(slide.elements ?? [])].sort((a, b) => (a.order ?? 0) - (b.order ?? 0)),
    [slide.elements],
  );

  return (
    <div
      style={{
        width: `${width * PT_TO_PX * scale}px`,
        height: `${height * PT_TO_PX * scale}px`,
      }}
      className="relative shrink-0 bg-white text-slate-900 shadow-lg rounded-md overflow-hidden"
    >
      <div
        style={{
          width: pt(width),
          height: pt(height),
          transform: `scale(${scale})`,
          transformOrigin: 'top left',
          position: 'relative',
          backgroundColor: '#ffffff',
          ...fillToCss(slide.fill),
        }}
      >
        {layoutEls.map((el, i) => renderElement(el, `l-${i}`))}
        {els.map((el, i) => renderElement(el, `e-${i}`))}
      </div>
    </div>
  );
});

function LazySlideThumb({
  slide,
  width,
  height,
  scale,
  rootRef,
}: {
  slide: Slide;
  width: number;
  height: number;
  scale: number;
  rootRef: React.RefObject<HTMLElement | null>;
}) {
  const holderRef = useRef<HTMLDivElement>(null);
  const [visible, setVisible] = useState(
    () => typeof IntersectionObserver === 'undefined',
  );

  useEffect(() => {
    if (visible || typeof IntersectionObserver === 'undefined') return;
    const el = holderRef.current;
    if (!el) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setVisible(true);
          observer.disconnect();
        }
      },
      { root: rootRef.current, rootMargin: '120px' },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [visible, rootRef]);

  return (
    <div
      ref={holderRef}
      style={{
        width: `${width * PT_TO_PX * scale}px`,
        height: `${height * PT_TO_PX * scale}px`,
      }}
      className="w-full overflow-hidden rounded border border-[var(--border)] bg-white pointer-events-none"
    >
      {visible ? (
        <SlideCanvas slide={slide} width={width} height={height} scale={scale} />
      ) : (
        <div className="w-full h-full bg-slate-100" />
      )}
    </div>
  );
}

function parseSlides(buffer: ArrayBuffer, signal: AbortSignal): Promise<ParsedDeck> {
  return new Promise((resolve, reject) => {
    signal.throwIfAborted();
    const worker = new Worker(new URL('../lib/pptx.worker.ts', import.meta.url), {
      type: 'module',
    });
    const cleanup = () => {
      worker.terminate();
      signal.removeEventListener('abort', abort);
    };
    const abort = () => {
      cleanup();
      reject(signal.reason);
    };
    signal.addEventListener('abort', abort, { once: true });
    worker.onerror = (event) => {
      cleanup();
      reject(new Error(event.message || '预览进程启动失败'));
    };
    worker.onmessageerror = () => {
      cleanup();
      reject(new Error('预览数据反序列化失败'));
    };
    worker.onmessage = ({
      data,
    }: MessageEvent<{ deck: ParsedDeck; posters: Record<string, string>; error?: string }>) => {
      cleanup();
      if (data.error) {
        reject(new Error(data.error));
        return;
      }
      try {
        const posters = data.posters && typeof data.posters === 'object' ? data.posters : {};
        const addPoster = (elements?: PptxElement[]) => {
          for (const el of elements ?? []) {
            if (el.type === 'group') addPoster(el.elements);
            if (el.type === 'video' || el.type === 'audio') {
              el.blob =
                typeof el.ref === 'string' && Object.prototype.hasOwnProperty.call(posters, el.ref)
                  ? posters[el.ref]
                  : '';
            }
          }
        };
        for (const slide of data.deck.slides) {
          addPoster(slide.elements);
          addPoster(slide.layoutElements);
        }
        resolve(data.deck);
      } catch (error) {
        reject(error);
      }
    };
    worker.postMessage(buffer, [buffer]);
  });
}

export function PptxPreview({ url, name }: PptxPreviewProps) {
  const [deck, setDeck] = useState<ParsedDeck | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [slideIdx, setSlideIdx] = useState(0);
  const [sidebarOpen, setSidebarOpen] = useState(() =>
    typeof window !== 'undefined'
      ? window.matchMedia('(min-width: 768px)').matches
      : true,
  );
  const [notesOpen, setNotesOpen] = useState(false);
  const [manualZoom, setManualZoom] = useState<number | null>(null);
  const [stageSize, setStageSize] = useState({ width: 960, height: 540 });
  const stageRef = useRef<HTMLDivElement>(null);
  const viewerRef = useRef<HTMLDivElement>(null);
  const sidebarRef = useRef<HTMLElement>(null);
  const convertedSlidesRef = useRef<Set<number>>(new Set());

  useEffect(() => {
    const controller = new AbortController();
    convertedSlidesRef.current = new Set([0]);
    setLoading(true);
    setError('');
    setDeck(null);
    setSlideIdx(0);
    setManualZoom(null);
    setNotesOpen(false);
    void fetchOfficeArrayBuffer(url, controller.signal)
      .then(async (buf) => {
        if (controller.signal.aborted) return null;
        return parseSlides(buf,controller.signal);
      })
      .then(async (parsed) => {
        if (controller.signal.aborted || !parsed) return;
        if (!parsed.slides || parsed.slides.length === 0) {
          throw new Error('未在演示文稿中找到幻灯片');
        }
        sanitizeDeckSlides(parsed.slides);
        await convertMetafilesInSlides(parsed.slides.slice(0,1), controller.signal);
        if (controller.signal.aborted) return;
        setDeck({
          slides: parsed.slides,
          size: {
            width: parsed.size?.width || 960,
            height: parsed.size?.height || 540,
          },
        });
      })
      .catch((e) => {
        if (!controller.signal.aborted) {
          setError(
            e instanceof Error
              ? `PowerPoint 解析失败：${e.message}`
              : 'PowerPoint 解析失败',
          );
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [url]);

  useEffect(() => {
    if (!deck) return;
    const ac = new AbortController();
    const pending = [slideIdx, slideIdx + 1, slideIdx - 1].filter(
      (i) =>
        !convertedSlidesRef.current.has(i) &&
        deck.slides[i] &&
        collectMetafileRefs([deck.slides[i]]).length > 0,
    );
    if (!pending.length) return;
    void (async () => {
      for (const i of pending) {
        const slide = structuredClone(deck.slides[i]);
        const beforeRefs = collectMetafileRefs([slide]).length;
        await convertMetafilesInSlides([slide], ac.signal);
        if (ac.signal.aborted) return;
        convertedSlidesRef.current.add(i);
        const afterRefs = collectMetafileRefs([slide]).length;
        if (afterRefs === beforeRefs) continue;
        setDeck((old) =>
          old && old.slides[i] === deck.slides[i]
            ? { ...old, slides: old.slides.map((s, idx) => (idx === i ? slide : s)) }
            : old,
        );
      }
    })().catch(() => {
      /* Keep already rendered content if an optional metafile fails. */
    });
    return () => ac.abort();
  }, [slideIdx, deck?.size]);

  useEffect(() => {
    if (deck && !loading) {
      viewerRef.current?.focus({ preventScroll: true });
    }
  }, [deck, loading]);

  useEffect(() => {
    const el = stageRef.current;
    if (!el) return;
    const update = () => {
      setStageSize((cur) =>
        cur.width === el.clientWidth && cur.height === el.clientHeight
          ? cur
          : { width: el.clientWidth, height: el.clientHeight },
      );
    };
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, [deck, sidebarOpen, notesOpen]);

  const activeSlide = deck?.slides[slideIdx] ?? deck?.slides[0] ?? null;

  const fitScale = useMemo(() => {
    if (!deck) return 1;
    const availW = Math.max(200, stageSize.width - 40);
    const availH = Math.max(150, stageSize.height - 40);
    return Math.min(
      availW / (deck.size.width * PT_TO_PX),
      availH / (deck.size.height * PT_TO_PX),
      2,
    );
  }, [deck, stageSize]);

  const effectiveScale = manualZoom ?? fitScale;

  if (loading) {
    return (
      <div
        role="status"
        className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]"
      >
        <span className="inline-flex items-center gap-2">
          <Loader2 className="w-4 h-4 animate-spin text-[var(--accent)]" />
          正在解析 PowerPoint 演示文稿…
        </span>
      </div>
    );
  }

  if (error || !deck || !activeSlide) {
    return (
      <div
        role="alert"
        className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] p-6 text-center text-xs text-[var(--danger)]"
      >
        {error || `无法预览 ${name}`}
      </div>
    );
  }

  const total = deck.slides.length;
  const thumbScale = 148 / (deck.size.width * PT_TO_PX);

  return (
    <div
      ref={viewerRef}
      tabIndex={0}
      data-pptx-viewer="true"
      onKeyDown={(e) => {
        if ((e.key === 'ArrowLeft' || e.key === 'PageUp') && slideIdx > 0) {
          e.preventDefault();
          e.stopPropagation();
          setSlideIdx((i) => Math.max(0, i - 1));
        } else if ((e.key === 'ArrowRight' || e.key === 'PageDown') && slideIdx < total - 1) {
          e.preventDefault();
          e.stopPropagation();
          setSlideIdx((i) => Math.min(total - 1, i + 1));
        } else if (e.key === 'Home') {
          e.preventDefault();
          e.stopPropagation();
          setSlideIdx(0);
        } else if (e.key === 'End') {
          e.preventDefault();
          e.stopPropagation();
          setSlideIdx(total - 1);
        }
      }}
      className="flex-1 min-h-0 flex flex-col rounded-[14px] border border-[var(--border)] overflow-hidden bg-[var(--surface)] outline-none"
    >
      <style>{`.hd-pptx-text p { margin: 0; }`}</style>
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 border-b border-[var(--border)] bg-[var(--surface-2)] text-xs shrink-0">
        <div className="flex items-center gap-2 min-w-0">
          <button
            type="button"
            aria-label="切换幻灯片缩略图"
            onClick={() => setSidebarOpen((v) => !v)}
            className={`w-7 h-7 rounded-lg grid place-items-center cursor-pointer ${
              sidebarOpen
                ? 'bg-[var(--accent-soft)] text-[var(--accent)]'
                : 'text-[var(--fg-2)] hover:bg-[var(--hover)]'
            }`}
          >
            <PanelLeft className="w-4 h-4" />
          </button>
          <Presentation className="w-4 h-4 text-[#EA580C] shrink-0" />
          <span className="font-medium text-[var(--fg)]">PowerPoint 预览</span>
        </div>

        <div className="flex items-center gap-1 shrink-0">
          <button
            type="button"
            aria-label="上一页"
            disabled={slideIdx <= 0}
            onClick={() => setSlideIdx((i) => Math.max(0, i - 1))}
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
          >
            <ChevronLeft className="w-4 h-4" />
          </button>
          <span className="px-1.5 text-xs font-mono-num text-[var(--fg-2)]">
            {slideIdx + 1} / {total}
          </span>
          <button
            type="button"
            aria-label="下一页"
            disabled={slideIdx >= total - 1}
            onClick={() => setSlideIdx((i) => Math.min(total - 1, i + 1))}
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
          >
            <ChevronRight className="w-4 h-4" />
          </button>
          <button
            type="button"
            aria-label="切换演讲者备注"
            onClick={() => setNotesOpen((v) => !v)}
            className={`inline-flex items-center gap-1 h-7 px-2 rounded-lg text-xs cursor-pointer ${
              notesOpen
                ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-medium'
                : 'text-[var(--fg-2)] hover:bg-[var(--hover)]'
            }`}
          >
            <MessageSquareText className="w-3.5 h-3.5" /> 备注
          </button>
          <button
            type="button"
            aria-label="缩小幻灯片"
            onClick={() => setManualZoom(Math.max(0.25, +(effectiveScale / 1.15).toFixed(3)))}
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <ZoomOut className="w-3.5 h-3.5" />
          </button>
          <span className="text-[11px] font-mono-num text-[var(--fg-2)] w-11 text-center">
            {Math.round(effectiveScale * 100)}%
          </span>
          <button
            type="button"
            aria-label="放大幻灯片"
            onClick={() => setManualZoom(Math.min(2.5, +(effectiveScale * 1.15).toFixed(3)))}
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <ZoomIn className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            onClick={() => setManualZoom(null)}
            title="适应窗口"
            className="inline-flex items-center gap-1 h-7 px-2 rounded-lg text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <Maximize2 className="w-3.5 h-3.5" /> 适配
          </button>
        </div>
      </div>

      {/* Body */}
      <div className="relative flex-1 min-h-0 flex overflow-hidden">
        {sidebarOpen && (
          <>
            <div
              aria-hidden="true"
              onClick={() => setSidebarOpen(false)}
              className="md:hidden absolute inset-0 z-10 bg-black/35"
            />
            <aside
              ref={sidebarRef}
              className="absolute inset-y-0 left-0 z-20 w-44 shrink-0 border-r border-[var(--border)] bg-[var(--surface)] md:bg-[var(--surface-2)]/60 overflow-y-auto p-2 space-y-2 shadow-xl md:static md:shadow-none"
            >
              {deck.slides.map((s, idx) => (
                <button
                  key={idx}
                  type="button"
                  onClick={() => {
                    setSlideIdx(idx);
                    if (
                      typeof window !== 'undefined' &&
                      !window.matchMedia('(min-width: 768px)').matches
                    ) {
                      setSidebarOpen(false);
                    }
                  }}
                  className={`w-full flex flex-col gap-1 p-1.5 rounded-lg border cursor-pointer transition-colors ${
                    idx === slideIdx
                      ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                      : 'border-transparent hover:bg-[var(--hover)]'
                  }`}
                >
                  <LazySlideThumb
                    slide={s}
                    width={deck.size.width}
                    height={deck.size.height}
                    scale={thumbScale}
                    rootRef={sidebarRef}
                  />
                  <span className="text-[10.5px] font-mono-num text-[var(--fg-2)] text-left">
                    第 {idx + 1} 页
                  </span>
                </button>
              ))}
            </aside>
          </>
        )}

        <div className="flex-1 min-w-0 min-h-0 flex flex-col">
          <div
            ref={stageRef}
            className="flex-1 min-h-0 flex overflow-auto p-5 bg-[#e5e7eb] dark:bg-slate-900"
          >
            <div className="m-auto">
              <SlideCanvas
                slide={activeSlide}
                width={deck.size.width}
                height={deck.size.height}
                scale={effectiveScale}
              />
            </div>
          </div>

          {notesOpen && (
            <div className="max-h-36 overflow-y-auto px-4 py-2.5 border-t border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)] shrink-0">
              <div className="text-[11px] font-semibold text-[var(--fg)] mb-1">
                演讲者备注（第 {slideIdx + 1} 页）
              </div>
              <div className="whitespace-pre-wrap">
                {activeSlide.note?.trim() || '本页无备注'}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
