import assert from 'node:assert/strict';
import test from 'node:test';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';
import { createRoot } from 'react-dom/client';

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
      'HTMLVideoElement',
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

test('videoSubtitles parses SRT, VTT, ASS, matches sibling subtitles, and persists resume position', withDom(async () => {
  const {
    parseSubtitles,
    findActiveSubtitles,
    findMatchingSubtitles,
    needsTranscodeVideo,
    formatResolutionLabel,
    loadResumePosition,
    saveResumePosition,
  } = await loadModule('../src/lib/videoSubtitles.ts');

  const srt = `1
00:00:02,000 --> 00:00:05,500
<i>你好世界</i>
Hello World

2
00:00:06,000 --> 00:00:09,000
第二句`;
  const srtCues = parseSubtitles(srt, 'movie.srt');
  assert.equal(srtCues.length, 2);
  assert.equal(srtCues[0].text, '你好世界\nHello World');
  assert.deepEqual(findActiveSubtitles(srtCues, 3.0), ['你好世界\nHello World']);
  assert.deepEqual(findActiveSubtitles(srtCues, 5.8), []);

  const ass = `[Script Info]
Title: Test
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:10.00,0:00:14.50,Default,,0,0,0,,{\\an8}古琴教学\\N第一课`;
  const assCues = parseSubtitles(ass, 'lesson.ass');
  assert.equal(assCues.length, 1);
  assert.equal(assCues[0].text, '古琴教学\n第一课');

  const subs = findMatchingSubtitles('Movie.2026.mp4', [
    { name: 'Movie.2026.chs.srt' },
    { name: 'Movie.2026.eng.vtt' },
    { name: 'Other.srt' },
  ]);
  assert.equal(subs.length, 2);
  assert.equal(subs[0].label, '简体中文 (SRT)');
  assert.equal(subs[1].label, 'English (VTT)');

  assert.equal(needsTranscodeVideo('古琴教学.flv'), true);
  assert.equal(needsTranscodeVideo('movie.mp4'), false);
  assert.equal(formatResolutionLabel(3840, 2160), '4K · 2160p');

  saveResumePosition('vid-1', 125, 600);
  assert.equal(loadResumePosition('vid-1'), 125);
  saveResumePosition('vid-1', 595, 600); // within 15s of end clears resume
  assert.equal(loadResumePosition('vid-1'), 0);
}));

test('VideoPlayer routes .flv through /api/files/video, loads SRT subtitles, and opens episode drawer', withDom(async () => {
  const { VideoPlayer } = await loadModule('../src/components/VideoPlayer.tsx');

  const flv1 = {
    id: '1::study/lesson01.flv',
    mount: '1',
    relPath: 'study/lesson01.flv',
    name: 'lesson01.flv',
    kind: 'vid',
    cat: 'vid',
    size: '10.1 MB',
    mtime: '2026-07-11',
    perm: '-rw-r--r--',
    folder: 'study',
    rawUrl: '/api/files/raw?mountId=1&path=study%2Flesson01.flv',
  };
  const flv2 = {
    ...flv1,
    id: '1::study/lesson02.flv',
    relPath: 'study/lesson02.flv',
    name: 'lesson02.flv',
  };
  const srtFile = {
    id: '1::study/lesson01.chs.srt',
    mount: '1',
    relPath: 'study/lesson01.chs.srt',
    name: 'lesson01.chs.srt',
    kind: 'text',
    cat: 'code',
    size: '1 KB',
    mtime: '2026-07-11',
    perm: '-rw-r--r--',
    folder: 'study',
  };

  let selected = null;
  const container = document.createElement('div');
  document.body.appendChild(container);
  const root = createRoot(container);

  await act(async () => {
    root.render(
      React.createElement(VideoPlayer, {
        item: flv1,
        srcUrl: flv1.rawUrl,
        siblings: [flv1, flv2, srtFile],
        onSelectSibling: (n) => { selected = n; },
        loadSiblingText: async () => '1\n00:00:00,000 --> 00:00:10,000\n古琴第一讲',
      }),
    );
    await flush();
  });

  const video = container.querySelector('video');
  assert.ok(video, 'video element missing');
  assert.ok(video.getAttribute('src')?.startsWith('/api/files/video?'), `expected /api/files/video src for .flv, got ${video.getAttribute('src')}`);
  assert.ok(container.textContent.includes('FLV'));
  assert.ok(container.textContent.includes('CC'));
  assert.ok(container.textContent.includes('古琴第一讲'));

  // Open episode drawer and select lesson02.flv
  const epBtn = container.querySelector('button[aria-label="同目录选集"]');
  assert.ok(epBtn, 'episode drawer button missing');
  await act(async () => {
    epBtn.click();
    await flush();
  });
  const ep2Btn = Array.from(container.querySelectorAll('button')).find((b) => b.textContent.includes('lesson02.flv'));
  assert.ok(ep2Btn, 'episode 2 button missing');
  await act(async () => {
    ep2Btn.click();
    await flush();
  });
  assert.equal(selected?.name, 'lesson02.flv');

  await act(async () => {
    root.unmount();
  });
  container.remove();
}));
