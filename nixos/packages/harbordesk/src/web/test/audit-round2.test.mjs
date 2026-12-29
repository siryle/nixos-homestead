import assert from 'node:assert/strict';
import test from 'node:test';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';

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
  ];
  const prev = {};
  for (const k of keys) {
    prev[k] = Object.getOwnPropertyDescriptor(globalThis, k);
    const val =
      k === 'matchMedia'
        ? () => ({
            matches: false,
            media: '',
            addEventListener: () => {},
            removeEventListener: () => {},
            addListener: () => {},
            removeListener: () => {},
          })
        : k === 'fetch'
          ? dom.window.fetch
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
      globalThis.IS_REACT_ACT_ENVIRONMENT = prevAct;
      for (const k of keys) {
        if (prev[k]) Object.defineProperty(globalThis, k, prev[k]);
        else delete globalThis[k];
      }
      dom.window.close();
    },
  };
}

function setInputValue(el, value) {
  const proto = el instanceof globalThis.HTMLTextAreaElement
    ? globalThis.HTMLTextAreaElement.prototype
    : globalThis.HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, 'value').set;
  setter.call(el, value);
  el.dispatchEvent(new globalThis.Event('input', { bubbles: true }));
}

async function flushMicrotasks() {
  for (let i = 0; i < 6; i++) {
    await Promise.resolve();
  }
}

test('formatTime(0) returns fallback and formatSpeed(<1KB/s) uses B/s', async () => {
  const { formatTime, formatSpeed } = await loadModule('../src/lib/format.ts');
  assert.equal(formatTime(0), '—');
  assert.equal(formatTime(0, '无'), '无');
  assert.equal(formatTime(null), '—');
  assert.deepEqual(formatSpeed(512), { value: '512', unit: 'B/s' });
  assert.deepEqual(formatSpeed(2048), { value: '2.0', unit: 'KB/s' });
  assert.deepEqual(formatSpeed(0), { value: '0', unit: 'KB/s' });
});

test('InfraStatusCard refreshes on task events and visible polling and cancels on unmount', async () => {
  const { InfraStatusCard } = await loadModule('../src/components/InfraStatusCard.tsx');
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const root = createRoot(env.dom.window.document.getElementById('root'));
  let poll;
  let cleared = false;
  let state = 'online';
  let calls = 0;
  let signal;
  let hold = false;
  env.dom.window.setInterval = (callback, ms) => {
    assert.equal(ms, 15000);
    poll = callback;
    return 77;
  };
  env.dom.window.clearInterval = (id) => { if (id === 77) cleared = true; };
  globalThis.fetch = async (_url, init) => {
    calls++;
    signal = init.signal;
    if (hold) return await new Promise(() => {});
    return Response.json({
      snapraid: { installed: false },
      https: { cookieSecure: false, trustedProxies: '' },
      backup: { jobCount: 0 },
      ups: { enabled: true, state },
    });
  };
  try {
    await act(async () => {
      root.render(React.createElement(InfraStatusCard));
      await flushMicrotasks();
    });
    assert.match(document.body.textContent, /市电在线/);
    state = 'on_battery';
    await act(async () => {
      window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
      await flushMicrotasks();
    });
    assert.match(document.body.textContent, /电池供电中/);
    state = 'unreachable';
    await act(async () => { poll(); await flushMicrotasks(); });
    assert.match(document.body.textContent, /通信中断/);
    const count = calls;
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    await act(async () => poll());
    assert.equal(calls, count, 'hidden document must not poll');
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    hold = true;
    await act(async () => { poll(); });
    await act(async () => root.unmount());
    assert.equal(signal.aborted, true);
    assert.equal(cleared, true);
    window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
    assert.equal(calls, count + 1, 'event listener survived unmount');
  } finally {
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('InfraStatusCard renders Chinese UPS labels, canceled backup copy, and clickable tiles', async () => {
  const { InfraStatusCard, formatUPSStateLabel } = await loadModule('../src/components/InfraStatusCard.tsx');
  assert.equal(formatUPSStateLabel('online'), '市电在线');
  assert.equal(formatUPSStateLabel('on_battery'), '电池供电中');
  assert.equal(formatUPSStateLabel('low_battery'), '电量告急');
  assert.equal(formatUPSStateLabel('unreachable'), '通信中断');
  assert.equal(formatUPSStateLabel('unknown'), '状态未知');
  assert.equal(formatUPSStateLabel('disabled'), '未启用');

  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  let openedApp = null;
  globalThis.fetch = async (url) => {
    assert.match(String(url), /\/api\/harbordesk\/infra\/status/);
    return new globalThis.Response(
      JSON.stringify({
        snapraid: { installed: true, ok: true, summary: '已同步' },
        https: { cookieSecure: false, trustedProxies: '', caddyInstalled: false, ddnsInstalled: false },
        backup: { jobCount: 2, lastStatus: 'canceled', lastOkAt: '2026-12-29T06:00:00Z' },
        ups: { enabled: true, state: 'on_battery', chargePct: 68 },
      }),
      { status: 200, headers: { 'Content-Type': 'application/json' } },
    );
  };
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      root.render(React.createElement(InfraStatusCard, { onOpenApp: (p) => { openedApp = p; } }));
      await flushMicrotasks();
    });
    const text = env.dom.window.document.body.textContent || '';
    assert.match(text, /最近已取消/);
    assert.match(text, /电池供电中 · 68%/);
    const buttons = [...env.dom.window.document.querySelectorAll('button')];
    const upsBtn = buttons.find((b) => b.textContent?.includes('UPS 保护'));
    assert.ok(upsBtn, 'UPS tile should be a button when onOpenApp is provided');
    await act(async () => {
      upsBtn.click();
    });
    assert.equal(openedApp, 'ups');
  } finally {
    await act(async () => {
      root.unmount();
    });
    env.cleanup();
  }
});

