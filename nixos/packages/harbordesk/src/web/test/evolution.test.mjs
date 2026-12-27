import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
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
    'location',
    'fetch',
    'AbortController',
    'Headers',
    'Response',
    'Window',
  ];
  const prev = {};
  for (const k of keys) {
    prev[k] = Object.getOwnPropertyDescriptor(globalThis, k);
    if (k === 'navigator') {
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
  return new Promise((resolve) => setTimeout(resolve, 10));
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

test('manifest.webmanifest registers PNG 192/512/maskable icons and webp wallpaper replaces jpg', () => {
  const publicDir = new URL('../public/', import.meta.url);
  const manifest = JSON.parse(
    fs.readFileSync(new URL('manifest.webmanifest', publicDir), 'utf8'),
  );
  const icons = manifest.icons ?? [];
  assert.ok(icons.some((i) => i.src === '/icon-192.png' && i.sizes === '192x192' && i.type === 'image/png'));
  assert.ok(icons.some((i) => i.src === '/icon-512.png' && i.sizes === '512x512' && i.type === 'image/png'));
  assert.ok(
    icons.some(
      (i) =>
        i.src === '/icon-maskable-512.png' &&
        i.sizes === '512x512' &&
        i.purpose === 'maskable',
    ),
  );
  assert.ok(icons.some((i) => i.src === '/favicon.svg' && i.sizes === 'any'));

  assert.equal(fs.existsSync(new URL('wallpaper-silk.webp', publicDir)), true);
  assert.equal(fs.existsSync(new URL('wallpaper-silk.jpg', publicDir)), false);

  const indexHtml = fs.readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  assert.match(indexHtml, /rel="apple-touch-icon"\s+href="\/icon-192\.png"/);
  assert.match(indexHtml, /rel="manifest"\s+href="\/manifest\.webmanifest"/);
  assert.match(indexHtml, /name="theme-color"/);
});

test('computeVirtualWindow slices 10,000 items into bounded window and skips small lists', async () => {
  const { computeVirtualWindow } = await loadModule('../src/lib/useVirtualList.ts');

  const small = computeVirtualWindow({
    totalCount: 40,
    rowHeight: 40,
    scrollTop: 500,
    viewportHeight: 400,
    overscan: 5,
    threshold: 80,
  });
  assert.equal(small.virtualized, false);
  assert.equal(small.startIndex, 0);
  assert.equal(small.endIndex, 40);
  assert.equal(small.paddingTop, 0);
  assert.equal(small.paddingBottom, 0);

  const huge = computeVirtualWindow({
    totalCount: 10000,
    rowHeight: 40,
    scrollTop: 4000,
    viewportHeight: 400,
    overscan: 5,
    threshold: 80,
  });
  assert.equal(huge.virtualized, true);
  assert.equal(huge.totalHeight, 400000);
  assert.equal(huge.startIndex, 95);
  assert.equal(huge.endIndex, 115);
  assert.equal(huge.paddingTop, 95 * 40);
  assert.equal(huge.paddingBottom, (10000 - 115) * 40);
  assert.ok(huge.endIndex - huge.startIndex <= 25);
});

test('NotificationsPanel loads masked settings, preserves secrets on empty save, and displays test results', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    let savedBody = null;
    const toasts = [];
    const baseSettings = {
      enabled: true,
      cooldownMinutes: 15,
      tempThresholdC: 52,
      diskFreePctThreshold: 12,
      events: {
        smart: true,
        temp: true,
        diskSpace: true,
        container: true,
        backup: true,
        imageUpdate: true,
        nixosUpgrade: false,
      },
      webhook: {
        enabled: true,
        url: 'https://hooks.example.com/nas',
        hasSecret: true,
      },
      ntfy: {
        enabled: false,
        serverUrl: 'https://ntfy.sh',
        topic: 'nas',
        hasToken: false,
      },
      telegram: { enabled: false, hasBotToken: true, chatId: '12345' },
      smtp: {
        enabled: false,
        host: 'smtp.example.com',
        port: 587,
        tlsMode: 'tls',
        username: 'nas',
        hasPassword: true,
        from: 'nas@example.com',
        to: 'admin@example.com',
      },
    };
    globalThis.fetch = async (url, init) => {
      const u = String(url);
      if (u.endsWith('/api/harbordesk/notifications/settings') && init?.method === 'PUT') {
        savedBody = JSON.parse(init.body);
        return new Response(JSON.stringify(baseSettings), { status: 200 });
      }
      if (u.endsWith('/api/harbordesk/notifications/settings')) {
        return new Response(JSON.stringify(baseSettings), { status: 200 });
      }
      if (u.endsWith('/api/harbordesk/notifications/history')) {
        return new Response(
          JSON.stringify({
            items: [
              {
                id: 1,
                at: '2026-12-27T08:00:00Z',
                event: 'temp',
                severity: 'warning',
                title: 'NVMe 温度偏高',
                results: [
                  { channel: 'webhook', ok: true },
                  { channel: 'smtp', ok: false, error: 'timeout' },
                ],
              },
            ],
          }),
          { status: 200 },
        );
      }
      if (u.endsWith('/api/harbordesk/notifications/test')) {
        const body = JSON.parse(init.body || '{}');
        return new Response(
          JSON.stringify({ ok: true, message: `${body.channel || 'all'} 测试成功` }),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 404 });
    };

    const { NotificationsPanel } = await loadModule(
      '../src/components/NotificationsPanel.tsx',
    );
    await act(async () => {
      root.render(React.createElement(NotificationsPanel, { onToast: (m) => toasts.push(m) }));
      await flush();
      await flush();
    });

    assert.match(document.body.textContent, /已保存（留空保持不变）/);
    assert.match(document.body.textContent, /NVMe 温度偏高/);
    assert.match(document.body.textContent, /timeout/);

    const eventsHeading = Array.from(document.querySelectorAll('h2')).find(
      (h) => h.textContent?.trim() === '订阅事件',
    );
    assert.ok(eventsHeading);
    const eventsSection = eventsHeading.closest('section');
    assert.ok(eventsSection);
    assert.match(eventsSection.className, /\bflex-col\b/);
    assert.match(eventsSection.className, /\bgap-3\b/);
    assert.doesNotMatch(eventsSection.className, /\bspace-y-3\b/);
    const eventsGrid = eventsHeading.nextElementSibling;
    assert.ok(eventsGrid);
    assert.match(eventsGrid.className, /\blg:grid-cols-4\b/);
    assert.equal(eventsGrid.querySelectorAll('input[type="checkbox"]').length, 7);
    assert.doesNotMatch(eventsSection.textContent, /硬盘健康状态异常|超过上方阈值|可用空间低于/);

    const secretInput = document.querySelector('input[aria-label="Webhook Secret"]');
    assert.ok(secretInput);
    assert.equal(secretInput.value, '');

    const saveBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('保存设置'),
    );
    assert.ok(saveBtn);
    await act(async () => {
      saveBtn.click();
      await flush();
    });
    assert.ok(savedBody, 'PUT /notifications/settings should be called');
    assert.equal(savedBody.tempThresholdC, 52);
    assert.equal(savedBody.diskFreePctThreshold, 12);
    assert.equal(savedBody.events.nixosUpgrade, false);
    assert.equal(savedBody.smtp.tlsMode, 'tls');
    assert.equal('secret' in savedBody.webhook, false);
    assert.equal('clearSecret' in savedBody.webhook, false);
    assert.equal('botToken' in savedBody.telegram, false);
    assert.equal('password' in savedBody.smtp, false);

    const testBtn = document.querySelector('button[aria-label="测试 Webhook"]');
    assert.ok(testBtn);
    await act(async () => {
      testBtn.click();
      await flush();
      await flush();
    });
    assert.match(document.body.textContent, /webhook 测试成功/);
    assert.ok(toasts.some((t) => t.includes('webhook 测试成功')));
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('ProxySecurityPanel renders live check status, warnings, recommended share-only mode, and Nginx/Caddy switching', async () => {
  const env = setupDom('http://10.10.10.22');
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    globalThis.fetch = async () =>
      new Response(
        JSON.stringify({
          remoteAddr: '10.10.10.1:54321',
          remoteIP: '10.10.10.1',
          resolvedClientIP: '203.0.113.5',
          xForwardedFor: '203.0.113.5',
          xForwardedProto: 'https',
          forwardedHeadersPresent: true,
          remoteIsTrustedProxy: false,
          trustedProxies: '127.0.0.1,10.0.0.0/8',
          cookieSecure: false,
          publicShareUrl: 'https://share.myhome.test',
          requestScheme: 'http',
          requestHost: '10.10.10.22:8080',
          listenPort: 8080,
          recommendedMode: 'share-only',
          warnings: ['检测到代理头但来源不在 trustedProxies 中'],
        }),
        { status: 200 },
      );

    const { ProxySecurityPanel } = await loadModule(
      '../src/components/ProxySecurityPanel.tsx',
    );
    await act(async () => {
      root.render(React.createElement(ProxySecurityPanel, { onToast: () => {} }));
      await flush();
      await flush();
    });

    const text = document.body.textContent ?? '';
    assert.match(text, /强烈建议仅将 \/s\/ 外链分享路径暴露公网/);
    assert.match(text, /10\.10\.10\.1:54321/);
    assert.match(text, /203\.0\.113\.5/);
    assert.match(text, /127\.0\.0\.1,10\.0\.0\.0\/8/);
    assert.match(text, /检测到代理头但来源不在 trustedProxies 中/);

    const pre = () => document.querySelector('pre')?.textContent ?? '';
    assert.match(pre(), /location \/s\//);
    assert.match(pre(), /http:\/\/10\.10\.10\.22:8080/);
    assert.match(pre(), /share\.myhome\.test/);

    const caddyBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === 'Caddy',
    );
    assert.ok(caddyBtn);
    await act(async () => caddyBtn.click());
    assert.match(pre(), /handle \/s\/\*/);
    assert.match(pre(), /reverse_proxy http:\/\/10\.10\.10\.22:8080/);

    const fullBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('完整工作台反代'),
    );
    assert.ok(fullBtn);
    await act(async () => fullBtn.click());
    assert.match(pre(), /flush_interval -1/);
    assert.doesNotMatch(pre(), /handle \/s\/\*/);
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('FileSearchModal filters and triggers quick commands via keyboard/click while preserving file search', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const executed = [];
    let closed = 0;
    const navigated = [];
    globalThis.fetch = async (url) => {
      if (String(url).startsWith('/api/search?')) {
        return new Response(
          JSON.stringify({
            items: [
              {
                mountId: '1',
                name: 'report.pdf',
                relPath: 'docs/report.pdf',
                isDir: false,
                size: 1024,
              },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response('[]', { status: 200 });
    };

    const { FileSearchModal } = await loadModule(
      '../src/components/FileSearchModal.tsx',
    );
    await act(async () => {
      root.render(
        React.createElement(FileSearchModal, {
          mounts: [{ id: '1', name: '媒体库', type: 'local', path: '/mnt/media', access: 'rw', note: '' }],
          isAdmin: true,
          isDemo: false,
          commands: [
            {
              id: 'action:theme-toggle',
              group: 'action',
              actionId: 'theme-toggle',
              title: '切换为深色主题',
              subtitle: '外观 · 切换深浅色主题',
              keywords: 'theme dark light',
            },
            {
              id: 'action:refresh-status',
              group: 'action',
              actionId: 'refresh-status',
              title: '刷新状态',
              subtitle: '重新获取系统状态',
              keywords: 'refresh reload',
            },
          ],
          initialMode: 'all',
          onClose: () => {
            closed += 1;
          },
          onNavigate: (m, p) => navigated.push({ m, p }),
          onRunCommand: (cmd) => executed.push(cmd.id),
          onAction: async () => {},
          onToast: () => {},
          onOpenStackEditor: () => {},
          onShare: () => {},
        }),
      );
      await flush();
    });

    assert.match(document.body.textContent, /快捷操作与导航/);
    const input = document.querySelector('input[aria-label="全局搜索关键词"]');
    assert.ok(input);

    // Filter to theme command and press Enter
    await act(async () => {
      setInputValue(input, '深色');
      await new Promise((r) => setTimeout(r, 250));
    });
    assert.match(document.body.textContent, /切换为深色主题/);
    assert.match(document.body.textContent, /report\.pdf/);

    await act(async () => {
      input.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    });
    assert.deepEqual(executed, ['action:theme-toggle']);
    assert.equal(closed, 1);

    // Click "所在目录" on file search result
    const locateBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === '所在目录',
    );
    assert.ok(locateBtn);
    await act(async () => locateBtn.click());
    assert.deepEqual(navigated, [{ m: '1', p: 'docs' }]);
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});
