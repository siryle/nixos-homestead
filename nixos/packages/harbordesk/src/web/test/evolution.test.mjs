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

test('NAS windows combine both trash sources and use the chosen container for diagnostics',async()=>{
 const env=setupDom();
 const {createRoot}=await import('react-dom/client');
 const root=createRoot(document.getElementById('root'));
 try{
 let probe;
 globalThis.fetch=async(url,opts)=>{
   if(url.endsWith('/recycle'))return Response.json([{root:'/srv/storage/media',path:'movie.mkv',size:1024,id:'x',deleted:new Date().toISOString(),days:27}]);
   if(url.endsWith('/docker-network'))return Response.json({items:[{ID:'a'.repeat(64),Name:'sample',Running:true,Mode:'bridge',Ports:{'80/tcp':[{HostPort:'28080',HostIp:'0.0.0.0'}]},Networks:{}}],firewall:{},rules:{}});
   if(url.endsWith('/probe')){probe=JSON.parse(opts.body);return Response.json('HTTP 200')}
   throw Error(url)
 };
 const {RecyclePanel}=await loadModule('../src/components/ShareTools.tsx');
 await act(async()=>{root.render(React.createElement(RecyclePanel,{trash:[{id:'1',mount:'data',name:'memo.txt',deleted:'today'}]}))});
 await act(async()=>{await flush()});
 assert.match(document.body.textContent,/memo.txt/);
 assert.match(document.body.textContent,/movie.mkv/);
 assert.match(document.body.textContent,/27 天/);
 const {DockerNetwork}=await loadModule('../src/components/NasPanels.tsx');
 await act(async()=>{root.render(React.createElement(DockerNetwork))});
 await act(async()=>{await flush()});
 const click=async label=>act(async()=>{Array.from(document.querySelectorAll('button')).find(b=>b.textContent.includes(label)).click();await flush()});
 await click('28080');
 await click('测试');
 assert.deepEqual(probe,{id:'a'.repeat(64),mode:'http',host:'10.10.10.10',port:28080});
 assert.match(document.body.textContent,/HTTP 200/);
 }finally{await act(async()=>root.unmount());env.restore()}
});

test('existing USB partitions open read-only without enabling automatic mount or formatting', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const volume = { external:true, id:'stable', instance:'plug1', model:'USB Disk', device:'/dev/sdz1',
      disk:'/dev/sdz', fs:'ntfs', label:'Windows', size:123456, name:'Movies', canTrust:true, mountPoint:'/mnt/hd-test' };
    const calls = [];
    globalThis.fetch = async (url, opts) => {
      calls.push([url, opts?.body]);
      return Response.json([volume]);
    };
    const {MediaVolumes} = await loadModule('../src/components/MediaVolumes.tsx');
    await act(async () => { root.render(React.createElement(MediaVolumes,{external:true,onToast:()=>{}})); });
    await act(async () => { await flush(); });
    assert.match(document.body.textContent,/Windows/);
    await act(async () => { document.querySelector('article button').click(); await flush(); });
    assert.equal(document.querySelector('form select').value,'ro');
    assert.equal(document.querySelector('form input[type=checkbox]').checked,false);
    await act(async () => { document.querySelector('form button:not([type=button])').click(); await flush(); });
    assert.deepEqual(JSON.parse(calls.find(([,body])=>body)[1]), {
      action:'mount', id:'stable', instance:'plug1', name:'Movies', auto:false, writable:false,
    });
    assert.ok(calls.every(([url])=>url==='/api/host/disks/media'));
  } finally { await act(async()=>root.unmount()); env.restore(); }
});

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
      wecom: {
        enabled: false,
        corpId: '',
        agentId: 0,
        hasSecret: false,
        toUser: '@all',
        msgType: 'text',
        apiBaseUrl: 'https://qyapi.weixin.qq.com',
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

    assert.match(document.body.textContent, /NVMe 温度偏高/);
    assert.match(document.body.textContent, /timeout/);

    // All notification channels stay collapsed by default until clicked or toggled on.
    assert.equal(document.querySelector('input[aria-label="Webhook Secret"]'), null);
    const webhookToggle = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Webhook'),
    );
    assert.ok(webhookToggle);
    assert.equal(webhookToggle.getAttribute('aria-expanded'), 'false');
    await act(async () => {
      webhookToggle.click();
      await flush();
    });
    assert.equal(webhookToggle.getAttribute('aria-expanded'), 'true');
    assert.match(document.body.textContent, /已保存（留空保持不变）/);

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
    assert.equal(eventsGrid.querySelectorAll('input[type="checkbox"]').length, 10);
    const media = Array.from(eventsGrid.querySelectorAll('label')).find(l => l.textContent.includes('磁盘接入'));
    assert.equal(media.querySelector('input').checked, true);
    const expiry = Array.from(eventsGrid.querySelectorAll('label')).find(l => l.textContent.includes('外链分享即将到期'));
    assert.equal(expiry.querySelector('input').checked,false);
    await act(async()=>{expiry.querySelector('input').click();await flush()});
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
    assert.equal(savedBody.events.shareExpiry, true);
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
    assert.ok(text.includes('公网仅开放 /s/、/assets/ 和 /api/public/shares/，管理后台仅限局域网 / VPN'));
    assert.match(text, /10\.10\.10\.1:54321/);
    assert.match(text, /203\.0\.113\.5/);
    assert.match(text, /127\.0\.0\.1,10\.0\.0\.0\/8/);
    assert.match(text, /检测到代理头但来源不在 trustedProxies 中/);

    const pre = () => document.querySelector('pre')?.textContent ?? '';
    assert.match(pre(), /location \/s\//);
    assert.ok(pre().includes('location /api/public/shares/'));
    assert.ok(pre().includes('location /assets/'));
    assert.match(pre(), /http:\/\/10\.10\.10\.22:8080/);
    assert.match(pre(), /share\.myhome\.test/);

    const caddyBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === 'Caddy',
    );
    assert.ok(caddyBtn);
    await act(async () => caddyBtn.click());
    assert.match(pre(), /handle \/s\/\*/);
    assert.ok(pre().includes('handle /api/public/shares/*'));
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

