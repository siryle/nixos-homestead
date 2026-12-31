import assert from 'node:assert/strict';
import test from 'node:test';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';

const require = createRequire(import.meta.url);

async function loadModule(relPath) {
  const { outputFiles } = await build({
    entryPoints: [
      new URL(relPath, import.meta.url).pathname.replace(/^\/([A-Z]:)/i, '$1'),
    ],
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    jsx: 'automatic',
    external: ['react', 'react-dom', 'react-dom/client', 'react/jsx-runtime', 'lucide-react'],
    plugins: [
      {
        name: 'stub-css',
        setup(b) {
          b.onLoad({ filter: /\.css$/ }, () => ({ contents: '', loader: 'js' }));
        },
      },
    ],
  });
  const mod = { exports: {} };
  new Function('require', 'module', 'exports', outputFiles[0].text)(
    require,
    mod,
    mod.exports,
  );
  return mod.exports;
}

function withDom(fn) {
  return async () => {
    const dom = new JSDOM('<div id="root"></div>', {
      url: 'http://10.10.10.10',
      pretendToBeVisual: true,
    });
    const keys = [
      'window',
      'document',
      'navigator',
      'HTMLElement',
      'HTMLInputElement',
      'HTMLTextAreaElement',
      'HTMLSelectElement',
      'Element',
      'Node',
      'Event',
      'MouseEvent',
      'KeyboardEvent',
      'CustomEvent',
      'localStorage',
      'fetch',
    ];
    const prev = {};
    for (const k of keys) {
      prev[k] = Object.getOwnPropertyDescriptor(globalThis, k);
      Object.defineProperty(globalThis, k, {
        value: dom.window[k],
        configurable: true,
        writable: true,
      });
    }
    const prevAct = globalThis.IS_REACT_ACT_ENVIRONMENT;
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    try {
      await fn();
    } finally {
      globalThis.IS_REACT_ACT_ENVIRONMENT = prevAct;
      for (const k of keys) {
        if (prev[k]) Object.defineProperty(globalThis, k, prev[k]);
        else delete globalThis[k];
      }
      dom.window.close();
    }
  };
}

function flush() {
  return new Promise((r) => setTimeout(r, 30));
}

test('liveFileQuery safely encodes private IDs and avoids calling private routes for public shares', async () => {
  const { liveFileQuery } = await loadModule('../src/liveAdapter.ts');
  assert.equal(
    liveFileQuery({ id: '1::movies/a.flv', mount: '1' }),
    'mountId=1&path=movies%2Fa.flv',
  );
  assert.equal(liveFileQuery({ id: 'share::folder/a.flv', mount: 'share' }), '');
  assert.equal(liveFileQuery({ id: 'invalid-no-separator', mount: '1' }), '');
  assert.equal(liveFileQuery({ id: '1::only-path', mount: '' }), '');
});

