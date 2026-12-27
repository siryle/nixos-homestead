import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';

const require = createRequire(import.meta.url);

async function loadComponent(relPath, exportName) {
  const { outputFiles } = await build({
    entryPoints: [new URL(relPath, import.meta.url).pathname.replace(/^\/([A-Z]:)/i, '$1')],
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    jsx: 'automatic',
    external: ['react', 'react-dom', 'react/jsx-runtime', 'lucide-react'],
    plugins: [{
      name: 'stub-css',
      setup(b) {
        b.onLoad({ filter: /\.css$/ }, () => ({ contents: '', loader: 'js' }));
      },
    }],
  });
  const mod = { exports: {} };
  new Function('require', 'module', 'exports', outputFiles[0].text)(require, mod, mod.exports);
  return mod.exports[exportName];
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

test('StacksView removes overview tab and recent activity completely', withDom(async (root) => {
  const StacksView = await loadComponent('../src/components/StacksView.tsx', 'StacksView');
  await act(async () => root.render(React.createElement(StacksView, {
    live: true,
    workspace: {
      info: { name: 'homeserver', version: '29.10.1', os: 'NixOS', arch: 'x86_64', cpus: 16, totalMemory: 16 * 1024 ** 3, connected: true },
      backups: [],
      events: [{ id: '1', title: '重启应用栈', detail: '完成', kind: 'info', at: new Date().toISOString() }],
      updates: { checkedAt: null, updates: {}, errors: {} },
      settings: { hostLabel: '', backupSchedule: 'off', updateCheckSchedule: 'off', autoUpdateSchedule: 'off', blacklist: [] },
    },
    containers: [],
    stacks: [{ name: 'metacine', status: 'running', services: '1/1', cpu: '0.1%', mem: '64 MB', port: 8080, desc: '', tint: '', composeYaml: '', envText: '' }],
    images: [],
    volumes: [],
    networks: [],
    unusedVols: [],
    onClearInitialEditor: () => {},
    onAction: async () => {},
    onToast: () => {},
  })));
  const buttons = [...document.querySelectorAll('button')].map((b) => b.textContent?.trim());
  assert.ok(!buttons.includes('概览'), 'overview tab must be removed');
  assert.ok(buttons.some((t) => t?.startsWith('应用栈')), 'stacks tab must remain');
  assert.doesNotMatch(document.body.textContent, /近期活动/);
  assert.match(document.body.textContent, /metacine/);
}));

test('SettingsView merges Docker metrics with Docker right of OS and shows hardware info for admins only', withDom(async (root) => {
  const SettingsView = await loadComponent('../src/components/SettingsView.tsx', 'SettingsView');
  const baseProps = {
    live: true,
    status: {
      app: 'HarborDesk', version: '0.9.7', mode: 'integrated', demo: false,
      hostname: 'homeserver', os: 'linux', arch: 'amd64', goVersion: 'go1.24',
      dataDir: '/var/lib/harbordesk', stacksDir: '/opt/stacks',
      webHost: '0.0.0.0', webPort: '8090', ffmpeg: true, time: '', services: {},
    },
    theme: 'light',
    stacks: [{ name: 'metacine', status: 'running', services: '1/1', cpu: '0.1%', mem: '64 MB', port: 8080, desc: '', tint: '', composeYaml: '', envText: '' }],
    mounts: [],
    registries: [],
    automation: { hostLabel: '', backupSchedule: 'off', updateCheckSchedule: 'off', autoUpdateSchedule: 'off', blacklist: [] },
    workspace: {
      info: { name: 'homeserver', version: '29.10.1', os: 'NixOS 26.11 (Zokor)', arch: 'x86_64', cpus: 16, totalMemory: 16 * 1024 ** 3, usedMemory: 5 * 1024 ** 3, cpu: 7.1, connected: true },
      backups: [], events: [], updates: { checkedAt: null, updates: {}, errors: {} },
      settings: { hostLabel: '', backupSchedule: 'off', updateCheckSchedule: 'off', autoUpdateSchedule: 'off', blacklist: [] },
    },
    containers: [{ id: 'c1', name: 'metacine', image: 'img', stack: 'metacine', state: 'running', status: 'Up', ports: '', portMappings: [], cpu: null, memory: null }],
    hardware: {
      cpuModel: 'Intel(R) Core(TM) i5-13500',
      cpuCores: 14, cpuThreads: 20,
      cpuTempC: 42,
      fans: [{ label: 'CPU Fan', rpm: 1180 }, { label: 'System Fan', rpm: 920 }],
      disks: [
        { device: '/dev/nvme0n1', model: 'Samsung SSD 980 PRO 1TB', kind: 'NVMe', sizeBytes: 1000204886016, tempC: 38 },
        { device: '/dev/sda', model: 'WDC WD80EFZZ-68BTXN0', kind: 'HDD', sizeBytes: 8001563222016, tempC: 34 },
      ],
    },
    onThemeChange: () => {},
    onRefreshStatus: () => {},
    onAction: async () => {},
    onToast: () => {},
  };

  await act(async () => root.render(React.createElement(SettingsView, { ...baseProps, isAdmin: true })));
  const adminText = document.body.textContent;
  assert.match(adminText, /NixOS 26\.11 \(Zokor\)/);
  assert.match(adminText, /Docker已连接 · 29\.10\.1/);
  assert.match(adminText, /Intel\(R\) Core\(TM\) i5-13500/);
  assert.match(adminText, /核心 14 核 \/ 20 线程/);
  assert.match(adminText, /占用 7\.1%/);
  assert.match(adminText, /占用 31%/);
  assert.match(adminText, /42 °C/);
  assert.match(adminText, /CPU 1180 RPM/);
  assert.match(adminText, /系统 920 RPM/);
  const fanRows = [...document.querySelectorAll('.settings-status-fan-row')];
  assert.equal(fanRows.length, 2);
  assert.deepEqual(
    fanRows.map((row) => [
      row.querySelector('.settings-status-fan-label')?.textContent,
      row.querySelector('.settings-status-fan-rpm')?.textContent,
      row.querySelector('.settings-status-fan-unit')?.textContent,
    ]),
    [['CPU', '1180', 'RPM'], ['系统', '920', 'RPM']],
  );
  assert.match(adminText, /Samsung SSD 980 PRO 1TB/);
  assert.match(adminText, /1 TB/);
  assert.match(adminText, /38 °C/);
  assert.match(adminText, /WDC WD80EFZZ-68BTXN0/);
  assert.match(adminText, /8 TB/);
  assert.match(adminText, /34 °C/);
  // Verify logical ordering: Host -> OS -> Docker (with version) -> Containers -> Stacks -> Hardware
  const idxSys = adminText.indexOf('系统NixOS');
  const idxDocker = adminText.indexOf('Docker已连接 · 29.10.1');
  const idxContainers = adminText.indexOf('容器 / 运行中');
  const idxHardware = adminText.indexOf('硬件与散热');
  assert.ok(idxSys >= 0 && idxDocker > idxSys && idxContainers > idxDocker && idxHardware > idxContainers, 'Runtime status order mismatch');
  assert.doesNotMatch(adminText, /Docker 版本/);
  assert.doesNotMatch(adminText, /外观主题/);

  await act(async () => root.render(React.createElement(SettingsView, { ...baseProps, isAdmin: true, hardware: { ...baseProps.hardware, cpuCores: 0, cpuThreads: 16 } })));
  assert.match(document.body.textContent, /核心 — \/ 16 线程/);
  assert.doesNotMatch(document.body.textContent, /16 核/);

  await act(async () => root.render(React.createElement(SettingsView, { ...baseProps, isAdmin: false })));
  const userText = document.body.textContent;
  assert.match(userText, /系统平台/);
  assert.doesNotMatch(userText, /Docker已连接/);
  assert.doesNotMatch(userText, /CPU 型号/);
  assert.doesNotMatch(userText, /硬盘 · \/dev/);
}));
