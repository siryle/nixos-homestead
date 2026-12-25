import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';

const require = createRequire(import.meta.url);

async function loadModule(relPath) {
  const { outputFiles } = await build({
    entryPoints: [new URL(relPath, import.meta.url).pathname.replace(/^\/([A-Z]:)/i, '$1')],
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
  new Function('require', 'module', 'exports', outputFiles[0].text)(require, mod, mod.exports);
  return mod.exports;
}

function withDom(fn) {
  return async () => {
    const dom = new JSDOM('<div id="root"></div>', { url: 'http://nas.test', pretendToBeVisual: true });
    const prev = {};
    for (const k of ['window', 'document', 'HTMLElement', 'localStorage', 'Event', 'CustomEvent']) {
      prev[k] = globalThis[k];
      globalThis[k] = dom.window[k];
    }
    globalThis.IS_REACT_ACT_ENVIRONMENT = true;
    const { createRoot } = await import('react-dom/client');
    const root = createRoot(document.getElementById('root'));
    try {
      await fn(root);
    } finally {
      await act(async () => root.unmount());
      dom.window.close();
      for (const k of Object.keys(prev)) {
        if (prev[k] === undefined) delete globalThis[k];
        else globalThis[k] = prev[k];
      }
    }
  };
}

test('format.ts consolidates binary byte, speed, rate, and time formatting', async () => {
  const { formatBytes, formatSpeed, formatRate, formatTime } = await loadModule('../src/lib/format.ts');
  assert.equal(formatBytes(0), '0 B');
  assert.equal(formatBytes(0, { zero: '—' }), '—');
  assert.equal(formatBytes(512), '512 B');
  assert.equal(formatBytes(1024), '1.0 KB');
  assert.equal(formatBytes(2048, { compact: true }), '2.0 KB');
  assert.equal(formatBytes(1024 * 1024 * 2.5), '2.5 MB');
  assert.equal(formatBytes(1024 ** 3 * 1.25), '1.25 GB');

  assert.deepEqual(formatSpeed(0), { value: '0', unit: 'KB/s' });
  assert.deepEqual(formatSpeed(2048), { value: '2.0', unit: 'KB/s' });
  assert.equal(formatRate(0), '0 B/s');
  assert.equal(formatRate(2048), '2 KB/s');
  assert.equal(formatRate(2 * 1024 * 1024), '2.0 MB/s');

  assert.equal(formatTime(''), '—');
  assert.match(formatTime(1700000000), /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
  assert.equal(formatTime('invalid'), 'invalid');
});

test('desktopPrefs deduplicates and reorders pins and persists theme/wallpaper', withDom(async () => {
  const {
    dedupePins,
    reorderPins,
    loadDesktopPins,
    DESKTOP_PINS_KEY,
    loadWallpaper,
    saveWallpaper,
    resolveIsDark,
    WALLPAPER_PRESETS,
  } = await loadModule('../src/lib/desktopPrefs.ts');

  assert.deepEqual(dedupePins(['files', 'stacks', 'files', 'logs']), ['files', 'stacks', 'logs']);
  assert.deepEqual(reorderPins(['a', 'b', 'c', 'd'], 'c', 'a'), ['c', 'a', 'b', 'd']);
  assert.deepEqual(reorderPins(['a', 'b', 'c'], 'a', 'c'), ['b', 'c', 'a']);
  assert.deepEqual(reorderPins(['a', 'b'], 'missing', 'a'), ['a', 'b']);

  window.localStorage.setItem(DESKTOP_PINS_KEY, JSON.stringify(['files', 'files', 'settings']));
  assert.deepEqual(loadDesktopPins(['disks']), ['files', 'settings']);

  assert.equal(WALLPAPER_PRESETS.length, 4);
  assert.equal(loadWallpaper(), 'silk');
  saveWallpaper('aurora');
  assert.equal(loadWallpaper(), 'aurora');
  window.localStorage.setItem('harbordesk-wallpaper', 'unknown-id');
  assert.equal(loadWallpaper(), 'silk');

  assert.equal(resolveIsDark('dark', false), true);
  assert.equal(resolveIsDark('light', true), false);
  assert.equal(resolveIsDark('system', true), true);
  assert.equal(resolveIsDark('system', false), false);
}));

test('DesktopWindow uses role=region, keeps minimized content mounted, and avoids modal dialog selector', withDom(async (root) => {
  const { DesktopWindow } = await loadModule('../src/components/desktop/DesktopWindow.tsx');
  const win = {
    id: 'terminal',
    title: '本地终端',
    maximized: true,
    minimized: false,
    zIndex: 101,
    x: 40,
    y: 50,
    w: 800,
    h: 500,
  };
  await act(async () =>
    root.render(
      React.createElement(
        DesktopWindow,
        {
          win,
          focused: true,
          onFocus: () => {},
          onMinimize: () => {},
          onToggleMaximize: () => {},
          onClose: () => {},
          onMove: () => {},
          onResize: () => {},
        },
        React.createElement('div', { 'data-testid': 'pty-node' }, 'alive'),
      ),
    ),
  );
  assert.equal(document.querySelector('[role="dialog"][aria-modal="true"]'), null);
  const region = document.querySelector('[role="region"][data-window-id="terminal"]');
  assert.ok(region);
  assert.equal(region.getAttribute('aria-hidden'), null);

  await act(async () =>
    root.render(
      React.createElement(
        DesktopWindow,
        {
          win: { ...win, minimized: true },
          focused: false,
          onFocus: () => {},
          onMinimize: () => {},
          onToggleMaximize: () => {},
          onClose: () => {},
          onMove: () => {},
          onResize: () => {},
        },
        React.createElement('div', { 'data-testid': 'pty-node' }, 'alive'),
      ),
    ),
  );
  assert.ok(document.querySelector('[data-testid="pty-node"]'), 'Minimized window child must remain mounted');
  assert.equal(region.getAttribute('aria-hidden'), 'true');
  assert.equal(region.hasAttribute('inert'), true);
}));

test('filterCommandItems matches apps, open windows, stacks, scripts, and settings sections', async () => {
  const { filterCommandItems } = await loadModule('../src/components/FileSearchModal.tsx');
  const items = [
    { id: 'app:files', group: 'app', title: '文件空间', subtitle: '打开应用', keywords: 'files webdav' },
    { id: 'win:terminal', group: 'window', title: '本地终端', subtitle: '切换至此窗口' },
    { id: 'stack:immich', group: 'stack', title: 'immich', subtitle: '应用栈 · 运行中', keywords: 'photos' },
    { id: 'script:s1', group: 'script', title: '夜间备份', subtitle: '用户脚本', keywords: 'cron backup' },
    { id: 'settings:appearance', group: 'settings', title: '外观与桌面', subtitle: '控制面板 · 主题、壁纸与桌面布局', keywords: 'theme wallpaper silk' },
  ];
  assert.equal(filterCommandItems(items, '').length, 5);
  assert.deepEqual(filterCommandItems(items, 'wallpaper').map((i) => i.id), ['settings:appearance']);
  assert.deepEqual(filterCommandItems(items, 'IMMICH').map((i) => i.id), ['stack:immich']);
  assert.deepEqual(filterCommandItems(items, '备份').map((i) => i.id), ['script:s1']);
  assert.deepEqual(filterCommandItems(items, '终端').map((i) => i.id), ['win:terminal']);
  assert.equal(filterCommandItems(items, 'nonexistent-xyz').length, 0);
});

test('Modal renders through a portal on document.body at z-[900] and handles Escape close', withDom(async (root) => {
  const { Modal } = await loadModule('../src/components/Modal.tsx');
  let closed = false;
  await act(async () =>
    root.render(
      React.createElement(
        Modal,
        {
          title: '测试弹窗',
          onClose: () => {
            closed = true;
          },
        },
        React.createElement('button', { type: 'button' }, '确认'),
      ),
    ),
  );
  const dialog = document.querySelector('[role="dialog"][aria-modal="true"]');
  assert.ok(dialog);
  // Portal must be attached directly under document.body, outside #root
  assert.equal(document.getElementById('root').contains(dialog), false);
  assert.equal(document.body.contains(dialog), true);
  assert.match(dialog.parentElement.className, /z-\[900\]/);

  await act(async () => {
    window.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  });
  assert.equal(closed, true);
}));

test('layoutMode prefs default to desktop, validate values, and persist sidebar mode', withDom(async () => {
  const { LAYOUT_MODE_KEY, isLayoutMode, loadLayoutMode, saveLayoutMode } = await loadModule('../src/lib/desktopPrefs.ts');
  assert.equal(isLayoutMode('desktop'), true);
  assert.equal(isLayoutMode('sidebar'), true);
  assert.equal(isLayoutMode('invalid'), false);
  assert.equal(loadLayoutMode(), 'desktop');

  saveLayoutMode('sidebar');
  assert.equal(window.localStorage.getItem(LAYOUT_MODE_KEY), 'sidebar');
  assert.equal(loadLayoutMode(), 'sidebar');

  window.localStorage.setItem(LAYOUT_MODE_KEY, 'unknown');
  assert.equal(loadLayoutMode(), 'desktop');
}));

test('ClassicSidebarShell keeps a single 文件空间 entry and omits desktop switch button', withDom(async (root) => {
  const { ClassicSidebarShell } = await loadModule('../src/components/ClassicSidebarShell.tsx');
  const navigated = [];
  await act(async () =>
    root.render(
      React.createElement(
        ClassicSidebarShell,
        {
          activePage: 'files',
          isAdmin: true,
          isDemo: false,
          status: { app: 'HarborDesk', version: '1.1.9', mode: 'integrated', demo: false },
          snapshot: null,
          storagePools: [],
          activeTaskCount: 2,
          authUser: { id: 1, username: 'admin', role: 'admin' },
          avatarVer: 1,
          avatarMissing: true,
          onAvatarError: () => {},
          onNavigate: (p) => navigated.push(p),
          onOpenSearch: () => {},
          onLogout: () => {},
        },
        React.createElement('div', { 'data-testid': 'classic-body' }, 'content'),
      ),
    ),
  );
  const nav = document.querySelector('nav[aria-label="经典侧栏导航"]');
  assert.ok(nav);
  const labels = Array.from(nav.querySelectorAll('button')).map((b) => b.textContent?.trim() ?? '');
  assert.equal(labels.filter((t) => t.includes('文件空间')).length, 1);
  assert.equal(labels.some((t) => t.includes('星标收藏') || t.includes('外链分享') || t.includes('回收站')), false);
  assert.equal(document.body.textContent?.includes('切换到桌面模式'), false);

  const settingsBtn = Array.from(nav.querySelectorAll('button')).find((b) => b.textContent?.includes('控制面板'));
  assert.ok(settingsBtn);
  await act(async () => settingsBtn.click());
  assert.deepEqual(navigated, ['settings']);
}));

test('index.css defines Plan A horizontal submenu override under .hd-classic-shell', async () => {
  const fs = await import('node:fs');
  const css = fs.readFileSync(new URL('../src/index.css', import.meta.url), 'utf8');
  assert.match(css, /\.hd-classic-shell\s+\.hd-win-body-layout\s*\{[^}]*flex-direction:\s*column/);
  assert.match(css, /\.hd-classic-shell\s+\.hd-win-sidebar\s*\{[^}]*flex-direction:\s*row/);
  assert.match(css, /\.hd-nav-active\s*\{/);
});