test('backupTarget helper parses legacy targets, renders empty S3 endpoint, and honors clearTargetSecret', async () => {
  const {
    parseLegacyTarget,
    previewTargetURL,
    shouldClearTargetSecret,
    buildTargetPayload,
  } = await loadModule('../src/lib/backupTarget.ts');

  const legacyS3 = parseLegacyTarget('restic', 's3:https://s3.example.com/my-bucket/nas/repo');
  assert.equal(legacyS3.targetType, 's3');
  assert.equal(legacyS3.s3Endpoint, 'https://s3.example.com');
  assert.equal(legacyS3.s3Bucket, 'my-bucket');
  assert.equal(legacyS3.s3Prefix, 'nas/repo');

  const legacySftp = parseLegacyTarget('restic', 'sftp:backup@nas.local:/volume1/restic');
  assert.equal(legacySftp.targetType, 'sftp');
  assert.equal(legacySftp.sftpUser, 'backup');
  assert.equal(legacySftp.sftpHost, 'nas.local');
  assert.equal(legacySftp.sftpPath, '/volume1/restic');

  const legacyRest = parseLegacyTarget('restic', 'rest:https://admin@rest.example.com:8443/repo');
  assert.equal(legacyRest.targetType, 'rest');
  assert.equal(legacyRest.restUsername, 'admin');
  assert.equal(legacyRest.restUrl, 'https://rest.example.com:8443/repo');

  const baseForm = {
    kind: 'restic',
    targetType: 's3',
    target: '',
    s3Provider: 'AWS',
    s3Endpoint: '',
    s3Region: 'us-east-1',
    s3Bucket: 'homelab',
    s3Prefix: 'backup',
    s3AccessKey: 'AKIA',
    s3SecretKey: '',
    sftpHost: 'nas.local',
    sftpPort: 22,
    sftpUser: 'backup',
    sftpPath: '/repo',
    sftpKeyPath: '',
    sftpPassword: '',
    restUrl: 'https://rest.example.com/repo',
    restUsername: 'admin',
    restPassword: '',
    hasRestPassword: true,
    rcloneBackend: 'webdav',
    rcloneRemote: 'cloud',
    rclonePath: 'backup',
    webdavUrl: '',
    webdavVendor: 'other',
    webdavUser: '',
    webdavPassword: '',
    clearTargetSecret: false,
  };
  assert.equal(previewTargetURL(baseForm), 's3:s3.amazonaws.com/homelab/backup');

  // Restic SFTP must not send sftpPassword even if populated in form state
  const resticSftpPayload = buildTargetPayload({
    ...baseForm,
    targetType: 'sftp',
    sftpPassword: 'ignored-in-restic',
  });
  assert.equal('sftpPassword' in resticSftpPayload, false);

  // Explicit clearTargetSecret or clearing REST username triggers secret cleanup
  assert.equal(shouldClearTargetSecret({ ...baseForm, targetType: 'rest', clearTargetSecret: true }), true);
  assert.equal(
    shouldClearTargetSecret({ ...baseForm, targetType: 'rest', restUsername: '', restPassword: '' }),
    true,
  );
  assert.equal(shouldClearTargetSecret({ ...baseForm, targetType: 'rest' }), false);

  const restPayload = buildTargetPayload({ ...baseForm, targetType: 'rest', restPassword: 'secret' });
  assert.equal(restPayload?.type, 'rest');
  assert.equal(restPayload?.restPassword, 'secret');
});

test('officeFetch sanitizeRenderedDocxContainer escapes </style> breakout and strips dangerous URLs', withDom(async () => {
  const { sanitizeRenderedDocxContainer } = await loadModule('../src/lib/officeFetch.ts');
  const root = document.createElement('div');
  const styleEl = document.createElement('style');
  styleEl.textContent = 'body { color: red; background: url(http://evil/x); } </style><script>alert(1)</script>';
  root.appendChild(styleEl);
  sanitizeRenderedDocxContainer(root, styleEl);
  const out = styleEl.textContent || '';
  assert.ok(!out.toLowerCase().includes('</style'), `expected escaped </style, got: ${out}`);
  assert.ok(!out.toLowerCase().includes('http://evil'), `expected stripped url, got: ${out}`);
}));

test('videoSubtitles strips ASS vector drawing commands without corrupting dialogue text', async () => {
  const { parseSubtitles } = await loadModule('../src/lib/videoSubtitles.ts');
  const ass = `[Script Info]
Title: Test

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:01.00,0:00:04.00,Default,,0,0,0,,{\\p1}m 0 0 l 100 0 100 100{\\p0}你好世界
Dialogue: 0,0:00:05.00,0:00:07.00,Default,,0,0,0,,{\\p1}m 0 0 l 50 50
`;
  const cues = parseSubtitles(ass, 'test.ass');
  assert.equal(cues.length, 1);
  assert.equal(cues[0].text, '你好世界');
});

test('audioMeta parseCueSheet skips CD-Extra non-AUDIO tracks', async () => {
  const { parseCueSheet } = await loadModule('../src/lib/audioMeta.ts');
  const cue = `PERFORMER "Artist"
TITLE "CD Extra"
FILE "disc.ape" WAVE
  TRACK 01 AUDIO
    TITLE "First Song"
    INDEX 01 00:00:00
  TRACK 02 MODE2/2352
    TITLE "Data Track"
    INDEX 01 03:30:00
`;
  const parsed = parseCueSheet(cue);
  assert.equal(parsed.tracks.length, 1);
  assert.equal(parsed.tracks[0].title, 'First Song');
});

