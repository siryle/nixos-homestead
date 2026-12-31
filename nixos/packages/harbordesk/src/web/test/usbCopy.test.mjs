import assert from 'node:assert/strict';
import test from 'node:test';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';
import { createRoot } from 'react-dom/client';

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
      Object.defineProperty(globalThis, k, { value: dom.window[k], configurable: true, writable: true });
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
  return new Promise((r) => setTimeout(r, 20));
}

test('desktopApps registers standalone usbcopy app with icon', async () => {
  const { DESKTOP_APPS, DesktopAppIcon } = await loadModule('../src/components/desktop/desktopApps.tsx');
  const app = DESKTOP_APPS.find((a) => a.id === 'usbcopy');
  assert.ok(app, 'usbcopy app must be registered in DESKTOP_APPS');
  assert.equal(app.name, 'USB 拷贝');
  assert.equal(app.desktop, true);
  assert.equal(app.adminOnly, true);
  assert.equal(typeof DesktopAppIcon, 'function');
});

test('UsbCopyView supports sync-delete vs one-way copy modes, conflict policy, ignore rules, and safe eject', withDom(async () => {
  const { UsbCopyView } = await loadModule('../src/components/UsbCopyView.tsx');
  const requests = [];
  const toasts = [];
  let tasks = [
    {
      id: 'uc-1',
      name: '照片库镜像',
      sourcePath: '/srv/storage/Photos',
      targetPath: '/mnt/hd-00112233445566778899aabb/Photos',
      syncMode: 'sync',
      conflictPolicy: 'overwrite',
      deleteExcluded: false,
      excludes: ['.DS_Store', '@eaDir/**'],
      running: false,
      sourceReady: true,
      targetReady: true,
      createdAt: '2026-12-31T08:00:00Z',
      updatedAt: '2026-12-31T08:00:00Z',
      lastStatus: 'ok',
      lastSummary: '镜像同步完成',
    },
  ];
  const volumes = [
    {
      id: '00112233445566778899aabb',
      instance: 'inst-1',
      disk: '/dev/sdb',
      device: '/dev/sdb1',
      model: 'WD Elements 2TB',
      uuid: '1234-5678',
      label: 'WD2TB',
      fs: 'exfat',
      size: 2_000_000_000_000,
      external: true,
      mountPoint: '/mnt/hd-00112233445566778899aabb',
      name: 'WD2TB',
      auto: true,
      writable: true,
      readOnly: false,
      mounted: true,
      canTrust: true,
    },
  ];

  globalThis.fetch = async (url, init = {}) => {
    const u = String(url);
    const method = (init.method || 'GET').toUpperCase();
    requests.push({ url: u, method, body: init.body ? JSON.parse(String(init.body)) : undefined });
    if (u.endsWith('/api/harbordesk/usb-copy') && method === 'GET') {
      return Response.json({
        status: { rcloneReady: true, rcloneVersion: 'rclone v1.69.0', taskCount: tasks.length, runningTaskIds: [] },
        tasks,
        history: [],
      });
    }
    if (u.endsWith('/api/host/disks/media') && method === 'GET') {
      return Response.json(volumes);
    }
    if (u.endsWith('/api/host/disks/media') && method === 'POST') {
      return Response.json([]);
    }
    if (u.endsWith('/api/harbordesk/usb-copy/tasks') && method === 'POST') {
      const payload = JSON.parse(String(init.body));
      const created = {
        ...payload,
        id: 'uc-2',
        running: false,
        sourceReady: true,
        targetReady: true,
        createdAt: '2026-12-31T10:00:00Z',
        updatedAt: '2026-12-31T10:00:00Z',
      };
      tasks = [...tasks, created];
      return Response.json(created, { status: 201 });
    }
    return Response.json({});
  };

  const container = document.createElement('div');
  document.body.appendChild(container);
  const root = createRoot(container);

  await act(async () => {
    root.render(React.createElement(UsbCopyView, { onToast: (m) => toasts.push(m) }));
    await flush();
  });

  // Auto-mounted USB badge and saved task are shown.
  assert.ok(container.textContent.includes('USB 自动挂载就绪（1 卷）'));
  assert.ok(container.textContent.includes('照片库镜像'));
  assert.ok(container.textContent.includes('镜像同步 · 清理多余'));

  // Open new task editor and switch to one-way copy with "newer" conflict policy.
  const newBtn = Array.from(container.querySelectorAll('button')).find((b) => b.textContent.includes('新建任务'));
  assert.ok(newBtn, 'new task button missing');
  await act(async () => {
    newBtn.click();
    await flush();
  });

  const copyCard = Array.from(container.querySelectorAll('button')).find((b) => b.textContent.includes('单向更新'));
  assert.ok(copyCard, 'one-way copy mode button missing');
  await act(async () => {
    copyCard.click();
    await flush();
  });

  const conflictSelect = container.querySelector('select[aria-label="同名文件覆盖策略"]');
  assert.ok(conflictSelect, 'conflict policy select must appear in one-way update mode');

  const inputs = container.querySelectorAll('input');
  const setVal = (el, val) => {
    Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set.call(el, val);
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
  };
  await act(async () => {
    setVal(inputs[0], '相机素材导入');
    setVal(inputs[1], '/mnt/hd-00112233445566778899aabb/DCIM');
    setVal(inputs[2], '/srv/storage/Camera');
    Object.getOwnPropertyDescriptor(window.HTMLSelectElement.prototype, 'value').set.call(conflictSelect, 'newer');
    conflictSelect.dispatchEvent(new Event('change', { bubbles: true }));
    await flush();
  });

  const formEl = container.querySelector('form');
  await act(async () => {
    formEl.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    await flush();
  });

  const createReq = requests.find((r) => r.url.endsWith('/api/harbordesk/usb-copy/tasks') && r.method === 'POST');
  assert.ok(createReq, 'expected POST /api/harbordesk/usb-copy/tasks');
  assert.equal(createReq.body.syncMode, 'copy');
  assert.equal(createReq.body.conflictPolicy, 'newer');
  assert.equal(createReq.body.deleteExcluded, false);
  assert.ok(createReq.body.excludes.includes('.DS_Store'));

  // Trigger safe eject button and confirm dialog.
  const ejectBtn = Array.from(container.querySelectorAll('button')).find((b) => b.textContent.includes('安全弹出'));
  assert.ok(ejectBtn, 'safe eject button missing');
  await act(async () => {
    ejectBtn.click();
    await flush();
  });
  const confirmBtn = Array.from(document.querySelectorAll('button')).find((b) => b.textContent.trim() === '确认弹出');
  assert.ok(confirmBtn, 'confirm eject button missing');
  await act(async () => {
    confirmBtn.click();
    await flush();
  });
  const ejectReq = requests.find((r) => r.url.endsWith('/api/host/disks/media') && r.method === 'POST');
  assert.ok(ejectReq, 'expected POST /api/host/disks/media');
  assert.equal(ejectReq.body.action, 'eject');
  assert.equal(ejectReq.body.id, '00112233445566778899aabb');

  await act(async () => {
    root.unmount();
  });
  container.remove();
}));
