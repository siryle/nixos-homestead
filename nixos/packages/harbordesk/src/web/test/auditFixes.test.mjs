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
    plugins: [{
      name: 'stub-css',
      setup(b) {
        b.onLoad({ filter: /\.css$/ }, () => ({ contents: '', loader: 'js' }));
      },
    }],
  });
  const mod = { exports: {} };
  new Function('require', 'module', 'exports', outputFiles[0].text)(require, mod, mod.exports);
  return mod.exports;
}

test('renderMarkdownSafe strips dangerous tags/attrs and adds rel=noopener noreferrer', async () => {
  const dom = new JSDOM('<div></div>', { url: 'http://nas.test' });
  const prev = { window: globalThis.window, document: globalThis.document };
  globalThis.window = dom.window;
  globalThis.document = dom.window.document;
  try {
    const { renderMarkdownSafe } = await loadModule('../src/lib/markdown.ts');
    const html = renderMarkdownSafe(
      '# Title\n\n<script>alert(1)</script><iframe src="https://evil.test"></iframe><form><button>x</button></form>\n\n<p style="color:red" onclick="alert(2)">ok</p>\n\n[link](https://example.com)',
    );
    assert.doesNotMatch(html, /<script|<iframe|<form|<button|onclick=|style=/i);
    assert.match(html, /rel="noopener noreferrer"/);
    assert.match(html, /target="_blank"/);
    assert.match(html, /Title/);
  } finally {
    dom.window.close();
    globalThis.window = prev.window;
    globalThis.document = prev.document;
  }
});

test('detectCodeLanguageLabel lives in lightweight fileMeta module', async () => {
  const { detectCodeLanguageLabel } = await loadModule('../src/lib/fileMeta.ts');
  assert.equal(detectCodeLanguageLabel('compose.yaml'), 'YAML');
  assert.equal(detectCodeLanguageLabel('README.mdx'), 'Markdown');
  assert.equal(detectCodeLanguageLabel('configuration.nix'), 'Nix');
  assert.equal(detectCodeLanguageLabel('archive.zip'), null);
});

test('StackEditorModal renders partial stack status accurately instead of 非活动', async () => {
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
    const { StackEditorModal } = await loadModule('../src/components/StackEditorModal.tsx');
    await act(async () =>
      root.render(
        React.createElement(StackEditorModal, {
          stack: {
            name: 'demo-stack',
            status: 'partial',
            services: '1/2',
            cpu: '1%',
            mem: '10 MB',
            port: 8080,
            desc: 'partial test',
            tint: '',
            composeYaml: 'services:\n  app:\n    image: alpine\n',
            envText: '',
          },
          onClose: () => {},
          onSave: async () => {},
          onRedeploy: async () => {},
          onToast: () => {},
        }),
      ),
    );
    assert.match(document.body.textContent, /部分运行/);
    assert.doesNotMatch(document.body.textContent, /非活动/);
  } finally {
    await act(async () => root.unmount());
    dom.window.close();
    for (const k of Object.keys(prev)) {
      if (prev[k] === undefined) delete globalThis[k];
      else globalThis[k] = prev[k];
    }
  }
});
