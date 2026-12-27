import { test } from 'node:test';
import assert from 'node:assert/strict';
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
    external: ['react', 'react-dom', 'react/jsx-runtime', 'lucide-react'],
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
    'AbortController',
    'Headers',
    'FormData',
    'Response',
    'MutationObserver',
    'Range',
    'Window',
  ];
  const prev = {};
  for (const k of keys) {
    prev[k] = Object.getOwnPropertyDescriptor(globalThis, k);
    if (k === 'matchMedia') {
      Object.defineProperty(globalThis, k, {
        configurable: true,
        writable: true,
        value: () => ({
          matches: true,
          media: '',
          addEventListener: () => {},
          removeEventListener: () => {},
          addListener: () => {},
          removeListener: () => {},
        }),
      });
    } else if (k === 'navigator') {
      Object.defineProperty(globalThis, k, {
        configurable: true,
        writable: true,
        value: dom.window.navigator,
      });
    } else if (k in dom.window) {
      Object.defineProperty(globalThis, k, {
        configurable: true,
        writable: true,
        value: dom.window[k],
      });
    }
  }
  if (!dom.window.matchMedia) {
    dom.window.matchMedia = globalThis.matchMedia;
  }
  if (dom.window.Range && !dom.window.Range.prototype.getClientRects) {
    dom.window.Range.prototype.getClientRects = () => ({
      length: 0,
      item: () => null,
      [Symbol.iterator]: function* () {},
    });
  }
  if (dom.window.Range && !dom.window.Range.prototype.getBoundingClientRect) {
    dom.window.Range.prototype.getBoundingClientRect = () => ({
      x: 0, y: 0, top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0,
      toJSON: () => ({}),
    });
  }
  if (!dom.window.HTMLElement.prototype.getClientRects) {
    dom.window.HTMLElement.prototype.getClientRects = () => [];
  }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  return {
    dom,
    restore() {
      dom.window.close();
      for (const k of keys) {
        if (prev[k]) Object.defineProperty(globalThis, k, prev[k]);
        else delete globalThis[k];
      }
    },
  };
}

function flush() {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

function setInputValue(input, value) {
  const proto =
    input.tagName === 'SELECT'
      ? window.HTMLSelectElement.prototype
      : window.HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, 'value').set;
  setter.call(input, value);
  input.dispatchEvent(new window.Event('input', { bubbles: true }));
  input.dispatchEvent(new window.Event('change', { bubbles: true }));
}

test('copyText falls back to textarea + execCommand when navigator.clipboard is undefined', async () => {
  const env = setupDom('http://10.10.10.10');
  try {
    Object.defineProperty(env.dom.window.navigator, 'clipboard', {
      configurable: true,
      value: undefined,
    });
    let copied = '';
    let called = 0;
    env.dom.window.document.execCommand = (cmd) => {
      assert.equal(cmd, 'copy');
      called += 1;
      const ta = env.dom.window.document.querySelector('textarea');
      assert.ok(ta, 'hidden textarea should exist during execCommand');
      copied = ta.value;
      return true;
    };
    const { copyText } = await loadModule('../src/lib/clipboard.ts');
    await copyText('http://10.10.10.10/s/abc');
    assert.equal(called, 1);
    assert.equal(copied, 'http://10.10.10.10/s/abc');
    assert.equal(env.dom.window.document.querySelector('textarea'), null);
  } finally {
    env.restore();
  }
});