test('TabErrorBoundary hides Retry for ChunkLoadError and shows Retry for normal errors', async () => {
  const { TabErrorBoundary } = await loadModule('../src/components/TabErrorBoundary.tsx');
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const origError = console.error;
  console.error = () => {};

  function Boom({ err }) {
    throw err;
  }

  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      const chunkErr = new Error('Failed to fetch dynamically imported module: foo.js');
      chunkErr.name = 'ChunkLoadError';
      root.render(React.createElement(TabErrorBoundary, { label: '测试模块' }, React.createElement(Boom, { err: chunkErr })));
    });
    let text = env.dom.window.document.body.textContent || '';
    assert.match(text, /前端资源可能已更新/);
    assert.doesNotMatch(text, /重试/);
    assert.match(text, /刷新页面/);

    await act(async () => {
      root.unmount();
    });
    const root2 = createRoot(env.dom.window.document.getElementById('root'));
    await act(async () => {
      root2.render(React.createElement(TabErrorBoundary, { label: '普通模块' }, React.createElement(Boom, { err: new Error('runtime boom') })));
    });
    text = env.dom.window.document.body.textContent || '';
    assert.match(text, /runtime boom/);
    assert.match(text, /重试/);
    await act(async () => {
      root2.unmount();
    });
  } finally {
    console.error = origError;
    env.cleanup();
  }
});

