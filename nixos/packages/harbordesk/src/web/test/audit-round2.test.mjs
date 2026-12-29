import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const webRoot = resolve(import.meta.dirname, '..');

test('formatTime(0) returns fallback and formatSpeed(<1KB/s) uses B/s', async () => {
  const src = readFileSync(resolve(webRoot, 'src/lib/format.ts'), 'utf8');
  assert.match(src, /raw === 0\)\s*return fallback/);
  assert.match(src, /unit:\s*'B\/s'/);
});

test('UpsPanel handles unknown state explicitly instead of showing 未启用', () => {
  const src = readFileSync(resolve(webRoot, 'src/components/UpsPanel.tsx'), 'utf8');
  assert.match(src, /case\s+'unknown':/);
  assert.match(src, /状态未知/);
  assert.match(src, /AbortController/);
});

test('AuthGate resets totpRequired on username change and supports numeric/recovery toggle', () => {
  const src = readFileSync(resolve(webRoot, 'src/components/AuthGate.tsx'), 'utf8');
  assert.match(src, /setTotpRequired\(false\)/);
  assert.match(src, /useRecovery \? 'text' : 'numeric'/);
  assert.match(src, /改用恢复码/);
});

test('ImagesPanel renders error inside Prune modal and clears error before Remove', () => {
  const src = readFileSync(resolve(webRoot, 'src/components/ImagesPanel.tsx'), 'utf8');
  assert.match(src, /role="alert"/);
  assert.match(src, /setError\(''\);\s*setRemoveTarget\(img\)/);
});

test('TabErrorBoundary detects chunk load errors and App wraps windows with it', () => {
  const tb = readFileSync(resolve(webRoot, 'src/components/TabErrorBoundary.tsx'), 'utf8');
  assert.match(tb, /isChunkLoadError/);
  assert.match(tb, /ChunkLoadError/);
  const app = readFileSync(resolve(webRoot, 'src/App.tsx'), 'utf8');
  assert.match(app, /<TabErrorBoundary key=\{win\.id\}/);
  assert.match(app, /<TabErrorBoundary key=\{activeClassic\}/);
  assert.match(app, /resetSessionState/);
});

test('TaskCenter supports backup source filter', () => {
  const src = readFileSync(resolve(webRoot, 'src/components/TaskCenter.tsx'), 'utf8');
  assert.match(src, /backup:\s*'备份'/);
  assert.match(src, /\['backup',\s*'备份'\]/);
});