test('SettingsView preserves unsaved automation draft across polls and guards concurrent saves', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const { SettingsView } = await loadModule(
      '../src/components/SettingsView.tsx',
    );
    let resolveSave;
    const calls = [];
    const onAction = (type, payload) => {
      calls.push({ type, payload });
      return new Promise((resolve) => {
        resolveSave = resolve;
      });
    };
    const makeProps = (automation) => ({
      live: true,
      isAdmin: true,
      currentUser: { id: 1, username: 'admin', role: 'admin' },
      status: null,
      containers: [
        { id: 'c1', name: 'media', image: 'nginx:latest', state: 'running', stack: 'media' },
      ],
      stacks: [{ name: 'media', status: 'running', services: '1/1', cpu: '0%', mem: '1 MB', port: 0, hasUpdate: false, blacklisted: false, desc: '', tint: '' }],
      mounts: [],
      registries: [],
      automation,
      initialTab: 'resources',
      onRefreshStatus: () => {},
      onAction,
      onToast: () => {},
    });

    const initialAuto = {
      hostLabel: 'homeserver',
      backupSchedule: 'off',
      updateCheckSchedule: 'off',
      autoUpdateSchedule: 'off',
      blacklist: [],
    };
    await act(async () => {
      root.render(React.createElement(SettingsView, makeProps(initialAuto)));
    });

    // Open blacklist picker and toggle 'media' so draft diverges from saved automation.
    const pickBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.trim() === '添加',
    );
    assert.ok(pickBtn, 'blacklist picker button should be rendered');
    await act(async () => pickBtn.click());
    const checkbox = document.querySelector('[role="dialog"] input[type="checkbox"]');
    assert.ok(checkbox, 'stack blacklist checkbox should exist');
    await act(async () => checkbox.click());
    const confirmBtn = Array.from(
      document.querySelectorAll('[role="dialog"] button'),
    ).find((b) => b.textContent?.includes('完成') || b.textContent?.includes('确定') || b.textContent?.includes('关闭'));
    if (confirmBtn) await act(async () => confirmBtn.click());

    assert.match(document.body.textContent, /media/);

    // Simulate 15s poll returning a brand-new object reference (same values).
    await act(async () => {
      root.render(
        React.createElement(
          SettingsView,
          makeProps({ ...initialAuto, blacklist: [] }),
        ),
      );
    });
    assert.match(document.body.textContent, /media/, 'unsaved blacklist edit should survive same-value poll');

    // Simulate poll returning DIFFERENT server value while user still has unsaved edits.
    await act(async () => {
      root.render(
        React.createElement(
          SettingsView,
          makeProps({ ...initialAuto, updateCheckSchedule: 'daily', blacklist: [] }),
        ),
      );
    });
    assert.match(document.body.textContent, /media/, 'unsaved blacklist edit should survive changed poll');

    // Double-click Save: only one concurrent PUT should fire.
    const saveBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('保存策略'),
    );
    assert.ok(saveBtn, 'save strategy button should exist');
    await act(async () => {
      saveBtn.click();
    });
    assert.equal(saveBtn.disabled, true);
    await act(async () => {
      saveBtn.click();
    });
    assert.equal(calls.length, 1);
    assert.deepEqual(calls[0].payload.blacklist, ['container:media']);

    await act(async () => {
      resolveSave();
      await flush();
    });
    assert.equal(saveBtn.disabled, false);
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('QuickLookModal clears stale content on item switch and preserves mdSourceMode after fetch', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    let resolveFetch;
    globalThis.fetch = () =>
      new Promise((resolve) => {
        resolveFetch = resolve;
      });
    const { QuickLookModal } = await loadModule(
      '../src/components/QuickLookModal.tsx',
    );
    const mdItem = {
      id: '1::a.md',
      mount: '1',
      folder: '',
      name: 'a.md',
      kind: 'md',
      cat: 'code',
      size: '10 B',
      mtime: '',
      perm: 'RO',
      rawUrl: '/api/files/raw?mountId=1&path=a.md',
      content: 'OLD_CONTENT',
    };
    const nextItem = {
      id: '1::b.md',
      mount: '1',
      folder: '',
      name: 'b.md',
      kind: 'md',
      cat: 'code',
      size: '20 B',
      mtime: '',
      perm: 'RO',
      rawUrl: '/api/files/raw?mountId=1&path=b.md',
    };
    const baseProps = {
      siblings: [mdItem, nextItem],
      onClose: () => {},
      onSelect: () => {},
      onSave: async () => {},
      onOpenStackEditor: () => {},
      onToast: () => {},
    };

    await act(async () => {
      root.render(React.createElement(QuickLookModal, { ...baseProps, item: mdItem }));
    });
    assert.match(document.body.textContent, /OLD_CONTENT/);

    // Switch to source mode BEFORE async fetch resolves.
    const srcBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.trim() === '源码',
    );
    assert.ok(srcBtn, 'markdown source toggle button should exist');
    await act(async () => {
      srcBtn.click();
      await flush();
    });
    assert.match(document.body.textContent, /只读预览/);

    // Resolve fetch for a.md — user must stay in source mode!
    await act(async () => {
      resolveFetch(
        new Response(JSON.stringify({ content: '# Loaded A' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );
      await flush();
      await flush();
    });
    assert.match(
      document.body.textContent,
      /只读预览/,
      'async content load must not kick user out of mdSourceMode',
    );

    // Switch item.id to b.md (no initial content): stale content must be cleared immediately.
    await act(async () => {
      root.render(React.createElement(QuickLookModal, { ...baseProps, item: nextItem }));
      await flush();
    });
    assert.doesNotMatch(document.body.textContent, /Loaded A/);
    assert.doesNotMatch(document.body.textContent, /OLD_CONTENT/);
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('SystemUpdateView renders action errors inside confirmation modal', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    globalThis.fetch = async (url, init) => {
      if (String(url).includes('/api/host/system/upgrade') && init?.method === 'POST') {
        return new Response(JSON.stringify({ error: 'dirty git worktree' }), {
          status: 409,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(
        JSON.stringify({
          helperConnected: true,
          actionReady: true,
          activeGen: 10,
          nixosVersion: '25.05',
          kernelVersion: '6.12',
          rootTotalBytes: 1000,
          rootFreeBytes: 500,
          uptimeSec: 3600,
          git: { isRepo: true, branch: 'main', commit: 'abc123', dirty: false },
          job: { status: 'idle', logTail: [] },
          power: { pending: false },
          generations: [{ number: 10, current: true, date: '2026-01-01T00:00:00Z' }],
          tools: { nvd: true },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    };
    const { SystemUpdateView } = await loadModule(
      '../src/components/SystemUpdateView.tsx',
    );
    await act(async () => {
      root.render(React.createElement(SystemUpdateView, { onToast: () => {} }));
      await flush();
    });

    const openModalBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('拉取更新并切换'),
    );
    assert.ok(openModalBtn);
    await act(async () => openModalBtn.click());

    const dialog = document.querySelector('[role="dialog"]');
    assert.ok(dialog);
    const input = dialog.querySelector('input');
    await act(async () => setInputValue(input, 'SWITCH'));

    const submitBtn = Array.from(dialog.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('确认执行'),
    );
    assert.ok(submitBtn);
    await act(async () => {
      submitBtn.click();
      await flush();
    });

    assert.match(
      dialog.textContent,
      /dirty git worktree/,
      'error should appear inside the open confirmation modal',
    );
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('PublicShareView shows explicit fallback on preview failure and guards unlock double-submit', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    let unlocked = false;
    let unlockCount = 0;
    let resolveUnlock;
    globalThis.fetch = async (url) => {
      const s = String(url);
      if (s.endsWith('/unlock')) {
        unlockCount += 1;
        return new Promise((resolve) => {
          resolveUnlock = () => {
            unlocked = true;
            resolve(
              new Response(JSON.stringify({ ok: true }), {
                status: 200,
                headers: { 'Content-Type': 'application/json' },
              }),
            );
          };
        });
      }
      if (s.includes('/raw?')) {
        return new Response('forbidden', { status: 403 });
      }
      return new Response(
        JSON.stringify({
          share: { name: 'notes.txt', isDir: false, allowDownload: false },
          unlocked,
          kind: 'code',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    };
    const { PublicShareView } = await loadModule(
      '../src/components/PublicShareView.tsx',
    );
    await act(async () => {
      root.render(React.createElement(PublicShareView, { token: 'tok1' }));
      await flush();
    });

    const form = document.querySelector('form');
    const btn = form.querySelector('button');
    const input = form.querySelector('input');
    await act(async () => setInputValue(input, '1234'));
    await act(async () => {
      form.dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }));
    });
    assert.equal(btn.disabled, true);
    await act(async () => {
      form.dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }));
    });
    assert.equal(unlockCount, 1, 'unlock form must guard against double-submit');

    await act(async () => {
      resolveUnlock();
      await flush();
      await flush();
    });
    assert.doesNotMatch(document.body.textContent, /正在读取…/);
    assert.match(document.body.textContent, /无法加载文件预览/);
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('renderMarkdownSafe forbids svg and math tags', async () => {
  const env = setupDom();
  try {
    const { renderMarkdownSafe } = await loadModule('../src/lib/markdown.ts');
    const html = renderMarkdownSafe(
      'ok\n\n<svg onload="alert(1)"><circle r="5"/></svg>\n\n<math><mi>x</mi></math>',
    );
    assert.doesNotMatch(html, /<svg|<math/i);
    assert.match(html, /ok/);
  } finally {
    env.restore();
  }
});

test('api request merges Headers cleanly without clobbering Content-Type', async () => {
  const env = setupDom();
  try {
    const seen = [];
    globalThis.fetch = async (url, init) => {
      seen.push({ url, headers: new Headers(init.headers), body: init.body });
      return new Response(JSON.stringify({ ok: true }), { status: 200 });
    };
    const { request } = await loadModule('../src/api.ts');
    await request('/api/text', {
      method: 'POST',
      headers: { 'Content-Type': 'text/plain', 'X-Custom': '1' },
      body: 'hello',
    });
    assert.equal(seen[0].headers.get('Content-Type'), 'text/plain');
    assert.equal(seen[0].headers.get('X-Custom'), '1');

    const fd = new FormData();
    fd.append('k', 'v');
    await request('/api/upload', { method: 'POST', body: fd });
    assert.equal(seen[1].headers.get('Content-Type'), null);

    await request('/api/json', { method: 'POST', body: '{}' });
    assert.equal(seen[2].headers.get('Content-Type'), 'application/json');
  } finally {
    env.restore();
  }
});

test('runLiveAction file.trash reports partial failure summary', async () => {
  const env = setupDom();
  try {
    globalThis.fetch = async (_url, init) => {
      const body = JSON.parse(init.body);
      if (body.paths[0] === 'bad.txt') {
        return new Response(JSON.stringify({ error: 'permission denied' }), {
          status: 403,
        });
      }
      return new Response(JSON.stringify({ ok: true }), { status: 200 });
    };
    const { runLiveAction } = await loadModule('../src/liveAdapter.ts');
    await assert.rejects(
      runLiveAction('file.trash', { ids: ['1::ok.txt', '1::bad.txt'] }),
      /部分删除失败（成功 1\/2）.*bad\.txt.*permission denied/,
    );
  } finally {
    env.restore();
  }
});