test('AuthGate resets totpRequired on username change and toggles recovery code mode', async () => {
  const { AuthGate } = await loadModule('../src/components/AuthGate.tsx');
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  let loginCalls = 0;
  globalThis.fetch = async (url) => {
    const s = String(url);
    if (s.includes('/api/auth/login')) {
      loginCalls += 1;
      return new globalThis.Response(JSON.stringify({ error: '需要两步验证码', totpRequired: true }), {
        status: 401,
        headers: { 'Content-Type': 'application/json' },
      });
    }
    return new globalThis.Response(JSON.stringify({ setupRequired: false }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      root.render(React.createElement(AuthGate, { setupRequired: false, onAuthenticated: () => {} }));
      await flushMicrotasks();
    });
    const userInput = env.dom.window.document.querySelector('input[autocomplete="username"]');
    const passInput = env.dom.window.document.querySelector('input[type="password"]');
    const form = env.dom.window.document.querySelector('form');
    await act(async () => {
      setInputValue(userInput, 'sean');
      setInputValue(passInput, 'secret123');
    });
    await act(async () => {
      form.dispatchEvent(new globalThis.Event('submit', { bubbles: true, cancelable: true }));
      await flushMicrotasks();
    });
    assert.equal(loginCalls, 1);
    let totpInput = env.dom.window.document.querySelector('input[autocomplete="one-time-code"]');
    assert.ok(totpInput, 'TOTP input should appear after totpRequired response');
    assert.equal(totpInput.getAttribute('inputmode'), 'numeric');

    const toggleBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('改用恢复码'),
    );
    assert.ok(toggleBtn, 'Recovery toggle button should be visible');
    await act(async () => {
      toggleBtn.click();
    });
    totpInput = env.dom.window.document.querySelector('input[autocomplete="one-time-code"]');
    assert.equal(totpInput.getAttribute('inputmode'), 'text');

    await act(async () => {
      setInputValue(userInput, 'otheruser');
    });
    assert.equal(
      env.dom.window.document.querySelector('input[autocomplete="one-time-code"]'),
      null,
      'Changing username must clear totpRequired state',
    );
  } finally {
    await act(async () => {
      root.unmount();
    });
    env.cleanup();
  }
});