test('NotificationsPanel renders resolved badge, filters history via query params, clears via DELETE, and retries failed row', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const historyUrls = [];
    let deleteCount = 0;
    const testedChannels = [];
    globalThis.fetch = async (url, init) => {
      const u = String(url);
      if (u.startsWith('/api/harbordesk/notifications/settings')) {
        return new Response(
          JSON.stringify({
            enabled: true,
            cooldownMinutes: 30,
            tempThresholdC: 55,
            diskFreePctThreshold: 10,
            events: {
              smart: true,
              temp: true,
              diskSpace: true,
              container: true,
              backup: true,
              imageUpdate: true,
              nixosUpgrade: true,
            },
            webhook: { enabled: true, url: 'https://hooks.example.com' },
            wecom: { enabled: false, corpId: '', agentId: 0, hasSecret: false, toUser: '@all', msgType: 'text', apiBaseUrl: 'https://qyapi.weixin.qq.com' },
            telegram: { enabled: false, chatId: '' },
            smtp: { enabled: true, host: 'smtp.example.com', port: 587, tlsMode: 'starttls', username: '', from: '', to: '' },
          }),
          { status: 200 },
        );
      }
      if (u.startsWith('/api/harbordesk/notifications/history')) {
        if (init?.method === 'DELETE') {
          deleteCount += 1;
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        historyUrls.push(u);
        return new Response(
          JSON.stringify({
            items:
              deleteCount > 0
                ? []
                : [
                    {
                      id: 10,
                      at: '2026-12-27T09:00:00Z',
                      event: 'diskSpace',
                      severity: 'warning',
                      title: '根分区空间告警',
                      resolved: true,
                      results: [
                        { channel: 'webhook', ok: true },
                        { channel: 'smtp', ok: false, error: 'conn refused' },
                      ],
                    },
                  ],
          }),
          { status: 200 },
        );
      }
      if (u.endsWith('/api/harbordesk/notifications/test')) {
        const body = JSON.parse(init?.body || '{}');
        testedChannels.push(body.channel);
        return new Response(JSON.stringify({ ok: true, message: '重试成功' }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    };

    const { NotificationsPanel } = await loadModule(
      '../src/components/NotificationsPanel.tsx',
    );
    await act(async () => {
      root.render(React.createElement(NotificationsPanel, { onToast: () => {} }));
      await flush();
      await flush();
    });

    assert.ok(document.body.textContent.includes('已恢复'));
    assert.ok(document.body.textContent.includes('conn refused'));

    // Retry button on failed smtp row
    const retryBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === '重试测试',
    );
    assert.ok(retryBtn, 'failed row should render 重试测试 button');
    await act(async () => {
      retryBtn.click();
      await flush();
      await flush();
    });
    assert.deepEqual(testedChannels, ['smtp']);

    // Filter controls send query params and stay compact on one line
    const eventSelect = document.querySelector('select[aria-label="按事件筛选"]');
    const statusSelect = document.querySelector('select[aria-label="按状态筛选"]');
    const searchInput = document.querySelector('input[aria-label="搜索告警记录"]');
    assert.ok(eventSelect && statusSelect && searchInput);
    assert.ok(!eventSelect.className.includes('w-full'), 'event select must not include w-full');
    assert.ok(!statusSelect.className.includes('w-full'), 'status select must not include w-full');
    assert.match(eventSelect.className, /\bpy-0\b/);
    assert.match(statusSelect.className, /\bpy-0\b/);
    assert.ok(eventSelect.className.includes('max-w-[126px]'), 'event select should cap width');

    await act(async () => {
      setInputValue(eventSelect, 'diskSpace');
      setInputValue(statusSelect, 'fail');
      setInputValue(searchInput, '空间');
      await new Promise((r) => setTimeout(r, 250));
      await flush();
    });
    const lastUrl = historyUrls[historyUrls.length - 1];
    assert.ok(lastUrl.includes('event=diskSpace'), `expected event param in ${lastUrl}`);
    assert.ok(lastUrl.includes('status=fail'), `expected status=fail param in ${lastUrl}`);
    assert.ok(lastUrl.includes('q='), `expected q param in ${lastUrl}`);

    // Inline clear confirmation calls DELETE
    const clearBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.includes('清空记录'),
    );
    assert.ok(clearBtn);
    await act(async () => {
      clearBtn.click();
      await flush();
    });
    const confirmClearBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === '确认清空',
    );
    assert.ok(confirmClearBtn, 'clicking 清空记录 should show inline confirm');
    await act(async () => {
      confirmClearBtn.click();
      await flush();
      await flush();
    });
    assert.equal(deleteCount, 1);
    assert.ok(document.body.textContent.includes('暂无告警发送记录'));
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('SystemUpdateView renders inline diffSummary expanded for preview builds and preflightWarnings amber box', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    globalThis.fetch = async (url) => {
      if (String(url).endsWith('/api/host/system/overview')) {
        return new Response(
          JSON.stringify({
            hostname: 'homeserver',
            nixosVersion: 'NixOS 26.11',
            kernelVersion: '6.12.0',
            uptimeSec: 7200,
            activeGen: 42,
            rootTotalBytes: 100 * 1024 ** 3,
            rootUsedBytes: 40 * 1024 ** 3,
            rootFreeBytes: 60 * 1024 ** 3,
            flakeRoot: '/etc/nixos/nixos-homestead',
            flakeAttr: 'homeserver',
            flake: {
              mode: 'channel',
              channel: 'nixos-26.11',
              stateVersion: '25.11',
            },
            git: { isRepo: true, branch: 'main', commit: 'abc1234', dirty: false },
            generations: [],
            job: {
              id: 'job-1',
              mode: 'set_channel_build',
              status: 'success',
              stage: 'done',
              diffSummary: '[U.] linux 6.12.0 -> 6.14.1\n[U.] go 1.24.0 -> 1.25.0',
              preflightWarnings: [
                'system.stateVersion 保持 25.11 不变',
                '根分区可用空间 60 GiB（建议 ≥ 20 GiB）',
                '跨版本构建请留意 lecoo-ec-hwmon 与 go.overrideAttrs 兼容性',
              ],
              logTail: ['build ok'],
            },
            power: { pending: false },
            tools: { nvd: true },
            helperConnected: true,
            actionReady: true,
          }),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 404 });
    };

    const { SystemUpdateView } = await loadModule(
      '../src/components/SystemUpdateView.tsx',
    );
    await act(async () => {
      root.render(React.createElement(SystemUpdateView, { onToast: () => {} }));
      await flush();
      await flush();
    });

    const text = document.body.textContent ?? '';
    assert.ok(text.includes('nvd 变更摘要'));
    assert.ok(text.includes('linux 6.12.0 -> 6.14.1'), 'preview build diffSummary should default expanded');
    assert.ok(text.includes('system.stateVersion 保持 25.11 不变'));
    assert.ok(text.includes('lecoo-ec-hwmon'));
    assert.ok(text.includes('go.overrideAttrs'));

    // Collapse inline diffSummary
    const diffToggle = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.includes('nvd 变更摘要'),
    );
    assert.ok(diffToggle);
    assert.equal(diffToggle.getAttribute('aria-expanded'), 'true');
    await act(async () => {
      diffToggle.click();
      await flush();
    });
    assert.equal(diffToggle.getAttribute('aria-expanded'), 'false');
    assert.equal((document.body.textContent ?? '').includes('linux 6.12.0 -> 6.14.1'), false);

    // Channel selector modal shows cross-channel reminder when picking a different channel
    const channelBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.includes('切换通道 / 大版本'),
    );
    assert.ok(channelBtn);
    await act(async () => {
      channelBtn.click();
      await flush();
    });
    const preset2705 = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === 'nixos-27.05',
    );
    assert.ok(preset2705);
    await act(async () => {
      preset2705.click();
      await flush();
    });
    const modalText = document.body.textContent ?? '';
    assert.ok(modalText.includes('nixos-26.11'));
    assert.ok(modalText.includes('nixos-27.05'));
    assert.ok(modalText.includes('仅预构建预览'));
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('ShortcutsModal lists real implemented shortcuts and closes on Escape and backdrop click', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    let closed = 0;
    const { ShortcutsModal } = await loadModule(
      '../src/components/ShortcutsModal.tsx',
    );
    await act(async () => {
      root.render(React.createElement(ShortcutsModal, { onClose: () => { closed += 1; } }));
      await flush();
    });

    const text = document.body.textContent ?? '';
    for (const expected of [
      'Ctrl+K',
      '⌘+K',
      '命令面板与搜索',
      '快捷键速查',
      'Alt+Tab',
      'Alt+W',
      'Ctrl+S',
      'Esc',
    ]) {
      assert.ok(text.includes(expected), `expected shortcut text "${expected}"`);
    }

    await act(async () => {
      window.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      await flush();
    });
    assert.equal(closed, 1);

    const dialog = document.querySelector('[role="dialog"]');
    assert.ok(dialog);
    await act(async () => {
      dialog.parentElement.dispatchEvent(new window.MouseEvent('mousedown', { bubbles: true }));
      await flush();
    });
    assert.equal(closed, 2);
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('QuickLookModal previews archive entries with truncation banner and shows open-in-new-tab for PDF', async () => {
  const env = setupDom();
  env.dom.window.matchMedia = () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  });
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const requestedUrls = [];
    globalThis.fetch = async (url) => {
      const u = String(url);
      requestedUrls.push(u);
      if (u.startsWith('/api/files/archive/list?')) {
        return new Response(
          JSON.stringify({
            entries: [
              { name: 'src/', isDir: true, size: 0, modTime: '2026-12-27T08:00:00Z' },
              { name: 'src/main.go', isDir: false, size: 2048, modTime: '2026-12-27T08:05:00Z' },
            ],
            truncated: true,
            total: 620,
          }),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 404 });
    };

    const { QuickLookModal } = await loadModule(
      '../src/components/QuickLookModal.tsx',
    );
    const archiveItem = {
      id: '1::backup.tar.gz',
      name: 'backup.tar.gz',
      mount: '1',
      folder: '',
      relPath: 'backup.tar.gz',
      kind: 'archive',
      cat: 'archive',
      size: '12 KB',
      mtime: '2026-12-27 08:00',
      perm: 'RW',
      rawUrl: '/api/files/raw?mountId=1&path=backup.tar.gz',
    };
    await act(async () => {
      root.render(
        React.createElement(QuickLookModal, {
          item: archiveItem,
          siblings: [archiveItem],
          onClose: () => {},
          onSelect: () => {},
          onSave: async () => {},
          onOpenStackEditor: () => {},
          onToast: () => {},
        }),
      );
      await flush();
      await flush();
    });

    assert.ok(
      requestedUrls.some((u) => u.startsWith('/api/files/archive/list?mountId=1&path=backup.tar.gz')),
      `expected archive list fetch, got ${JSON.stringify(requestedUrls)}`,
    );
    const archiveText = document.body.textContent ?? '';
    assert.ok(archiveText.includes('src/main.go'));
    assert.ok(archiveText.includes('目录'));
    assert.ok(archiveText.includes('2.0 KB'));
    assert.ok(archiveText.includes('超过 500 项'));

    const pdfItem = {
      id: '1::manual.pdf',
      name: 'manual.pdf',
      mount: '1',
      folder: '',
      relPath: 'manual.pdf',
      kind: 'pdf',
      cat: 'pdf',
      size: '2 MB',
      mtime: '2026-12-27 08:00',
      perm: 'RO',
      rawUrl: '/api/files/raw?mountId=1&path=manual.pdf',
    };
    await act(async () => {
      root.render(
        React.createElement(QuickLookModal, {
          item: pdfItem,
          siblings: [pdfItem],
          onClose: () => {},
          onSelect: () => {},
          onSave: async () => {},
          onOpenStackEditor: () => {},
          onToast: () => {},
        }),
      );
      await flush();
    });

    const pdfLink = Array.from(document.querySelectorAll('a')).find(
      (a) => a.textContent?.includes('在新窗口打开'),
    );
    assert.ok(pdfLink, 'PDF preview in QuickLookModal should render 在新窗口打开 link');
    assert.equal(pdfLink.getAttribute('target'), '_blank');
    assert.equal(pdfLink.getAttribute('rel'), 'noopener noreferrer');
    assert.equal(pdfLink.getAttribute('href'), '/api/files/raw?mountId=1&path=manual.pdf');
    assert.ok((document.body.textContent ?? '').includes('如手机浏览器仅显示第 1 页'));
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('PublicShareView PDF preview shows open-in-new-tab link and mobile hint', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    globalThis.fetch = async (url) => {
      if (String(url).endsWith('/api/public/shares/tok123/')) {
        return new Response(
          JSON.stringify({
            share: { name: 'guide.pdf', isDir: false, allowDownload: true },
            unlocked: true,
            kind: 'pdf',
          }),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 404 });
    };

    const { PublicShareView } = await loadModule(
      '../src/components/PublicShareView.tsx',
    );
    await act(async () => {
      root.render(React.createElement(PublicShareView, { token: 'tok123' }));
      await flush();
      await flush();
    });

    const pdfLink = Array.from(document.querySelectorAll('a')).find(
      (a) => a.textContent?.includes('在新窗口打开'),
    );
    assert.ok(pdfLink, 'PDF preview in PublicShareView should render 在新窗口打开 link');
    assert.equal(pdfLink.getAttribute('target'), '_blank');
    assert.equal(pdfLink.getAttribute('rel'), 'noopener noreferrer');
    assert.ok((document.body.textContent ?? '').includes('如手机浏览器仅显示第 1 页'));
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('FilesView wires drag-and-drop upload highlight and subfolder target on folder rows/cards', () => {
  const src = fs.readFileSync(
    new URL('../src/components/FilesView.tsx', import.meta.url),
    'utf8',
  );
  assert.ok(src.includes('function folderDropProps(f: DemoFile)'));
  assert.ok(src.includes('data-drop-folder'));
  assert.ok(src.includes('e.stopPropagation();'));
  assert.ok(src.includes('ring-2 ring-[var(--accent)]'));
  assert.ok(src.includes('ring-2 ring-inset ring-[var(--accent)]'));
  assert.ok(src.includes('folder: targetFolder'));
  assert.ok(src.includes('folder={action.folder ?? subFolder}'));
});

test('FileSearchModal includes 快捷键速查 command entry', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    let shortcutsOpened = 0;
    const { FileSearchModal } = await loadModule(
      '../src/components/FileSearchModal.tsx',
    );
    await act(async () => {
      root.render(
        React.createElement(FileSearchModal, {
          mounts: [],
          isDemo: true,
          initialMode: 'all',
          onClose: () => {},
          onNavigate: () => {},
          onOpenShortcuts: () => { shortcutsOpened += 1; },
          onAction: async () => {},
          onToast: () => {},
          onOpenStackEditor: () => {},
          onShare: () => {},
        }),
      );
      await flush();
    });

    const shortcutBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.includes('快捷键速查'),
    );
    assert.ok(shortcutBtn, 'command palette should include 快捷键速查');
    await act(async () => {
      shortcutBtn.click();
      await flush();
    });
    assert.equal(shortcutsOpened, 1);
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('StorageAnalyzerPanel fetches analysis, renders summary and categories, switches tabs, and navigates on click', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const requestedUrls = [];
    const navigated = [];
    globalThis.fetch = async (url) => {
      const u = String(url);
      requestedUrls.push(u);
      if (u.startsWith('/api/files/storage/analyze')) {
        return new Response(
          JSON.stringify({
            mountId: 0,
            indexedFiles: 1234,
            indexedDirs: 56,
            totalBytes: 10 * 1024 ** 3,
            byKind: [
              { kind: 'vid', count: 10, bytes: 6 * 1024 ** 3 },
              { kind: 'img', count: 200, bytes: 2 * 1024 ** 3 },
              { kind: 'audio', count: 50, bytes: 512 * 1024 ** 2 },
              { kind: 'archive', count: 5, bytes: 512 * 1024 ** 2 },
              { kind: 'pdf', count: 20, bytes: 512 * 1024 ** 2 },
              { kind: 'other', count: 949, bytes: 512 * 1024 ** 2 },
            ],
            topDirs: [
              { mountId: 1, relPath: 'movies/4k', bytes: 5 * 1024 ** 3, fileCount: 8 },
            ],
            largestFiles: [
              {
                mountId: 1,
                relPath: 'movies/4k/demo.mkv',
                name: 'demo.mkv',
                kind: 'vid',
                size: 3 * 1024 ** 3,
                mtime: 1735286400,
              },
            ],
            duplicateCandidates: [
              {
                size: 512 * 1024 ** 2,
                count: 2,
                reclaimableBytes: 512 * 1024 ** 2,
                files: [
                  { mountId: 1, relPath: 'backup/copy-a.tar', name: 'copy-a.tar' },
                  { mountId: 2, relPath: 'archive/copy-b.tar', name: 'copy-b.tar' },
                ],
              },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 404 });
    };

    const { StorageAnalyzerPanel } = await loadModule(
      '../src/components/StorageAnalyzerPanel.tsx',
    );
    await act(async () => {
      root.render(
        React.createElement(StorageAnalyzerPanel, {
          mounts: [
            { id: '1', name: '媒体库', type: 'local', path: '/mnt/media', access: 'rw', note: '' },
            { id: '2', name: '归档盘', type: 'local', path: '/mnt/archive', access: 'rw', note: '' },
          ],
          onNavigate: (m, p) => navigated.push({ m, p }),
        }),
      );
      await flush();
      await flush();
    });

    assert.ok(requestedUrls.some((u) => u.startsWith('/api/files/storage/analyze?mountId=0')));
    const mountSelect = document.querySelector('select[aria-label="筛选挂载卷"]');
    assert.ok(mountSelect);
    assert.ok(!mountSelect.className.includes('w-full'), 'mount select must not include w-full');

    const text = document.body.textContent ?? '';
    for (const expected of ['1,234', '56', '10.00 GB', '512.0 MB', '视频', '图片', '音频', '压缩包', '文档/代码', '其他', 'movies/4k']) {
      assert.ok(text.includes(expected), `expected summary/category text "${expected}"`);
    }

    // Click directory row to navigate
    const dirBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('movies/4k'),
    );
    assert.ok(dirBtn);
    await act(async () => dirBtn.click());
    assert.deepEqual(navigated[0], { m: '1', p: 'movies/4k' });

    // Switch to 大文件 Top 50 tab and click file row
    const filesTab = Array.from(document.querySelectorAll('button[role="tab"]')).find((b) =>
      b.textContent?.includes('大文件 Top 50'),
    );
    assert.ok(filesTab);
    await act(async () => filesTab.click());
    const fileBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('demo.mkv'),
    );
    assert.ok(fileBtn);
    await act(async () => fileBtn.click());
    assert.deepEqual(navigated[1], { m: '1', p: 'movies/4k' });

    // Switch to 重复文件候选 tab and click duplicate file row
    const dupsTab = Array.from(document.querySelectorAll('button[role="tab"]')).find((b) =>
      b.textContent?.includes('重复文件候选'),
    );
    assert.ok(dupsTab);
    await act(async () => dupsTab.click());
    const dupBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('copy-b.tar'),
    );
    assert.ok(dupBtn);
    await act(async () => dupBtn.click());
    assert.deepEqual(navigated[2], { m: '2', p: 'archive' });
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('MetricsHistoryPanel fetches 24h metrics, switches to 6h, renders SVG paths, and handles null sensors gracefully', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    const requestedUrls = [];
    let nullSensors = false;
    globalThis.fetch = async (url) => {
      const u = String(url);
      requestedUrls.push(u);
      if (u.startsWith('/api/harbordesk/metrics/history?')) {
        return new Response(
          JSON.stringify({
            hours: u.includes('hours=6') ? 6 : 24,
            intervalSec: 60,
            points: [
              {
                at: 1735286400,
                cpuPct: 18.5,
                memPct: 44.2,
                load1: 0.42,
                cpuTempC: nullSensors ? null : 42,
                diskTempC: nullSensors ? null : 36,
                fan1Rpm: nullSensors ? null : 1200,
                fan2Rpm: nullSensors ? null : 980,
              },
              {
                at: 1735286460,
                cpuPct: 26.0,
                memPct: 46.8,
                load1: 0.55,
                cpuTempC: nullSensors ? null : 45,
                diskTempC: nullSensors ? null : 37,
                fan1Rpm: nullSensors ? null : 1350,
                fan2Rpm: nullSensors ? null : 1020,
              },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 404 });
    };

    const { MetricsHistoryPanel } = await loadModule(
      '../src/components/MetricsHistoryPanel.tsx',
    );
    await act(async () => {
      root.render(React.createElement(MetricsHistoryPanel));
      await flush();
      await flush();
    });

    assert.ok(requestedUrls.some((u) => u.endsWith('/api/harbordesk/metrics/history?hours=24')));
    assert.equal(document.querySelectorAll('svg[role="img"]').length, 3);
    assert.ok(document.querySelectorAll('svg[role="img"] path').length >= 6);
    assert.ok((document.body.textContent ?? '').includes('性能与温度趋势'));
    assert.ok((document.body.textContent ?? '').includes('1350 RPM'));

    for(const [name,hours] of [['7 天',168],['30 天',720]]){
      const btn=Array.from(document.querySelectorAll('button')).find(b=>b.textContent?.trim()===name);
      await act(async()=>{btn.click();await flush()});
      assert.ok(requestedUrls.some(u=>u.endsWith('/metrics/history?hours='+hours)));
    }
    // Switch to 6 小时 and return null sensor values
    nullSensors = true;
    const range6Btn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === '6 小时',
    );
    assert.ok(range6Btn);
    await act(async () => {
      range6Btn.click();
      await flush();
      await flush();
    });
    assert.ok(requestedUrls.some((u) => u.endsWith('/api/harbordesk/metrics/history?hours=6')));
    const text = document.body.textContent ?? '';
    assert.ok(text.includes('暂无温度传感器数据'));
    assert.ok(text.includes('暂无风扇转速数据'));
    assert.equal(document.querySelectorAll('svg[role="img"]').length, 1);

    // Switch hero chart to Load1
    const loadBtn = Array.from(document.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === '系统负载 Load1',
    );
    assert.ok(loadBtn);
    await act(async () => {
      loadBtn.click();
      await flush();
    });
    assert.ok((document.body.textContent ?? '').includes('系统负载 (Load 1m)'));
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('ResourceView removes duplicate history tab and renders persisted network/disk history charts', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    globalThis.fetch = async (url) => {
      const u = String(url);
      if (u.startsWith('/api/harbordesk/metrics/history?')) {
        return new Response(
          JSON.stringify({
            hours: 24,
            intervalSec: 60,
            points: [
              {
                at: 1735286400,
                cpuPct: 18.5,
                memPct: 55.2,
                load1: 0.48,
                cpuTempC: 44,
                diskTempC: 35,
                fan1Rpm: 1180,
                fan2Rpm: 940,
                netRxBps: 1024 * 1024,
                netTxBps: 256 * 1024,
                diskReadBps: 8 * 1024 * 1024,
                diskWriteBps: 2 * 1024 * 1024,
                diskIops: 220,
              },
              {
                at: 1735286460,
                cpuPct: 24.0,
                memPct: 56.8,
                load1: 0.62,
                cpuTempC: 47,
                diskTempC: 36,
                fan1Rpm: 1240,
                fan2Rpm: 980,
                netRxBps: 3 * 1024 * 1024,
                netTxBps: 512 * 1024,
                diskReadBps: 12 * 1024 * 1024,
                diskWriteBps: 4 * 1024 * 1024,
                diskIops: 310,
              },
            ],
          }),
          { status: 200 },
        );
      }
      if (u === '/api/host/nas/resources') {
        return new Response(
          JSON.stringify({
            processes: [{ Name: 'harbordesk', PID: 101, Memory: 180 * 1024 * 1024, CPU: 2.4, Owned: false, Start: '1' }],
            rates: {
              'net:eno1': { Name: 'eno1', RX: 3 * 1024 * 1024, TX: 512 * 1024, Read: 0, Write: 0, IOPS: 0, Latency: 0 },
              'net:vethabc': { Name: 'vethabc', RX: 99 * 1024 * 1024, TX: 99 * 1024 * 1024, Read: 0, Write: 0, IOPS: 0, Latency: 0 },
              'io:nvme0n1': { Name: 'nvme0n1', RX: 0, TX: 0, Read: 12 * 1024 * 1024, Write: 4 * 1024 * 1024, IOPS: 310, Latency: 0.4 },
            },
            total: {
              'net:eno1': { Name: 'eno1', RX: 1024 * 1024 * 1024, TX: 512 * 1024 * 1024, Read: 0, Write: 0, IOPS: 0, Latency: 0 },
            },
          }),
          { status: 200 },
        );
      }
      if (u === '/api/host/nas/containers') {
        return new Response(
          JSON.stringify([
            { Name: 'immich_server', CPUPerc: '9.4%', MemUsage: '2.1 GiB / 16 GiB', MemPerc: '13.1%', NetIO: '1M / 2M', BlockIO: '3M / 4M' },
          ]),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 404 });
    };

    const { ResourceView } = await loadModule('../src/components/NasPanels.tsx');
    await act(async () => {
      root.render(React.createElement(ResourceView));
      await flush();
      await flush();
      await flush();
    });

    const navLabels = Array.from(document.querySelectorAll('nav button')).map((b) => b.textContent ?? '');
    assert.equal(navLabels.length, 5);
    assert.ok(!navLabels.some((t) => t.includes('温度与历史')));
    assert.ok((document.body.textContent ?? '').includes('高占用容器 Top 3'));
    assert.ok((document.body.textContent ?? '').includes('immich_server'));
    assert.equal(document.querySelectorAll('svg[role="img"]').length, 3);

    // Network tab shows persisted curve
    const netBtn = Array.from(document.querySelectorAll('nav button')).find((b) => (b.textContent ?? '').includes('网络流量'));
    await act(async () => {
      netBtn.click();
      await flush();
      await flush();
    });
    assert.ok((document.body.textContent ?? '').includes('物理网卡吞吐历史'));
    assert.equal(document.querySelectorAll('svg[role="img"]').length, 1);

    // Disk IO tab shows persisted curve and IOPS toggle
    const ioBtn = Array.from(document.querySelectorAll('nav button')).find((b) => (b.textContent ?? '').includes('磁盘性能'));
    await act(async () => {
      ioBtn.click();
      await flush();
      await flush();
    });
    assert.ok((document.body.textContent ?? '').includes('物理磁盘读写历史'));
    assert.equal(document.querySelectorAll('svg[role="img"]').length, 1);
    const iopsBtn = Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.trim() === 'IOPS');
    await act(async () => {
      iopsBtn.click();
      await flush();
    });
    assert.ok((document.body.textContent ?? '').includes('物理磁盘 IOPS 历史'));
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('NetworkView renders full-bleed TrafficChart, Caddy settings card, and DDNS tab', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    let runCalled = false;
    globalThis.fetch = async (url, init = {}) => {
      const u = String(url);
      if (u === '/api/host/network/overview') {
        return new Response(
          JSON.stringify({
            manager: 'NetworkManager',
            bridgeCount: 2,
            defaultGateway: '10.10.10.254',
            dnsServers: ['10.10.10.254'],
            helperConnected: true,
            interfaces: [],
            routes: [],
            listeningPorts: [],
            trafficHistory: [
              { timestamp: '22:52:44', interface: 'eno1', rxBytesPerSec: 1024, txBytesPerSec: 2048 },
              { timestamp: '23:09:17', interface: 'eno1', rxBytesPerSec: 512000, txBytesPerSec: 128000 },
            ],
          }),
          { status: 200 },
        );
      }
      if (u === '/api/harbordesk/settings/management') {
        return new Response(JSON.stringify({ httpPort: 80, runningPort: 80, restartRequired: false }), { status: 200 });
      }
      if (u === '/api/harbordesk/network/proxy-config') {
        return new Response(
          JSON.stringify({
            draft: { domain: 'nas.example.com', acmeEmail: '', internalTls: false, openFirewall: false, harbordeskPort: 8080, extraConfig: '' },
            caddyInstalled: false,
            ddclientInstalled: false,
            cookieSecure: false,
            trustedProxies: '',
            listenPort: 80,
            publicShareUrl: '',
          }),
          { status: 200 },
        );
      }
      if (u === '/api/harbordesk/network/proxy-check') {
        return new Response(
          JSON.stringify({
            remoteAddr: '10.10.10.5:1234',
            resolvedClientIP: '10.10.10.5',
            cookieSecure: false,
            publicShareUrl: '',
            requestScheme: 'http',
            listenPort: 80,
            warnings: [],
          }),
          { status: 200 },
        );
      }
      if (u === '/api/harbordesk/network/ddns/run' && init.method === 'POST') {
        runCalled = true;
        return new Response(
          JSON.stringify({
            settings: {
              enabled: true,
              provider: 'cloudflare',
              domain: 'nas.example.com',
              zone: '',
              username: '',
              hasSecret: true,
              proxied: false,
              customUrl: '',
              intervalMinutes: 5,
              enableIpv4: true,
              enableIpv6: false,
              ipv4ProbeUrl: '',
              ipv6ProbeUrl: '',
            },
            status: {
              lastCheckAt: '2026-12-29T15:00:00Z',
              lastUpdateAt: '2026-12-29T15:00:00Z',
              lastIpv4: '203.0.113.88',
              lastStatus: 'ok',
              history: [{ at: '2026-12-29T15:00:00Z', status: 'ok', ipv4: '203.0.113.88', message: '已同步至 cloudflare' }],
            },
            running: false,
            ddclientInstalled: false,
          }),
          { status: 200 },
        );
      }
      if (u === '/api/harbordesk/network/ddns') {
        return new Response(
          JSON.stringify({
            settings: {
              enabled: true,
              provider: 'cloudflare',
              domain: 'nas.example.com',
              zone: '',
              username: '',
              hasSecret: true,
              proxied: false,
              customUrl: '',
              intervalMinutes: 5,
              enableIpv4: true,
              enableIpv6: false,
              ipv4ProbeUrl: '',
              ipv6ProbeUrl: '',
            },
            status: { lastStatus: 'idle', history: [] },
            running: false,
            ddclientInstalled: false,
          }),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 404 });
    };

    const { NetworkView } = await loadModule('../src/components/NetworkView.tsx');
    await act(async () => {
      root.render(React.createElement(NetworkView, { onToast: () => {} }));
      await flush();
      await flush();
    });

    // Edge-to-edge TrafficChart matches viewBox width with zero horizontal inset.
    const chartSvg = document.querySelector('svg[aria-label="实时吞吐趋势"]');
    assert.ok(chartSvg);
    const vbWidth = chartSvg.getAttribute('viewBox').split(' ')[2];
    const line = chartSvg.querySelector('line');
    assert.equal(line.getAttribute('x1'), '0');
    assert.equal(line.getAttribute('x2'), vbWidth);

    // Access & Reverse Proxy tab includes Caddy HTTPS draft panel.
    const accessBtn = Array.from(document.querySelectorAll('nav button')).find((b) => (b.textContent ?? '').includes('访问与反代'));
    await act(async () => {
      accessBtn.click();
      await flush();
      await flush();
    });
    assert.ok(document.querySelector('[aria-label="Caddy HTTPS 反向代理设置"]'));
    assert.ok(document.querySelector('[aria-label="反向代理与安全自检"]'));

    // DDNS tab renders settings and triggers manual sync.
    const ddnsBtn = Array.from(document.querySelectorAll('nav button')).find((b) => (b.textContent ?? '').includes('DDNS 动态域名'));
    assert.ok(ddnsBtn);
    await act(async () => {
      ddnsBtn.click();
      await flush();
      await flush();
    });
    assert.ok(document.querySelector('[aria-label="DDNS 动态域名设置"]'));
    const runBtn = Array.from(document.querySelectorAll('button')).find((b) => (b.textContent ?? '').includes('立即同步'));
    assert.ok(runBtn);
    await act(async () => {
      runBtn.click();
      await flush();
      await flush();
    });
    assert.equal(runCalled, true);
    assert.ok((document.body.textContent ?? '').includes('203.0.113.88'));
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('FilesView switches to 空间分析 without Rules-of-Hooks crash and switches back to mount', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  try {
    globalThis.fetch = async (url) => {
      const u = String(url);
      if (u.startsWith('/api/files/storage/analyze')) {
        return new Response(
          JSON.stringify({
            mountId: 0,
            indexedFiles: 42,
            indexedDirs: 7,
            totalBytes: 1024 * 1024 * 100,
            byKind: [{ kind: 'doc', count: 42, bytes: 1024 * 1024 * 100 }],
            topDirs: [{ mountId: 1, relPath: 'docs', bytes: 1024 * 1024 * 100, fileCount: 42 }],
            largestFiles: [],
            duplicateCandidates: [],
          }),
          { status: 200 },
        );
      }
      return new Response('{}', { status: 200 });
    };

    const { FilesView } = await loadModule('../src/components/FilesView.tsx');
    const mounts = [
      { id: '1', name: '主存储', type: 'local', path: '/mnt/main', access: 'rw', note: '' },
    ];
    const files = [
      {
        id: '1::readme.txt',
        mount: '1',
        folder: '',
        name: 'readme.txt',
        kind: 'text',
        cat: 'code',
        size: '1 KB',
        mtime: '2026-12-27 08:00',
        perm: 'RW',
      },
    ];
    await act(async () => {
      root.render(
        React.createElement(FilesView, {
          live: false,
          page: 'files',
          mount: '1',
          mounts,
          onMountChange: () => {},
          files,
          shares: [],
          trash: [],
          onAction: async () => {},
          onToast: () => {},
          onOpenStackEditor: () => {},
        }),
      );
      await flush();
    });

    assert.ok((document.body.textContent ?? '').includes('readme.txt'));

    // Click 空间分析 sidebar item
    const storageNavBtn = Array.from(document.querySelectorAll('nav button')).find((b) =>
      b.textContent?.includes('空间分析'),
    );
    assert.ok(storageNavBtn, 'FilesView sidebar should include 空间分析');
    await act(async () => {
      storageNavBtn.click();
      await flush();
      await flush();
    });

    assert.ok((document.body.textContent ?? '').includes('已索引文件'));
    assert.ok((document.body.textContent ?? '').includes('100.0 MB'));

    // Switch back to mount via sidebar
    const mountNavBtn = Array.from(document.querySelectorAll('nav button')).find((b) =>
      b.textContent?.includes('主存储'),
    );
    assert.ok(mountNavBtn, 'FilesView sidebar should include 主存储 mount');
    await act(async () => {
      mountNavBtn.click();
      await flush();
    });

    assert.ok((document.body.textContent ?? '').includes('readme.txt'));
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('DataBackupPanel renders Restic/Rclone jobs, readiness badges, and USB one-click backup', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  let usbBody = null;
  try {
    globalThis.fetch = async (url, init) => {
      const u = String(url);
      if (u.endsWith('/api/harbordesk/data-backups/status')) {
        return Response.json({
          resticReady: true,
          resticVersion: 'restic 0.17.3',
          rcloneReady: true,
          rcloneVersion: 'rclone v1.68.2',
          jobCount: 1,
          enabledCount: 1,
          runningJobIds: [],
        });
      }
      if (u.endsWith('/api/harbordesk/data-backups/jobs')) {
        return Response.json({
          items: [
            {
              id: 'bk-1',
              name: '家庭照片加密快照',
              kind: 'restic',
              enabled: true,
              sourcePaths: ['/srv/storage/Photos'],
              target: '/mnt/hd-0123456789abcdef01234567/restic',
              schedule: '0 3 * * *',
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
              lastStatus: 'ok',
              lastSummary: '已完成 1 个目录的加密版本快照',
            },
          ],
        });
      }
      if (u.endsWith('/api/harbordesk/data-backups/history')) {
        return Response.json({ items: [] });
      }
      if (u.endsWith('/api/host/disks/media')) {
        return Response.json([
          {
            id: 'usb1',
            disk: 'sda',
            model: 'SanDisk',
            label: 'BACKUP_USB',
            mountPoint: '/mnt/hd-0123456789abcdef01234567',
            name: 'BACKUP_USB',
            external: true,
            mounted: true,
            writable: true,
            readOnly: false,
          },
        ]);
      }
      if (u.includes('/api/harbordesk/data-backups/usb-backup') && init?.method === 'POST') {
        usbBody = JSON.parse(init.body);
        return Response.json({
          id: 'bk-usb-1',
          jobId: 'usb:/mnt/hd-0123456789abcdef01234567',
          jobName: 'USB 一键备份',
          kind: 'usb',
          trigger: 'usb',
          status: 'ok',
          summary: '已通过 rclone copy 同步 1 个目录',
          startedAt: '2026-12-29T12:00:00Z',
          finishedAt: '2026-12-29T12:00:02Z',
          durationMs: 2000,
        });
      }
      return Response.json({});
    };

    const { DataBackupPanel } = await loadModule('../src/components/DataBackupPanel.tsx');
    const toasts = [];
    await act(async () => {
      root.render(React.createElement(DataBackupPanel, { onToast: (m) => toasts.push(m) }));
      await flush();
      await flush();
    });

    assert.match(document.body.textContent, /Restic 已就绪/);
    assert.match(document.body.textContent, /Rclone 已就绪/);
    assert.match(document.body.textContent, /家庭照片加密快照/);
    assert.match(document.body.textContent, /BACKUP_USB/);

    const usbBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('一键备份'),
    );
    assert.ok(usbBtn, 'USB one-click backup button should be visible');
    await act(async () => {
      usbBtn.click();
      await flush();
      await flush();
    });
    assert.ok(usbBody, 'POST /data-backups/usb-backup should be called');
    assert.equal(usbBody.targetMount, '/mnt/hd-0123456789abcdef01234567');
    assert.equal(usbBody.dryRun, false);
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});

test('UpsPanel renders live NUT telemetry and saves auto-shutdown settings', async () => {
  const env = setupDom();
  const { createRoot } = await import('react-dom/client');
  const root = createRoot(document.getElementById('root'));
  let savedPayload = null;
  try {
    globalThis.fetch = async (url, init) => {
      const u = String(url);
      if (u.endsWith('/api/harbordesk/ups/status')) {
        return Response.json({
          upscReady: true,
          autoShutdownArmed: false,
          settings: {
            enabled: true,
            upsName: 'ups',
            host: '127.0.0.1',
            port: 3493,
            pollSeconds: 15,
            lowBatteryPct: 25,
            criticalBatteryPct: 15,
            autoShutdown: false,
            shutdownDelaySec: 60,
          },
          reading: {
            state: 'online',
            statusRaw: 'OL',
            batteryCharge: 100,
            batteryRuntimeSec: 2400,
            loadPct: 18,
            inputVoltage: 230.5,
            outputVoltage: 230.5,
            manufacturer: 'APC',
            model: 'BK650M2-CH',
            target: 'ups@127.0.0.1:3493',
            checkedAt: '2026-12-29T12:00:00Z',
          },
        });
      }
      if (u.endsWith('/api/harbordesk/ups/settings') && init?.method === 'PUT') {
        savedPayload = JSON.parse(init.body);
        return Response.json({
          upscReady: true,
          autoShutdownArmed: false,
          settings: savedPayload,
          reading: { state: 'online', batteryCharge: 100 },
        });
      }
      return Response.json({});
    };

    const { UpsPanel } = await loadModule('../src/components/UpsPanel.tsx');
    await act(async () => {
      root.render(React.createElement(UpsPanel, { onToast: () => {} }));
      await flush();
      await flush();
    });

    assert.match(document.body.textContent, /市电在线/);
    assert.match(document.body.textContent, /100%/);
    assert.match(document.body.textContent, /40 分钟/);
    assert.match(document.body.textContent, /APC BK650M2-CH/);

    const autoCheck = document.querySelector('input[aria-label="启用低电量自动关机"]');
    assert.ok(autoCheck);
    await act(async () => {
      autoCheck.click();
      await flush();
    });
    const saveBtn = Array.from(document.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('保存设置'),
    );
    assert.ok(saveBtn);
    await act(async () => {
      saveBtn.click();
      await flush();
    });
    assert.ok(savedPayload, 'PUT /ups/settings should be called');
    assert.equal(savedPayload.autoShutdown, true);
  } finally {
    await act(async () => root.unmount());
    env.restore();
  }
});