test('UsbCopyView requires confirmation for mirror sync, dispatches harbordesk:task, and keeps eject error', withDom(async () => {
  const React = require('react');
  const { act } = React;
  const { createRoot } = require('react-dom/client');
  const { UsbCopyView } = await loadModule('../src/components/UsbCopyView.tsx');

  let runCalls = 0;
  let ejectCalls = 0;
  const taskEvents = [];
  window.addEventListener('harbordesk:task', (e) => taskEvents.push(e.detail));

  globalThis.fetch = async (url, init = {}) => {
    const s = String(url);
    const method = (init.method || 'GET').toUpperCase();
    if (s.includes('/api/harbordesk/usb-copy/tasks/task-1/run') && method === 'POST') {
      runCalls += 1;
      return Response.json({ taskId: 'bg-task-99', taskName: '镜像备份' });
    }
    if (s.includes('/api/harbordesk/usb-copy')) {
      return Response.json({
        status: { rcloneReady: true, taskCount: 1, runningTaskIds: [] },
        tasks: [
          {
            id: 'task-1',
            name: '镜像备份',
            sourcePath: '/srv/storage/photos',
            targetPath: '/mnt/hd-usb1/photos',
            syncMode: 'sync',
            conflictPolicy: 'overwrite',
            deleteExcluded: false,
            excludes: [],
            sourceReady: true,
            targetReady: true,
            running: false,
          },
        ],
        history: [],
      });
    }
    if (s.includes('/api/host/disks/media') && method === 'POST') {
      ejectCalls += 1;
      return new Response(JSON.stringify({ error: '设备正被占用' }), {
        status: 409,
        headers: { 'Content-Type': 'application/json' },
      });
    }
    if (s.includes('/api/host/disks/media')) {
      return Response.json([
        {
          id: 'sdb1',
          instance: 'inst-1',
          disk: '/dev/sdb',
          device: '/dev/sdb1',
          name: 'USB_DISK',
          label: 'USB_DISK',
          fs: 'ntfs',
          size: 1024 * 1024 * 1024,
          external: true,
          offline: false,
          mounted: true,
          writable: true,
          mountPoint: '/mnt/hd-usb1',
        },
      ]);
    }
    return Response.json({});
  };

  const toasts = [];
  const root = createRoot(document.getElementById('root'));
  await act(async () => {
    root.render(React.createElement(UsbCopyView, { onToast: (m) => toasts.push(m) }));
    await flush();
  });

  // Clicking 立即同步 on a mirror sync task must open a confirmation dialog first
  const runBtn = Array.from(document.querySelectorAll('button')).find((b) =>
    b.textContent.includes('立即同步'),
  );
  assert.ok(runBtn, 'run button missing');
  await act(async () => {
    runBtn.click();
    await flush();
  });
  assert.equal(runCalls, 0, 'mirror sync must not start before confirmation');
  assert.ok(document.body.textContent.includes('确认执行镜像同步'), 'confirm dialog missing');

  const confirmBtn = Array.from(document.querySelectorAll('button')).find(
    (b) => b.textContent.trim() === '开始镜像同步',
  );
  assert.ok(confirmBtn, 'confirm mirror sync button missing');
  await act(async () => {
    confirmBtn.click();
    await flush();
  });
  assert.equal(runCalls, 1, 'mirror sync should run once after confirmation');
  assert.equal(taskEvents.length, 1);
  assert.equal(taskEvents[0].id, 'bg-task-99');

  // Switch to USB devices tab and trigger safe eject error — dialog must stay open with error
  const devicesTab = Array.from(document.querySelectorAll('button')).find((b) =>
    b.textContent.includes('已连接 USB'),
  );
  assert.ok(devicesTab, 'USB devices tab missing');
  await act(async () => {
    devicesTab.click();
    await flush();
  });
  const ejectBtn = Array.from(document.querySelectorAll('button')).find((b) =>
    b.textContent.includes('安全弹出'),
  );
  assert.ok(ejectBtn, 'eject button missing');
  await act(async () => {
    ejectBtn.click();
    await flush();
  });
  const confirmEjectBtn = Array.from(document.querySelectorAll('button')).find(
    (b) => b.textContent.trim() === '确认弹出',
  );
  assert.ok(confirmEjectBtn, 'confirm eject button missing');
  await act(async () => {
    confirmEjectBtn.click();
    await flush();
  });
  assert.equal(ejectCalls, 1);
  assert.ok(
    document.body.textContent.includes('设备正被占用'),
    'eject dialog should display failure reason instead of closing silently',
  );

  await act(async () => {
    root.unmount();
  });
}));

