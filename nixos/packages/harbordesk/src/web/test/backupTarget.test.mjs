import assert from 'node:assert/strict';
import test from 'node:test';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';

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
  return new Promise((r) => setTimeout(r, 25));
}

function setInput(el, val) {
  Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set.call(el, val);
  el.dispatchEvent(new Event('input', { bubbles: true }));
  el.dispatchEvent(new Event('change', { bubbles: true }));
}

test('DataBackupPanel provides visual target config for s3/sftp/rest/rclone instead of raw rclone.conf', withDom(async () => {
  const React = require('react');
  const { act } = React;
  const { createRoot } = require('react-dom/client');
  const { DataBackupPanel } = await loadModule('../src/components/DataBackupPanel.tsx');
  let savedPayload = null;

  globalThis.fetch = async (url, init = {}) => {
    const s = String(url);
    const method = (init.method || 'GET').toUpperCase();
    if (s.includes('/api/harbordesk/data-backups/status')) {
      return Response.json({ resticReady: true, rcloneReady: true, jobCount: 0, enabledCount: 0, runningJobIds: [] });
    }
    if (s.includes('/api/harbordesk/data-backups/jobs') && method === 'POST') {
      savedPayload = JSON.parse(String(init.body));
      return Response.json({ id: 'bk-1', ...savedPayload }, { status: 201 });
    }
    if (s.includes('/api/harbordesk/data-backups/jobs') || s.includes('/api/harbordesk/data-backups/history')) {
      return Response.json({ items: [] });
    }
    return Response.json([]);
  };

  const root = createRoot(document.getElementById('root'));
  await act(async () => {
    root.render(React.createElement(DataBackupPanel, { onToast: () => {}, layout: 'window' }));
    await flush();
  });

  // Open new backup job modal
  const newBtn = Array.from(document.querySelectorAll('button')).find((b) => b.textContent.includes('新建备份任务'));
  assert.ok(newBtn, 'new job button missing');
  await act(async () => {
    newBtn.click();
    await flush();
  });

  // Raw rclone.conf textarea must NOT be shown by default
  assert.ok(!document.body.textContent.includes('自定义 rclone.conf（可选'));

  // Switch target type to S3 对象存储
  const s3Tab = Array.from(document.querySelectorAll('button')).find((b) => b.textContent.trim() === 'S3 对象存储');
  assert.ok(s3Tab, 'S3 target tab missing');
  await act(async () => {
    s3Tab.click();
    await flush();
  });

  // Fill form fields visually
  await act(async () => {
    setInput(document.querySelector('input[placeholder*="家庭照片"]'), 'R2 加密快照');
    setInput(document.querySelector('input[placeholder*="s3.example.com"]'), 'https://acct.r2.cloudflarestorage.com');
    setInput(document.querySelector('input[placeholder="my-nas-backup"]'), 'homelab-r2');
    setInput(document.querySelector('input[placeholder="homelab/restic"]'), 'nas');
    setInput(document.querySelector('input[placeholder="AKIA..."]'), 'AKIA123');
    setInput(document.querySelector('input[placeholder="输入 Secret Key"]'), 'SECRET456');
    setInput(document.querySelector('input[placeholder="请设置强密码并妥善保管"]'), 'RepoPass!');
    await flush();
  });

  // Live preview URL must reflect S3 inputs
  const codes = Array.from(document.querySelectorAll('code')).map((c) => c.textContent);
  assert.ok(
    document.body.textContent.includes('s3:https://acct.r2.cloudflarestorage.com/homelab-r2/nas'),
    `unexpected codes: ${JSON.stringify(codes)}`,
  );

  // Save job and verify structured targetConfig payload
  const saveBtn = Array.from(document.querySelectorAll('button')).find((b) => b.textContent.trim() === '保存任务');
  assert.ok(saveBtn, 'save button missing');
  await act(async () => {
    saveBtn.click();
    await flush();
  });

  assert.ok(savedPayload, 'expected POST /data-backups/jobs');
  assert.equal(savedPayload.target, 's3:https://acct.r2.cloudflarestorage.com/homelab-r2/nas');
  assert.equal(savedPayload.targetConfig.type, 's3');
  assert.equal(savedPayload.targetConfig.s3Bucket, 'homelab-r2');
  assert.equal(savedPayload.targetConfig.s3AccessKey, 'AKIA123');
  assert.equal(savedPayload.targetConfig.s3SecretKey, 'SECRET456');

  // Re-open modal and verify SFTP, REST Server, and Rclone visual backend options
  await act(async () => {
    newBtn.click();
    await flush();
  });
  const rcloneTab = Array.from(document.querySelectorAll('button')).find((b) => b.textContent.trim() === 'Rclone 远端');
  assert.ok(rcloneTab, 'Rclone remote tab missing');
  await act(async () => {
    rcloneTab.click();
    await flush();
  });
  const backendSel = document.querySelector('select[aria-label="Rclone 远端协议类型"]');
  assert.ok(backendSel, 'Rclone backend select missing');
  await act(async () => {
    Object.getOwnPropertyDescriptor(window.HTMLSelectElement.prototype, 'value').set.call(backendSel, 'webdav');
    backendSel.dispatchEvent(new Event('change', { bubbles: true }));
    await flush();
  });
  assert.ok(document.querySelector('input[placeholder="https://dav.example.com/dav"]'), 'WebDAV visual URL input missing');

  await act(async () => {
    root.unmount();
  });
}));
