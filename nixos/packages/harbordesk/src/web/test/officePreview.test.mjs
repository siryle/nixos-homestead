import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync, writeFileSync, unlinkSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { randomBytes } from 'node:crypto';
import esbuild from 'esbuild';
import { JSDOM } from 'jsdom';
import JSZip from 'jszip';

const here = resolve(fileURLToPath(new URL('.', import.meta.url)));
const webRoot = resolve(here, '..');

async function loadTsModule(relPath) {
  const result = await esbuild.build({
    entryPoints: [resolve(webRoot, relPath)],
    bundle: true,
    platform: 'node',
    format: 'esm',
    packages: 'external',
    write: false,
  });
  const tmpFile = resolve(here, `.tmp-office-${randomBytes(6).toString('hex')}.mjs`);
  writeFileSync(tmpFile, result.outputFiles[0].text, 'utf8');
  try {
    return await import(pathToFileURL(tmpFile).href);
  } finally {
    try {
      unlinkSync(tmpFile);
    } catch {
      // ignore cleanup error
    }
  }
}

function setupDom() {
  const dom = new JSDOM('<!doctype html><html><body></body></html>');
  globalThis.window = dom.window;
  globalThis.document = dom.window.document;
  globalThis.DOMParser = dom.window.DOMParser;
  return dom;
}

async function buildSampleXlsx() {
  const zip = new JSZip();
  zip.file(
    'xl/workbook.xml',
    `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"
          xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <workbookPr date1904="0"/>
  <sheets>
    <sheet name="汇总" sheetId="1" r:id="rId1"/>
    <sheet name="明细" sheetId="2" r:id="rId2"/>
  </sheets>
</workbook>`,
  );
  zip.file(
    'xl/_rels/workbook.xml.rels',
    `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Target="worksheets/sheet1.xml"/>
  <Relationship Id="rId2" Target="/xl/worksheets/sheet2.xml"/>
</Relationships>`,
  );
  zip.file(
    'xl/theme/theme1.xml',
    `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <a:themeElements>
    <a:clrScheme name="Office">
      <a:lt1><a:srgbClr val="FFFFFF"/></a:lt1>
      <a:dk1><a:srgbClr val="111111"/></a:dk1>
      <a:lt2><a:srgbClr val="EEECE1"/></a:lt2>
      <a:dk2><a:srgbClr val="1F497D"/></a:dk2>
      <a:accent1><a:srgbClr val="2563EB"/></a:accent1>
    </a:clrScheme>
  </a:themeElements>
</a:theme>`,
  );
  zip.file(
    'xl/styles.xml',
    `<?xml version="1.0" encoding="UTF-8"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <fonts count="2">
    <font><sz val="11"/><color theme="1"/></font>
    <font><b/><sz val="12"/><color rgb="FFFFFFFF"/></font>
  </fonts>
  <fills count="3">
    <fill><patternFill patternType="none"/></fill>
    <fill><patternFill patternType="gray125"/></fill>
    <fill><patternFill patternType="solid"><fgColor theme="4"/></patternFill></fill>
  </fills>
  <borders count="1"><border><left/><right/><top/><bottom/></border></borders>
  <cellXfs count="3">
    <xf numFmtId="0" fontId="0" fillId="0" borderId="0"/>
    <xf numFmtId="0" fontId="1" fillId="2" borderId="0"><alignment horizontal="center"/></xf>
    <xf numFmtId="14" fontId="0" fillId="0" borderId="0"/>
  </cellXfs>
</styleSheet>`,
  );
  zip.file(
    'xl/sharedStrings.xml',
    `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="2" uniqueCount="2">
  <si><t>标题,包含逗号</t></si>
  <si><r><t>富文本</t></r><r><t>合并</t></r></si>
</sst>`,
  );
  zip.file(
    'xl/worksheets/sheet1.xml',
    `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <cols><col min="1" max="2" width="18"/></cols>
  <sheetData>
    <row r="1" ht="24">
      <c r="A1" t="s" s="1"><v>0</v></c>
      <c r="C1" t="inlineStr"><is><t>内联</t></is></c>
    </row>
    <row r="2">
      <c r="A2" t="s"><v>1</v></c>
      <c r="B2" s="2"><v>46023</v></c>
      <c r="C2"><f>1+2</f><v>3</v></c>
    </row>
  </sheetData>
  <mergeCells count="1"><mergeCell ref="A1:B1"/></mergeCells>
</worksheet>`,
  );
  zip.file(
    'xl/worksheets/sheet2.xml',
    `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="b"><v>1</v></c></row>
  </sheetData>
</worksheet>`,
  );
  return zip.generateAsync({ type: 'arraybuffer' });
}

