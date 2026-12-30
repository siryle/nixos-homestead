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

export function isSafeDataImageUrl(url: string | undefined | null): boolean {
  if (!url) return false;
  return /^data:image\/(png|jpe?g|gif|webp|bmp|svg\+xml|x-icon|tiff);base64,/i.test(url.trim());
}

export function isSafeHref(url: string | undefined | null): boolean {
  if (!url) return false;
  const trimmed = url.trim();
  if (!trimmed) return false;
  if (trimmed.startsWith('#')) return true;
  try {
    const parsed = new URL(trimmed, 'http://localhost');
    return (
      parsed.protocol === 'http:' ||
      parsed.protocol === 'https:' ||
      parsed.protocol === 'mailto:'
    );
  } catch {
    return false;
  }
}

export function sanitizeOfficeHtml(html: string): string {
  const clean = DOMPurify.sanitize(html, {
    USE_PROFILES: { html: true },
    FORBID_TAGS: ['script', 'iframe', 'object', 'embed', 'form', 'input', 'button', 'textarea', 'select', 'style', 'link', 'meta', 'base'],
    FORBID_ATTR: ['srcdoc', 'formaction'],
    ALLOWED_URI_REGEXP: /^(?:(?:https?|mailto):|#|data:image\/(?:png|jpe?g|gif|webp|bmp);base64,)/i,
  });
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
    if (/^https?:/i.test(href.trim())) {
      el.setAttribute('target', '_blank');
      el.setAttribute('rel', 'noopener noreferrer');
    }
  });
  return tpl.innerHTML;
}

export function sanitizeRenderedDocxContainer(root: HTMLElement, styleEl?: HTMLElement | null): void {
  // Strip dangerous tags in rendered DOM.
  root.querySelectorAll('script, iframe, object, embed, form, meta, base, link, applet').forEach((el) => {
    el.remove();
  });

  // Strip event handlers, neutralize unsafe hrefs, and block external tracking images.
  root.querySelectorAll('*').forEach((el) => {
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      if (name.startsWith('on') || name === 'srcdoc' || name === 'formaction') {
        el.removeAttribute(attr.name);
        continue;
      }
      if (name === 'href' || name === 'xlink:href') {
        if (!isSafeHref(attr.value)) {
          el.removeAttribute(attr.name);
        } else if (/^https?:/i.test(attr.value.trim())) {
          el.setAttribute('target', '_blank');
          el.setAttribute('rel', 'noopener noreferrer');
        }
      }
      if (name === 'src' || name === 'poster') {
        const val = attr.value.trim();
        const isSafeLocal =
          isSafeDataImageUrl(val) || val.startsWith('blob:');
        if (!isSafeLocal) {
          el.removeAttribute(attr.name);
        }
      }
      if (name === 'style' && /url\s*\(\s*['"]?\s*(?:https?:|\/\/|javascript:)/i.test(attr.value)) {
        el.setAttribute(
          'style',
          attr.value.replace(/url\s*\([^)]*\)/gi, 'none'),
        );
      }
    }
  });

  // Neutralize remote URLs / @import / expressions in generated <style> elements.
  const styleNodes: Element[] = [];
  if (styleEl) {
    styleNodes.push(...Array.from(styleEl.querySelectorAll('style')));
    if (styleEl.tagName === 'STYLE') styleNodes.push(styleEl);
  }
  styleNodes.push(...Array.from(root.querySelectorAll('style')));
  for (const s of styleNodes) {
    const css = s.textContent ?? '';
    if (!css) continue;
    const cleaned = css
      .replace(/@import[^;]*;?/gi, '')
      .replace(/expression\s*\([^)]*\)/gi, '')
      .replace(/url\s*\(\s*['"]?\s*(?:https?:|\/\/|javascript:|vbscript:)[^)]*\)/gi, 'none');
    if (cleaned !== css) {
      s.textContent = cleaned;
    }
  }
}
