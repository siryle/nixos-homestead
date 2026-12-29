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
    const { StacksView } = await loadModule(
      '../src/components/StacksView.tsx',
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
      containers: [
        { id: 'c1', name: 'media', image: 'nginx:latest', state: 'running', stack: 'media' },
      ],
      stacks: [{ name: 'media', status: 'running', services: '1/1', cpu: '0%', mem: '1 MB', port: 0, hasUpdate: false, blacklisted: false, desc: '', tint: '' }],
      images: [],
      volumes: [],
      networks: [],
      unusedVols: [],
      registries: [],
      automation,
      onClearInitialEditor: () => {},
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
      root.render(React.createElement(StacksView, makeProps(initialAuto)));
    });
    const maintTab = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.trim() === '镜像维护',
    );
    assert.ok(maintTab, '镜像维护 tab should exist in StacksView');
    await act(async () => maintTab.click());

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
          StacksView,
          makeProps({ ...initialAuto, blacklist: [] }),
        ),
      );
    });
    assert.match(document.body.textContent, /media/, 'unsaved blacklist edit should survive same-value poll');

    // Simulate poll returning DIFFERENT server value while user still has unsaved edits.
    await act(async () => {
      root.render(
        React.createElement(
          StacksView,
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

function relativeLuminance(hex) {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex.trim());
  assert.ok(m, `Expected hex color, got ${hex}`);
  const ch = [m[1], m[2], m[3]].map((s) => {
    const v = parseInt(s, 16) / 255;
    return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
}

function contrastRatio(hexA, hexB) {
  const l1 = relativeLuminance(hexA);
  const l2 = relativeLuminance(hexB);
  const [hi, lo] = l1 >= l2 ? [l1, l2] : [l2, l1];
  return (hi + 0.05) / (lo + 0.05);
}

test('CSS tokens define WCAG-compliant --danger-btn and SystemUpdateView drops --surface-1', async () => {
  const fs = await import('node:fs');
  const css = fs.readFileSync(
    new URL('../src/index.css', import.meta.url),
    'utf8',
  );
  const rootMatch = /:root\s*\{([\s\S]*?)\n\}/.exec(css);
  const darkMatch = /\[data-theme="dark"\]\s*\{([\s\S]*?)\n\}/.exec(css);
  assert.ok(rootMatch && darkMatch, 'root and dark token blocks must exist');

  for (const [label, block] of [
    ['light', rootMatch[1]],
    ['dark', darkMatch[1]],
  ]) {
    const btn = /--danger-btn:\s*(#[0-9a-f]{6})/i.exec(block);
    const hover = /--danger-btn-hover:\s*(#[0-9a-f]{6})/i.exec(block);
    assert.ok(btn, `${label} --danger-btn token must exist`);
    assert.ok(hover, `${label} --danger-btn-hover token must exist`);
    assert.ok(
      contrastRatio('#ffffff', btn[1]) >= 4.5,
      `${label} --danger-btn (${btn[1]}) must achieve >= 4.5:1 with white text`,
    );
    assert.ok(
      contrastRatio('#ffffff', hover[1]) >= 4.5,
      `${label} --danger-btn-hover (${hover[1]}) must achieve >= 4.5:1 with white text`,
    );
  }

  const sysUpdate = fs.readFileSync(
    new URL('../src/components/SystemUpdateView.tsx', import.meta.url),
    'utf8',
  );
  assert.doesNotMatch(sysUpdate, /--surface-1/, '--surface-1 must be removed');
  assert.match(sysUpdate, /AbortController/, 'SystemUpdateView must guard requests with AbortController');
});

test('useVirtualList resets scrollTop when resetKey changes and computeVirtualWindow applies headerOffset', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const { computeVirtualWindow, useVirtualList } = await loadModule(
      '../src/lib/useVirtualList.ts',
    );
    const items = Array.from({ length: 200 }, (_, i) => i);

    const w0 = computeVirtualWindow({
      totalCount: 200,
      rowHeight: 40,
      scrollTop: 80,
      viewportHeight: 400,
      overscan: 0,
      threshold: 80,
      headerOffset: 80,
    });
    assert.equal(w0.startIndex, 0, 'scrollTop equal to headerOffset must start at row 0');

    const w1 = computeVirtualWindow({
      totalCount: 200,
      rowHeight: 40,
      scrollTop: 280,
      viewportHeight: 400,
      overscan: 0,
      threshold: 80,
      headerOffset: 80,
    });
    assert.equal(w1.startIndex, 5, 'scrollTop 280 with 80px headerOffset must start at row 5');

    let latestRef = null;
    function Harness({ resetKey }) {
      const vl = useVirtualList(items, { rowHeight: 40, resetKey });
      latestRef = vl.containerRef;
      return React.createElement(
        'div',
        { ref: vl.containerRef, style: { height: '400px', overflow: 'auto' } },
        vl.visibleItems.map((n) => React.createElement('div', { key: n }, String(n))),
      );
    }

    await act(async () => {
      root.render(React.createElement(Harness, { resetKey: 'a' }));
    });
    latestRef.current.scrollTop = 500;
    assert.equal(latestRef.current.scrollTop, 500);

    await act(async () => {
      root.render(React.createElement(Harness, { resetKey: 'b' }));
    });
    assert.equal(latestRef.current.scrollTop, 0, 'scrollTop must reset to 0 on resetKey change');
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('LocalTerminalView guards zero-size fit and transitions connecting -> disconnected on close', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  let fitCalls = 0;
  let lastWs = null;

  class MockResizeObserver {
    observe() {}
    disconnect() {}
  }
  class MockWebSocket {
    static OPEN = 1;
    constructor() {
      this.readyState = 0;
      lastWs = this;
    }
    send() {}
    close() {}
  }
  const prevRO = globalThis.ResizeObserver;
  const prevWS = globalThis.WebSocket;
  globalThis.ResizeObserver = MockResizeObserver;
  globalThis.WebSocket = MockWebSocket;

  try {
    const { outputFiles } = await build({
      entryPoints: [
        new URL('../src/components/LocalTerminalView.tsx', import.meta.url).pathname.replace(/^\/([A-Z]:)/i, '$1'),
      ],
      bundle: true,
      write: false,
      format: 'cjs',
      platform: 'node',
      jsx: 'automatic',
      external: ['react', 'react-dom', 'react/jsx-runtime', 'lucide-react'],
      plugins: [
        {
          name: 'mock-xterm',
          setup(b) {
            b.onLoad({ filter: /\.css$/ }, () => ({ contents: '', loader: 'js' }));
            b.onResolve({ filter: /^@xterm\// }, (args) => ({ path: args.path, namespace: 'mock-xterm' }));
            b.onLoad({ filter: /.*/, namespace: 'mock-xterm' }, (args) => {
              if (args.path === '@xterm/addon-fit') {
                return {
                  contents: `exports.FitAddon = class { fit() { globalThis.__mockFitCalls++; } };`,
                  loader: 'js',
                };
              }
              return {
                contents: `exports.Terminal = class {
                  constructor() { this.cols = 80; this.rows = 24; this.buffer = { active: { type: 'normal', viewportY: 0, getNullCell: () => ({}), getLine: () => null } }; }
                  loadAddon() {}
                  open() {}
                  onRender() { return { dispose() {} }; }
                  onWriteParsed() { return { dispose() {} }; }
                  onScroll() { return { dispose() {} }; }
                  onResize() { return { dispose() {} }; }
                  onData() { return { dispose() {} }; }
                  write() {}
                  writeln() {}
                  focus() {}
                  clear() {}
                  dispose() {}
                };`,
                loader: 'js',
              };
            });
          },
        },
      ],
    });
    globalThis.__mockFitCalls = 0;
    const mod = { exports: {} };
    new Function('require', 'module', 'exports', outputFiles[0].text)(require, mod, mod.exports);

    await act(async () => {
      root.render(React.createElement(mod.exports.LocalTerminalView));
    });
    fitCalls = globalThis.__mockFitCalls;
    assert.equal(fitCalls, 0, 'fit.fit() must not run while host has zero dimensions');
    assert.match(document.body.textContent, /连接中/);

    assert.ok(lastWs, 'WebSocket should be instantiated');
    await act(async () => {
      lastWs.onclose();
    });
    assert.match(
      document.body.textContent,
      /已断开/,
      'closing during connecting must transition to disconnected',
    );
  } finally {
    delete globalThis.__mockFitCalls;
    globalThis.ResizeObserver = prevRO;
    globalThis.WebSocket = prevWS;
    await act(async () => root.unmount());
    env.restore();
  }
});

test('FileSearchModal preserves activeIdx when async file results arrive and scrolls on ArrowDown', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    let resolveSearch;
    globalThis.fetch = (url) => {
      if (String(url).includes('/api/search')) {
        return new Promise((resolve) => {
          resolveSearch = () =>
            resolve(
              new Response(
                JSON.stringify({
                  items: [
                    { mountId: 1, name: 'report-1.txt', relPath: 'report-1.txt', isDir: false, size: 12 },
                    { mountId: 1, name: 'report-2.txt', relPath: 'report-2.txt', isDir: false, size: 24 },
                  ],
                }),
                { status: 200, headers: { 'Content-Type': 'application/json' } },
              ),
            );
        });
      }
      return Promise.resolve(
        new Response(JSON.stringify([]), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );
    };

    const scrolled = [];
    env.dom.window.Element.prototype.scrollIntoView = function (opts) {
      scrolled.push({ idx: this.getAttribute('data-active-idx'), opts });
    };

    const { FileSearchModal } = await loadModule('../src/components/FileSearchModal.tsx');
    await act(async () => {
      root.render(
        React.createElement(FileSearchModal, {
          mounts: [{ id: '1', name: 'Media', type: 'local', access: 'rw' }],
          isAdmin: false,
          isDemo: false,
          commands: [
            { id: 'c1', group: 'action', title: 'Alpha cmd', subtitle: 'first', keywords: 'x' },
            { id: 'c2', group: 'action', title: 'Beta cmd', subtitle: 'second', keywords: 'x' },
          ],
          onClose: () => {},
          onNavigate: () => {},
          onAction: async () => {},
          onToast: () => {},
          onOpenStackEditor: () => {},
          onShare: () => {},
        }),
      );
      await flush();
    });

    const input = document.querySelector('input[aria-label="全局搜索关键词"]');
    await act(async () => {
      setInputValue(input, 'x');
      input.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    });
    const activeBefore = document.querySelector('[role="option"][aria-selected="true"]');
    assert.equal(activeBefore?.getAttribute('data-active-idx'), '1');
    assert.ok(scrolled.some((s) => s.idx === '1' && s.opts?.block === 'nearest'));

    // Wait for debounce timer (200ms) and resolve async search.
    await act(async () => {
      await new Promise((r) => setTimeout(r, 230));
    });
    assert.ok(resolveSearch, 'debounced search request should have started');
    await act(async () => {
      resolveSearch();
      await flush();
      await flush();
    });

    const activeAfter = document.querySelector('[role="option"][aria-selected="true"]');
    assert.equal(
      activeAfter?.getAttribute('data-active-idx'),
      '1',
      'async search results arriving must not reset activeIdx back to 0',
    );
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('QuickLookModal uses generic file glyph for non-video fallback, scales image dimensions, and sets aria-labels', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const { QuickLookModal } = await loadModule('../src/components/QuickLookModal.tsx');
    const zipItem = {
      id: '1::archive.zip',
      mount: '1',
      folder: '',
      name: 'archive.zip',
      kind: 'archive',
      cat: 'archive',
      size: '10 MB',
      mtime: '',
      perm: 'RO',
    };
    const imgItem = {
      id: '1::photo.png',
      mount: '1',
      folder: '',
      name: 'photo.png',
      kind: 'img',
      cat: 'media',
      size: '1 MB',
      mtime: '',
      perm: 'RO',
      rawUrl: '/api/files/raw?mountId=1&path=photo.png',
    };

    await act(async () => {
      root.render(
        React.createElement(QuickLookModal, {
          item: zipItem,
          siblings: [zipItem, imgItem],
          onClose: () => {},
          onSelect: () => {},
          onSave: async () => {},
          onOpenStackEditor: () => {},
          onToast: () => {},
        }),
      );
    });
    assert.match(document.body.textContent, /ZIP/);
    assert.doesNotMatch(document.body.textContent, /演示媒体预览/);
    assert.ok(
      document.querySelector('button[aria-label="关闭文件信息"]'),
      'info drawer close button must have aria-label',
    );

    await act(async () => {
      root.render(
        React.createElement(QuickLookModal, {
          item: imgItem,
          siblings: [zipItem, imgItem],
          onClose: () => {},
          onSelect: () => {},
          onSave: async () => {},
          onOpenStackEditor: () => {},
          onToast: () => {},
        }),
      );
    });
    const zoomIn = document.querySelector('button[aria-label="放大图片"]');
    const zoomOut = document.querySelector('button[aria-label="缩小图片"]');
    assert.ok(zoomIn && zoomOut, 'zoom buttons must have aria-labels');
    await act(async () => zoomIn.click());
    const img = document.querySelector('img[alt="photo.png"]');
    assert.equal(img?.style.width, '125%', 'zoom must adjust rendered width instead of transform scale');
    assert.equal(img?.style.transform, '', 'zoom must not use transform: scale');
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('NotificationsPanel defaults all channels collapsed, expands on toggle, and registers beforeunload when dirty', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    globalThis.fetch = async (url) => {
      if (String(url).includes('/history')) {
        return new Response(JSON.stringify({ items: [] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(
        JSON.stringify({
          enabled: true,
          cooldownMinutes: 30,
          tempThresholdC: 55,
          diskFreePctThreshold: 10,
          events: { smart: true, temp: true, diskSpace: true, container: true, backup: true, imageUpdate: true, nixosUpgrade: true, ups: true },
          webhook: { enabled: false, url: '' },
          wecom: { enabled: false, corpId: '', agentId: 0, hasSecret: false, toUser: '@all', msgType: 'text', apiBaseUrl: 'https://qyapi.weixin.qq.com' },
          telegram: { enabled: true, chatId: '12345', hasBotToken: true },
          smtp: { enabled: false, host: '', port: 587, tlsMode: 'starttls', username: '', from: '', to: '' },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    };

    const { NotificationsPanel } = await loadModule('../src/components/NotificationsPanel.tsx');
    await act(async () => {
      root.render(React.createElement(NotificationsPanel, { onToast: () => {} }));
      await flush();
      await flush();
    });

    assert.equal(
      document.querySelector('input[aria-label="Telegram Chat ID"]'),
      null,
      'all notification channels should stay collapsed on initial load',
    );
    assert.equal(
      document.querySelector('input[aria-label="Webhook URL"]'),
      null,
      'disabled Webhook channel should stay collapsed',
    );

    // Checking "启用" on a collapsed channel should expand it immediately.
    const webhookEnable = document.querySelector('input[aria-label="启用 Webhook"]');
    assert.ok(webhookEnable);
    await act(async () => {
      webhookEnable.click();
      await flush();
    });
    assert.ok(
      document.querySelector('input[aria-label="Webhook URL"]'),
      'enabling a collapsed channel should expand its config card',
    );

    const evt = new window.Event('beforeunload', { cancelable: true });
    window.dispatchEvent(evt);
    assert.equal(evt.defaultPrevented, true, 'dirty panel must prevent beforeunload');
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('StackCard renders clickable title with update/blacklist indicators and modal cancel buttons disable while busy', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const { StackCard } = await loadModule('../src/components/stacks/StackCard.tsx');
    let opened = 0;
    await act(async () => {
      root.render(
        React.createElement(StackCard, {
          stack: {
            name: 'jellyfin',
            desc: 'Media server',
            status: 'running',
            services: 1,
            cpu: '2%',
            mem: '512 MB',
            port: 8096,
            hasUpdate: true,
            blacklisted: true,
            tint: '',
            composeYaml: '',
          },
          onOpen: () => {
            opened += 1;
          },
          actions: React.createElement('div'),
        }),
      );
    });
    const titleBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === 'jellyfin',
    );
    assert.ok(titleBtn, 'StackCard title should be clickable button when onOpen is provided');
    await act(async () => titleBtn.click());
    assert.equal(opened, 1);
    assert.match(document.body.textContent, /有更新/);
    assert.match(document.body.textContent, /已排除自动更新/);

    const fs = await import('node:fs');
    for (const rel of [
      '../src/components/StacksView.tsx',
      '../src/components/NetworkView.tsx',
      '../src/components/SmbView.tsx',
    ]) {
      const src = fs.readFileSync(new URL(rel, import.meta.url), 'utf8');
      const buttons = src.split('<button').slice(1);
      const hasGuardedCancel = buttons.some((chunk) => {
        const end = chunk.search(/>\s*取消\s*<\/button>/);
        if (end === -1) return false;
        const attrs = chunk.slice(0, end);
        return /disabled=\{(?:confirmBusy|saving)\}/.test(attrs);
      });
      assert.ok(hasGuardedCancel, `${rel} cancel button must disable while busy`);
    }
    const stacksSrc = fs.readFileSync(
      new URL('../src/components/StacksView.tsx', import.meta.url),
      'utf8',
    );
    assert.match(stacksSrc, /暂无匹配的应用栈/, 'StacksView must show empty state when filtered is empty');
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('FilesView switches between files, trash, and shares without Rules-of-Hooks crash', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const { FilesView } = await loadModule('../src/components/FilesView.tsx');
    const baseProps = {
      live: false,
      mounts: [{ id: 'data', name: '数据', type: 'local', path: '/data', used: '1 GB', total: '10 GB', perm: 'RW' }],
      files: [],
      shares: [],
      trash: [{ id: 't1', name: 'deleted.png', mount: 'data', size: '12 KB', deleted: '2026-12-27' }],
      initialMount: 'data',
      onAction: async () => 'ok',
      onOpenStackEditor: () => {},
      onToast: () => {},
    };
    await act(async () => {
      root.render(React.createElement(FilesView, { ...baseProps, page: 'files' }));
      await flush();
    });
    const clickNav = (label) =>
      Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.includes(label));

    const trashBtn = clickNav('回收站');
    assert.ok(trashBtn, 'Trash nav button must exist');
    await act(async () => {
      trashBtn.click();
      await flush();
    });
    assert.match(document.body.textContent, /deleted\.png/);

    const sharesBtn = clickNav('外链分享');
    assert.ok(sharesBtn, 'Shares nav button must exist');
    await act(async () => {
      sharesBtn.click();
      await flush();
    });
    assert.match(document.body.textContent, /外链分享/);

    const dataBtn = clickNav('数据');
    assert.ok(dataBtn, 'Mount nav button must exist');
    await act(async () => {
      dataBtn.click();
      await flush();
    });
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});
