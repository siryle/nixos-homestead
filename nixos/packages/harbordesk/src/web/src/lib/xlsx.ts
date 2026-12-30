import JSZip from 'jszip';

export const XLSX_MAX_ROWS = 2000;
export const XLSX_MAX_COLS = 100;
const XLSX_MAX_XML_BYTES = 24 * 1024 * 1024;
const XLSX_MAX_TOTAL_XML_BYTES = 64 * 1024 * 1024;

export interface XlsxCellStyle {
  bold?: boolean;
  italic?: boolean;
  underline?: boolean;
  strike?: boolean;
  fontSize?: number;
  fontColor?: string;
  bgColor?: string;
  alignH?: 'left' | 'center' | 'right' | 'justify';
  alignV?: 'top' | 'middle' | 'bottom';
  wrapText?: boolean;
  borderTop?: string;
  borderBottom?: string;
  borderLeft?: string;
  borderRight?: string;
}

export interface XlsxCell {
  row: number;
  col: number;
  text: string;
  rawValue?: string | number | boolean | null;
  formula?: string;
  type: 'string' | 'number' | 'boolean' | 'date' | 'error' | 'empty';
  rowSpan?: number;
  colSpan?: number;
  style?: XlsxCellStyle;
}

export interface XlsxSheet {
  name: string;
  rowCount: number;
  colCount: number;
  totalRows: number;
  totalCols: number;
  truncatedRows: boolean;
  truncatedCols: boolean;
  colWidths: number[];
  rowHeights: Record<number, number>;
  /** Keyed by `${row}:${col}` (0-based). Covered merge cells are omitted. */
  cells: Map<string, XlsxCell>;
  /** Covered cells belonging to a merge range, keyed by `${row}:${col}`. */
  mergedSkip: Set<string>;
}

export interface XlsxWorkbook {
  sheets: XlsxSheet[];
  warnings: string[];
}

// Standard ECMA-376 indexed color palette (indices 0..63).
const INDEXED_COLORS = [
  '#000000', '#FFFFFF', '#FF0000', '#00FF00', '#0000FF', '#FFFF00', '#FF00FF', '#00FFFF',
  '#000000', '#FFFFFF', '#FF0000', '#00FF00', '#0000FF', '#FFFF00', '#FF00FF', '#00FFFF',
  '#800000', '#008000', '#000080', '#808000', '#800080', '#008080', '#C0C0C0', '#808080',
  '#9999FF', '#993366', '#FFFFCC', '#CCFFFF', '#660066', '#FF8080', '#0066CC', '#CCCCFF',
  '#000080', '#FF00FF', '#FFFF00', '#00FFFF', '#800080', '#800000', '#008080', '#0000FF',
  '#00CCFF', '#CCFFFF', '#CCFFCC', '#FFFF99', '#99CCFF', '#FF99CC', '#CC99FF', '#FFCC99',
  '#3366FF', '#33CCCC', '#99CC00', '#FFCC00', '#FF9900', '#FF6600', '#666699', '#969696',
  '#003366', '#339966', '#003300', '#333300', '#993300', '#993366', '#333399', '#333333',
];

const BUILTIN_DATE_FMTS = new Set([
  14, 15, 16, 17, 18, 19, 20, 21, 22,
  27, 28, 29, 30, 31, 32, 33, 34, 35, 36,
  45, 46, 47, 50, 51, 52, 53, 54, 55, 56, 57, 58,
]);

export function colIndexToLetter(idx: number): string {
  let n = idx + 1;
  let out = '';
  while (n > 0) {
    const rem = (n - 1) % 26;
    out = String.fromCharCode(65 + rem) + out;
    n = Math.floor((n - 1) / 26);
  }
  return out;
}

export function parseCellRef(ref: string): { row: number; col: number } | null {
  const m = /^\$?([A-Z]+)\$?(\d+)$/i.exec(ref.trim());
  if (!m) return null;
  const letters = m[1].toUpperCase();
  let col = 0;
  for (let i = 0; i < letters.length; i++) {
    col = col * 26 + (letters.charCodeAt(i) - 64);
  }
  const row = Number(m[2]) - 1;
  if (!Number.isFinite(row) || row < 0 || col <= 0) return null;
  return { row, col: col - 1 };
}

