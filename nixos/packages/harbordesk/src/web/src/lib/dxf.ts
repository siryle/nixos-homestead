/**
 * Self-contained pure-TypeScript ASCII DXF parser for HarborDesk QuickLook.
 * Zero external dependencies; handles UTF-8 with GB18030 fallback for legacy Chinese CAD files.
 */

export interface DxfPoint {
  x: number;
  y: number;
}

export interface DxfLineEntity {
  type: 'line';
  layer: string;
  color: string;
  x1: number;
  y1: number;
  x2: number;
  y2: number;
}

export interface DxfPolylineEntity {
  type: 'polyline';
  layer: string;
  color: string;
  points: DxfPoint[];
  closed: boolean;
}

export interface DxfCircleEntity {
  type: 'circle';
  layer: string;
  color: string;
  cx: number;
  cy: number;
  r: number;
}

export interface DxfArcEntity {
  type: 'arc';
  layer: string;
  color: string;
  cx: number;
  cy: number;
  r: number;
  startAngle: number; // radians
  endAngle: number; // radians
}

export interface DxfEllipseEntity {
  type: 'ellipse';
  layer: string;
  color: string;
  cx: number;
  cy: number;
  majorX: number;
  majorY: number;
  ratio: number;
  startParam: number;
  endParam: number;
}

export interface DxfTextEntity {
  type: 'text';
  layer: string;
  color: string;
  x: number;
  y: number;
  height: number;
  rotation: number; // radians
  text: string;
}

export interface DxfPointEntity {
  type: 'point';
  layer: string;
  color: string;
  x: number;
  y: number;
}

export interface DxfSolidEntity {
  type: 'solid';
  layer: string;
  color: string;
  points: DxfPoint[];
}

export type DxfEntity =
  | DxfLineEntity
  | DxfPolylineEntity
  | DxfCircleEntity
  | DxfArcEntity
  | DxfEllipseEntity
  | DxfTextEntity
  | DxfPointEntity
  | DxfSolidEntity;

export interface DxfLayerInfo {
  name: string;
  color: string;
  count: number;
}

export interface DxfBounds {
  minX: number;
  minY: number;
  maxX: number;
  maxY: number;
}

export interface DxfDocument {
  entities: DxfEntity[];
  layers: DxfLayerInfo[];
  bounds: DxfBounds;
  encoding: 'utf-8' | 'gb18030';
  warnings: string[];
}

interface Pair {
  code: number;
  value: string;
}

// AutoCAD Color Index (ACI) table for standard colors (0..15 + key ramps).
const ACI_COLORS: Record<number, string> = {
  1: '#ef4444', // red
  2: '#eab308', // yellow
  3: '#22c55e', // green
  4: '#06b6d4', // cyan
  5: '#3b82f6', // blue
  6: '#d946ef', // magenta
  7: '#e2e8f0', // white/black adaptive
  8: '#94a3b8', // gray
  9: '#cbd5e1', // light gray
  10: '#f87171',
  11: '#fca5a5',
  12: '#dc2626',
  30: '#f97316',
  40: '#f59e0b',
  50: '#facc15',
  60: '#a3e635',
  70: '#84cc16',
  80: '#4ade80',
  90: '#22c55e',
  100: '#10b981',
  110: '#14b8a6',
  120: '#06b6d4',
  130: '#0ea5e9',
  140: '#38bdf8',
  150: '#3b82f6',
  160: '#60a5fa',
  170: '#6366f1',
  180: '#818cf8',
  190: '#a855f7',
  200: '#c084fc',
  210: '#e879f9',
  220: '#ec4899',
  230: '#f43f5e',
  250: '#334155',
  251: '#475569',
  252: '#64748b',
  253: '#94a3b8',
  254: '#cbd5e1',
  255: '#f1f5f9',
};

export function aciToHex(aci: number | undefined): string {
  if (aci === undefined || aci === 256 || aci === 0) return ACI_COLORS[7];
  const abs = Math.abs(aci);
  if (ACI_COLORS[abs]) return ACI_COLORS[abs];
  // Approximate color ramp for indices 10..249
  const hue = Math.round(((abs - 10) / 240) * 360) % 360;
  const shade = abs % 10;
  const light = shade >= 6 ? 38 : shade >= 4 ? 50 : shade >= 2 ? 62 : 70;
  return hslToHex(hue, 72, light);
}

