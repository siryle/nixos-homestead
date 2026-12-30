import assert from 'node:assert/strict';
import test from 'node:test';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';
import { Activity } from 'lucide-react';

const require = createRequire(import.meta.url);

async function loadModule(relPath) {
  const { outputFiles } = await build({
    entryPoints: [new URL(relPath, import.meta.url).pathname.replace(/^\/([A-Z]:)/i, '$1')],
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
  new Function('require', 'module', 'exports', outputFiles[0].text)(require, mod, mod.exports);
  return mod.exports;
}

function setupDom(url = 'http://10.10.10.10') {
  const dom = new JSDOM('<div id="root"></div>', { url, pretendToBeVisual: true });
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
    Object.defineProperty(globalThis, k, { configurable: true, writable: true, value: val });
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
  for (let i = 0; i < n; i += 1) {
    await new Promise((r) => setTimeout(r, 0));
  }
}

function setInputValue(el, value) {
  const proto =
    el instanceof globalThis.HTMLSelectElement
      ? globalThis.HTMLSelectElement.prototype
      : globalThis.HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
  if (setter) setter.call(el, value);
  else el.value = value;
  el.dispatchEvent(new globalThis.Event(el.tagName === 'SELECT' ? 'change' : 'input', { bubbles: true }));
}

test('safeMaxFinite handles NaN, nulls, empty arrays, and 50k 30d samples without stack overflow; isVirtualNet covers tunnels and VLANs', async () => {
  const { safeMaxFinite, isVirtualNet } = await loadModule('../src/components/NasPanels.tsx');
  assert.equal(safeMaxFinite([]), null);
  assert.equal(safeMaxFinite([NaN, Infinity, -Infinity, null, undefined]), null);
  assert.equal(safeMaxFinite([12, NaN, 48.5, Infinity, 9]), 48.5);
  assert.equal(safeMaxFinite([-10, -3, -20]), -3);

  const big = new Array(50_000).fill(12.3);
  big[43_210] = 97.4;
  big[100] = Number.NaN;
  assert.equal(safeMaxFinite(big), 97.4);

  for (const name of [
    'lo',
    'veth1234',
    'docker0',
    'br-abc',
    'bond0',
    'tun0',
    'tap1',
    'wg0',
    'tailscale0',
    'zt123',
    'vxlan.10',
    'podman0',
    'kube-ipvs0',
    'cali123',
    'dummy0',
    'sit0',
    'ip6tnl0',
    'eno1.100',
  ]) {
    assert.equal(isVirtualNet(name), true, `expected ${name} to be virtual`);
  }
  for (const name of ['eno1', 'enp3s0', 'eth0', 'wlan0']) {
    assert.equal(isVirtualNet(name), false, `expected ${name} to be physical`);
  }
});

test('formatAxisTime keeps real minutes for 7d/30d and normalizeUnixMs supports seconds and ms', async () => {
  const { formatAxisTime, normalizeUnixMs } = await loadModule('../src/components/MetricsHistoryPanel.tsx');
  const d = new Date(2026, 11, 29, 14, 37, 0);
  const sec = Math.floor(d.getTime() / 1000);
  assert.equal(normalizeUnixMs(sec), d.getTime());
  assert.equal(normalizeUnixMs(d.getTime()), d.getTime());
  assert.equal(formatAxisTime(sec, 168), '12-29 14:37');
  assert.equal(formatAxisTime(sec, 720), '12-29 14:37');
  assert.equal(formatAxisTime(d.getTime(), 168), '12-29 14:37');
  assert.equal(formatAxisTime(sec, 6), '14:37');
});

test('EdgeChartCard renders isolated dots, clamps Catmull-Rom control points, distinguishes out-of-window hover, and supports keyboard crosshair nav', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const { EdgeChartCard } = await loadModule('../src/components/MetricsHistoryPanel.tsx');
  const root = createRoot(env.dom.window.document.getElementById('root'));

  try {
    // 1. Isolated dots: [val, null, val]
    const isolatedPoints = [
      { at: 1735286400, cpuPct: 20, memPct: 40, load1: 0.2 },
      { at: 1735286460, cpuPct: 20, memPct: 40, load1: 0.2 },
      { at: 1735286520, cpuPct: 20, memPct: 40, load1: 0.2 },
    ];
    await act(async () => {
      root.render(
        React.createElement(EdgeChartCard, {
          title: '隔离点测试',
          icon: Activity,
          points: isolatedPoints,
          hours: 1,
          series: [
            {
              key: 'cpu',
              label: 'CPU',
              color: 'var(--accent)',
              unit: '%',
              values: [20, null, 80],
              format: (v) => String(v),
            },
          ],
          fixedRange: [0, 100],
          tickUnit: '%',
          hoverIndex: null,
          onHoverIndex: () => {},
        }),
      );
      await flush();
    });
    const isoCircles = env.dom.window.document.querySelectorAll('svg[role="img"] circle[r="2.6"]');
    assert.equal(isoCircles.length, 2, 'should render two isolated point circles for [20, null, 80]');

    // 2. Catmull-Rom clamp on sharp spike/zero sequence
    const spikePoints = Array.from({ length: 6 }, (_, i) => ({
      at: 1735286400 + i * 60,
      cpuPct: 0,
      memPct: 0,
      load1: 0,
    }));
    const spikeValues = [0, 0, 100, 0, 100, 0];
    await act(async () => {
      root.render(
        React.createElement(EdgeChartCard, {
          title: '尖峰钳位测试',
          icon: Activity,
          points: spikePoints,
          hours: 1,
          height: 164,
          series: [
            {
              key: 'cpu',
              label: 'CPU',
              color: 'var(--accent)',
              unit: '%',
              values: spikeValues,
              format: (v) => String(v),
            },
          ],
          fixedRange: [0, 100],
          tickUnit: '%',
          hoverIndex: null,
          onHoverIndex: () => {},
        }),
      );
      await flush();
    });
    const linePath = env.dom.window.document.querySelector('svg[role="img"] path[fill="none"]');
    assert.ok(linePath);
    const d = linePath.getAttribute('d') || '';
    const plotH = Math.max(88, 164 - 28);
    const padTop = 2;
    for (const match of d.matchAll(/C([-\d.]+),([-\d.]+)\s+([-\d.]+),([-\d.]+)\s+([-\d.]+),([-\d.]+)/g)) {
      const cp1y = Number(match[2]);
      const cp2y = Number(match[4]);
      assert.ok(cp1y >= padTop && cp1y <= padTop + plotH, `cp1y ${cp1y} out of bounds`);
      assert.ok(cp2y >= padTop && cp2y <= padTop + plotH, `cp2y ${cp2y} out of bounds`);
    }

    // 3. Out-of-window hover on trimmed chart
    const trimmedPoints = [
      { at: 1735286400, cpuPct: 10, memPct: 20, load1: 0.1 },
      { at: 1735286460, cpuPct: 10, memPct: 20, load1: 0.1 },
      { at: 1735286520, cpuPct: 10, memPct: 20, load1: 0.1 },
      { at: 1735286580, cpuPct: 10, memPct: 20, load1: 0.1 },
    ];
    let lastHover = null;
    function Harness() {
      const [h, setH] = React.useState(0);
      lastHover = h;
      return React.createElement(EdgeChartCard, {
        title: '裁剪悬停测试',
        icon: Activity,
        points: trimmedPoints,
        hours: 1,
        series: [
          {
            key: 'net',
            label: '接收',
            color: 'var(--accent)',
            unit: 'B',
            values: [null, null, 42, 99],
            format: (v) => String(v),
          },
        ],
        fixedRange: [0, 100],
        tickUnit: 'B',
        hoverIndex: h,
        onHoverIndex: setH,
      });
    }
    await act(async () => {
      root.render(React.createElement(Harness));
      await flush();
    });
    assert.match(env.dom.window.document.body.textContent, /此时段无数据/);
    assert.match(env.dom.window.document.body.textContent, /接收—/);
    assert.equal(env.dom.window.document.querySelector('[aria-live="polite"]')?.textContent, '裁剪悬停测试 此时段无数据');

    // 4. Keyboard navigation: ArrowRight -> index 2 (42B), ArrowRight -> index 3 (99B), Escape -> null
    const svg = env.dom.window.document.querySelector('svg[role="img"]');
    assert.equal(svg.getAttribute('tabindex'), '0');
    await act(async () => {
      svg.dispatchEvent(new env.dom.window.KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
    });
    assert.equal(lastHover, 2);
    assert.match(env.dom.window.document.querySelector('[aria-live="polite"]')?.textContent || '', /接收 42B/);
    await act(async () => {
      svg.dispatchEvent(new env.dom.window.KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
    });
    assert.equal(lastHover, 3);
    assert.match(env.dom.window.document.querySelector('[aria-live="polite"]')?.textContent || '', /接收 99B/);
    await act(async () => {
      svg.dispatchEvent(new env.dom.window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });
    assert.equal(lastHover, null);
  } finally {
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('MobileStatusStrip routes CPU and Memory buttons to resources', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const { MobileStatusStrip } = await loadModule('../src/components/desktop/SystemWidget.tsx');
  const root = createRoot(env.dom.window.document.getElementById('root'));
  const opened = [];
  try {
    await act(async () => {
      root.render(
        React.createElement(MobileStatusStrip, {
          isAdmin: true,
          snapshot: {
            workspace: {
              info: { cpu: 23, totalMemory: 1000, usedMemory: 500, connected: true },
            },
            containers: [],
            stacks: [],
          },
          storagePools: [],
          onOpenApp: (page) => opened.push(page),
        }),
      );
      await flush();
    });
    const buttons = [...env.dom.window.document.querySelectorAll('button')];
    const cpuBtn = buttons.find((b) => b.textContent?.includes('CPU'));
    const memBtn = buttons.find((b) => b.textContent?.includes('内存'));
    await act(async () => {
      cpuBtn.click();
      memBtn.click();
    });
    assert.deepEqual(opened, ['resources', 'resources']);
  } finally {
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('NetworkView forces manual refresh during backoff, keeps rollback polling on routes tab, and handles diag form errors and history', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const { NetworkView } = await loadModule('../src/components/NetworkView.tsx');
  const root = createRoot(env.dom.window.document.getElementById('root'));
  let ovCalls = 0;
  let shouldFailOverview = true;
  let diagFail = true;
  let pollFn = null;
  let pollMs = 0;
  const origSetInterval = env.dom.window.setInterval;
  const origClearInterval = env.dom.window.clearInterval;
  env.dom.window.setInterval = (cb, ms) => {
    pollFn = cb;
    pollMs = ms;
    return 99;
  };
  env.dom.window.clearInterval = () => {};

  const toasts = [];
  globalThis.fetch = async (url, init) => {
    const u = String(url);
    if (u === '/api/host/network/overview') {
      ovCalls += 1;
      if (shouldFailOverview) {
        return new Response(JSON.stringify({ error: 'temp fail' }), { status: 500, headers: { 'Content-Type': 'application/json' } });
      }
      return Response.json({
        manager: 'NetworkManager',
        bridgeCount: 1,
        defaultGateway: '10.10.10.254',
        dnsServers: ['10.10.10.254'],
        helperConnected: true,
        rollback: { pending: true, connection: 'eno1', remainingSec: 42 },
        interfaces: [],
        routes: [],
        listeningPorts: [],
        trafficHistory: [
          { timestamp: '10:00:00', interface: 'eno1', rxBytesPerSec: 1024, txBytesPerSec: 2048 },
          { timestamp: '10:00:03', interface: 'eno1', rxBytesPerSec: 4096, txBytesPerSec: 1024 },
        ],
      });
    }
    if (u === '/api/harbordesk/settings/management') {
      return Response.json({ httpPort: 80, runningPort: 80, restartRequired: false });
    }
    if (u === '/api/host/network/diag') {
      if (diagFail) {
        return new Response(JSON.stringify({ error: 'diag boom' }), { status: 500, headers: { 'Content-Type': 'application/json' } });
      }
      const body = JSON.parse(init?.body || '{}');
      return Response.json({ ok: true, kind: body.kind, target: body.target, latency: '1.2ms', output: `ok ${body.target}` });
    }
    return new Response('{}', { status: 404 });
  };

  try {
    await act(async () => {
      root.render(React.createElement(NetworkView, { onToast: (m) => toasts.push(m) }));
      await flush();
      await flush();
    });
    assert.equal(ovCalls, 1);

    // Backoff active: clicking「刷新状态」must bypass backoff via load(true)
    shouldFailOverview = false;
    const refreshBtn = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('刷新状态'),
    );
    await act(async () => {
      refreshBtn.click();
      await flush();
      await flush();
    });
    assert.equal(ovCalls, 2, 'manual refresh must force load(true) even during backoff');
    assert.match(env.dom.window.document.body.textContent, /42s/);

    // Switch to routes tab: rollback.pending keeps polling active
    const routesBtn = [...env.dom.window.document.querySelectorAll('nav button')].find((b) =>
      b.textContent?.includes('路由与诊断'),
    );
    await act(async () => {
      routesBtn.click();
      await flush();
    });
    assert.equal(pollMs, 3000);
    assert.ok(pollFn, 'rollback polling should stay active on routes tab');
    const beforePoll = ovCalls;
    await act(async () => {
      pollFn();
      await flush();
    });
    assert.equal(ovCalls, beforePoll + 1);

    // Diag form: port disabled when kind !== tcp
    const form = env.dom.window.document.querySelector('form[aria-label="连通性诊断表单"]');
    assert.ok(form);
    const kindSelect = form.querySelector('select[aria-label="诊断类型"]');
    const portInput = form.querySelector('input[aria-label="TCP 端口"]');
    assert.equal(portInput.disabled, true);
    await act(async () => setInputValue(kindSelect, 'tcp'));
    assert.equal(portInput.disabled, false);

    // Run failing diag -> inline alert shown
    const submitBtn = form.querySelector('button[type="submit"]');
    await act(async () => {
      submitBtn.click();
      await flush();
      await flush();
    });
    assert.match(env.dom.window.document.body.textContent, /诊断失败：diag boom/);

    // Run successful diag -> error cleared, result shown with copy button
    diagFail = false;
    await act(async () => {
      submitBtn.click();
      await flush();
      await flush();
    });
    assert.doesNotMatch(env.dom.window.document.body.textContent, /诊断失败：diag boom/);
    assert.match(env.dom.window.document.body.textContent, /ok 10\.10\.10\.254/);
    assert.ok(env.dom.window.document.querySelector('button[aria-label^="复制 TCP"]'));
  } finally {
    env.dom.window.setInterval = origSetInterval;
    env.dom.window.clearInterval = origClearInterval;
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('InfraStatusCard handles overview-refresh event, danger UPS tone, collectors warning, and compact header', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const { InfraStatusCard } = await loadModule('../src/components/InfraStatusCard.tsx');
  const root = createRoot(env.dom.window.document.getElementById('root'));
  let calls = 0;
  let upsState = 'low_battery';
  globalThis.fetch = async () => {
    calls += 1;
    return Response.json({
      snapraid: { installed: true, ok: true, summary: '已同步' },
      backup: { jobCount: 1, lastStatus: 'ok', lastOkAt: '2026-12-29T00:00:00Z' },
      ups: { enabled: true, state: upsState, chargePct: 8 },
      collectors: { smart: { failures: 2 } },
    });
  };
  try {
    await act(async () => {
      root.render(React.createElement(InfraStatusCard, { onOpenApp: () => {} }));
      await flush();
    });
    const text = env.dom.window.document.body.textContent || '';
    assert.match(text, /安全与保护概览/);
    assert.match(text, /电量告急/);
    assert.match(text, /部分采集器异常：smart\(2\)/);
    const upsTile = [...env.dom.window.document.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('UPS 保护'),
    );
    assert.match(upsTile.className, /danger/);

    upsState = 'online';
    await act(async () => {
      env.dom.window.dispatchEvent(new env.dom.window.Event('harbordesk:overview-refresh'));
      await flush();
    });
    assert.equal(calls, 2);
    assert.match(env.dom.window.document.body.textContent, /市电在线/);
  } finally {
    await act(async () => root.unmount());
    env.cleanup();
  }
});

test('DiskHealth sorts temperature samples by timestamp, avoids 76C cap and preserveAspectRatio=none, and renders outside axes', async () => {
  const env = setupDom();
  const { createRoot } = require('react-dom/client');
  const { DiskHealth } = await loadModule('../src/components/NasPanels.tsx');
  const root = createRoot(env.dom.window.document.getElementById('root'));
  globalThis.fetch = async (url) => {
    const u = String(url);
    if (u.endsWith('/api/host/nas/disks')) {
      return Response.json({
        disks: [{ path: '/dev/nvme0n1', serial: 'S1', model: 'NVMe Test', kind: 'NVMe', smart: { tempC: 92 } }],
        series: {
          '/dev/nvme0n1': [
            { at: 1735287000, sample: { tempC: 92 } },
            { at: 1735286400, sample: { tempC: 35 } },
            { at: 1735286700, sample: { tempC: 60 } },
          ],
        },
      });
    }
    return new Response('{}', { status: 404 });
  };
  try {
    await act(async () => {
      root.render(React.createElement(DiskHealth));
      await flush();
      await flush();
    });
    const svg = env.dom.window.document.querySelector('svg[aria-label="磁盘温度趋势"]');
    assert.ok(svg);
    assert.equal(svg.getAttribute('preserveAspectRatio'), null);
    const yAxis = env.dom.window.document.querySelector('[data-axis="y"]');
    assert.ok(yAxis);
    assert.match(yAxis.textContent, /94°C/);
    assert.match(yAxis.textContent, /33°C/);
    const poly = svg.querySelector('polyline');
    const pts = (poly.getAttribute('points') || '').trim().split(/\s+/).map((pair) => pair.split(',').map(Number));
    assert.equal(pts.length, 3);
    assert.ok(pts[0][0] < pts[1][0] && pts[1][0] < pts[2][0], 'points must be sorted ascending by time');
    assert.ok(pts[0][1] > pts[1][1] && pts[1][1] > pts[2][1], 'higher temperature (92C) must map to smaller y');
  } finally {
    await act(async () => root.unmount());
    env.cleanup();
  }
});