function normalizeZipPath(baseDir: string, target: string): string {
  const raw = target.startsWith('/') ? target.slice(1) : `${baseDir}${target}`;
  const parts = raw.replace(/\\/g, '/').split('/');
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === '.') continue;
    if (part === '..') stack.pop();
    else stack.push(part);
  }
  return stack.join('/');
}

function throwIfAborted(signal?: AbortSignal): void {
  if (!signal?.aborted) return;
  const err = new Error('已取消解析');
  err.name = 'AbortError';
  throw err;
}

function parseXml(text: string): Document {
  const parser = new DOMParser();
  const doc = parser.parseFromString(text, 'application/xml');
  const parserError =
    doc.getElementsByTagName('parsererror').length > 0 ||
    doc.getElementsByTagNameNS('*', 'parsererror').length > 0;
  if (parserError) {
    throw new Error('表格 XML 格式损坏，无法解析');
  }
  return doc;
}

function getChildrenByLocalName(el: Element | Document, name: string): Element[] {
  const out: Element[] = [];
  const children = el.childNodes;
  for (let i = 0; i < children.length; i++) {
    const node = children[i];
    if (node.nodeType === 1 && (node as Element).localName === name) {
      out.push(node as Element);
    }
  }
  return out;
}

function getFirstChildByLocalName(el: Element | Document, name: string): Element | null {
  const children = el.childNodes;
  for (let i = 0; i < children.length; i++) {
    const node = children[i];
    if (node.nodeType === 1 && (node as Element).localName === name) {
      return node as Element;
    }
  }
  return null;
}

function getAttr(el: Element, name: string): string | null {
  return el.getAttribute(name);
}

function applyTint(hex: string, tint: number): string {
  const clean = hex.replace('#', '');
  if (clean.length !== 6 || !Number.isFinite(tint) || tint === 0) return hex;
  const r = parseInt(clean.slice(0, 2), 16);
  const g = parseInt(clean.slice(2, 4), 16);
  const b = parseInt(clean.slice(4, 6), 16);
  const adj = (c: number) => {
    const v = tint < 0 ? c * (1 + tint) : c + (255 - c) * tint;
    return Math.max(0, Math.min(255, Math.round(v)));
  };
  return `#${adj(r).toString(16).padStart(2, '0')}${adj(g).toString(16).padStart(2, '0')}${adj(b).toString(16).padStart(2, '0')}`;
}

