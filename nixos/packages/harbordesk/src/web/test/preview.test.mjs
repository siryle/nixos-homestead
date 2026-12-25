import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import ts from 'typescript';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, '..');

async function loadTsModule(relPath) {
  const full = path.join(root, relPath);
  const src = readFileSync(full, 'utf8');
  const transpiled = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.ESNext,
      target: ts.ScriptTarget.ES2022,
    },
    fileName: full,
  }).outputText;
  const encoded = Buffer.from(transpiled, 'utf8').toString('base64');
  return import(`data:text/javascript;base64,${encoded}`);
}

test('DXF preview bounds direct entities and repeated empty INSERT expansion', async () => {
  const { parseDxfText } = await loadTsModule('src/lib/dxf.ts');
  const direct = parseDxfText('0\nSECTION\n2\nENTITIES\n' + '0\nPOINT\n10\n1\n20\n1\n'.repeat(60_010) + '0\nENDSEC\n0\nEOF');
  assert.equal(direct.entities.length,60_000);
  assert.ok(direct.warnings.some(w=>w.includes('上限')));
  const repeated = parseDxfText('0\nSECTION\n2\nBLOCKS\n0\nBLOCK\n2\nempty\n'+'0\nINSERT\n2\nempty\n'.repeat(10)+'0\nENDBLK\n0\nENDSEC\n0\nSECTION\n2\nENTITIES\n0\nINSERT\n2\nempty\n0\nENDSEC\n0\nEOF');
  assert.equal(repeated.entities.length,0);
  assert.ok(repeated.warnings.some(w=>w.includes('上限')),'empty blocks must consume the expansion budget too');
});

test('DXF parser handles layers, lines, circles, bulge polylines, INSERT blocks and MTEXT', async () => {
  const { parseDxfText, cleanMText } = await loadTsModule('src/lib/dxf.ts');
  const sample = [
    '0', 'SECTION',
    '2', 'TABLES',
    '0', 'TABLE',
    '2', 'LAYER',
    '0', 'LAYER',
    '2', 'WALLS',
    '62', '1',
    '0', 'ENDTAB',
    '0', 'ENDSEC',
    '0', 'SECTION',
    '2', 'BLOCKS',
    '0', 'BLOCK',
    '2', 'BOLT',
    '10', '0',
    '20', '0',
    '0', 'CIRCLE',
    '8', '0',
    '10', '0',
    '20', '0',
    '40', '2',
    '0', 'ENDBLK',
    '0', 'ENDSEC',
    '0', 'SECTION',
    '2', 'ENTITIES',
    '0', 'LINE',
    '8', 'WALLS',
    '10', '0',
    '20', '0',
    '11', '100',
    '21', '0',
    '0', 'LWPOLYLINE',
    '8', 'WALLS',
    '70', '1',
    '10', '0',
    '20', '0',
    '42', '0.5',
    '10', '20',
    '20', '0',
    '0', 'MTEXT',
    '8', '0',
    '10', '10',
    '20', '10',
    '40', '5',
    '1', '{\\fSimSun;直径 %%c12\\P说明}',
    '0', 'INSERT',
    '2', 'BOLT',
    '8', 'WALLS',
    '10', '50',
    '20', '25',
    '41', '2',
    '42', '2',
    '0', 'ENDSEC',
    '0', 'EOF',
  ].join('\n');

  const doc = parseDxfText(sample);
  assert.ok(doc.entities.length >= 4);
  const circle = doc.entities.find((e) => e.type === 'circle');
  assert.ok(circle, 'expected expanded INSERT circle');
  assert.equal(circle.cx, 50);
  assert.equal(circle.cy, 25);
  assert.equal(circle.r, 4);
  assert.equal(circle.layer, 'WALLS');
  assert.equal(circle.color, '#ef4444');

  const poly = doc.entities.find((e) => e.type === 'polyline');
  assert.ok(poly && poly.points.length > 4, 'expected bulge arc expansion');

  const text = doc.entities.find((e) => e.type === 'text');
  assert.equal(text.text, '直径 ⌀12\n说明');
  assert.equal(cleanMText('%%d90 %%p0.1'), '°90 ±0.1');
});

test('DXF decoder falls back to GB18030 and rejects binary DXF headers', async () => {
  const { decodeDxfBytes } = await loadTsModule('src/lib/dxf.ts');
  // "中文" in GBK/GB18030: D6 D0 CE C4
  const gbkBytes = new Uint8Array([0xd6, 0xd0, 0xce, 0xc4]);
  const decoded = decodeDxfBytes(gbkBytes.buffer);
  assert.equal(decoded.encoding, 'gb18030');
  assert.equal(decoded.text, '中文');

  const binHeader = new TextEncoder().encode('AutoCAD Binary DXF\r\n\x1a\x00rest');
  assert.throws(() => decodeDxfBytes(binHeader.buffer), /二进制 DXF/);
});

test('fileMeta detects common text/config/code language labels without CodeMirror runtime', async () => {
  const src = readFileSync(path.join(root, 'src/lib/fileMeta.ts'), 'utf8');
  const fnMatch = src.slice(src.indexOf('export function detectCodeLanguageLabel'));
  const transpiled = ts.transpileModule(fnMatch, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
  }).outputText;
  const mod = await import(`data:text/javascript;base64,${Buffer.from(transpiled, 'utf8').toString('base64')}`);
  assert.equal(mod.detectCodeLanguageLabel('Config.ini'), 'INI');
  assert.equal(mod.detectCodeLanguageLabel('app.service'), 'INI');
  assert.equal(mod.detectCodeLanguageLabel('docker-compose.yaml'), 'YAML');
  assert.equal(mod.detectCodeLanguageLabel('Dockerfile'), 'Dockerfile');
  assert.equal(mod.detectCodeLanguageLabel('query.sql'), 'SQL');
  assert.equal(mod.detectCodeLanguageLabel('main.go'), 'Go');
  assert.equal(mod.detectCodeLanguageLabel('script.py'), 'Python');
  assert.equal(mod.detectCodeLanguageLabel('server.log'), 'Log');
  assert.equal(mod.detectCodeLanguageLabel('index.html'), 'HTML');
});