function hslToHex(h: number, s: number, l: number): string {
  s /= 100;
  l /= 100;
  const k = (n: number) => (n + h / 30) % 12;
  const a = s * Math.min(l, 1 - l);
  const f = (n: number) =>
    l - a * Math.max(-1, Math.min(k(n) - 3, Math.min(9 - k(n), 1)));
  const hex = (x: number) =>
    Math.round(255 * x)
      .toString(16)
      .padStart(2, '0');
  return `#${hex(f(0))}${hex(f(8))}${hex(f(4))}`;
}

export function decodeDxfBytes(buffer: ArrayBuffer): {
  text: string;
  encoding: 'utf-8' | 'gb18030';
} {
  if (buffer.byteLength > 32 * 1024 * 1024) throw new Error('图纸超过 32 MB，请下载后使用 CAD 打开');
  const bytes = new Uint8Array(buffer);
  // Check for binary DXF signature: "AutoCAD Binary DXF\r\n\x1a\x00"
  if (
    bytes.length >= 22 &&
    bytes[0] === 0x41 &&
    bytes[1] === 0x75 &&
    bytes[2] === 0x74 &&
    bytes[3] === 0x6f &&
    bytes[4] === 0x43 &&
    bytes[5] === 0x41 &&
    bytes[6] === 0x44 &&
    bytes[7] === 0x20 &&
    bytes[8] === 0x42 &&
    bytes[9] === 0x69
  ) {
    throw new Error('暂不支持二进制 DXF 格式，请在 CAD 中另存为 ASCII DXF 后预览');
  }
  try {
    const text = new TextDecoder('utf-8', { fatal: true }).decode(bytes);
    return { text, encoding: 'utf-8' };
  } catch {
    const text = new TextDecoder('gb18030').decode(bytes);
    return { text, encoding: 'gb18030' };
  }
}