function resolveColor(colorEl: Element | null, themeColors: string[]): string | undefined {
  if (!colorEl) return undefined;
  const rgb = getAttr(colorEl, 'rgb');
  const tintRaw = getAttr(colorEl, 'tint');
  const tint = tintRaw !== null ? Number(tintRaw) : 0;
  if (rgb) {
    const clean = rgb.replace(/^#/, '');
    const hex = clean.length === 8 ? `#${clean.slice(2)}` : clean.length === 6 ? `#${clean}` : undefined;
    return hex ? applyTint(hex, tint) : undefined;
  }
  const theme = getAttr(colorEl, 'theme');
  if (theme !== null) {
    const idx = Number(theme);
    const base = themeColors[idx];
    if (base) return applyTint(base, tint);
  }
  const indexed = getAttr(colorEl, 'indexed');
  if (indexed !== null) {
    const idx = Number(indexed);
    if (idx === 64 || idx === 65) return undefined; // system fg/bg
    const base = INDEXED_COLORS[idx];
    if (base) return applyTint(base, tint);
  }
  return undefined;
}

const DEFAULT_THEME_COLORS = [
  '#FFFFFF', '#000000', '#EEECE1', '#1F497D',
  '#4F81BD', '#C0504D', '#9BBB59', '#8064A2',
  '#4BACC6', '#F79646', '#0000FF', '#800080',
];

function parseThemeColors(xml: string): string[] {
  // Default Office theme order: lt1(0), dk1(1), lt2(2), dk2(3), accent1..6(4..9), hlink(10), folHlink(11)
  const doc = parseXml(xml);
  const clrScheme = Array.from(doc.getElementsByTagName('*')).find((el) => el.localName === 'clrScheme');
  if (!clrScheme) return [...DEFAULT_THEME_COLORS];
  const keys = ['lt1', 'dk1', 'lt2', 'dk2', 'accent1', 'accent2', 'accent3', 'accent4', 'accent5', 'accent6', 'hlink', 'folHlink'];
  return keys.map((key, i) => {
    const node = getFirstChildByLocalName(clrScheme, key);
    if (!node) return DEFAULT_THEME_COLORS[i];
    const srgb = getFirstChildByLocalName(node, 'srgbClr');
    if (srgb && getAttr(srgb, 'val')) return `#${getAttr(srgb, 'val')!.slice(-6)}`;
    const sys = getFirstChildByLocalName(node, 'sysClr');
    if (sys && getAttr(sys, 'lastClr')) return `#${getAttr(sys, 'lastClr')!.slice(-6)}`;
    return DEFAULT_THEME_COLORS[i];
  });
}

function borderSideCss(sideEl: Element | null, themeColors: string[]): string | undefined {
  if (!sideEl) return undefined;
  const style = getAttr(sideEl, 'style');
  if (!style || style === 'none') return undefined;
  const color = resolveColor(getFirstChildByLocalName(sideEl, 'color'), themeColors) ?? '#cbd5e1';
  const width =
    style === 'thick' ? '2px' : style === 'medium' || style === 'mediumDashed' || style === 'mediumDashDot' ? '1.5px' : '1px';
  const kind =
    style === 'double'
      ? 'double'
      : style.toLowerCase().includes('dash')
        ? 'dashed'
        : style.toLowerCase().includes('dot')
          ? 'dotted'
          : 'solid';
  return `${width} ${kind} ${color}`;
}

interface ParsedStyleTable {
  numFmts: Map<number, string>;
  cellXfs: Array<{ numFmtId: number; style: XlsxCellStyle }>;
}

function isBoolStyleEnabled(el: Element | null, isUnderline = false): boolean {
  if (!el) return false;
  const val = getAttr(el, 'val');
  if (val === null) return true;
  const lower = val.trim().toLowerCase();
  if (lower === '0' || lower === 'false') return false;
  if (isUnderline && lower === 'none') return false;
  return true;
}

function parseStyles(xml: string, themeColors: string[]): ParsedStyleTable {
  const doc = parseXml(xml);
  const root = doc.documentElement;
  const numFmts = new Map<number, string>();
  const numFmtsEl = getFirstChildByLocalName(root, 'numFmts');
  if (numFmtsEl) {
    for (const nf of getChildrenByLocalName(numFmtsEl, 'numFmt')) {
      const id = Number(getAttr(nf, 'numFmtId'));
      const code = getAttr(nf, 'formatCode') ?? '';
      if (Number.isFinite(id)) numFmts.set(id, code);
    }
  }

  const fonts: Array<Partial<XlsxCellStyle>> = [];
  const fontsEl = getFirstChildByLocalName(root, 'fonts');
  if (fontsEl) {
    for (const f of getChildrenByLocalName(fontsEl, 'font')) {
      const sz = getFirstChildByLocalName(f, 'sz');
      const szVal = sz ? Number(getAttr(sz, 'val')) : undefined;
      fonts.push({
        bold: isBoolStyleEnabled(getFirstChildByLocalName(f, 'b')),
        italic: isBoolStyleEnabled(getFirstChildByLocalName(f, 'i')),
        underline: isBoolStyleEnabled(getFirstChildByLocalName(f, 'u'), true),
        strike: isBoolStyleEnabled(getFirstChildByLocalName(f, 'strike')),
        fontSize: szVal && Number.isFinite(szVal) ? Math.max(10, Math.min(28, szVal)) : undefined,
        fontColor: resolveColor(getFirstChildByLocalName(f, 'color'), themeColors),
      });
    }
  }

  const fills: Array<string | undefined> = [];
  const fillsEl = getFirstChildByLocalName(root, 'fills');
  if (fillsEl) {
    for (const fill of getChildrenByLocalName(fillsEl, 'fill')) {
      const pf = getFirstChildByLocalName(fill, 'patternFill');
      if (!pf) {
        fills.push(undefined);
        continue;
      }
      const pType = getAttr(pf, 'patternType');
      if (pType === 'solid') {
        fills.push(resolveColor(getFirstChildByLocalName(pf, 'fgColor'), themeColors));
      } else {
        fills.push(undefined);
      }
    }
  }

  const borders: Array<Partial<XlsxCellStyle>> = [];
  const bordersEl = getFirstChildByLocalName(root, 'borders');
  if (bordersEl) {
    for (const b of getChildrenByLocalName(bordersEl, 'border')) {
      borders.push({
        borderTop: borderSideCss(getFirstChildByLocalName(b, 'top'), themeColors),
        borderBottom: borderSideCss(getFirstChildByLocalName(b, 'bottom'), themeColors),
        borderLeft: borderSideCss(getFirstChildByLocalName(b, 'left'), themeColors),
        borderRight: borderSideCss(getFirstChildByLocalName(b, 'right'), themeColors),
      });
    }
  }

  const cellXfs: Array<{ numFmtId: number; style: XlsxCellStyle }> = [];
  const xfsEl = getFirstChildByLocalName(root, 'cellXfs');
  if (xfsEl) {
    for (const xf of getChildrenByLocalName(xfsEl, 'xf')) {
      const numFmtId = Number(getAttr(xf, 'numFmtId') ?? 0);
      const fontId = Number(getAttr(xf, 'fontId') ?? -1);
      const fillId = Number(getAttr(xf, 'fillId') ?? -1);
      const borderId = Number(getAttr(xf, 'borderId') ?? -1);
      const alignEl = getFirstChildByLocalName(xf, 'alignment');
      const hRaw = alignEl ? getAttr(alignEl, 'horizontal') : null;
      const vRaw = alignEl ? getAttr(alignEl, 'vertical') : null;
      const style: XlsxCellStyle = {
        ...(fonts[fontId] ?? {}),
        ...(fills[fillId] ? { bgColor: fills[fillId] } : {}),
        ...(borders[borderId] ?? {}),
        wrapText: alignEl ? getAttr(alignEl, 'wrapText') === '1' || getAttr(alignEl, 'wrapText') === 'true' : false,
      };
      if (hRaw === 'left' || hRaw === 'center' || hRaw === 'right' || hRaw === 'justify') {
        style.alignH = hRaw;
      }
      if (vRaw === 'top' || vRaw === 'bottom') style.alignV = vRaw;
      else if (vRaw === 'center') style.alignV = 'middle';
      cellXfs.push({ numFmtId: Number.isFinite(numFmtId) ? numFmtId : 0, style });
    }
  }

  return { numFmts, cellXfs };
}

function stripFormatLiterals(code: string): string {
  return code
    .split(';')[0]
    .replace(/"[^"]*"/g, '')
    .replace(/\\./g, '')
    .replace(/\[[^\]]*\]/g, '')
    .toLowerCase();
}