test('QuickLookModal previews .rar archives via /api/files/archive/list and displays totalEntries', withDom(async () => {
  const React = require('react');
  const { act } = React;
  const { createRoot } = require('react-dom/client');
  const { QuickLookModal } = await loadModule('../src/components/QuickLookModal.tsx');

  if (!window.matchMedia) {
    window.matchMedia = () => ({
      matches: true,
      media: '',
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
    });
  }

  const requested = [];
  globalThis.fetch = async (url) => {
    const s = String(url);
    requested.push(s);
    if (s.includes('/api/files/archive/list?')) {
      return Response.json({
        name: '03.笔记.rar',
        format: 'rar',
        entries: [
          { name: '笔记', size: 0, isDir: true, modTime: '2026-10-14T15:00:16Z' },
          { name: '笔记/第一章.md', size: 2048, isDir: false, modTime: '2026-10-14T15:00:16Z' },
        ],
        totalEntries: 505,
        totalSize: 102400,
        truncated: true,
      });
    }
    return Response.json({});
  };

  const item = {
    id: '1::data/03.笔记.rar',
    mount: '1',
    relPath: 'data/03.笔记.rar',
    name: '03.笔记.rar',
    kind: 'archive',
    cat: 'archive',
    size: '105.4 KB',
    mtime: '2026-10-14 15:00:16',
    perm: 'RW',
    folder: 'data',
    rawUrl: '/api/files/raw?mountId=1&path=data%2F03.%E7%AC%94%E8%AE%B0.rar',
  };

  const root = createRoot(document.getElementById('root'));
  await act(async () => {
    root.render(
      React.createElement(QuickLookModal, {
        item,
        siblings: [item],
        onClose: () => {},
        onSelect: () => {},
        onSave: async () => {},
        onOpenStackEditor: () => {},
        onToast: () => {},
      }),
    );
    await flush();
  });

  assert.ok(
    requested.some((u) => u.includes('/api/files/archive/list?mountId=1&path=data%2F03.')),
    `expected archive/list fetch for .rar, got: ${JSON.stringify(requested)}`,
  );
  assert.ok(document.body.textContent.includes('压缩包内容预览'));
  assert.ok(document.body.textContent.includes('笔记/第一章.md'));
  assert.ok(
    document.body.textContent.includes('2 / 505 项'),
    `expected truncated totalEntries badge, got: ${document.body.textContent}`,
  );

  await act(async () => {
    root.unmount();
  });
}));

test('FileContextModal offers online extraction for .rar archives', withDom(async () => {
  const React = require('react');
  const { act } = React;
  const { createRoot } = require('react-dom/client');
  const { FileContextModal } = await loadModule('../src/components/FileContextModal.tsx');

  const actions = [];
  const root = createRoot(document.getElementById('root'));
  await act(async () => {
    root.render(
      React.createElement(FileContextModal, {
        item: {
          id: '1::data/03.笔记.rar',
          mount: '1',
          relPath: 'data/03.笔记.rar',
          name: '03.笔记.rar',
          kind: 'archive',
          cat: 'archive',
          size: '105.4 KB',
          mtime: '2026-10-14 15:00:16',
          perm: 'RW',
          folder: 'data',
        },
        onAction: async (actName, payload) => actions.push({ actName, payload }),
        onClose: () => {},
      }),
    );
    await flush();
  });

  const extractBtn = Array.from(document.querySelectorAll('button')).find((b) =>
    b.textContent.includes('解压到同级新文件夹'),
  );
  assert.ok(extractBtn, 'expected online extract button for .rar');
  assert.equal(extractBtn.disabled, false);

  await act(async () => {
    root.unmount();
  });
}));
