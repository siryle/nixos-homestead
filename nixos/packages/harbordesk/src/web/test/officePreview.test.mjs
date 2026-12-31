import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync, writeFileSync, unlinkSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { randomBytes } from 'node:crypto';
import { createRequire } from 'node:module';
import esbuild from 'esbuild';
import { JSDOM } from 'jsdom';
import JSZip from 'jszip';

const here = resolve(fileURLToPath(new URL('.', import.meta.url)));
const webRoot = resolve(here, '..');
const webRequire = createRequire(resolve(webRoot, 'package.json'));

async function loadTsModule(relPath) {
  const result = await esbuild.build({
    entryPoints: [resolve(webRoot, relPath)],
    bundle: true,
    platform: 'node',
    format: 'esm',
    write: false,
    plugins: [
      {
        name: 'resolve-node-modules-as-file-url',
        setup(build) {
          build.onResolve({ filter: /^[^./]/ }, (args) => {
            if (args.kind === 'entry-point' || /^[A-Za-z]:[\\/]/.test(args.path)) {
              return null;
            }
            if (args.path.startsWith('node:') || args.path.startsWith('file:')) {
              return { path: args.path, external: true };
            }
            const resolved = webRequire.resolve(args.path);
            return { path: pathToFileURL(resolved).href, external: true };
          });
        },
      },
    ],
  });
  const tmpFile = resolve(tmpdir(), `hd-office-test-${randomBytes(6).toString('hex')}.mjs`);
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
  assert.equal(mod.isSafeDataImageUrl('data:image/svg+xml;base64,PHN2Zz4='), false);
  assert.equal(mod.isSafeDataImageUrl('data:image/png;base64,iVBOR!@#$'), false);
  assert.equal(mod.isSafeDataImageUrl('data:image/png;base64,'), false);
  assert.equal(mod.isSafeDataImageUrl('https://evil.example/pixel.png'), false);

  assert.equal(mod.isSafeHref('https://example.com'), true);
  assert.equal(mod.isSafeHref('http://example.com/a'), true);
  assert.equal(mod.isSafeHref('mailto:test@example.com'), true);
  assert.equal(mod.isSafeHref('#section-1'), true);
  assert.equal(mod.isSafeHref('javascript:alert(1)'), false);
  assert.equal(mod.isSafeHref('vbscript:msgbox(1)'), false);
  assert.equal(mod.isSafeHref('//evil.example/phish'), false);
  assert.equal(mod.isSafeHref('/relative/path'), false);
  assert.equal(mod.isSafeHref('relative/path.html'), false);

  const dirty =
    '<p onclick="alert(1)" style="position:fixed;z-index:999;background:url(https://evil.example/x.png);color:#2563EB;font-size:14px">Hello<script>evil()</script><img src="https://track.example/a.png" onerror="x()"><img src="data:image/svg+xml;base64,PHN2Zz4="><a href="javascript:alert(2)">bad</a><a href="//evil.example">proto-rel</a></p>';
  const clean = mod.sanitizeOfficeHtml(dirty);
  assert.doesNotMatch(clean, /<script/i);
  assert.doesNotMatch(clean, /onclick/i);
  assert.doesNotMatch(clean, /onerror/i);
  assert.doesNotMatch(clean, /javascript:/i);
  assert.doesNotMatch(clean, /track\.example/i);
  assert.doesNotMatch(clean, /evil\.example/i);
  assert.doesNotMatch(clean, /svg\+xml/i);
  assert.doesNotMatch(clean, /position\s*:/i);
  assert.doesNotMatch(clean, /z-index\s*:/i);
  assert.doesNotMatch(clean, /url\s*\(/i);
  assert.match(clean, /color:\s*#2563EB/i);

  const allBadStyle = mod.sanitizeOfficeHtml(
    '<div style="position:absolute;background:url(javascript:alert(1));font-family:expression(alert(1))">x</div>',
  );
  assert.doesNotMatch(allBadStyle, /style=/i);

  const container = dom.window.document.createElement('div');
  container.innerHTML =
    '<section><script>bad()</script><a href="https://example.com" onclick="x()">ok</a><a href="javascript:bad()">no</a><a href="//evil.example/r">rel</a><img src="https://evil.example/t.png" srcset="https://evil.example/2x.png" background="https://evil.example/b.png"><img src="data:image/png;base64,AAA"><svg><image xlink:href="https://evil.example/svg.png"/><image xlink:href="data:image/svg+xml;base64,PHN2Zz4="/><image xlink:href="data:image/png;base64,BBB"/></svg><object data="https://evil.example/o.swf"></object><div style="background:url(https://evil.example/in.png);color:#111;content:\'\\61\' ; background-image:vbscript:foo;mask:url(data:image/svg+xml;base64,PHN2Zz4=)">styled</div></section>';
  const styleWrap = dom.window.document.createElement('div');
  styleWrap.innerHTML =
    '<style>@import url("https://evil.example/s.css"); @font-face { font-family: BadFont; src: url("https://evil.example/f.woff2"); } .a { background: url(https://evil.example/bg.png); color: #000; mask: url(data:image/svg+xml;base64,PHN2Zz4=); content: "\\75rl(x)"; }</style>';
  mod.sanitizeRenderedDocxContainer(container, styleWrap);

  assert.equal(container.querySelector('script'), null);
  assert.equal(container.querySelector('object'), null);
  const links = container.querySelectorAll('a');
  assert.equal(links[0].getAttribute('onclick'), null);
  assert.equal(links[0].getAttribute('rel'), 'noopener noreferrer');
  assert.equal(links[1].getAttribute('href'), null);
  assert.equal(links[2].getAttribute('href'), null);
  const imgs = container.querySelectorAll('img');
  assert.equal(imgs[0].getAttribute('src'), null);
  assert.equal(imgs[0].getAttribute('srcset'), null);
  assert.equal(imgs[0].getAttribute('background'), null);
  assert.equal(imgs[1].getAttribute('src'), 'data:image/png;base64,AAA');
  const svgImages = container.querySelectorAll('image');
  assert.equal(svgImages[0].getAttribute('xlink:href'), null);
  assert.equal(svgImages[1].getAttribute('xlink:href'), null);
  assert.equal(svgImages[2].getAttribute('xlink:href'), 'data:image/png;base64,BBB');
  const inlineStyled = container.querySelector('div');
  assert.doesNotMatch(inlineStyled.getAttribute('style') ?? '', /evil\.example|vbscript|svg\+xml|\\/i);
  assert.match(inlineStyled.getAttribute('style') ?? '', /color:#111/i);
  const cssText = styleWrap.querySelector('style').textContent;
  assert.doesNotMatch(cssText, /evil\.example|@import|BadFont|svg\+xml|\\/i);
  assert.match(cssText, /color:\s*#000/i);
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

test('parseXlsxBuffer handles style val=0, unit formats, 1900 dates, CSV formula injection, external rels, bad XML/ZIP, abort, and zip-bomb guard', async () => {
  setupDom();
  const { parseXlsxBuffer, sheetToCsv } = await loadTsModule('src/lib/xlsx.ts');

  const zip = new JSZip();
  zip.file(
    'xl/workbook.xml',
    `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"
          xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <workbookPr date1904="0"/>
  <sheets>
    <sheet name="Edge" sheetId="1" r:id="rId1"/>
    <sheet name="ExtSheet" sheetId="2" r:id="rIdExt"/>
  </sheets>
</workbook>`,
  );
  zip.file(
    'xl/_rels/workbook.xml.rels',
    `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Target="worksheets/sheet1.xml"/>
  <Relationship Id="rIdExt" Target="https://evil.example/sheet.xml" TargetMode="External"/>
</Relationships>`,
  );
  zip.file(
    'xl/styles.xml',
    `<?xml version="1.0" encoding="UTF-8"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <numFmts count="3">
    <numFmt numFmtId="164" formatCode="0.00 USD"/>
    <numFmt numFmtId="165" formatCode="0.00 m"/>
    <numFmt numFmtId="166" formatCode="0.00 hPa"/>
  </numFmts>
  <fonts count="2">
    <font><sz val="11"/></font>
    <font><b val="0"/><i val="0"/><u val="none"/><strike val="0"/><sz val="11"/></font>
  </fonts>
  <fills count="1"><fill><patternFill patternType="none"/></fill></fills>
  <borders count="1"><border><left/><right/><top/><bottom/></border></borders>
  <cellXfs count="6">
    <xf numFmtId="0" fontId="0" fillId="0" borderId="0"/>
    <xf numFmtId="0" fontId="1" fillId="0" borderId="0"/>
    <xf numFmtId="164" fontId="0" fillId="0" borderId="0"/>
    <xf numFmtId="165" fontId="0" fillId="0" borderId="0"/>
    <xf numFmtId="166" fontId="0" fillId="0" borderId="0"/>
    <xf numFmtId="14" fontId="0" fillId="0" borderId="0"/>
  </cellXfs>
</styleSheet>`,
  );
  zip.file(
    'xl/worksheets/sheet1.xml',
    `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1">
      <c r="A1" t="inlineStr" s="1"><is><t>NotBold</t></is></c>
      <c r="B1" s="2"><v>12.5</v></c>
      <c r="C1" s="3"><v>3.2</v></c>
      <c r="D1" s="4"><v>1013.25</v></c>
    </row>
    <row r="2">
      <c r="A2" s="5"><v>1</v></c>
      <c r="B2" s="5"><v>59</v></c>
      <c r="C2" s="5"><v>60</v></c>
      <c r="D2" s="5"><v>61</v></c>
    </row>
    <row r="3">
      <c r="A3" t="inlineStr"><is><t>=SUM(A1:A2)</t></is></c>
      <c r="B3" t="inlineStr"><is><t>+cmd</t></is></c>
      <c r="C3" t="inlineStr"><is><t>-string</t></is></c>
      <c r="D3"><v>-42.5</v></c>
      <c r="E3" t="inlineStr"><is><t>@calc</t></is></c>
      <c r="F3" t="inlineStr"><is><t>	=tab</t></is></c>
    </row>
  </sheetData>
</worksheet>`,
  );
  // Also include sheet2.xml on disk to verify TargetMode="External" skips it.
  zip.file(
    'xl/worksheets/sheet2.xml',
    `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData/></worksheet>`,
  );

  const buf = await zip.generateAsync({ type: 'arraybuffer' });
  const wb = await parseXlsxBuffer(buf);
  assert.equal(wb.sheets.length, 1);

  const s = wb.sheets[0];
  const a1 = s.cells.get('0:0');
  assert.equal(a1.style.bold, false);
  assert.equal(a1.style.italic, false);
  assert.equal(a1.style.underline, false);
  assert.equal(a1.style.strike, false);

  assert.equal(s.cells.get('0:1').type, 'number');
  assert.equal(s.cells.get('0:2').type, 'number');
  assert.equal(s.cells.get('0:3').type, 'number');

  assert.equal(s.cells.get('1:0').text, '1900-01-01');
  assert.equal(s.cells.get('1:1').text, '1900-02-28');
  assert.equal(s.cells.get('1:2').text, '1900-02-29');
  assert.equal(s.cells.get('1:3').text, '1900-03-01');

  const csvLines = sheetToCsv(s).replace(/^\ufeff/, '').split('\r\n');
  assert.equal(csvLines[2], "'=SUM(A1:A2),'+cmd,'-string,-42.5,'@calc,'\t=tab");

  // Corrupted / non-ZIP throws clear Chinese message.
  await assert.rejects(
    () => parseXlsxBuffer(new TextEncoder().encode('not-a-zip').buffer),
    /已损坏|不是有效的/,
  );

  // Malformed XML throws clear Chinese message.
  const badXmlZip = new JSZip();
  badXmlZip.file('xl/workbook.xml', '<workbook><unclosed>');
  const badXmlBuf = await badXmlZip.generateAsync({ type: 'arraybuffer' });
  await assert.rejects(
    () => parseXlsxBuffer(badXmlBuf),
    /XML 格式损坏/,
  );

  // AbortSignal cancels cleanly.
  const ac = new AbortController();
  ac.abort();
  await assert.rejects(
    () => parseXlsxBuffer(buf, ac.signal),
    (err) => err && err.name === 'AbortError',
  );

  // Zip-bomb streaming byte limit rejects oversized sharedStrings.xml.
  const bombZip = new JSZip();
  bombZip.file(
    'xl/workbook.xml',
    `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheets><sheet name="S1" sheetId="1"/></sheets></workbook>`,
  );
  // 25 MB of zeros compresses tiny in deflate, exceeding the 24 MB single-XML limit.
  const hugeContent = 'a'.repeat(25 * 1024 * 1024);
  bombZip.file('xl/sharedStrings.xml', hugeContent, { compression: 'DEFLATE' });
  const bombBuf = await bombZip.generateAsync({ type: 'arraybuffer', compression: 'DEFLATE' });
  await assert.rejects(
    () => parseXlsxBuffer(bombBuf),
    /超过安全上限/,
  );
});

test('fileMeta labels, QuickLookModal, and PublicShareView wiring cover docx, xlsx, pptx, dxf', async () => {
  const { fileTypeLabel } = await loadTsModule('src/lib/fileMeta.ts');
  assert.equal(fileTypeLabel({ kind: 'docx', name: 'a.docx' }), 'Word 文档');
  assert.equal(fileTypeLabel({ kind: 'xlsx', name: 'b.xlsx' }), 'Excel 表格');
  assert.equal(fileTypeLabel({ kind: 'pptx', name: 'c.pptx' }), 'PowerPoint 演示文稿');

  const quickLook = readFileSync(resolve(webRoot, 'src/components/QuickLookModal.tsx'), 'utf8');
  assert.match(quickLook, /DocxPreview/);
  assert.match(quickLook, /XlsxPreview/);
  assert.match(quickLook, /PptxPreview/);
  assert.match(quickLook, /\[data-pptx-viewer\]/);
  assert.match(quickLook, /item\.kind === 'pptx'/);

  const pptxView = readFileSync(resolve(webRoot, 'src/components/PptxPreview.tsx'), 'utf8');
  assert.match(pptxView, /emf-converter/);
  assert.match(pptxView, /isDegenerate/);
  assert.match(pptxView, /whitespace-nowrap/);
  assert.match(pptxView, /overflow-visible/);
  assert.match(pptxView, /vectorEffect="non-scaling-stroke"/);
  assert.match(pptxView, /hd-pptx-text p \{ margin: 0; \}/);
  assert.match(pptxView, /const PT_TO_PX = 96 \/ 72;/);
  assert.match(pptxView, /width: pt\(width\)/);
  assert.match(pptxView, /strokeWidth=\{strokeW \* PT_TO_PX\}/);

  const publicShare = readFileSync(resolve(webRoot, 'src/components/PublicShareView.tsx'), 'utf8');
  assert.match(publicShare, /DocxPreview/);
  assert.match(publicShare, /XlsxPreview/);
  assert.match(publicShare, /PptxPreview/);
  assert.match(publicShare, /DxfPreview/);

  const adapter = readFileSync(resolve(webRoot, 'src/liveAdapter.ts'), 'utf8');
  assert.match(adapter, /\.docx.*kind: 'docx'/);
  assert.match(adapter, /\.xlsx.*kind: 'xlsx'/);
  assert.match(adapter, /\.pptx.*kind: 'pptx'/);
  assert.doesNotMatch(adapter, /\.doc\b|\.xls\b|\.ppt\b/);

  const filesView = readFileSync(resolve(webRoot, 'src/components/FilesView.tsx'), 'utf8');
  const openItemMatch = filesView.match(/function openItem\(f: DemoFile\) \{[\s\S]*?\n  \}/);
  assert.ok(openItemMatch, 'FilesView should define openItem');
  assert.match(openItemMatch[0], /setQuickLookId\(f\.id\)/);
  assert.doesNotMatch(openItemMatch[0], /onToast\(`QuickLook 预览：/);
});

test('shared task contract reports remaining time and suppresses speed when paused', async () => {
  const task = JSON.parse(
    readFileSync(resolve(webRoot, '../internal/server/testdata/task.json'), 'utf8'),
  );
  const { formatTaskSpeed, formatTaskBytes, isTransferTask } =
    await loadTsModule('src/lib/taskUtils.ts');
  assert.match(formatTaskSpeed(task), /约剩 6 秒/);
  assert.equal(formatTaskSpeed({ ...task, paused: true }), '已暂停');
  const zip = { ...task, type: 'download', totalBytes: 0 };
  assert.ok(isTransferTask(zip));
  assert.ok(formatTaskBytes(zip));
  assert.doesNotMatch(formatTaskSpeed(zip), /约剩/);
});

test('PowerPoint charts render signed geometry, series and pie proportions', async () => {
  const { renderToStaticMarkup } = await import('react-dom/server');
  const { SlideChart } = await loadTsModule('src/components/SlideChart.tsx');
  const chart = {
    left: 12,
    top: 36,
    width: 480,
    height: 300,
    colors: ['336699'],
    data: [
      {
        key: '月度',
        values: [
          { x: '一月', y: -2 },
          { x: '二月', y: 6 },
        ],
      },
    ],
  };
  const render = (chartType) =>
    new JSDOM(renderToStaticMarkup(SlideChart({ chart: { ...chart, chartType } }))).window.document;
  const bar = render('barChart');
  const bars = bar.querySelectorAll('svg > g > rect[fill="#336699"]');
  assert.equal(bars.length, 2);
  assert.equal(Number(bars[0].getAttribute('height')) * 3, Number(bars[1].getAttribute('height')));
  assert.equal(
    Number(bars[0].getAttribute('y')),
    Number(bars[1].getAttribute('y')) + Number(bars[1].getAttribute('height')),
  );
  assert.match(bar.body.textContent, /二月/);
  assert.equal(render('lineChart').querySelectorAll('circle').length, 2);
  assert.equal(
    render('pieChart').querySelector('circle').getAttribute('stroke-dasharray'),
    '25 75',
  );
});

test('Office expansion limits and real PPTX text position survive parsing', async () => {
  const { inspectOfficePackage } = await loadTsModule('src/lib/officePackage.ts');
  const { parse } = await import('pptxtojson/dist/index.js');
  const zip = new JSZip();
  const ns =
    'xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"';
  const rels = (...items) =>
    '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">' +
    items
      .map(
        ([kind, target], i) =>
          '<Relationship Id="rId' +
          (i + 1) +
          '" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/' +
          kind +
          '" Target="' +
          target +
          '"/>',
      )
      .join('') +
    '</Relationships>';
  zip.file('_rels/.rels', rels(['officeDocument', 'ppt/presentation.xml']));
  zip.file(
    '[Content_Types].xml',
    '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/><Override PartName="/ppt/slides/slide1.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slide+xml"/></Types>',
  );
  zip.file(
    'ppt/presentation.xml',
    '<p:presentation ' +
      ns +
      '><p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst><p:sldSz cx="12192000" cy="6858000"/></p:presentation>',
  );
  zip.file(
    'ppt/_rels/presentation.xml.rels',
    rels(['slide', 'slides/slide1.xml'], ['theme', 'theme/theme1.xml']),
  );
  zip.file(
    'ppt/theme/theme1.xml',
    '<a:theme ' +
      ns +
      '><a:themeElements><a:clrScheme name="Test"><a:accent1><a:srgbClr val="336699"/></a:accent1></a:clrScheme></a:themeElements></a:theme>',
  );
  zip.file(
    'ppt/slides/slide1.xml',
    '<p:sld ' +
      ns +
      '><p:cSld><p:spTree><p:sp><p:nvSpPr><p:cNvPr id="2" name="Title"/><p:cNvSpPr txBox="1"/><p:nvPr/></p:nvSpPr><p:spPr><a:xfrm><a:off x="914400" y="457200"/><a:ext cx="3657600" cy="914400"/></a:xfrm></p:spPr><p:txBody><a:bodyPr/><a:p><a:r><a:rPr sz="2400"/><a:t>中文标题</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>',
  );
  zip.file(
    'ppt/slides/_rels/slide1.xml.rels',
    rels(['slideLayout', '../slideLayouts/slideLayout1.xml']),
  );
  zip.file(
    'ppt/slideLayouts/slideLayout1.xml',
    '<p:sldLayout ' + ns + '><p:cSld><p:spTree/></p:cSld></p:sldLayout>',
  );
  zip.file(
    'ppt/slideLayouts/_rels/slideLayout1.xml.rels',
    rels(['slideMaster', '../slideMasters/slideMaster1.xml']),
  );
  zip.file(
    'ppt/slideMasters/slideMaster1.xml',
    '<p:sldMaster ' + ns + '><p:cSld><p:spTree/></p:cSld></p:sldMaster>',
  );
  zip.file('ppt/slideMasters/_rels/slideMaster1.xml.rels', rels(['theme', '../theme/theme1.xml']));
  const buf = await zip.generateAsync({ type: 'arraybuffer' });
  await inspectOfficePackage(buf);
  const deck = await parse(buf);
  assert.equal(deck.slides.length, 1);
  const title = deck.slides[0].elements[0];
  assert.deepEqual(
    [title.left, title.top, title.width, title.height].map(Math.round),
    [72, 36, 288, 72],
  );
  assert.match(title.content, /中文标题/);
  zip.file('word/document.xml', 'a'.repeat(16 * 1024 * 1024 + 1));
  await assert.rejects(
    inspectOfficePackage(await zip.generateAsync({ type: 'arraybuffer', compression: 'DEFLATE' })),
    /解压体积/,
  );
});

test('DOCX sanitizer blocks nested @import, image-set, svg use href, and fixed overlay; DocxPreview uses sandboxed iframe', async () => {
  const { sanitizeRenderedDocxContainer } = await loadTsModule('src/lib/officeFetch.ts');
  const root = document.createElement('div');
  const styleEl = document.createElement('div');
  styleEl.innerHTML = `<style>@@import;import "https://evil.example/a.css"; .x { background-image: image-set("https://evil.example/p.png" 1x); }</style>`;
  root.innerHTML = `<div style="position: fixed; inset: 0; z-index: 99999; color: red"><svg><use href="https://evil.example/x.svg#a"></use></svg></div>`;
  sanitizeRenderedDocxContainer(root, styleEl);
  assert.doesNotMatch(styleEl.textContent || '', /@import/i);
  assert.doesNotMatch(styleEl.textContent || '', /evil\.example/i);
  assert.doesNotMatch(root.firstElementChild?.getAttribute('style') || '', /position|z-index/i);
  assert.equal(root.querySelector('use')?.getAttribute('href'), null);

  const docxSrc = readFileSync(resolve(webRoot, 'src/components/DocxPreview.tsx'), 'utf8');
  assert.match(docxSrc, /sandbox="allow-popups allow-popups-to-escape-sandbox"/);
  assert.match(docxSrc, /srcDoc=\{srcDoc\}/);
});

test('renderMarkdownSafe blocks input tags, remote image beacons, and protocol-relative blank links', async () => {
  const { renderMarkdownSafe } = await loadTsModule('src/lib/markdown.ts');
  const html = renderMarkdownSafe(
    '![track](https://evil.example/beacon.png)\n\n<input type="password" />\n\n<a href="//evil.example" target="_blank">go</a>',
  );
  assert.doesNotMatch(html, /evil\.example\/beacon\.png/i);
  assert.doesNotMatch(html, /<input\b/i);
  assert.match(html, /rel="noopener noreferrer"/);
});

test('SlideChart tolerates missing values and empty area series without crashing', async () => {
  const { SlideChart } = await loadTsModule('src/components/SlideChart.tsx');
  const res = SlideChart({
    chart: {
      chartType: 'areaChart',
      left: 0,
      top: 0,
      width: 200,
      height: 120,
      data: [{ key: 'A', values: [{ x: 0, y: 10 }] }, { key: 'B', values: [] }],
    },
  });
  assert.ok(res);
  const broken = SlideChart({
    chart: {
      chartType: 'barChart',
      left: 0,
      top: 0,
      width: 200,
      height: 120,
      data: [{ key: 'Bad' }],
    },
  });
  assert.ok(broken);
});