export function cleanMText(raw: string): string {
  return raw
    .replace(/\\P/g, '\n')
    .replace(/\\~/g, ' ')
    .replace(/\\[fFhHcCwWqQtTaAoOlLkKpPxX][^;]*;/g, '')
    .replace(/\\S([^;^#]*)[\^#]([^;]*);/g, '$1/$2')
    .replace(/[{}]/g, '')
    .replace(/%%[cC]/g, '⌀')
    .replace(/%%[dD]/g, '°')
    .replace(/%%[pP]/g, '±')
    .replace(/%%[uUoO]/g, '')
    .replace(/\\\\/g, '\\')
    .trim();
}

function expandBulgeSegment(
  p1: DxfPoint,
  p2: DxfPoint,
  bulge: number,
): DxfPoint[] {
  if (!bulge || Math.abs(bulge) < 1e-4) return [p2];
  const dx = p2.x - p1.x;
  const dy = p2.y - p1.y;
  const chord = Math.hypot(dx, dy);
  if (chord < 1e-6) return [p2];
  const theta = 4 * Math.atan(bulge);
  const sinHalf = Math.sin(theta / 2);
  if (Math.abs(sinHalf) < 1e-6) return [p2];
  const radius = Math.abs(chord / (2 * sinHalf));
  const distToCenter = Math.cos(theta / 2) * (chord / (2 * sinHalf));
  const mx = (p1.x + p2.x) / 2;
  const my = (p1.y + p2.y) / 2;
  const nx = -dy / chord;
  const ny = dx / chord;
  const cx = mx + nx * distToCenter;
  const cy = my + ny * distToCenter;
  const a1 = Math.atan2(p1.y - cy, p1.x - cx);
  const steps = Math.max(4, Math.min(24, Math.ceil((Math.abs(theta) / Math.PI) * 12)));
  const out: DxfPoint[] = [];
  for (let i = 1; i <= steps; i++) {
    const ang = a1 + (theta * i) / steps;
    out.push({ x: cx + Math.cos(ang) * radius, y: cy + Math.sin(ang) * radius });
  }
  return out;
}

function sampleSpline(points: DxfPoint[], closed: boolean): DxfPoint[] {
  if (points.length < 3) return points;
  const out: DxfPoint[] = [];
  const src = closed ? [...points, points[0]] : points;
  // Simple smooth quadratic/cubic averaging along control polygon
  out.push(src[0]);
  for (let i = 1; i < src.length - 1; i++) {
    const p0 = src[i - 1];
    const p1 = src[i];
    const p2 = src[i + 1];
    const sx = (p0.x + p1.x) / 2;
    const sy = (p0.y + p1.y) / 2;
    const ex = (p1.x + p2.x) / 2;
    const ey = (p1.y + p2.y) / 2;
    const steps = 6;
    for (let s = 0; s <= steps; s++) {
      const t = s / steps;
      const omt = 1 - t;
      out.push({
        x: omt * omt * sx + 2 * omt * t * p1.x + t * t * ex,
        y: omt * omt * sy + 2 * omt * t * p1.y + t * t * ey,
      });
    }
  }
  out.push(src[src.length - 1]);
  return out;
}

interface RawInsert {
  block: string;
  layer: string;
  colorIndex?: number;
  x: number;
  y: number;
  sx: number;
  sy: number;
  rotation: number; // radians
}

interface RawBlock {
  baseX: number;
  baseY: number;
  entities: DxfEntity[];
  inserts: RawInsert[];
}

function parsePairs(text: string): Pair[] {
  const lines = text.split(/\r\n|\r|\n/);
  const pairs: Pair[] = [];
  for (let i = 0; i + 1 < lines.length; i += 2) {
    const code = Number.parseInt(lines[i].trim(), 10);
    if (Number.isNaN(code)) continue;
    pairs.push({ code, value: lines[i + 1].trim() });
  }
  return pairs;
}

export function parseDxfBuffer(buffer: ArrayBuffer): DxfDocument {
  const { text, encoding } = decodeDxfBytes(buffer);
  const doc = parseDxfText(text);
  doc.encoding = encoding;
  return doc;
}

export function parseDxfText(text: string): DxfDocument {
  if (text.length > 32 * 1024 * 1024) throw new Error('图纸超过预览大小限制，请下载后使用 CAD 打开');
  const pairs = parsePairs(text);
  const layerColors = new Map<string, string>();
  const blocks = new Map<string, RawBlock>();
  const rootEntities: DxfEntity[] = [];
  const rootInserts: RawInsert[] = [];
  const warnings: string[] = [];

  const colorOf = (layer: string, aci?: number): string => {
    if (aci !== undefined && aci !== 256 && aci !== 0) return aciToHex(aci);
    return layerColors.get(layer) ?? ACI_COLORS[7];
  };

  let i = 0;
  let section = '';

  const readEntityBlock = (
    endAtSection: boolean,
    targetEntities: DxfEntity[],
    targetInserts: RawInsert[],
  ) => {
    while (i < pairs.length) {
      const p = pairs[i];
      if (p.code === 0 && (p.value === 'ENDSEC' || (!endAtSection && p.value === 'ENDBLK'))) {
        return;
      }
      if (p.code !== 0) {
        i++;
        continue;
      }
      const type = p.value;
      i++;
      const attrs: Pair[] = [];
      while (i < pairs.length && pairs[i].code !== 0) {
        attrs.push(pairs[i]);
        i++;
      }

      const firstNum = (code: number, def = 0): number => {
        const hit = attrs.find((a) => a.code === code);
        if (!hit) return def;
        const v = Number.parseFloat(hit.value);
        return Number.isFinite(v) ? v : def;
      };
      const firstStr = (code: number, def = ''): string => {
        const hit = attrs.find((a) => a.code === code);
        return hit ? hit.value : def;
      };
      const optInt = (code: number): number | undefined => {
        const hit = attrs.find((a) => a.code === code);
        if (!hit) return undefined;
        const v = Number.parseInt(hit.value, 10);
        return Number.isFinite(v) ? v : undefined;
      };

      const layer = firstStr(8, '0');
      const aci = optInt(62);
      const color = colorOf(layer, aci);

      switch (type) {
        case 'LINE':
          targetEntities.push({
            type: 'line',
            layer,
            color,
            x1: firstNum(10),
            y1: firstNum(20),
            x2: firstNum(11),
            y2: firstNum(21),
          });
          break;
        case 'CIRCLE':
          targetEntities.push({
            type: 'circle',
            layer,
            color,
            cx: firstNum(10),
            cy: firstNum(20),
            r: Math.abs(firstNum(40)),
          });
          break;
        case 'ARC':
          targetEntities.push({
            type: 'arc',
            layer,
            color,
            cx: firstNum(10),
            cy: firstNum(20),
            r: Math.abs(firstNum(40)),
            startAngle: (firstNum(50) * Math.PI) / 180,
            endAngle: (firstNum(51) * Math.PI) / 180,
          });
          break;
        case 'ELLIPSE':
          targetEntities.push({
            type: 'ellipse',
            layer,
            color,
            cx: firstNum(10),
            cy: firstNum(20),
            majorX: firstNum(11, 1),
            majorY: firstNum(21, 0),
            ratio: Math.max(0.01, Math.abs(firstNum(40, 1))),
            startParam: firstNum(41, 0),
            endParam: firstNum(42, Math.PI * 2),
          });
          break;
        case 'POINT':
          targetEntities.push({
            type: 'point',
            layer,
            color,
            x: firstNum(10),
            y: firstNum(20),
          });
          break;
        case 'SOLID':
        case '3DFACE': {
          const pts: DxfPoint[] = [
            { x: firstNum(10), y: firstNum(20) },
            { x: firstNum(11), y: firstNum(21) },
            { x: firstNum(13), y: firstNum(23) },
            { x: firstNum(12), y: firstNum(22) },
          ];
          targetEntities.push({ type: 'solid', layer, color, points: pts });
          break;
        }
        case 'LWPOLYLINE': {
          const closed = (firstNum(70) & 1) !== 0;
          const verts: { x: number; y: number; bulge: number }[] = [];
          let cur: { x: number; y: number; bulge: number } | null = null;
          for (const a of attrs) {
            if (a.code === 10) {
              if (cur) verts.push(cur);
              cur = { x: Number.parseFloat(a.value) || 0, y: 0, bulge: 0 };
            } else if (a.code === 20 && cur) {
              cur.y = Number.parseFloat(a.value) || 0;
            } else if (a.code === 42 && cur) {
              cur.bulge = Number.parseFloat(a.value) || 0;
            }
          }
          if (cur) verts.push(cur);
          if (verts.length > 0) {
            const expanded: DxfPoint[] = [{ x: verts[0].x, y: verts[0].y }];
            const count = closed ? verts.length : verts.length - 1;
            for (let v = 0; v < count; v++) {
              const a = verts[v];
              const b = verts[(v + 1) % verts.length];
              expanded.push(...expandBulgeSegment(a, b, a.bulge));
            }
            targetEntities.push({
              type: 'polyline',
              layer,
              color,
              points: expanded,
              closed: false, // closed segment already expanded
            });
          }
          break;
        }
        case 'POLYLINE': {
          const closed = (firstNum(70) & 1) !== 0;
          const verts: { x: number; y: number; bulge: number }[] = [];
          while (i < pairs.length) {
            const next = pairs[i];
            if (next.code === 0 && next.value === 'SEQEND') {
              i++;
              while (i < pairs.length && pairs[i].code !== 0) i++;
              break;
            }
            if (next.code === 0 && next.value === 'VERTEX') {
              i++;
              let x = 0,
                y = 0,
                bulge = 0;
              while (i < pairs.length && pairs[i].code !== 0) {
                const va = pairs[i];
                if (va.code === 10) x = Number.parseFloat(va.value) || 0;
                if (va.code === 20) y = Number.parseFloat(va.value) || 0;
                if (va.code === 42) bulge = Number.parseFloat(va.value) || 0;
                i++;
              }
              verts.push({ x, y, bulge });
              continue;
            }
            break;
          }
          if (verts.length > 0) {
            const expanded: DxfPoint[] = [{ x: verts[0].x, y: verts[0].y }];
            const count = closed ? verts.length : verts.length - 1;
            for (let v = 0; v < count; v++) {
              expanded.push(
                ...expandBulgeSegment(
                  verts[v],
                  verts[(v + 1) % verts.length],
                  verts[v].bulge,
                ),
              );
            }
            targetEntities.push({
              type: 'polyline',
              layer,
              color,
              points: expanded,
              closed: false,
            });
          }
          break;
        }
        case 'SPLINE': {
          const closed = (firstNum(70) & 1) !== 0;
          const fitPts: DxfPoint[] = [];
          const ctrlPts: DxfPoint[] = [];
          let curFit: DxfPoint | null = null;
          let curCtrl: DxfPoint | null = null;
          for (const a of attrs) {
            if (a.code === 11) {
              if (curFit) fitPts.push(curFit);
              curFit = { x: Number.parseFloat(a.value) || 0, y: 0 };
            } else if (a.code === 21 && curFit) {
              curFit.y = Number.parseFloat(a.value) || 0;
            } else if (a.code === 10) {
              if (curCtrl) ctrlPts.push(curCtrl);
              curCtrl = { x: Number.parseFloat(a.value) || 0, y: 0 };
            } else if (a.code === 20 && curCtrl) {
              curCtrl.y = Number.parseFloat(a.value) || 0;
            }
          }
          if (curFit) fitPts.push(curFit);
          if (curCtrl) ctrlPts.push(curCtrl);
          const pts = fitPts.length >= 2 ? fitPts : ctrlPts;
          if (pts.length >= 2) {
            targetEntities.push({
              type: 'polyline',
              layer,
              color,
              points: sampleSpline(pts, closed),
              closed,
            });
          }
          break;
        }
        case 'TEXT': {
          const val = cleanMText(firstStr(1));
          if (val) {
            targetEntities.push({
              type: 'text',
              layer,
              color,
              x: firstNum(10),
              y: firstNum(20),
              height: Math.max(0.5, Math.abs(firstNum(40, 2.5))),
              rotation: (firstNum(50) * Math.PI) / 180,
              text: val,
            });
          }
          break;
        }
        case 'MTEXT': {
          const raw = attrs
            .filter((a) => a.code === 3 || a.code === 1)
            .map((a) => a.value)
            .join('');
          const val = cleanMText(raw);
          if (val) {
            targetEntities.push({
              type: 'text',
              layer,
              color,
              x: firstNum(10),
              y: firstNum(20),
              height: Math.max(0.5, Math.abs(firstNum(40, 2.5))),
              rotation: (firstNum(50) * Math.PI) / 180,
              text: val,
            });
          }
          break;
        }
        case 'INSERT': {
          const block = firstStr(2);
          if (block) {
            targetInserts.push({
              block,
              layer,
              colorIndex: aci,
              x: firstNum(10),
              y: firstNum(20),
              sx: firstNum(41, 1) || 1,
              sy: firstNum(42, 1) || 1,
              rotation: (firstNum(50) * Math.PI) / 180,
            });
          }
          break;
        }
      }
    }
  };

  while (i < pairs.length) {
    const p = pairs[i];
    if (p.code === 0 && p.value === 'SECTION') {
      i++;
      if (i < pairs.length && pairs[i].code === 2) {
        section = pairs[i].value.toUpperCase();
        i++;
      }
      if (section === 'TABLES') {
        let inLayerTable = false;
        while (i < pairs.length && !(pairs[i].code === 0 && pairs[i].value === 'ENDSEC')) {
          const cur = pairs[i];
          if (cur.code === 0 && cur.value === 'TABLE') {
            i++;
            if (i < pairs.length && pairs[i].code === 2) {
              inLayerTable = pairs[i].value.toUpperCase() === 'LAYER';
              i++;
            }
            continue;
          }
          if (cur.code === 0 && cur.value === 'ENDTAB') {
            inLayerTable = false;
            i++;
            continue;
          }
          if (inLayerTable && cur.code === 0 && cur.value === 'LAYER') {
            i++;
            let name = '';
            let colorIdx = 7;
            while (i < pairs.length && pairs[i].code !== 0) {
              if (pairs[i].code === 2) name = pairs[i].value;
              if (pairs[i].code === 62) {
                const c = Number.parseInt(pairs[i].value, 10);
                if (Number.isFinite(c)) colorIdx = c;
              }
              i++;
            }
            if (name) layerColors.set(name, aciToHex(colorIdx));
            continue;
          }
          i++;
        }
      } else if (section === 'BLOCKS') {
        while (i < pairs.length && !(pairs[i].code === 0 && pairs[i].value === 'ENDSEC')) {
          if (pairs[i].code === 0 && pairs[i].value === 'BLOCK') {
            i++;
            let blockName = '';
            let baseX = 0;
            let baseY = 0;
            while (i < pairs.length && pairs[i].code !== 0) {
              if (pairs[i].code === 2) blockName = pairs[i].value;
              if (pairs[i].code === 10) baseX = Number.parseFloat(pairs[i].value) || 0;
              if (pairs[i].code === 20) baseY = Number.parseFloat(pairs[i].value) || 0;
              i++;
            }
            const blk: RawBlock = { baseX, baseY, entities: [], inserts: [] };
            readEntityBlock(false, blk.entities, blk.inserts);
            if (i < pairs.length && pairs[i].code === 0 && pairs[i].value === 'ENDBLK') {
              i++;
              while (i < pairs.length && pairs[i].code !== 0) i++;
            }
            if (blockName) blocks.set(blockName, blk);
            continue;
          }
          i++;
        }
      } else if (section === 'ENTITIES') {
        readEntityBlock(true, rootEntities, rootInserts);
      } else {
        while (i < pairs.length && !(pairs[i].code === 0 && pairs[i].value === 'ENDSEC')) {
          i++;
        }
      }
      section = '';
      if (i < pairs.length && pairs[i].code === 0 && pairs[i].value === 'ENDSEC') {
        i++;
      }
      continue;
    }
    i++;
  }

  // Expand INSERT references safely (bounded depth & count).
  const MAX_ENTITIES = 60_000;
  const MAX_POINTS = 300_000;
  const allEntities: DxfEntity[] = [];
  let pointCount = 0;
  let insertVisits = 0;
  const warnLimit = () => {
    const message = '图纸复杂度超过预览上限，已部分截断显示';
    if (!warnings.includes(message)) warnings.push(message);
  };
  const reserveEntity = (entity: DxfEntity) => {
    const cost = entity.type === 'polyline' || entity.type === 'solid' ? entity.points.length : 1;
    if (allEntities.length >= MAX_ENTITIES || pointCount + cost > MAX_POINTS) {
      warnLimit();
      return false;
    }
    pointCount += cost;
    return true;
  };
  for (const entity of rootEntities) {
    if (!reserveEntity(entity)) break;
    allEntities.push(entity);
  }

  const transformPoint = (
    px: number,
    py: number,
    baseX: number,
    baseY: number,
    ins: RawInsert,
  ): DxfPoint => {
    const lx = (px - baseX) * ins.sx;
    const ly = (py - baseY) * ins.sy;
    const cos = Math.cos(ins.rotation);
    const sin = Math.sin(ins.rotation);
    return {
      x: ins.x + lx * cos - ly * sin,
      y: ins.y + lx * sin + ly * cos,
    };
  };

  const expandInsert = (ins: RawInsert, depth: number) => {
    if (depth > 5) return;
    if (++insertVisits > MAX_ENTITIES || allEntities.length >= MAX_ENTITIES) {
      warnLimit();
      return;
    }
    const blk = blocks.get(ins.block);
    if (!blk) return;
    const uniformScale = (Math.abs(ins.sx) + Math.abs(ins.sy)) / 2;
    for (const e of blk.entities) {
      if (!reserveEntity(e)) return;
      const layer = e.layer === '0' ? ins.layer : e.layer;
      const color =
        ins.colorIndex !== undefined && ins.colorIndex !== 256 && ins.colorIndex !== 0
          ? aciToHex(ins.colorIndex)
          : e.layer === '0' && e.color === ACI_COLORS[7]
            ? colorOf(layer, ins.colorIndex)
            : e.color;
      switch (e.type) {
        case 'line': {
          const p1 = transformPoint(e.x1, e.y1, blk.baseX, blk.baseY, ins);
          const p2 = transformPoint(e.x2, e.y2, blk.baseX, blk.baseY, ins);
          allEntities.push({ type: 'line', layer, color, x1: p1.x, y1: p1.y, x2: p2.x, y2: p2.y });
          break;
        }
        case 'polyline':
          allEntities.push({
            type: 'polyline',
            layer,
            color,
            closed: e.closed,
            points: e.points.map((pt) => transformPoint(pt.x, pt.y, blk.baseX, blk.baseY, ins)),
          });
          break;
        case 'solid':
          allEntities.push({
            type: 'solid',
            layer,
            color,
            points: e.points.map((pt) => transformPoint(pt.x, pt.y, blk.baseX, blk.baseY, ins)),
          });
          break;
        case 'circle': {
          const c = transformPoint(e.cx, e.cy, blk.baseX, blk.baseY, ins);
          allEntities.push({ type: 'circle', layer, color, cx: c.x, cy: c.y, r: e.r * uniformScale });
          break;
        }
        case 'arc': {
          const c = transformPoint(e.cx, e.cy, blk.baseX, blk.baseY, ins);
          allEntities.push({
            type: 'arc',
            layer,
            color,
            cx: c.x,
            cy: c.y,
            r: e.r * uniformScale,
            startAngle: e.startAngle + ins.rotation,
            endAngle: e.endAngle + ins.rotation,
          });
          break;
        }
        case 'ellipse': {
          const c = transformPoint(e.cx, e.cy, blk.baseX, blk.baseY, ins);
          const tip = transformPoint(e.cx + e.majorX, e.cy + e.majorY, blk.baseX, blk.baseY, ins);
          allEntities.push({
            type: 'ellipse',
            layer,
            color,
            cx: c.x,
            cy: c.y,
            majorX: tip.x - c.x,
            majorY: tip.y - c.y,
            ratio: e.ratio,
            startParam: e.startParam,
            endParam: e.endParam,
          });
          break;
        }
        case 'point': {
          const p = transformPoint(e.x, e.y, blk.baseX, blk.baseY, ins);
          allEntities.push({ type: 'point', layer, color, x: p.x, y: p.y });
          break;
        }
        case 'text': {
          const p = transformPoint(e.x, e.y, blk.baseX, blk.baseY, ins);
          allEntities.push({
            type: 'text',
            layer,
            color,
            x: p.x,
            y: p.y,
            height: Math.max(0.5, e.height * uniformScale),
            rotation: e.rotation + ins.rotation,
            text: e.text,
          });
          break;
        }
      }
    }
    for (const sub of blk.inserts) {
      if (insertVisits >= MAX_ENTITIES) { warnLimit(); break; }
      const origin = transformPoint(sub.x, sub.y, blk.baseX, blk.baseY, ins);
      expandInsert(
        {
          ...sub,
          layer: sub.layer === '0' ? ins.layer : sub.layer,
          x: origin.x,
          y: origin.y,
          sx: sub.sx * ins.sx,
          sy: sub.sy * ins.sy,
          rotation: sub.rotation + ins.rotation,
        },
        depth + 1,
      );
    }
  };

  for (const ins of rootInserts) {
    if (insertVisits >= MAX_ENTITIES) { warnLimit(); break; }
    expandInsert(ins, 0);
  }

  // Layer summary + bounding box.
  const layerMap = new Map<string, DxfLayerInfo>();
  let minX = Infinity,
    minY = Infinity,
    maxX = -Infinity,
    maxY = -Infinity;
  const grow = (x: number, y: number) => {
    if (!Number.isFinite(x) || !Number.isFinite(y)) return;
    if (x < minX) minX = x;
    if (y < minY) minY = y;
    if (x > maxX) maxX = x;
    if (y > maxY) maxY = y;
  };

  for (const e of allEntities) {
    const existing = layerMap.get(e.layer);
    if (existing) {
      existing.count++;
    } else {
      layerMap.set(e.layer, {
        name: e.layer,
        color: layerColors.get(e.layer) ?? e.color,
        count: 1,
      });
    }
    switch (e.type) {
      case 'line':
        grow(e.x1, e.y1);
        grow(e.x2, e.y2);
        break;
      case 'circle':
      case 'arc':
        grow(e.cx - e.r, e.cy - e.r);
        grow(e.cx + e.r, e.cy + e.r);
        break;
      case 'ellipse': {
        const len = Math.hypot(e.majorX, e.majorY);
        grow(e.cx - len, e.cy - len);
        grow(e.cx + len, e.cy + len);
        break;
      }
      case 'polyline':
      case 'solid':
        for (const p of e.points) grow(p.x, p.y);
        break;
      case 'point':
      case 'text':
        grow(e.x, e.y);
        break;
    }
  }

  if (!Number.isFinite(minX)) {
    minX = 0;
    minY = 0;
    maxX = 100;
    maxY = 100;
  }

  const layers = [...layerMap.values()].sort((a, b) => a.name.localeCompare(b.name));
  return {
    entities: allEntities,
    layers,
    bounds: { minX, minY, maxX, maxY },
    encoding: 'utf-8',
    warnings: [...new Set(warnings)],
  };
}