test('officeFetch appends proxy=1 and sanitizes unsafe HTML/DOM', async () => {
  const dom = setupDom();
  const mod = await loadTsModule('src/lib/officeFetch.ts');

  assert.equal(
    mod.buildProxyRawUrl('/api/files/raw?mountId=1&path=a.docx'),
    '/api/files/raw?mountId=1&path=a.docx&proxy=1',
  );
  assert.equal(
    mod.buildProxyRawUrl('/api/files/raw?mountId=1&proxy=0#frag'),
    '/api/files/raw?mountId=1&proxy=1#frag',
  );

  assert.equal(mod.isSafeDataImageUrl('data:image/png;base64,iVBORw0KGgo='), true);
  assert.equal(mod.isSafeDataImageUrl('https://evil.example/pixel.png'), false);
  assert.equal(mod.isSafeHref('https://example.com'), true);
  assert.equal(mod.isSafeHref('javascript:alert(1)'), false);

  const dirty = '<p onclick="alert(1)">Hello<script>evil()</script><img src="https://track.example/a.png" onerror="x()"><a href="javascript:alert(2)">bad</a></p>';
  const clean = mod.sanitizeOfficeHtml(dirty);
  assert.doesNotMatch(clean, /<script/i);
  assert.doesNotMatch(clean, /onclick/i);
  assert.doesNotMatch(clean, /onerror/i);
  assert.doesNotMatch(clean, /javascript:/i);
  assert.doesNotMatch(clean, /track\.example/i);

  const container = dom.window.document.createElement('div');
  container.innerHTML =
    '<section><script>bad()</script><a href="https://example.com" onclick="x()">ok</a><a href="javascript:bad()">no</a><img src="https://evil.example/t.png"><img src="data:image/png;base64,AAA"></section>';
  const styleWrap = dom.window.document.createElement('div');
  styleWrap.innerHTML = '<style>@import url("https://evil.example/s.css"); .a { background: url(https://evil.example/bg.png); }</style>';
  mod.sanitizeRenderedDocxContainer(container, styleWrap);

  assert.equal(container.querySelector('script'), null);
  const links = container.querySelectorAll('a');
  assert.equal(links[0].getAttribute('onclick'), null);
  assert.equal(links[0].getAttribute('rel'), 'noopener noreferrer');
  assert.equal(links[1].getAttribute('href'), null);
  const imgs = container.querySelectorAll('img');
  assert.equal(imgs[0].getAttribute('src'), null);
  assert.equal(imgs[1].getAttribute('src'), 'data:image/png;base64,AAA');
  assert.doesNotMatch(styleWrap.querySelector('style').textContent, /evil\.example/i);
});

test('parseXlsxBuffer parses sheets, shared/rich strings, merges, styles, dates, formulas, and CSV', async () => {
  setupDom();
  const { parseXlsxBuffer, colIndexToLetter, sheetToCsv } = await loadTsModule('src/lib/xlsx.ts');
  const buf = await buildSampleXlsx();
  const wb = await parseXlsxBuffer(buf);

  assert.equal(colIndexToLetter(0), 'A');
  assert.equal(colIndexToLetter(26), 'AA');
  assert.equal(wb.sheets.length, 2);

  const s1 = wb.sheets[0];
  assert.equal(s1.name, '汇总');
  const a1 = s1.cells.get('0:0');
  assert.equal(a1.text, '标题,包含逗号');
  assert.equal(a1.colSpan, 2);
  assert.equal(a1.style.bold, true);
  assert.equal(a1.style.bgColor.toUpperCase(), '#2563EB');
  assert.equal(s1.mergedSkip.has('0:1'), true);
  assert.equal(s1.cells.get('0:2').text, '内联');
  assert.equal(s1.cells.get('1:0').text, '富文本合并');
  assert.equal(s1.cells.get('1:1').type, 'date');
  assert.equal(s1.cells.get('1:1').text, '2026-01-01');
  assert.equal(s1.cells.get('1:2').formula, '1+2');
  assert.equal(s1.cells.get('1:2').text, '3');

  const csv = sheetToCsv(s1);
  assert.match(csv, /^\ufeff"标题,包含逗号"/);
  assert.equal(wb.sheets[1].cells.get('0:0').text, 'TRUE');
});

test('fileMeta labels and QuickLookModal wiring cover docx, xlsx, pptx only (no legacy binary)', async () => {
  const { fileTypeLabel } = await loadTsModule('src/lib/fileMeta.ts');
  assert.equal(fileTypeLabel({ kind: 'docx', name: 'a.docx' }), 'Word 文档');
  assert.equal(fileTypeLabel({ kind: 'xlsx', name: 'b.xlsx' }), 'Excel 表格');
  assert.equal(fileTypeLabel({ kind: 'pptx', name: 'c.pptx' }), 'PowerPoint 演示文稿');

  const quickLook = readFileSync(resolve(webRoot, 'src/components/QuickLookModal.tsx'), 'utf8');
  assert.match(quickLook, /DocxPreview/);
  assert.match(quickLook, /XlsxPreview/);
  assert.match(quickLook, /PptxPreview/);
  assert.match(quickLook, /\[data-pptx-viewer\]/);

  const adapter = readFileSync(resolve(webRoot, 'src/liveAdapter.ts'), 'utf8');
  assert.match(adapter, /\.docx.*kind: 'docx'/);
  assert.match(adapter, /\.xlsx.*kind: 'xlsx'/);
  assert.match(adapter, /\.pptx.*kind: 'pptx'/);
  assert.doesNotMatch(adapter, /\.doc\b|\.xls\b|\.ppt\b/);
});
