import DOMPurify from 'dompurify';

export const OFFICE_MAX_BYTES = 32 * 1024 * 1024;

export function buildProxyRawUrl(rawUrl: string): string {
  const hashIdx = rawUrl.indexOf('#');
  const hash = hashIdx >= 0 ? rawUrl.slice(hashIdx) : '';
  const withoutHash = hashIdx >= 0 ? rawUrl.slice(0, hashIdx) : rawUrl;
  const qIdx = withoutHash.indexOf('?');
  const base = qIdx >= 0 ? withoutHash.slice(0, qIdx) : withoutHash;
  const params = new URLSearchParams(qIdx >= 0 ? withoutHash.slice(qIdx + 1) : '');
  params.set('proxy', '1');
  const query = params.toString();
  return `${base}${query ? `?${query}` : ''}${hash}`;
}

export async function fetchOfficeArrayBuffer(
  rawUrl: string,
  signal: AbortSignal,
  limit = OFFICE_MAX_BYTES,
): Promise<ArrayBuffer> {
  const res = await fetch(buildProxyRawUrl(rawUrl), {
    signal,
    credentials: 'same-origin',
  });
  if (!res.ok) {
    throw new Error(`读取文档失败（HTTP ${res.status}）`);
  }
  const declaredLen = Number(res.headers.get('Content-Length'));
  if (Number.isFinite(declaredLen) && declaredLen > limit) {
    throw new Error(`文档超过 ${Math.round(limit / (1024 * 1024))} MB，请下载后打开`);
  }
  if (!res.body) {
    const buf = await res.arrayBuffer();
    if (buf.byteLength > limit) {
      throw new Error(`文档超过 ${Math.round(limit / (1024 * 1024))} MB，请下载后打开`);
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
      throw new Error(`文档超过 ${Math.round(limit / (1024 * 1024))} MB，请下载后打开`);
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
}

const SAFE_DATA_IMAGE_RE =
  /^data:image\/(?:png|jpe?g|gif|webp|bmp|x-icon|tiff);base64,[A-Za-z0-9+/=\s]+$/i;

const ALLOWED_INLINE_STYLE_PROPS = new Set([
  'color',
  'background-color',
  'font-size',
  'font-weight',
  'font-style',
  'text-decoration',
  'text-decoration-line',
  'text-align',
  'text-indent',
  'font-family',
  'line-height',
  'letter-spacing',
  'white-space',
  'tab-size',
  'vertical-align',
  'margin',
  'margin-top',
  'margin-bottom',
  'margin-left',
  'margin-right',
  'padding-left',
  'padding-right',
  'padding-top',
  'padding-bottom',
]);

export function isSafeDataImageUrl(url: string | undefined | null): boolean {
  if (!url) return false;
  return SAFE_DATA_IMAGE_RE.test(url.trim());
}

export function isSafeHref(url: string | undefined | null): boolean {
  if (!url) return false;
  const trimmed = url.trim();
  if (!trimmed) return false;
  if (trimmed.startsWith('#')) return true;
  if (trimmed.startsWith('//')) return false;
  if (!/^(?:https?|mailto):/i.test(trimmed)) return false;
  try {
    const parsed = new URL(trimmed);
    return (
      parsed.protocol === 'http:' ||
      parsed.protocol === 'https:' ||
      parsed.protocol === 'mailto:'
    );
  } catch {
    return false;
  }
}

export function sanitizeInlineStyle(styleValue: string): string {
  const safeDecls: string[] = [];
  for (const part of styleValue.split(';')) {
    const colonIdx = part.indexOf(':');
    if (colonIdx <= 0) continue;
    const prop = part.slice(0, colonIdx).trim().toLowerCase();
    const val = part.slice(colonIdx + 1).trim();
    if (!ALLOWED_INLINE_STYLE_PROPS.has(prop) || !val) continue;
    if (
      /[\\<>{}@]|\/\*|\*\/|url\s*\(|expression\s*\(|javascript:|vbscript:|data:|position|z-index|\bfixed\b|\babsolute\b|\bsticky\b/i.test(
        val,
      )
    ) {
      continue;
    }
    safeDecls.push(`${prop}: ${val}`);
  }
  return safeDecls.join('; ');
}

function sanitizeCssText(css: string): string {
  if (!css) return '';
  let out = css
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/\\/g, '');
  // Strip @import in a fixed-point loop so nested sequences like @@import;import cannot survive.
  for (let i = 0; i < 8; i++) {
    const next = out.replace(/@import[^;}\n]*;?/gi, '');
    if (next === out) break;
    out = next;
  }
  out = out
    .replace(/<\/style/gi, '<\\/style')
    .replace(/expression\s*\([^)]*\)/gi, '')
    .replace(/vbscript:/gi, '')
    .replace(/javascript:/gi, '')
    .replace(/data:image\/svg\+xml/gi, '')
    .replace(/(?:-webkit-)?image-set\s*\([^)]*\)/gi, 'none');

  const neutralizeUrls = (input: string) =>
    input.replace(/url\s*\(\s*([^)]*)\s*\)/gi, (_match, rawArg: string) => {
      const cleaned = rawArg.trim().replace(/^['"]|['"]$/g, '').trim();
      if (isSafeDataImageUrl(cleaned)) {
        return `url("${cleaned.replace(/\s+/g, '')}")`;
      }
      return 'none';
    });

  out = out.replace(/@font-face\s*\{[^}]*\}/gi, (block) => {
    const hasUnsafeUrl = /url\s*\(\s*([^)]*)\s*\)/gi.test(block);
    if (!hasUnsafeUrl) return block;
    let safe = true;
    block.replace(/url\s*\(\s*([^)]*)\s*\)/gi, (_m, rawArg: string) => {
      const cleaned = rawArg.trim().replace(/^['"]|['"]$/g, '').trim();
      if (!isSafeDataImageUrl(cleaned)) safe = false;
      return '';
    });
    return safe ? neutralizeUrls(block) : '';
  });

  return neutralizeUrls(out);
}