test('DataBackupPanel renders canceled status badge instead of red failure', async () => {
  const { DataBackupPanel } = await loadModule('../src/components/DataBackupPanel.tsx');
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  globalThis.fetch = async (url) => {
    const s = String(url);
    if (s.includes('/api/harbordesk/data-backups/status')) {
      return new globalThis.Response(JSON.stringify({
        resticReady: true,
        rcloneReady: true,
        jobCount: 1,
        enabledCount: 1,
        runningJobIds: [],
      }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (s.includes('/api/harbordesk/data-backups/jobs')) {
      return new globalThis.Response(JSON.stringify({
        items: [{
          id: 'job-cancel',
          name: '文档快照',
          kind: 'restic',
          enabled: true,
          sourcePaths: ['/srv/storage/data'],
          target: '/srv/backup/repo',
          schedule: 'daily',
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
          lastStatus: 'canceled',
          lastRunAt: '2026-12-29T05:00:00Z',
          lastDurationMs: 1200,
        }],
      }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (s.includes('/api/harbordesk/data-backups/history')) {
      return new globalThis.Response(JSON.stringify({
        items: [{
          id: 'run-1',
          jobId: 'job-cancel',
          jobName: '文档快照',
          kind: 'restic',
          trigger: 'manual',
          startedAt: '2026-12-29T05:00:00Z',
          finishedAt: '2026-12-29T05:00:01Z',
          durationMs: 1200,
          status: 'canceled',
          summary: '用户取消',
        }],
      }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    return new globalThis.Response(JSON.stringify({ volumes: [] }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      root.render(React.createElement(DataBackupPanel, { onToast: () => {} }));
      await flushMicrotasks();
    });
    const text = env.dom.window.document.body.textContent || '';
    const canceledMatches = text.match(/已取消/g) || [];
    assert.ok(canceledMatches.length >= 2, `Expected canceled badge in both job row and history, got: ${text}`);
    assert.match(text, /校验/);
  } finally {
    await act(async () => {
      root.unmount();
    });
    env.cleanup();
  }
});

test('UsersPanel requires confirmation before revoking a WebDAV app password', async () => {
  const { UsersPanel } = await loadModule('../src/components/UsersPanel.tsx');
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  let deleteCalls = 0;
  globalThis.fetch = async (url, init = {}) => {
    const s = String(url);
    if (s.includes('/api/auth/totp/status')) {
      return new globalThis.Response(JSON.stringify({ enabled: true, remainingRecoveryCodes: 8 }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (s.includes('/api/auth/webdav-passwords') && init.method === 'DELETE') {
      deleteCalls += 1;
      return new globalThis.Response(JSON.stringify({ ok: true }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (s.includes('/api/auth/webdav-passwords')) {
      return new globalThis.Response(JSON.stringify({ items: [{ id: 7, label: 'iPhone', createdAt: '2026-12-29T00:00:00Z' }] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (s.includes('/api/admin/users')) {
      return new globalThis.Response(JSON.stringify({ users: [{ id: 1, username: 'sean', role: 'admin', totpEnabled: true }] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    return new globalThis.Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } });
  };
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      root.render(React.createElement(UsersPanel, { currentUser: { id: 1, username: 'sean', role: 'admin' } }));
      await flushMicrotasks();
    });
    const revokeBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) => b.textContent?.trim() === '撤销');
    assert.ok(revokeBtn, 'Revoke button should be rendered');
    await act(async () => {
      revokeBtn.click();
    });
    assert.equal(deleteCalls, 0, 'Clicking revoke must open confirmation before calling DELETE');
    assert.match(env.dom.window.document.body.textContent || '', /撤销 WebDAV 应用密码/);
  } finally {
    await act(async () => {
      root.unmount();
    });
    env.cleanup();
  }
});

test('WorkspaceBackupsPanel shows loading copy before empty state', async () => {
  const { WorkspaceBackupsPanel } = await loadModule('../src/components/WorkspaceBackupsPanel.tsx');
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  let resolveFetch;
  globalThis.fetch = () => new Promise((r) => { resolveFetch = r; });
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      root.render(React.createElement(WorkspaceBackupsPanel));
    });
    assert.match(env.dom.window.document.body.textContent || '', /正在加载工作台备份/);
    assert.doesNotMatch(env.dom.window.document.body.textContent || '', /暂无工作台备份/);
    await act(async () => {
      resolveFetch(new globalThis.Response('[]', { status: 200, headers: { 'Content-Type': 'application/json' } }));
      await flushMicrotasks();
    });
    assert.match(env.dom.window.document.body.textContent || '', /暂无工作台备份/);
  } finally {
    await act(async () => {
      root.unmount();
    });
    env.cleanup();
  }
});

test('BackupView and UpsView render standalone WindowSidebarLayout tabs', async () => {
  const { BackupView } = await loadModule('../src/components/BackupView.tsx');
  const { UpsView } = await loadModule('../src/components/UpsView.tsx');
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  globalThis.fetch = async (url) => {
    const s = String(url);
    if (s.includes('/ups/status')) {
      return new globalThis.Response(JSON.stringify({
        settings: { enabled: false, upsName: 'ups', host: '127.0.0.1', port: 3493, pollSeconds: 15, lowBatteryPct: 25, criticalBatteryPct: 15, autoShutdown: false, shutdownDelaySec: 60 },
        reading: { state: 'disabled' },
        upscReady: true,
        autoShutdownArmed: false,
      }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (s.includes('/api/harbordesk/backups')) {
      return new globalThis.Response('[]', { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (s.includes('/data-backups/status')) {
      return new globalThis.Response(JSON.stringify({ resticReady: true, rcloneReady: true, jobCount: 0, enabledCount: 0, runningJobIds: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    return new globalThis.Response(JSON.stringify({ items: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  };
  const root = createRoot(env.dom.window.document.getElementById('root'));
  try {
    await act(async () => {
      root.render(React.createElement(BackupView, { onToast: () => {} }));
      await flushMicrotasks();
    });
    assert.match(env.dom.window.document.body.textContent || '', /用户数据备份/);
    assert.doesNotMatch(env.dom.window.document.body.textContent || '', /工作台备份/);
    await act(async () => {
      root.render(React.createElement(UpsView, { onToast: () => {} }));
      await flushMicrotasks();
    });
    assert.match(env.dom.window.document.body.textContent || '', /实时状态/);
    assert.match(env.dom.window.document.body.textContent || '', /保护策略/);
  } finally {
    await act(async () => {
      root.unmount();
    });
    env.cleanup();
  }
});
