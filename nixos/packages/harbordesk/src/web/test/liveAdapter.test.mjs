import assert from 'node:assert/strict';
import { test, beforeEach } from 'node:test';
import { build } from 'esbuild';

const { outputFiles } = await build({
  entryPoints: [
    new URL('../src/liveAdapter.ts', import.meta.url).pathname.replace(/^\/([A-Z]:)/i, '$1'),
  ],
  bundle: true,
  write: false,
  format: 'esm',
  platform: 'node',
});
const {
  runLiveAction,
  loadLiveFiles,
  loadLiveSnapshot,
  mapLiveFile,
  formatMemory,
} =
  await import(
    'data:text/javascript;base64,' + Buffer.from(outputFiles[0].text).toString('base64')
  );
globalThis.window = Object.assign(new EventTarget(), {
  location: { origin: 'http://nas.test' },
});
let calls;
let fixtures;
beforeEach(() => {
  calls = [];
  fixtures = {};
  globalThis.fetch = async (url, init = {}) => {
    const body = init.body ? JSON.parse(init.body) : undefined;
    calls.push({
      url: String(url),
      method: init.method ?? 'GET',
      body,
      signal: init.signal,
    });
    const data = fixtures[String(url)] ?? {};
    return new Response(JSON.stringify(data), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
});

test('mixed file deletion only marks explicitly confirmed remote files permanent', async () => {
  await runLiveAction('file.trash', { ids: ['1::local.txt', '2::remote.txt'], permanentIds: ['2::remote.txt'] });
  assert.equal(calls[0].body.permanent, false);
  assert.equal(calls[1].body.permanent, true);
  assert.deepEqual(calls.map(c => c.body.paths), [['local.txt'], ['remote.txt']]);
});

test('share snapshots use the configured public address and retain current-origin fallback', async () => {
  fixtures['/api/shares'] = { shares: [
    { id: 1, name: 'public.txt', token: 'public-token', url: 'https://share.example.com:8443/s/public-token' },
    { id: 2, name: 'relative.txt', token: 'relative-token', url: '/s/relative-token' },
    { id: 3, name: 'legacy.txt', token: 'legacy-token' },
  ] };
  const { snapshot } = await loadLiveSnapshot({ id: 1, username: 'admin', role: 'admin' });
  assert.deepEqual(snapshot.shares.map(share => share.url), [
    'https://share.example.com:8443/s/public-token',
    'http://nas.test/s/relative-token',
    'http://nas.test/s/legacy-token',
  ]);
});

test('Docker resource actions use the supported singular routes and confirmation fields', async () => {
  for (const type of ['volume.create','volume.remove','network.create','network.remove']) await runLiveAction(type, {name:'e2e-test'});
  assert.deepEqual(calls.map(c=>c.url), ['/api/docker/resources/volume','/api/docker/resources/volume/remove','/api/docker/resources/network','/api/docker/resources/network/remove']);
  assert.equal(calls[1].body.confirm,'e2e-test');
  assert.equal(calls[3].body.confirm,'e2e-test');
  await runLiveAction('image.remove',{id:'sha256:test',repository:'e2e-test',tag:'latest'});
  assert.equal(calls.at(-1).body.confirm,'sha256:test');
});

test('stack lifecycle maps deactivate and update to supported endpoints', async () => {
  await runLiveAction('stack.state', { name: '应用', status: 'inactive' });
  assert.equal(
    calls[0].url,
    '/api/docker/stacks/%E5%BA%94%E7%94%A8/deactivate',
  );
  assert.equal(calls[0].body.confirm, '应用');
  await runLiveAction('stack.update', { name: 'app' });
  assert.equal(calls[1].url, '/api/docker/stacks/app/update');
});
test('new stack preserves YAML, env and description', async () => {
  await runLiveAction('stack.save', {
    create: true,
    name: 'app',
    yaml: 'services:\n  api: {}',
    env: 'TOKEN=test',
    description: '描述',
  });
  assert.equal(calls[0].url, '/api/docker/stacks');
  assert.equal(calls[0].method, 'POST');
  assert.equal(calls[0].body.compose, 'services:\n  api: {}');
  assert.equal(calls[0].body.env, 'TOKEN=test');
  assert.equal(calls[0].body.description, '描述');
});
test('image push carries source identity and cleanup policy', async () => {
  const payload = {
    sourceId: 'sha256:abc',
    sourceRepository: 'nginx',
    sourceTag: 'alpine',
    server: 'ghcr.io',
    namespace: 'org',
    repository: 'nginx',
    tag: 'v1',
    cleanupTempTag: true,
  };
  await runLiveAction('image.push', payload);
  assert.deepEqual(calls[0].body, payload);
});
test('destructive cleanup sends confirmation and only previewed volume names', async () => {
  await runLiveAction('image.prune', { all: true });
  assert.deepEqual(calls[0].body, { all: true, confirm: 'PRUNE' });
  await runLiveAction('volumes.cleanup', { names: ['cache'] });
  assert.deepEqual(calls[1].body, {
    names: ['cache'],
    confirm: 'PRUNE_VOLUMES',
  });
});
test('directory loading follows pages without truncation, preserving nested Unicode paths', async () => {
  const controller = new AbortController();
  fixtures[
    '/api/files?mountId=1&path=%E7%88%B6%2F%E5%AD%90&offset=0&limit=200'
  ] = {
    items: [{ name: 'readme.md', relPath: '父/子/readme.md', isDir: false }],
    hasMore: true,
    nextOffset: 1,
    access: 'rw',
  };
  fixtures[
    '/api/files?mountId=1&path=%E7%88%B6%2F%E5%AD%90&offset=1&limit=200'
  ] = {
    items: [{ name: 'photo.jpg', relPath: '父/子/photo.jpg' }],
    hasMore: false,
    access: 'rw',
  };
  const files = await loadLiveFiles(
    [{ id: '1', access: 'rw' }],
    '1',
    '父/子',
    'files',
    controller.signal,
  );
  assert.equal(files.length, 2);
  assert.equal(files[0].folder, '父/子');
  assert.equal(files[0].kind, 'md');
  assert.match(files[1].rawUrl, /path=%E7%88%B6%2F%E5%AD%90%2Fphoto.jpg/);
  assert.ok(calls.every((c) => c.signal === controller.signal));
});
test('unknown binaries are never treated as editable Markdown', () => {
  const mount = { id: '1', access: 'ro' };
  assert.equal(mapLiveFile({ name: 'backup.bin' }, mount).kind, 'file');
  assert.equal(mapLiveFile({ name: 'backup.zip' }, mount).kind, 'archive');
  assert.equal(mapLiveFile({ name: 'settings.conf' }, mount).kind, 'text');
  assert.equal(mapLiveFile({ name: '.env' }, mount).kind, 'env');
});
test('snapshot loads real containers and registry.accounts', async () => {
  fixtures['/api/mounts'] = { mounts: [] };
  fixtures['/api/admin/mounts'] = { mounts: [] };
  fixtures['/api/docker/state'] = {
    containers: [{ id: 'container1', name: 'actual-name' }],
    registry: { accounts: [{ server: 'ghcr.io', username: 'user' }] },
  };
  const result = await loadLiveSnapshot({
    id: 1,
    role: 'admin',
    username: 'admin',
  });
  assert.deepEqual(result.warnings, []);
  assert.equal(result.snapshot.containers[0].id, 'container1');
  assert.equal(result.snapshot.registries[0].server, 'ghcr.io');
});

test('loadLiveSnapshot fresh option requests /api/docker/state?fresh=1', async () => {
  fixtures['/api/mounts'] = { mounts: [] };
  fixtures['/api/admin/mounts'] = { mounts: [] };
  fixtures['/api/docker/state?fresh=1'] = {
    containers: [{ id: 'c2', name: 'fresh-name' }],
  };
  calls.length = 0;
  const result = await loadLiveSnapshot(
    { id: 1, role: 'admin', username: 'admin' },
    { fresh: true },
  );
  assert.equal(result.snapshot.containers[0].id, 'c2');
  assert.ok(calls.some((c) => c.url === '/api/docker/state?fresh=1'));
});
test('HTTP errors reject actions instead of reporting success', async () => {
  globalThis.fetch = async () =>
    new Response(JSON.stringify({ error: 'Docker unavailable' }), {
      status: 503,
    });
  await assert.rejects(
    runLiveAction('image.pull', { image: 'nginx' }),
    /Docker unavailable/,
  );
});

test('failed Docker collection preserves diagnostics in the overview workspace', async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, init) => String(url) === '/api/docker/state'
    ? new Response(JSON.stringify({ error: 'Docker API GET /info: permission denied' }), { status: 503 })
    : originalFetch(url, init);
  const { snapshot, warnings } = await loadLiveSnapshot({ id: 1, role: 'admin', username: 'admin' });
  assert.equal(snapshot.workspace.info.connected, false);
  assert.match(snapshot.workspace.info.error, /permission denied/);
  assert.ok(warnings.some((w) => w.includes('permission denied')));
});