export function sanitizeOfficeHtml(html: string): string {
  const hook = (_node: Element, data: { attrName: string; attrValue: string; keepAttr: boolean }) => {
    if (data.attrName.toLowerCase() === 'style') {
      const filtered = sanitizeInlineStyle(data.attrValue);
      if (filtered) {
        data.attrValue = filtered;
      } else {
        data.keepAttr = false;
      }
    }
  };
  let clean = '';
  DOMPurify.addHook('uponSanitizeAttribute', hook);
  try {
    clean = DOMPurify.sanitize(html, {
      USE_PROFILES: { html: true },
      FORBID_TAGS: [
        'script',
        'iframe',
        'object',
        'embed',
        'form',
        'input',
        'button',
        'textarea',
        'select',
        'style',
        'link',
        'meta',
        'base',
      ],
      FORBID_ATTR: ['srcdoc', 'formaction', 'srcset', 'background'],
      ALLOWED_URI_REGEXP:
        /^(?:(?:https?|mailto):|#|data:image\/(?:png|jpe?g|gif|webp|bmp|x-icon|tiff);base64,[A-Za-z0-9+/=\s]+$)/i,
    });
  } finally {
    DOMPurify.removeHook('uponSanitizeAttribute');
  }
  if (typeof document === 'undefined') return clean;
  const tpl = document.createElement('template');
  tpl.innerHTML = clean;
  tpl.content.querySelectorAll('img, video, audio, source').forEach((el) => {
    const src = el.getAttribute('src');
    if (src && !isSafeDataImageUrl(src)) {
      el.removeAttribute('src');
    }
  });
  tpl.content.querySelectorAll('a[href]').forEach((el) => {
    const href = el.getAttribute('href') ?? '';
    if (!isSafeHref(href)) {
      el.removeAttribute('href');
    } else if (/^https?:/i.test(href.trim())) {
      el.setAttribute('target', '_blank');
      el.setAttribute('rel', 'noopener noreferrer');
    }
  });
  return tpl.innerHTML;
}

export function sanitizeRenderedDocxContainer(root: HTMLElement, styleEl?: HTMLElement | null): void {
  // Strip dangerous tags in rendered DOM.
  root
    .querySelectorAll('script, iframe, object, embed, form, meta, base, link, applet')
    .forEach((el) => {
      el.remove();
    });

  // Strip event handlers, neutralize unsafe hrefs/xlink:hrefs, and block external tracking resources.
  root.querySelectorAll('*').forEach((el) => {
    const tag = el.tagName.toLowerCase();
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      if (
        name.startsWith('on') ||
        name === 'srcdoc' ||
        name === 'formaction' ||
        name === 'srcset' ||
        name === 'background' ||
        name === 'data'
      ) {
        el.removeAttribute(attr.name);
        continue;
      }
      if (name === 'href' || name === 'xlink:href') {
        if (tag === 'a') {
          if (!isSafeHref(attr.value)) {
            el.removeAttribute(attr.name);
          } else if (/^(?:https?:|\/\/)/i.test(attr.value.trim())) {
            el.setAttribute('target', '_blank');
            el.setAttribute('rel', 'noopener noreferrer');
          }
        } else if (tag === 'image' || tag === 'feimage') {
          if (!isSafeDataImageUrl(attr.value)) {
            el.removeAttribute(attr.name);
          }
        } else {
          // Block <use href="https://..."> and any other non-anchor element hrefs.
          el.removeAttribute(attr.name);
        }
        continue;
      }
      if (name === 'src' || name === 'poster') {
        const val = attr.value.trim();
        const isSafeLocal = isSafeDataImageUrl(val) || val.startsWith('blob:');
        if (!isSafeLocal) {
          el.removeAttribute(attr.name);
        }
        continue;
      }
      if (name === 'style') {
        const cleaned = sanitizeCssText(attr.value)
          .replace(/\b(?:position|z-index)\s*:[^;]*(;|$)/gi, '')
          .trim();
        if (!cleaned) {
          el.removeAttribute(attr.name);
        } else if (cleaned !== attr.value) {
          el.setAttribute('style', cleaned);
        }
      }
    }
  });

  // Neutralize remote URLs / @import / @font-face / escapes / expressions in generated <style> elements.
  const styleNodes: Element[] = [];
  if (styleEl) {
    styleNodes.push(...Array.from(styleEl.querySelectorAll('style')));
    if (styleEl.tagName === 'STYLE') styleNodes.push(styleEl);
  }
  styleNodes.push(...Array.from(root.querySelectorAll('style')));
  for (const s of styleNodes) {
    const css = s.textContent ?? '';
    if (!css) continue;
    const cleaned = sanitizeCssText(css);
    if (cleaned !== css) {
      s.textContent = cleaned;
    }
  }
}
