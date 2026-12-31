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
      'HTMLSelectElement',
      'HTMLAudioElement',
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

test('audioMeta parses filenames, LRC lyrics, CUE sheets, and resolves APE/WAV mismatches', async () => {
  const {
    parseAudioFilename,
    parseLrc,
    parseCueSheet,
    resolveCueAudioFile,
    needsTranscodeAudio,
    parseAudioHeaderBytes,
  } = await loadModule('../src/lib/audioMeta.ts');

  const f = parseAudioFilename('不愿开口的秘密（正式版） - 艾岩.mp3');
  assert.equal(f.title, '不愿开口的秘密（正式版）');
  assert.equal(f.artist, '艾岩');
  assert.equal(f.format, 'MP3');

  const lrc = parseLrc('[ti:test]\n[00:10.50][01:02.00]副歌\n[00:05.00]第一句');
  assert.equal(lrc.length, 3);
  assert.equal(lrc[0].text, '第一句');
  assert.equal(lrc[1].time, 10.5);
  assert.equal(lrc[2].time, 62);

  const cueRaw = `REM DATE 1994
PERFORMER "群星"
TITLE "中国音乐大全·古琴卷·卷四"
FILE "中国音乐大全·古琴卷·卷四.wav" WAVE
  TRACK 01 AUDIO
    TITLE "流水"
    PERFORMER "管平湖"
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "广陵散"
    INDEX 01 07:15:37`;
  const sheet = parseCueSheet(cueRaw);
  assert.equal(sheet.title, '中国音乐大全·古琴卷·卷四');
  assert.equal(sheet.tracks.length, 2);
  assert.equal(sheet.tracks[0].title, '流水');
  assert.equal(sheet.tracks[0].performer, '管平湖');
  assert.equal(sheet.tracks[1].performer, '群星');
  assert.ok(Math.abs(sheet.tracks[1].startSec - (7 * 60 + 15 + 37 / 75)) < 0.01);
  assert.equal(sheet.tracks[0].endSec, sheet.tracks[1].startSec);

  const matched = resolveCueAudioFile('中国音乐大全·古琴卷·卷四.cue', sheet, [
    { name: '中国音乐大全·古琴卷·卷四.ape' },
    { name: '中国音乐大全·古琴卷·卷四.cue' },
  ]);
  assert.equal(matched?.name, '中国音乐大全·古琴卷·卷四.ape');
  assert.equal(needsTranscodeAudio('中国音乐大全·古琴卷·卷四.ape'), true);
  assert.equal(needsTranscodeAudio('song.mp3'), false);

  // Synthetic ID3v2.3 UTF-8 TIT2 + TPE1 frame test
  const enc = new TextEncoder();
  const makeFrame = (id, text) => {
    const body = new Uint8Array([3, ...enc.encode(text)]);
    const frame = new Uint8Array(10 + body.length);
    for (let i = 0; i < 4; i++) frame[i] = id.charCodeAt(i);
    frame[7] = body.length;
    frame.set(body, 10);
    return frame;
  };
  const f1 = makeFrame('TIT2', '夜曲');
  const f2 = makeFrame('TPE1', '周杰伦');
  const tagSize = f1.length + f2.length;
  const id3 = new Uint8Array(10 + tagSize);
  id3.set([0x49, 0x44, 0x33, 3, 0, 0, 0, 0, 0, tagSize], 0);
  id3.set(f1, 10);
  id3.set(f2, 10 + f1.length);
  const meta = parseAudioHeaderBytes(id3, 'unknown.mp3');
  assert.equal(meta.title, '夜曲');
  assert.equal(meta.artist, '周杰伦');
});

test('AudioPlayer renders CUE+APE split tracks using /api/files/audio transcode URL and parses LRC', withDom(async () => {
  const { AudioPlayer } = await loadModule('../src/components/AudioPlayer.tsx');

  const cueText = `PERFORMER "古琴名家"
TITLE "中国音乐大全·古琴卷·卷四"
FILE "中国音乐大全·古琴卷·卷四.ape" WAVE
  TRACK 01 AUDIO
    TITLE "阳关三叠"
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "平沙落雁"
    INDEX 01 05:20:00`;

  const apeItem = {
    id: '1::media/中国音乐大全·古琴卷·卷四.ape',
    mount: '1',
    relPath: 'media/中国音乐大全·古琴卷·卷四.ape',
    name: '中国音乐大全·古琴卷·卷四.ape',
    kind: 'audio',
    cat: 'audio',
    size: '160 MB',
    sizeBytes: 160 * 1024 * 1024,
    mtime: '2026-07-11',
    perm: '-rw-r--r--',
    folder: 'media',
    rawUrl: '/api/files/raw?mountId=1&path=media%2Ftest.ape',
  };
  const cueItem = {
    id: '1::media/中国音乐大全·古琴卷·卷四.cue',
    mount: '1',
    relPath: 'media/中国音乐大全·古琴卷·卷四.cue',
    name: '中国音乐大全·古琴卷·卷四.cue',
    kind: 'audio',
    cat: 'audio',
    size: '400 B',
    sizeBytes: 400,
    mtime: '2026-07-11',
    perm: '-rw-r--r--',
    folder: 'media',
    rawUrl: '/api/files/raw?mountId=1&path=media%2Ftest.cue',
  };

  const container = document.createElement('div');
  document.body.appendChild(container);
  const root = createRoot(container);

  await act(async () => {
    root.render(
      React.createElement(AudioPlayer, {
        item: cueItem,
        siblings: [apeItem, cueItem],
        loadSiblingText: async () => cueText,
      }),
    );
    await flush();
  });

  const audio = container.querySelector('audio');
  assert.ok(audio, 'audio element missing');
  assert.ok(audio.getAttribute('src')?.startsWith('/api/files/audio?'), `expected /api/files/audio src, got ${audio.getAttribute('src')}`);
  assert.ok(container.textContent.includes('阳关三叠'));
  assert.ok(container.textContent.includes('平沙落雁'));
  assert.ok(container.textContent.includes('APE + CUE'));

  // Clicking second CUE track updates title to 平沙落雁
  const track2Btn = Array.from(container.querySelectorAll('button')).find((b) => b.textContent.includes('平沙落雁'));
  assert.ok(track2Btn, 'track 2 button missing');
  await act(async () => {
    track2Btn.click();
    await flush();
  });
  assert.ok(container.querySelector('h2')?.textContent?.includes('平沙落雁'));

  await act(async () => {
    root.unmount();
  });
  container.remove();
}));