function isDateFormat(numFmtId: number, customCode?: string): boolean {
  if (BUILTIN_DATE_FMTS.has(numFmtId)) return true;
  if (!customCode) return false;
  const firstSection = customCode.split(';')[0];
  const hasElapsedTime = /\[(?:h+|m+|s+)\]/i.test(firstSection);
  const stripped = stripFormatLiterals(customCode);
  const withoutFracSec = stripped.replace(/s\.0+/g, 's');
  // Numeric formats such as "0.00 USD", "0.00 m", "0.00 hPa" must not be treated as dates.
  if (/[0#]/.test(withoutFracSec)) return false;
  if (hasElapsedTime) return true;
  return /(?:^|[^a-z])(?:y{1,4}|m{1,5}|d{1,4}|h{1,2}|s{1,2}|am\/pm|a\/p)(?:[^a-z]|$)/.test(
    withoutFracSec,
  );
}

function formatExcelDate(serial: number, date1904: boolean, customCode?: string, numFmtId = 14): string {
  if (!date1904 && Math.floor(serial) === 60) {
    return '1900-02-29';
  }
  const adjustedSerial = !date1904 && serial >= 1 && serial < 60 ? serial + 1 : serial;
  const days = date1904 ? adjustedSerial + 1462 : adjustedSerial;
  // Excel 1900 epoch quirk treats 1900 as a leap year; subtracting 25569 yields Unix days.
  const utcMs = Math.round((days - 25569) * 86400 * 1000);
  if (!Number.isFinite(utcMs)) return String(serial);
  const d = new Date(utcMs);
  const pad = (n: number) => String(n).padStart(2, '0');
  const y = d.getUTCFullYear();
  const m = pad(d.getUTCMonth() + 1);
  const day = pad(d.getUTCDate());
  const hh = pad(d.getUTCHours());
  const mm = pad(d.getUTCMinutes());
  const ss = pad(d.getUTCSeconds());
  const stripped = customCode ? stripFormatLiterals(customCode) : '';
  const hasTime =
    (numFmtId >= 18 && numFmtId <= 22) ||
    numFmtId === 45 ||
    numFmtId === 46 ||
    numFmtId === 47 ||
    /(?:^|[^a-z])(?:h{1,2}|s{1,2})(?:[^a-z]|$)/.test(stripped);
  const onlyTime =
    (numFmtId >= 18 && numFmtId <= 21) ||
    numFmtId === 45 ||
    numFmtId === 46 ||
    numFmtId === 47 ||
    (!/(?:^|[^a-z])(?:y{1,4}|d{1,4})(?:[^a-z]|$)/.test(stripped) &&
      /(?:^|[^a-z])h{1,2}(?:[^a-z]|$)/.test(stripped));
  if (onlyTime) return `${hh}:${mm}:${ss}`;
  if (hasTime && (d.getUTCHours() || d.getUTCMinutes() || d.getUTCSeconds())) {
    return `${y}-${m}-${day} ${hh}:${mm}`;
  }
  return `${y}-${m}-${day}`;
}

function formatNumericValue(val: number, numFmtId: number, customCode?: string): string {
  if (!Number.isFinite(val)) return String(val);
  if (numFmtId === 9) return `${Math.round(val * 100)}%`;
  if (numFmtId === 10) return `${(val * 100).toFixed(2)}%`;
  const stripped = customCode ? stripFormatLiterals(customCode) : '';
  if (stripped.includes('%')) {
    const decimals = /\.([0#]+)/.exec(stripped)?.[1].length ?? 0;
    return `${(val * 100).toFixed(Math.min(6, decimals))}%`;
  }
  if (numFmtId === 3 || numFmtId === 37 || numFmtId === 38) {
    return Math.round(val).toLocaleString('en-US');
  }
  if (numFmtId === 4 || numFmtId === 39 || numFmtId === 40) {
    return val.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  }
  if (Number.isInteger(val)) return String(val);
  return String(Number(val.toPrecision(12)));
}

function extractInlineOrSharedText(el: Element): string {
  const directT = getFirstChildByLocalName(el, 't');
  if (directT) return directT.textContent ?? '';
  let out = '';
  for (const r of getChildrenByLocalName(el, 'r')) {
    const t = getFirstChildByLocalName(r, 't');
    if (t) out += t.textContent ?? '';
  }
  return out;
}

function parseSharedStrings(xml: string): string[] {
  const doc = parseXml(xml);
  const out: string[] = [];
  for (const si of getChildrenByLocalName(doc.documentElement, 'si')) {
    out.push(extractInlineOrSharedText(si));
  }
  return out;
}

async function readZipEntryText(
  zip: JSZip,
  zipPath: string,
  budget: { remaining: number },
  signal?: AbortSignal,
): Promise<string | null> {
  throwIfAborted(signal);
  const entry = zip.file(zipPath);
  if (!entry) return null;
  const maxBytes = Math.min(XLSX_MAX_XML_BYTES, budget.remaining);
  if (maxBytes <= 0) {
    throw new Error('表格 XML 解压体积超过安全上限，请下载后打开');
  }
  const declaredSize = (entry as unknown as { _data?: { uncompressedSize?: number } })._data
    ?.uncompressedSize;
  if (typeof declaredSize === 'number' && Number.isFinite(declaredSize) && declaredSize > maxBytes) {
    throw new Error('表格 XML 解压体积超过安全上限，请下载后打开');
  }

  const bytes = await new Promise<Uint8Array>((resolve, reject) => {
    const chunks: Uint8Array[] = [];
    let total = 0;
    let settled = false;
    type InternalStream = {
      on(event: 'data', cb: (chunk: Uint8Array) => void): InternalStream;
      on(event: 'error', cb: (err: unknown) => void): InternalStream;
      on(event: 'end', cb: () => void): InternalStream;
      resume(): InternalStream;
      pause(): InternalStream;
    };
    const stream = (
      entry as unknown as { internalStream(type: 'uint8array'): InternalStream }
    ).internalStream('uint8array');
    const fail = (err: Error) => {
      if (settled) return;
      settled = true;
      try {
        stream.pause();
      } catch {
        // ignore pause failure
      }
      reject(err);
    };
    const onAbort = () => {
      const err = new Error('已取消解析');
      err.name = 'AbortError';
      fail(err);
    };
    if (signal) {
      if (signal.aborted) {
        onAbort();
        return;
      }
      signal.addEventListener('abort', onAbort, { once: true });
    }
    const cleanup = () => {
      signal?.removeEventListener('abort', onAbort);
    };

    stream
      .on('data', (chunk: Uint8Array) => {
        if (settled) return;
        total += chunk.byteLength;
        if (total > maxBytes) {
          cleanup();
          fail(new Error('表格 XML 解压体积超过安全上限，请下载后打开'));
          return;
        }
        chunks.push(chunk);
      })
      .on('error', (err: unknown) => {
        cleanup();
        fail(err instanceof Error ? err : new Error(String(err)));
      })
      .on('end', () => {
        cleanup();
        if (settled) return;
        settled = true;
        const merged = new Uint8Array(total);
        let offset = 0;
        for (const c of chunks) {
          merged.set(c, offset);
          offset += c.byteLength;
        }
        resolve(merged);
      })
      .resume();
  });

  budget.remaining -= bytes.byteLength;
  return new TextDecoder('utf-8').decode(bytes);
}

export async function parseXlsxBuffer(
  buffer: ArrayBuffer,
  signal?: AbortSignal,
): Promise<XlsxWorkbook> {
  throwIfAborted(signal);
  let zip: JSZip;
  try {
    zip = await JSZip.loadAsync(buffer);
  } catch {
    throw new Error('无法读取 Excel 文件：文件已损坏或不是有效的 .xlsx 压缩包');
  }
  const budget = { remaining: XLSX_MAX_TOTAL_XML_BYTES };
  const warnings: string[] = [];

  const wbXml = await readZipEntryText(zip, 'xl/workbook.xml', budget, signal);
  if (!wbXml) {
    throw new Error('不是有效的 .xlsx 文件（缺少 xl/workbook.xml）');
  }
  const wbDoc = parseXml(wbXml);
  const wbPr = getFirstChildByLocalName(wbDoc.documentElement, 'workbookPr');
  const date1904 = wbPr ? getAttr(wbPr, 'date1904') === '1' || getAttr(wbPr, 'date1904') === 'true' : false;

  const relsXml = await readZipEntryText(zip, 'xl/_rels/workbook.xml.rels', budget, signal);
  const relMap = new Map<string, string>();
  if (relsXml) {
    const relsDoc = parseXml(relsXml);
    for (const rel of getChildrenByLocalName(relsDoc.documentElement, 'Relationship')) {
      const targetMode = getAttr(rel, 'TargetMode');
      if (targetMode && targetMode.toLowerCase() === 'external') continue;
      const id = getAttr(rel, 'Id');
      const target = getAttr(rel, 'Target');
      if (id && target) relMap.set(id, normalizeZipPath('xl/', target));
    }
  }

  const themeXml = await readZipEntryText(zip, 'xl/theme/theme1.xml', budget, signal);
  const themeColors = themeXml ? parseThemeColors(themeXml) : [...DEFAULT_THEME_COLORS];

  const stylesXml = await readZipEntryText(zip, 'xl/styles.xml', budget, signal);
  const styles = stylesXml ? parseStyles(stylesXml, themeColors) : { numFmts: new Map(), cellXfs: [] };

  const sstXml = await readZipEntryText(zip, 'xl/sharedStrings.xml', budget, signal);
  const sharedStrings = sstXml ? parseSharedStrings(sstXml) : [];

  const sheetsEl = getFirstChildByLocalName(wbDoc.documentElement, 'sheets');
  const sheetNodes = sheetsEl ? getChildrenByLocalName(sheetsEl, 'sheet') : [];
  const sheets: XlsxSheet[] = [];

  for (let si = 0; si < sheetNodes.length; si++) {
    throwIfAborted(signal);
    const sNode = sheetNodes[si];
    const sheetName = getAttr(sNode, 'name') || `Sheet${si + 1}`;
    const rId = sNode.getAttribute('r:id') ?? sNode.getAttributeNS('http://schemas.openxmlformats.org/officeDocument/2006/relationships', 'id');
    if (rId && !relMap.has(rId)) continue;
    const targetPath = (rId && relMap.get(rId)) || `xl/worksheets/sheet${si + 1}.xml`;

    const sheetXml = await readZipEntryText(zip, targetPath, budget, signal);
    if (!sheetXml) continue;

    const doc = parseXml(sheetXml);
    const root = doc.documentElement;
    const colWidths: number[] = [];
    const colsEl = getFirstChildByLocalName(root, 'cols');
    if (colsEl) {
      for (const col of getChildrenByLocalName(colsEl, 'col')) {
        const min = Number(getAttr(col, 'min') ?? 1) - 1;
        const max = Number(getAttr(col, 'max') ?? min + 1) - 1;
        const w = Number(getAttr(col, 'width') ?? 0);
        if (!Number.isFinite(min) || !Number.isFinite(max) || !Number.isFinite(w) || w <= 0) continue;
        const px = Math.max(44, Math.min(360, Math.round(w * 7.5 + 12)));
        for (let c = Math.max(0, min); c <= Math.min(XLSX_MAX_COLS - 1, max); c++) {
          colWidths[c] = px;
        }
      }
    }

    const cells = new Map<string, XlsxCell>();
    const rowHeights: Record<number, number> = {};
    let totalRows = 0;
    let totalCols = 0;
    let maxKeptRow = 0;
    let maxKeptCol = 0;

    const sheetData = getFirstChildByLocalName(root, 'sheetData');
    if (sheetData) {
      let rowLoopIdx = 0;
      for (const rowEl of getChildrenByLocalName(sheetData, 'row')) {
        if ((rowLoopIdx++ & 127) === 0) throwIfAborted(signal);
        const rAttr = getAttr(rowEl, 'r');
        const rIdx = rAttr ? Number(rAttr) - 1 : totalRows;
        if (!Number.isFinite(rIdx) || rIdx < 0) continue;
        if (rIdx + 1 > totalRows) totalRows = rIdx + 1;
        if (rIdx >= XLSX_MAX_ROWS) continue;

        const htAttr = getAttr(rowEl, 'ht');
        if (htAttr) {
          const ht = Number(htAttr);
          if (Number.isFinite(ht) && ht > 0) {
            rowHeights[rIdx] = Math.max(20, Math.min(180, Math.round(ht * 1.33)));
          }
        }

        let fallbackCol = 0;
        for (const cEl of getChildrenByLocalName(rowEl, 'c')) {
          const ref = getAttr(cEl, 'r');
          const pos = ref ? parseCellRef(ref) : { row: rIdx, col: fallbackCol };
          if (!pos) continue;
          fallbackCol = pos.col + 1;
          if (pos.col + 1 > totalCols) totalCols = pos.col + 1;
          if (pos.col >= XLSX_MAX_COLS) continue;

          const t = getAttr(cEl, 't') ?? '';
          const sAttr = getAttr(cEl, 's');
          const xfIdx = sAttr !== null ? Number(sAttr) : -1;
          const xf = xfIdx >= 0 ? styles.cellXfs[xfIdx] : undefined;
          const customFmt = xf ? styles.numFmts.get(xf.numFmtId) : undefined;
          const vEl = getFirstChildByLocalName(cEl, 'v');
          const fEl = getFirstChildByLocalName(cEl, 'f');
          const isEl = getFirstChildByLocalName(cEl, 'is');
          const formula = fEl?.textContent ?? undefined;

          let type: XlsxCell['type'] = 'empty';
          let text = '';
          let rawValue: XlsxCell['rawValue'] = null;

          if (t === 's') {
            const idx = Number(vEl?.textContent ?? -1);
            type = 'string';
            text = sharedStrings[idx] ?? '';
            rawValue = text;
          } else if (t === 'inlineStr') {
            type = 'string';
            text = isEl ? extractInlineOrSharedText(isEl) : '';
            rawValue = text;
          } else if (t === 'str') {
            type = 'string';
            text = vEl?.textContent ?? '';
            rawValue = text;
          } else if (t === 'b') {
            const bv = vEl?.textContent === '1';
            type = 'boolean';
            text = bv ? 'TRUE' : 'FALSE';
            rawValue = bv;
          } else if (t === 'e') {
            type = 'error';
            text = vEl?.textContent ?? '#ERR';
            rawValue = text;
          } else if (vEl && vEl.textContent !== null && vEl.textContent !== '') {
            const num = Number(vEl.textContent);
            if (Number.isFinite(num)) {
              rawValue = num;
              if (xf && isDateFormat(xf.numFmtId, customFmt)) {
                type = 'date';
                text = formatExcelDate(num, date1904, customFmt, xf.numFmtId);
              } else {
                type = 'number';
                text = formatNumericValue(num, xf?.numFmtId ?? 0, customFmt);
              }
            } else {
              type = 'string';
              text = vEl.textContent;
              rawValue = text;
            }
          }

          if (type !== 'empty' || formula || (xf && (xf.style.bgColor || xf.style.borderTop || xf.style.borderBottom || xf.style.borderLeft || xf.style.borderRight))) {
            if (rIdx + 1 > maxKeptRow) maxKeptRow = rIdx + 1;
            if (pos.col + 1 > maxKeptCol) maxKeptCol = pos.col + 1;
            cells.set(`${rIdx}:${pos.col}`, {
              row: rIdx,
              col: pos.col,
              text,
              rawValue,
              formula,
              type,
              style: xf?.style,
            });
          }
        }
      }
    }

    const mergedSkip = new Set<string>();
    const mergesEl = getFirstChildByLocalName(root, 'mergeCells');
    if (mergesEl) {
      for (const mEl of getChildrenByLocalName(mergesEl, 'mergeCell')) {
        const ref = getAttr(mEl, 'ref');
        if (!ref) continue;
        const [startStr, endStr] = ref.split(':');
        const start = parseCellRef(startStr ?? '');
        const end = parseCellRef(endStr ?? startStr ?? '');
        if (!start || !end) continue;
        if (start.row >= XLSX_MAX_ROWS || start.col >= XLSX_MAX_COLS) continue;
        const endRow = Math.min(end.row, XLSX_MAX_ROWS - 1);
        const endCol = Math.min(end.col, XLSX_MAX_COLS - 1);
        const rowSpan = endRow - start.row + 1;
        const colSpan = endCol - start.col + 1;
        if (rowSpan <= 1 && colSpan <= 1) continue;
        const topKey = `${start.row}:${start.col}`;
        const existing = cells.get(topKey);
        if (existing) {
          existing.rowSpan = rowSpan;
          existing.colSpan = colSpan;
        } else {
          cells.set(topKey, {
            row: start.row,
            col: start.col,
            text: '',
            type: 'empty',
            rowSpan,
            colSpan,
          });
        }
        if (endRow + 1 > maxKeptRow) maxKeptRow = endRow + 1;
        if (endCol + 1 > maxKeptCol) maxKeptCol = endCol + 1;
        for (let r = start.row; r <= endRow; r++) {
          for (let c = start.col; c <= endCol; c++) {
            if (r === start.row && c === start.col) continue;
            mergedSkip.add(`${r}:${c}`);
          }
        }
      }
    }

    const truncatedRows = totalRows > XLSX_MAX_ROWS;
    const truncatedCols = totalCols > XLSX_MAX_COLS;
    if (truncatedRows || truncatedCols) {
      warnings.push(
        `工作表「${sheetName}」超过预览上限，已显示前 ${XLSX_MAX_ROWS} 行 / ${XLSX_MAX_COLS} 列（实际 ${totalRows} 行 × ${totalCols} 列）`,
      );
    }

    sheets.push({
      name: sheetName,
      rowCount: Math.max(1, maxKeptRow),
      colCount: Math.max(1, maxKeptCol),
      totalRows,
      totalCols,
      truncatedRows,
      truncatedCols,
      colWidths,
      rowHeights,
      cells,
      mergedSkip,
    });
  }

  return { sheets, warnings };
}

export function sheetToCsv(sheet: XlsxSheet): string {
  const esc = (cell: XlsxCell | undefined) => {
    let v = cell?.text ?? '';
    if (/^[\t\r ]*[=+\-@]/.test(v)) {
      const isSafeNegativeNumber =
        cell?.type === 'number' &&
        cell.rawValue != null &&
        /^-?\d+(\.\d+)?([eE][+-]?\d+)?$/.test(String(cell.rawValue));
      if (!isSafeNegativeNumber) {
        v = `'${v}`;
      }
    }
    if (/[",\r\n]/.test(v)) return `"${v.replace(/"/g, '""')}"`;
    return v;
  };
  const lines: string[] = [];
  for (let r = 0; r < sheet.rowCount; r++) {
    const row: string[] = [];
    for (let c = 0; c < sheet.colCount; c++) {
      const cell = sheet.cells.get(`${r}:${c}`);
      row.push(esc(cell));
    }
    lines.push(row.join(','));
  }
  return '\uFEFF' + lines.join('\r\n');
}