test('automation settings save through the workspace settings entry', async () => {
  await runLiveAction('settings.automation', { hostLabel: 'nas', backupSchedule: 'off', updateCheckSchedule: 'off', autoUpdateSchedule: 'off', blacklist: [] });
  assert.equal(calls[0].url, '/api/harbordesk/settings/automation');
});

test('mount mapping preserves editable SMB/115 metadata and actual slugs', async () => {
  fixtures['/api/mounts'] = {
    mounts: [
      { id: 1, kind: 'smb', access: 'rw', slug: 'network-drive', meta: {} },
      { id: 2, kind: '115', access: 'ro', slug: 'cloud', meta: {} },
    ],
  };
  fixtures['/api/admin/mounts'] = {
    mounts: [
      {
        id: 1,
        kind: 'smb',
        slug: 'network-drive',
        meta: {
          host: 'nas.local',
          port: 1445,
          share: 'media',
          username: 'reader',
          domain: 'HOME',
          basePath: 'films',
        },
      },
      {
        id: 2,
        kind: '115',
        slug: 'cloud',
        meta: { rootCid: '6789', redirect302: false },
      },
    ],
  };
  fixtures['/api/docker/state'] = {
    stacks: [{ name: 'partial-app', status: 'partial' }],
  };
  const { snapshot } = await loadLiveSnapshot({
    id: 1,
    username: 'admin',
    role: 'admin',
  });
  assert.equal(snapshot.mounts[0].configSmb.host, 'nas.local');
  assert.equal(snapshot.mounts[0].configSmb.port, 1445);
  assert.equal(snapshot.mounts[1].config115.rootCid, '6789');
  assert.equal(snapshot.mounts[1].config115.redirect302, false);
  assert.equal(
    mapLiveFile(
      { name: 'one.txt', relPath: 'docs/one.txt' },
      snapshot.mounts[0],
    ).webdavUrl,
    '/dav/network-drive/docs/one.txt',
  );
  assert.equal(snapshot.stacks[0].status, 'partial');
});
test('backup restore and batch deletion carry explicit backend confirmations', async () => {
  await runLiveAction('backup.restore', { id: 'backup-1' });
  assert.equal(calls[0].url, '/api/docker/backups/backup-1/restore');
  assert.deepEqual(calls[0].body, { confirm: 'RESTORE' });
  await runLiveAction('backup.delete', { ids: ['backup-1', 'backup-2'] });
  assert.equal(calls[1].method, 'DELETE');
  assert.deepEqual(calls[1].body, {
    confirm: 'DELETE_BACKUPS',
    ids: ['backup-1', 'backup-2'],
  });
});
test('directory requests can include hidden files without changing ordinary listings', async () => {
  fixtures['/api/files?mountId=1&path=&offset=0&limit=200&hidden=1'] = {
    items: [{ name: '.env', relPath: '.env' }],
    hasMore: false,
    access: 'rw',
  };
  const files = await loadLiveFiles(
    [{ id: '1', access: 'rw' }],
    '1',
    '',
    'files',
    new AbortController().signal,
    true,
  );
  assert.equal(files[0].kind, 'env');
  assert.match(calls[0].url, /hidden=1/);
});
test('memory values in MiB are formatted like StackPier without long decimals or wrong B unit', async () => {
  assert.equal(formatMemory(35.75390625, 0), '36 MB');
  assert.equal(formatMemory(41.125, 0), '41 MB');
  assert.equal(formatMemory(70.23828125, 0), '70 MB');
  assert.equal(formatMemory(29.33203125, 0), '29 MB');
  assert.equal(formatMemory(35.75390625, 1), '35.8 MB');
  assert.equal(formatMemory(1536, 1), '1.5 GB');
  assert.equal(formatMemory(0.5, 1), '512.0 KB');
  assert.equal(formatMemory(0, 0), '—');
  assert.equal(formatMemory(null, 0), '—');

  fixtures['/api/mounts'] = [];
  fixtures['/api/admin/mounts'] = [];
  fixtures['/api/shares'] = [];
  fixtures['/api/trash'] = [];
  fixtures['/api/docker/state'] = {
    stacks: [
      {
        name: 'nginx',
        status: 'running',
        running: 1,
        services: 1,
        cpu: 0.1,
        memory: 35.75390625,
      },
      {
        name: 'idle',
        status: 'inactive',
        running: 0,
        services: 1,
        cpu: 0,
        memory: 0,
      },
    ],
    containers: [],
    images: [],
    volumes: [],
    networks: [],
  };
  const { snapshot } = await loadLiveSnapshot({
    id: 1,
    username: 'admin',
    role: 'admin',
  });
  assert.equal(snapshot.stacks[0].mem, '36 MB');
  assert.equal(snapshot.stacks[1].mem, '—');
});
