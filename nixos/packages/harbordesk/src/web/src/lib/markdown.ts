import DOMPurify from 'dompurify';
import { marked } from 'marked';

/**
 * Safely render Markdown to HTML with strict DOMPurify tag/attribute bans,
 * external-link noopener hardening, and responsive table wrapping.
 */
export function renderMarkdownSafe(source: string): string {
  const rawHtml = marked.parse(source, {
    gfm: true,
    breaks: false,
    async: false,
  }) as string;
  const cleanHtml = DOMPurify.sanitize(rawHtml, {
    FORBID_TAGS: [
      'script',
      'style',
      'iframe',
      'object',
      'embed',
      'form',
      'textarea',
      'button',
      'select',
      'svg',
      'math',
    ],
    FORBID_ATTR: [
      'style',
      'onerror',
      'onload',
      'onclick',
      'onmouseover',
      'onfocus',
      'onblur',
    ],
    ADD_ATTR: ['align', 'target', 'rel'],
  });
  const tpl = document.createElement('template');
  tpl.innerHTML = cleanHtml;
  tpl.content.querySelectorAll('a').forEach((a) => {
    const href = a.getAttribute('href') || '';
    if (/^https?:\/\//i.test(href)) {
      a.setAttribute('target', '_blank');
      a.setAttribute('rel', 'noopener noreferrer');
    }
  });
  tpl.content.querySelectorAll('table').forEach((table) => {
    const wrapDiv = document.createElement('div');
    wrapDiv.className = 'md-table-wrap';
    table.parentNode?.insertBefore(wrapDiv, table);
    wrapDiv.appendChild(table);
  });
  tpl.content.querySelectorAll('[align]').forEach((el) => {
    const align = (el.getAttribute('align') || '').toLowerCase();
    if (align === 'center' || align === 'right' || align === 'left') {
      el.classList.add(`md-align-${align}`);
    }
  });
  return tpl.innerHTML;
}
