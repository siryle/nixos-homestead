import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { bumpVersion, isFunctionalFile, runAutoBump } from '../../scripts/bump-version.mjs';

const webRoot = path.resolve(import.meta.dirname, '..');

test('bumpVersion carries at 9 for patch and minor', () => {
  assert.equal(bumpVersion('0.4.0'), '0.4.1');
  assert.equal(bumpVersion('0.4.8'), '0.4.9');
  assert.equal(bumpVersion('0.4.9'), '0.5.0');
  assert.equal(bumpVersion('0.9.8'), '0.9.9');
  assert.equal(bumpVersion('0.9.9'), '1.0.0');
  assert.equal(bumpVersion('1.9.9'), '2.0.0');
  assert.throws(() => bumpVersion('0.10.0'));
});

test('isFunctionalFile excludes docs, tests, scripts, and build outputs', () => {
  assert.equal(isFunctionalFile('cmd/harbordesk/main.go'), true);
  assert.equal(isFunctionalFile('internal/server/server.go'), true);
  assert.equal(isFunctionalFile('web/src/App.tsx'), true);
  assert.equal(isFunctionalFile('deploy/linux/install.sh'), true);

  assert.equal(isFunctionalFile('README.md'), false);
  assert.equal(isFunctionalFile('docs/unified-workspace.md'), false);
  assert.equal(isFunctionalFile('internal/server/server_test.go'), false);
  assert.equal(isFunctionalFile('web/test/version.test.mjs'), false);
  assert.equal(isFunctionalFile('internal/webui/dist/assets/index.js'), false);
  assert.equal(isFunctionalFile('bin/harbordesk.exe'), false);
  assert.equal(isFunctionalFile('scripts/bump-version.mjs'), false);
  assert.equal(isFunctionalFile('deploy/linux/install_test.sh'), false);
  assert.equal(isFunctionalFile('deploy/linux/harbordesk.env.example'), false);
});

test('SystemWidget does not hardcode a stale fallback version string', () => {
  const widgetSrc = fs.readFileSync(
    path.join(webRoot, 'src/components/desktop/SystemWidget.tsx'),
    'utf8',
  );
  assert.doesNotMatch(widgetSrc, /status\?\.version \?\? '/);
  assert.doesNotMatch(widgetSrc, /BrandLogo|status\?\.version/);
});

test('runAutoBump ignores ancillary changes and bumps once per functional change', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'hd-ver-'));
  try {
    const write = (rel, content) => {
      const full = path.join(tmp, rel);
      fs.mkdirSync(path.dirname(full), { recursive: true });
      fs.writeFileSync(full, content, 'utf8');
    };
    write('VERSION', '0.4.9\n');
    write('internal/server/server.go', 'package server\nconst Version = "0.4.9"\n');
    write('internal/fileshelf/api/server.go', 'package api\nconst Version = "0.4.9"\n');
    write('web/package.json', '{\n  "name": "harbordesk-web",\n  "version": "0.4.9"\n}\n');
    write('web/src/App.tsx', 'export const ok = true;\n');
    write('README.md', '# Hello\n');

    const init = runAutoBump(tmp, { init: true });
    assert.equal(init.action, 'initialized');
    assert.equal(init.version, '0.4.9');

    // Ancillary edits must NOT bump version
    write('README.md', '# Updated docs\n');
    write('docs/guide.md', '# Guide\n');
    write('internal/server/foo_test.go', 'package server\n');
    write('web/test/a.test.mjs', '// test\n');
    const afterDocs = runAutoBump(tmp);
    assert.equal(afterDocs.action, 'unchanged');
    assert.equal(afterDocs.version, '0.4.9');

    // Functional change MUST bump 0.4.9 -> 0.5.0 across all version targets
    write('web/src/App.tsx', 'export const ok = true;\nconsole.log(1);\n');
    const bumped = runAutoBump(tmp);
    assert.equal(bumped.action, 'bumped');
    assert.equal(bumped.previous, '0.4.9');
    assert.equal(bumped.version, '0.5.0');
    assert.equal(fs.readFileSync(path.join(tmp, 'VERSION'), 'utf8').trim(), '0.5.0');
    assert.match(
      fs.readFileSync(path.join(tmp, 'internal/server/server.go'), 'utf8'),
      /const Version = "0\.5\.0"/,
    );
    assert.match(
      fs.readFileSync(path.join(tmp, 'internal/fileshelf/api/server.go'), 'utf8'),
      /const Version = "0\.5\.0"/,
    );
    assert.match(
      fs.readFileSync(path.join(tmp, 'web/package.json'), 'utf8'),
      /"version":\s*"0\.5\.0"/,
    );

    // Re-running immediately after bump must NOT bump again
    const stable = runAutoBump(tmp);
    assert.equal(stable.action, 'unchanged');
    assert.equal(stable.version, '0.5.0');
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});
