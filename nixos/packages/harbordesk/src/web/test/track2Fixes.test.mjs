import assert from 'node:assert/strict';
import test from 'node:test';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';

const require = createRequire(import.meta.url);

async function loadModule(relPath, plugins = []) {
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
      ...plugins,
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

function setupDom(url = 'http://10.10.10.10') {
  const dom = new JSDOM('<div id="root"></div>', {
    url,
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
    'matchMedia',
    'location',
    'fetch',
    'EventSource',
  ];
  const prev = {};
  for (const k of keys) {
    prev[k] = Object.getOwnPropertyDescriptor(globalThis, k);
    const val =
      k === 'matchMedia'
        ? (q) => ({
            matches: typeof q === 'string' && q.includes('min-width'),
            media: '',
            addEventListener: () => {},
            removeEventListener: () => {},
            addListener: () => {},
            removeListener: () => {},
          })
        : k === 'fetch'
          ? dom.window.fetch
          : k === 'EventSource'
            ? class {
                addEventListener() {}
                close() {}
              }
            : dom.window[k];
    Object.defineProperty(globalThis, k, {
      configurable: true,
      writable: true,
      value: val,
    });
  }
  const prevAct = globalThis.IS_REACT_ACT_ENVIRONMENT;
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  return {
    dom,
    cleanup() {
      dom.window.close();
      for (const k of keys) {
        if (prev[k]) Object.defineProperty(globalThis, k, prev[k]);
        else delete globalThis[k];
      }
      globalThis.IS_REACT_ACT_ENVIRONMENT = prevAct;
    },
  };
}

async function flush(n = 4) {
  for (let i = 0; i < n; i++) {
    await new Promise((r) => setTimeout(r, 0));
  }
}

function setInputValue(el, value) {
  const proto =
    el instanceof globalThis.HTMLTextAreaElement
      ? globalThis.HTMLTextAreaElement.prototype
      : el instanceof globalThis.HTMLSelectElement
        ? globalThis.HTMLSelectElement.prototype
        : globalThis.HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
  if (setter) setter.call(el, value);
  else el.value = value;
  el.dispatchEvent(new globalThis.Event(el.tagName === 'SELECT' ? 'change' : 'input', { bubbles: true }));
}

test('StorageMountsPanel shows empty state, confirms delete with ActionDialog, and validates demo modal', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const { StorageMountsPanel } = await loadModule('../src/components/StorageMountsPanel.tsx');
  const actions = [];
  const onAction = async (type, payload) => {
    actions.push({ type, payload });
  };
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    // Empty state
    await act(async () => {
      root.render(React.createElement(StorageMountsPanel, { live: false, mounts: [], onAction }));
      await flush();
    });
    assert.match(env.dom.window.document.body.textContent, /暂无存储挂载卷/);

    // Demo modal validation & access options
    const addBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('添加挂载卷'),
    );
    await act(async () => {
      addBtn.click();
    });
    // local type must NOT offer 302
    const accessOptionsLocal = [...env.dom.window.document.querySelectorAll('select')[1].querySelectorAll('option')].map(
      (o) => o.value,
    );
    assert.deepEqual(accessOptionsLocal, ['rw', 'ro']);

    // Saving without name shows inline validation error and does not call onAction
    const saveBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('保存挂载'),
    );
    await act(async () => {
      saveBtn.click();
    });
    assert.match(env.dom.window.document.querySelector('[role="alert"]')?.textContent || '', /请输入显示名称/);
    assert.equal(actions.length, 0);

    // Switching to pan115 exposes 302
    const typeSelect = env.dom.window.document.querySelectorAll('select')[0];
    await act(async () => {
      setInputValue(typeSelect, 'pan115');
    });
    const accessOptions115 = [...env.dom.window.document.querySelectorAll('select')[1].querySelectorAll('option')].map(
      (o) => o.value,
    );
    assert.deepEqual(accessOptions115, ['rw', 'ro', '302']);

    // Render with 2 mounts: edit locks type, delete opens ActionDialog confirmation
    const mounts = [
      { id: '1', name: '媒体盘', type: 'local', path: '/mnt/media', access: 'rw', note: '' },
      { id: '2', name: '备份盘', type: 'local', path: '/mnt/backup', access: 'ro', note: '' },
    ];
    await act(async () => {
      root.render(React.createElement(StorageMountsPanel, { live: false, mounts, onAction }));
      await flush();
    });
    const editButtons = [...env.dom.window.document.querySelectorAll('button')].filter(
      (b) => b.textContent?.trim() === '编辑',
    );
    await act(async () => {
      editButtons[0].click();
    });
    const editTypeSelect = env.dom.window.document.querySelectorAll('select')[0];
    assert.equal(editTypeSelect.disabled, true, 'type select should be locked when editing');
    const cancelBtn = [...env.dom.window.document.querySelectorAll('button')].find(
      (b) => b.textContent?.trim() === '取消',
    );
    await act(async () => cancelBtn.click());

    // Delete requires confirmation
    const delBtn = env.dom.window.document.querySelector('button[aria-label="删除挂载卷 备份盘"]');
    await act(async () => delBtn.click());
    assert.equal(actions.length, 0, 'should not delete before dialog confirmation');
    assert.match(env.dom.window.document.body.textContent, /删除挂载卷 · 备份盘/);
    const confirmBtn = [...env.dom.window.document.querySelectorAll('button')].find(
      (b) => b.textContent?.trim() === '确认删除',
    );
    await act(async () => {
      confirmBtn.click();
      await flush();
    });
    assert.equal(actions.length, 1);
    assert.equal(actions[0].type, 'mount.delete');
    assert.equal(actions[0].payload.id, '2');
  } finally {
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('SettingsView redirects legacy initialTab backups/resources and guards notificationsDirty', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const stubPlugin = {
    name: 'stub-settings-panels',
    setup(b) {
      b.onResolve({ filter: /^\.\/(NotificationsPanel|SystemUpdateView|HostOverviewStrip|MetricsHistoryPanel|UsersPanel|InfraStatusCard)$/ }, (args) => ({
        path: args.path,
        namespace: 'stub-settings',
      }));
      b.onLoad({ filter: /.*/, namespace: 'stub-settings' }, (args) => {
        if (args.path.endsWith('NotificationsPanel')) {
          return {
            contents: `import React from 'react'; export const NotificationsPanel=({onDirtyChange})=>React.createElement('button',{'data-testid':'mark-dirty',onClick:()=>onDirtyChange?.(true)},'mark-dirty');`,
          };
        }
        if (args.path.endsWith('SystemUpdateView')) {
          return { contents: `import React from 'react'; export const SystemUpdateView=()=>React.createElement('div',{'data-testid':'updates-panel'},'updates-ok');` };
        }
        const name = args.path.split('/').pop();
        return { contents: `export const ${name}=()=>null;` };
      });
    },
  };
  const { SettingsView } = await loadModule('../src/components/SettingsView.tsx', [stubPlugin]);
  const root = createRoot(env.dom.window.document.getElementById('root'));
  const opened = [];
  const toasts = [];
  const cleared = [];
  let confirmResult = false;
  const origConfirm = env.dom.window.confirm;
  env.dom.window.confirm = () => confirmResult;

  try {
    // 1. legacy 'backups' -> 'updates'
    await act(async () => {
      root.render(
        React.createElement(SettingsView, {
          live: true,
          isAdmin: true,
          status: null,
          initialTab: 'backups',
          onClearInitialTab: () => cleared.push('backups'),
          onRefreshStatus: () => {},
          onToast: (m) => toasts.push(m),
          onOpenApp: (p) => opened.push(p),
        }),
      );
      await flush();
    });
    assert.ok(env.dom.window.document.querySelector('[data-testid="updates-panel"]'));
    assert.equal(cleared.length, 1);

    // 2. legacy 'resources' -> opens 'files' + toast
    await act(async () => {
      root.render(
        React.createElement(SettingsView, {
          live: true,
          isAdmin: true,
          status: null,
          initialTab: 'resources',
          onClearInitialTab: () => cleared.push('resources'),
          onRefreshStatus: () => {},
          onToast: (m) => toasts.push(m),
          onOpenApp: (p) => opened.push(p),
        }),
      );
      await flush();
    });
    assert.deepEqual(opened, ['files']);
    assert.match(toasts[0] || '', /文件空间/);

    // 3. notificationsDirty blocks initialTab switch when confirm returns false
    await act(async () => {
      root.render(
        React.createElement(SettingsView, {
          live: true,
          isAdmin: true,
          status: null,
          initialTab: 'notifications',
          onClearInitialTab: () => {},
          onRefreshStatus: () => {},
          onToast: (m) => toasts.push(m),
          onOpenApp: (p) => opened.push(p),
        }),
      );
      await flush();
    });
    const dirtyBtn = env.dom.window.document.querySelector('[data-testid="mark-dirty"]');
    assert.ok(dirtyBtn);
    await act(async () => dirtyBtn.click());

    confirmResult = false;
    await act(async () => {
      root.render(
        React.createElement(SettingsView, {
          live: true,
          isAdmin: true,
          status: null,
          initialTab: 'general',
          onClearInitialTab: () => {},
          onRefreshStatus: () => {},
          onToast: (m) => toasts.push(m),
          onOpenApp: (p) => opened.push(p),
        }),
      );
      await flush();
    });
    // Still on notifications!
    assert.ok(env.dom.window.document.querySelector('[data-testid="mark-dirty"]'));

    confirmResult = true;
    await act(async () => {
      root.render(
        React.createElement(SettingsView, {
          live: true,
          isAdmin: true,
          status: null,
          initialTab: 'appearance',
          onClearInitialTab: () => {},
          onRefreshStatus: () => {},
          onToast: (m) => toasts.push(m),
          onOpenApp: (p) => opened.push(p),
        }),
      );
      await flush();
    });
    assert.equal(env.dom.window.document.querySelector('[data-testid="mark-dirty"]'), null);
    assert.match(env.dom.window.document.body.textContent, /桌面壁纸/);
  } finally {
    env.dom.window.confirm = origConfirm;
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('DataBackupPanel splits USB sources by comma/Chinese comma/newline and isolates snapshot restore error', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const { DataBackupPanel } = await loadModule('../src/components/DataBackupPanel.tsx');
  let usbBody = null;
  let saveCalls = 0;
  let restoreCalls = 0;
  const origConfirm = env.dom.window.confirm;
  env.dom.window.confirm = () => true;

  globalThis.fetch = async (url, init) => {
    const s = String(url);
    if (s.includes('/data-backups/status')) {
      return Response.json({ resticReady: true, rcloneReady: true, jobCount: 1, enabledCount: 1, runningJobIds: [] });
    }
    if (s.includes('/data-backups/jobs') && init?.method === 'POST' && !s.includes('/restore') && !s.includes('/run')) {
      saveCalls++;
      return new Response(JSON.stringify({ error: 'job save boom' }), { status: 400, headers: { 'Content-Type': 'application/json' } });
    }
    if (s.includes('/data-backups/jobs') && s.includes('/snapshots')) {
      return Response.json({
        items: [{ id: 'abc12345', short_id: 'abc12345', time: '2026-12-29T00:00:00Z', hostname: 'nas', paths: ['/srv/storage'] }],
      });
    }
    if (s.includes('/data-backups/jobs') && s.includes('/restore')) {
      restoreCalls++;
      return new Response(JSON.stringify({ error: 'restore boom' }), { status: 500, headers: { 'Content-Type': 'application/json' } });
    }
    if (s.includes('/data-backups/jobs')) {
      return Response.json({
        items: [
          {
            id: 'j1',
            name: '照片快照',
            kind: 'restic',
            enabled: true,
            sourcePaths: ['/srv/storage/Photos'],
            target: '/mnt/usb/repo',
            schedule: 'off',
            excludes: [],
            hasPassword: true,
            resticKeepDaily: 7,
            resticKeepWeekly: 4,
            resticKeepMonthly: 6,
            rcloneMode: 'copy',
            hasRcloneConfig: false,
            notifyOnSuccess: false,
            notifyOnFailure: true,
            running: false,
          },
        ],
      });
    }
    if (s.includes('/data-backups/history')) return Response.json({ items: [] });
    if (s.includes('/api/host/disks/media')) {
      return Response.json([
        { id: 'u1', disk: '/dev/sda', model: 'USB', label: 'EXT', mountPoint: '/mnt/hd-usb1', name: 'EXT', external: true, mounted: true, writable: true, readOnly: false },
      ]);
    }
    if (s.includes('/data-backups/usb-backup')) {
      usbBody = JSON.parse(init.body);
      return Response.json({ summary: 'ok' });
    }
    return Response.json({});
  };

  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      root.render(React.createElement(DataBackupPanel, { onToast: () => {} }));
      await flush(6);
    });

    // USB multi-source parsing with ASCII comma, Chinese comma, and newline
    const usbInput = env.dom.window.document.querySelector('textarea[aria-label="USB 备份源目录"]');
    assert.ok(usbInput);
    assert.match(env.dom.window.document.body.textContent, /源目录（逗号或换行分隔）/);
    await act(async () => {
      setInputValue(usbInput, '/srv/storage/Photos, /srv/storage/Docs，/srv/storage/Music\n/srv/storage/Video');
    });
    const usbBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('一键备份'),
    );
    await act(async () => {
      usbBtn.click();
      await flush(6);
    });
    assert.deepEqual(usbBody.sourcePaths, [
      '/srv/storage/Photos',
      '/srv/storage/Docs',
      '/srv/storage/Music',
      '/srv/storage/Video',
    ]);

    // Trigger jobModalError first
    const createBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('新建备份任务'),
    );
    await act(async () => createBtn.click());
    const nameInput = env.dom.window.document.querySelector('input[placeholder*="家庭照片"]');
    await act(async () => setInputValue(nameInput, '测试任务'));
    const saveBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('保存任务'),
    );
    await act(async () => {
      saveBtn.click();
      await flush(6);
    });
    assert.equal(saveCalls, 1);
    assert.match(env.dom.window.document.querySelector('[role="alert"]')?.textContent || '', /job save boom/);
    const cancelBtn = [...env.dom.window.document.querySelectorAll('button')].find(
      (b) => b.textContent?.trim() === '取消',
    );
    await act(async () => cancelBtn.click());

    // Open snapshots modal -> jobModalError MUST NOT leak into it
    const snapBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('快照与恢复'),
    );
    await act(async () => {
      snapBtn.click();
      await flush(6);
    });
    assert.equal(
      env.dom.window.document.querySelector('[role="dialog"] [role="alert"]'),
      null,
      'jobModalError must not appear inside snapshot restore modal',
    );

    // Restore failure shows restoreError inside snapshot modal
    const restoreBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('恢复所选快照'),
    );
    await act(async () => {
      restoreBtn.click();
      await flush(6);
    });
    assert.equal(restoreCalls, 1);
    assert.match(
      env.dom.window.document.querySelector('[role="dialog"] [role="alert"]')?.textContent || '',
      /restore boom/,
    );
  } finally {
    env.dom.window.confirm = origConfirm;
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('UpsPanel disables save when initial load fails and provides retry button', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const { UpsPanel } = await loadModule('../src/components/UpsPanel.tsx');
  let fail = true;
  globalThis.fetch = async (url) => {
    if (String(url).includes('/ups/status')) {
      if (fail) {
        return new Response(JSON.stringify({ error: 'nut offline' }), {
          status: 503,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return Response.json({
        settings: {
          enabled: false,
          upsName: 'ups',
          host: '127.0.0.1',
          port: 3493,
          pollSeconds: 15,
          lowBatteryPct: 25,
          criticalBatteryPct: 15,
          autoShutdown: false,
          shutdownDelaySec: 60,
        },
        reading: { state: 'disabled' },
        upscReady: true,
        autoShutdownArmed: false,
      });
    }
    return Response.json({});
  };
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      root.render(React.createElement(UpsPanel, { onToast: () => {} }));
      await flush(6);
    });
    const saveBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('保存设置'),
    );
    assert.ok(saveBtn);
    assert.equal(saveBtn.disabled, true, 'save button must be disabled when initial load fails');
    const retryBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('重试'),
    );
    assert.ok(retryBtn, 'retry button must be visible on load error');

    fail = false;
    await act(async () => {
      retryBtn.click();
      await flush(6);
    });
    assert.equal(saveBtn.disabled, false, 'save button should enable once status loads');
  } finally {
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('App guards Alt+W & layout switch when dirty, ignores non-array SSE tasks, and forwards FilesView navigateSeq', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  let sseTasksHandler = null;
  globalThis.EventSource = class {
    addEventListener(type, fn) {
      if (type === 'tasks') sseTasksHandler = fn;
    }
    close() {}
  };
  const appPlugin = {
    name: 'isolate-app-track2',
    setup(b) {
      b.onResolve({ filter: /^\.\/(api|liveAdapter|components\/.*)$/ }, (args) => {
        if (args.path.startsWith('./components/desktop/')) return null;
        return { path: args.path, namespace: 'test' };
      });
      b.onResolve({ filter: /^\.\.\/BrandLogo$/ }, () => ({ path: './components/BrandLogo', namespace: 'test' }));
      b.onResolve({ filter: /^\.\.\/PowerMenuButton$/ }, () => ({ path: './components/PowerMenuButton', namespace: 'test' }));
      b.onResolve({ filter: /^\.\.\/\.\.\/hostApi$/ }, () => ({ path: './hostApi', namespace: 'test' }));
      b.onLoad({ filter: /.*/, namespace: 'test' }, (args) => {
        if (args.path === './api') {
          return {
            contents:
              'export const fetchStatus=async()=>({demo:false,version:"test"}); export const fetchHardware=async()=>({}); export const fetchSystemInfo=async()=>({needsSetup:false}); export const fetchAuthMe=async()=>({id:1,username:"admin",role:"admin"}); export const authLogout=async()=>{}; export const fetchDemoState=async()=>({}); export const runDemoAction=async()=>({});',
          };
        }
        if (args.path === './hostApi') {
          return { contents: 'export const fetchNetworkOverview=async()=>({interfaces:[],trafficHistory:[]});' };
        }
        if (args.path === './liveAdapter') {
          return {
            contents:
              'export const loadLiveSnapshot=async()=>({snapshot:{mounts:[{id:"1",name:"主存储"}],files:[],stacks:[],shares:[],trash:[],images:[],volumes:[],networks:[]},warnings:[]}); export const runLiveAction=async()=>"done";',
          };
        }
        const name = args.path.split('/').pop();
        if (name === 'SettingsView') {
          return {
            contents: `import React from 'react'; export const SettingsView=({onDirtyChange})=>React.createElement('button',{'data-testid':'dirty-settings',onClick:()=>onDirtyChange?.(true)},'dirty-settings');`,
          };
        }
        if (name === 'FilesView') {
          return {
            contents: `import React from 'react'; export const FilesView=({initialSection,navigateSeq,initialFolder})=>React.createElement('div',{'data-testid':'files-state'},String(initialSection)+'|'+String(navigateSeq)+'|'+String(initialFolder));`,
          };
        }
        if (name === 'FileSearchModal') {
          return {
            contents: `import React from 'react'; export const FileSearchModal=({onNavigate,onOpenFilesSection,onClose})=>React.createElement('div',{role:'dialog'},React.createElement('button',{'data-testid':'jump-storage',onClick:()=>{onOpenFilesSection('storage');onClose();}},'jump-storage'),React.createElement('button',{'data-testid':'jump-dir',onClick:()=>{onNavigate('1','Docs');onClose();}},'jump-dir'));`,
          };
        }
        if (name === 'BrandLogo') return { contents: 'export const BrandLogo=()=>null;' };
        if (name === 'TabErrorBoundary') return { contents: 'export const TabErrorBoundary=({children})=>children;' };
        const names = name === 'TaskCenter' ? ['TaskDialog', 'TasksView'] : [name];
        return { contents: names.map((n) => `export const ${n}=()=>null;`).join('\n') };
      });
    },
  };
  const mod = await loadModule('../src/App.tsx', [appPlugin]);
  const App = mod.default;
  const origConfirm = env.dom.window.confirm;
  let confirmCount = 0;
  let confirmVal = false;
  env.dom.window.confirm = () => {
    confirmCount++;
    return confirmVal;
  };
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      root.render(React.createElement(App));
      await flush(6);
    });

    // SSE non-array tasks must not crash App
    assert.ok(sseTasksHandler);
    await act(async () => {
      sseTasksHandler({ data: JSON.stringify({ error: 'bad payload' }) });
      await flush();
    });
    assert.match(env.dom.window.document.body.textContent, /admin/);

    // Open Settings and mark dirty
    await act(async () => {
      env.dom.window.document.querySelector('[title="打开控制面板"]').click();
      await flush(4);
    });
    await act(async () => {
      env.dom.window.document.querySelector('[data-testid="dirty-settings"]').click();
    });

    // Alt+W asks confirm and keeps window open when declined
    confirmVal = false;
    await act(async () => {
      env.dom.window.dispatchEvent(new env.dom.window.KeyboardEvent('keydown', { key: 'w', altKey: true, bubbles: true }));
    });
    assert.equal(confirmCount, 1);
    assert.ok(env.dom.window.document.querySelector('[role="region"][aria-label="控制面板"]'));

    // Ctrl+K opens dialog; Alt+W while dialog open must NOT prompt or close window
    await act(async () => {
      env.dom.window.dispatchEvent(new env.dom.window.KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true }));
      await flush(4);
    });
    assert.ok(env.dom.window.document.querySelector('[role="dialog"]'));
    await act(async () => {
      env.dom.window.dispatchEvent(new env.dom.window.KeyboardEvent('keydown', { key: 'w', altKey: true, bubbles: true }));
    });
    assert.equal(confirmCount, 1, 'Alt+W must be ignored while a dialog is open');

    // Jump to FilesView 'storage' section, then jump to folder 'Docs' and confirm navigateSeq increments
    await act(async () => {
      env.dom.window.document.querySelector('[data-testid="jump-storage"]').click();
      await flush(4);
    });
    assert.equal(env.dom.window.document.querySelector('[data-testid="files-state"]')?.textContent, 'storage|1|');

    await act(async () => {
      env.dom.window.dispatchEvent(new env.dom.window.KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true }));
      await flush(4);
    });
    await act(async () => {
      env.dom.window.document.querySelector('[data-testid="jump-dir"]').click();
      await flush(4);
    });
    assert.equal(env.dom.window.document.querySelector('[data-testid="files-state"]')?.textContent, 'files|2|Docs');

    // Clear dirty and close with Alt+W
    confirmVal = true;
    await act(async () => {
      env.dom.window.document.querySelector('[title="控制面板"]').click();
      await flush();
    });
    await act(async () => {
      env.dom.window.dispatchEvent(new env.dom.window.KeyboardEvent('keydown', { key: 'w', altKey: true, bubbles: true }));
    });
    assert.equal(confirmCount, 2);
    assert.equal(env.dom.window.document.querySelector('[role="region"][aria-label="控制面板"]'), null);
  } finally {
    env.dom.window.confirm = origConfirm;
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('InfraStatusCard degrades when sub-objects missing and routes HTTPS/DDNS to network', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const { InfraStatusCard } = await loadModule('../src/components/InfraStatusCard.tsx');
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    globalThis.fetch = async () => Response.json({ snapraid: null });
    await act(async () => {
      root.render(React.createElement(InfraStatusCard, { onSelectTab: () => {}, onOpenApp: () => {} }));
      await flush(4);
    });
    assert.match(env.dom.window.document.body.textContent, /部分安全与保护概览数据暂不可用/);

    const opened = [];
    globalThis.fetch = async () =>
      Response.json({
        snapraid: { installed: false },
        https: { cookieSecure: true, trustedProxies: '', caddyInstalled: true, ddnsInstalled: true },
        backup: { jobCount: 0 },
        ups: { enabled: false, state: 'disabled' },
      });
    await act(async () => {
      root.render(React.createElement(InfraStatusCard, { key: 'ok', onOpenApp: (p) => opened.push(p) }));
      await flush(4);
    });
    const httpsBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('HTTPS / DDNS'),
    );
    await act(async () => httpsBtn.click());
    assert.deepEqual(opened, ['network']);
  } finally {
    await act(async () => root.unmount());
    env.cleanup();
  }
});
