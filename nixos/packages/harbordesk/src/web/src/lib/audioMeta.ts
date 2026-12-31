export interface LyricLine {
  time: number; // seconds, -1 for untimed lines
  text: string;
}

export interface CueTrack {
  number: number;
  title: string;
  performer: string;
  file: string;
  startSec: number;
  endSec?: number; // undefined for last track until audio duration is known
}

export interface CueSheet {
  title: string;
  performer: string;
  date: string;
  genre: string;
  files: string[];
  tracks: CueTrack[];
}

export function isCueFile(filename: string): boolean {
  return /\.cue$/i.test(filename.trim());
}

export function needsTranscodeAudio(filename: string): boolean {
  return /\.(ape|wma|wv|tta|dsf|dff)$/i.test(filename.trim());
}

export function fileStem(filename: string): string {
  const dot = filename.lastIndexOf('.');
  return (dot > 0 ? filename.slice(0, dot) : filename).trim().toLowerCase();
}

function unquoteCueValue(raw: string): string {
  const s = raw.trim();
  if (s.length >= 2 && s.startsWith('"') && s.endsWith('"')) {
    return s.slice(1, -1).trim();
  }
  return s;
}

function parseCueIndexSeconds(raw: string): number | null {
  const m = /^(\d{1,3}):(\d{1,2}):(\d{1,2})$/.exec(raw.trim());
  if (!m) return null;
  const min = Number(m[1]);
  const sec = Number(m[2]);
  const frames = Number(m[3]); // 75 frames per second on CD-DA
  if (!Number.isFinite(min) || !Number.isFinite(sec) || !Number.isFinite(frames)) return null;
  return min * 60 + sec + frames / 75;
}

export function parseCueSheet(raw: string): CueSheet {
  const sheet: CueSheet = {
    title: '',
    performer: '',
    date: '',
    genre: '',
    files: [],
    tracks: [],
  };
  let currentFile = '';
  let currentTrack: CueTrack | null = null;

  for (const rawLine of raw.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line) continue;

    if (/^REM\s+/i.test(line)) {
      const rest = line.replace(/^REM\s+/i, '').trim();
      if (/^DATE\s+/i.test(rest) && !sheet.date) {
        sheet.date = unquoteCueValue(rest.replace(/^DATE\s+/i, ''));
      } else if (/^GENRE\s+/i.test(rest) && !sheet.genre) {
        sheet.genre = unquoteCueValue(rest.replace(/^GENRE\s+/i, ''));
      }
      continue;
    }

    const fileMatch = /^FILE\s+(?:"([^"]+)"|(\S+))\s+/i.exec(line);
    if (fileMatch) {
      currentFile = (fileMatch[1] ?? fileMatch[2] ?? '').trim();
      if (currentFile && !sheet.files.includes(currentFile)) {
        sheet.files.push(currentFile);
      }
      continue;
    }

    const trackMatch = /^TRACK\s+(\d+)\s+(\S+)/i.exec(line);
    if (trackMatch) {
      if (currentTrack) sheet.tracks.push(currentTrack);
      if (trackMatch[2].toUpperCase() === 'AUDIO') {
        currentTrack = {
          number: Number(trackMatch[1]),
          title: '',
          performer: '',
          file: currentFile,
          startSec: 0,
        };
      } else {
        // Non-AUDIO track (e.g. MODE1/2352 data track on CD-Extra): stop attaching metadata to prior track.
        currentTrack = null;
      }
      continue;
    }

    if (/^TITLE\s+/i.test(line)) {
      const val = unquoteCueValue(line.replace(/^TITLE\s+/i, ''));
      if (currentTrack) currentTrack.title = val;
      else sheet.title = val;
      continue;
    }

    if (/^PERFORMER\s+/i.test(line)) {
      const val = unquoteCueValue(line.replace(/^PERFORMER\s+/i, ''));
      if (currentTrack) currentTrack.performer = val;
      else sheet.performer = val;
      continue;
    }

    const idxMatch = /^INDEX\s+(\d+)\s+(\d{1,3}:\d{1,2}:\d{1,2})/i.exec(line);
    if (idxMatch && currentTrack) {
      const idxNum = Number(idxMatch[1]);
      const sec = parseCueIndexSeconds(idxMatch[2]);
      if (sec !== null && (idxNum === 1 || (idxNum === 0 && currentTrack.startSec === 0))) {
        currentTrack.startSec = sec;
      }
    }
  }
  if (currentTrack) sheet.tracks.push(currentTrack);

  // Fill defaults and compute endSec for tracks sharing the same audio file
  for (let i = 0; i < sheet.tracks.length; i++) {
    const t = sheet.tracks[i];
    if (!t.performer) t.performer = sheet.performer;
    if (!t.title) t.title = `音轨 ${String(t.number).padStart(2, '0')}`;
    const next = sheet.tracks[i + 1];
    if (next && next.file === t.file && next.startSec >= t.startSec) {
      t.endSec = next.startSec;
    }
  }
  return sheet;
}

export function resolveCueAudioFile<T extends { name: string }>(
  cueFilename: string,
  cue: CueSheet,
  siblings: readonly T[],
): T | undefined {
  const audioExtRe = /\.(ape|flac|wav|wv|tta|m4a|mp3|ogg|opus|aac|wma|dsf|dff)$/i;
  const audioSiblings = siblings.filter((s) => audioExtRe.test(s.name));
  if (audioSiblings.length === 0) return undefined;

  // 1. Exact filename match from CUE FILE directive
  for (const f of cue.files) {
    const base = f.replace(/^.*[/\\]/, '').toLowerCase();
    const exact = audioSiblings.find((s) => s.name.toLowerCase() === base);
    if (exact) return exact;
  }
  // 2. Same stem as CUE FILE directive (handles classic FILE "album.wav" paired with album.ape/flac)
  for (const f of cue.files) {
    const targetStem = fileStem(f.replace(/^.*[/\\]/, ''));
    const byStem = audioSiblings.find((s) => fileStem(s.name) === targetStem);
    if (byStem) return byStem;
  }
  // 3. Same stem as the .cue filename itself
  const cueStem = fileStem(cueFilename);
  return audioSiblings.find((s) => fileStem(s.name) === cueStem);
}

export interface AudioMetadata {
  title: string;
  artist: string;
  album: string;
  year: string;
  format: string;
  bitrateKbps?: number;
  sampleRateHz?: number;
  bitDepth?: number;
  coverUrl?: string; // blob: URL created from embedded cover; caller must revoke
  embeddedLyrics?: string;
}

export type AudioLoopMode = 'list' | 'one' | 'shuffle';

export interface AudioPrefs {
  volume: number;
  muted: boolean;
  rate: number;
  loopMode: AudioLoopMode;
}

const AUDIO_PREFS_KEY = 'harbordesk-audio-prefs-v1';
const MAX_TAG_BYTES = 1536 * 1024; // 1.5 MiB cap for tag + embedded cover art

export function loadAudioPrefs(): AudioPrefs {
  const fallback: AudioPrefs = { volume: 0.85, muted: false, rate: 1, loopMode: 'list' };
  try {
    const raw = window.localStorage.getItem(AUDIO_PREFS_KEY);
    if (!raw) return fallback;
    const p = JSON.parse(raw) as Partial<AudioPrefs>;
    const volume =
      typeof p.volume === 'number' && Number.isFinite(p.volume)
        ? Math.max(0, Math.min(1, p.volume))
        : fallback.volume;
    const muted = Boolean(p.muted);
    const rate =
      typeof p.rate === 'number' && [0.75, 1, 1.25, 1.5, 2].includes(p.rate)
        ? p.rate
        : fallback.rate;
    const loopMode: AudioLoopMode =
      p.loopMode === 'one' || p.loopMode === 'shuffle' || p.loopMode === 'list'
        ? p.loopMode
        : fallback.loopMode;
    return { volume, muted, rate, loopMode };
  } catch {
    return fallback;
  }
}

export function saveAudioPrefs(prefs: AudioPrefs): void {
  try {
    window.localStorage.setItem(AUDIO_PREFS_KEY, JSON.stringify(prefs));
  } catch {
    // Ignore blocked storage.
  }
}

export function formatAudioTime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '00:00';
  const total = Math.floor(seconds);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  if (h > 0) {
    return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  }
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

export function formatSampleRate(hz?: number): string {
  if (!hz || !Number.isFinite(hz) || hz <= 0) return '';
  const khz = hz / 1000;
  return Number.isInteger(khz) ? `${khz} kHz` : `${khz.toFixed(1)} kHz`;
}

export function parseAudioFilename(filename: string): {
  title: string;
  artist: string;
  format: string;
} {
  const dot = filename.lastIndexOf('.');
  const ext = dot > 0 ? filename.slice(dot + 1).toUpperCase() : 'AUDIO';
  const base = (dot > 0 ? filename.slice(0, dot) : filename).trim();
  // Strip common leading track numbers like "01. " or "02 - "
  const withoutTrack = base.replace(/^\d{1,3}\s*[._-]\s*/, '').trim() || base;
  const sepIdx = withoutTrack.indexOf(' - ');
  if (sepIdx > 0 && sepIdx < withoutTrack.length - 3) {
    const left = withoutTrack.slice(0, sepIdx).trim();
    const right = withoutTrack.slice(sepIdx + 3).trim();
    if (left && right) {
      return { title: left, artist: right, format: ext };
    }
  }
  return { title: withoutTrack || filename, artist: '', format: ext };
}

export function parseLrc(raw: string): LyricLine[] {
  const timed: LyricLine[] = [];
  const plain: LyricLine[] = [];
  const tagRe = /\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]/g;

  for (const rawLine of raw.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line) continue;
    tagRe.lastIndex = 0;
    const times: number[] = [];
    let match: RegExpExecArray | null;
    while ((match = tagRe.exec(line)) !== null) {
      const min = Number(match[1]);
      const sec = Number(match[2]);
      const fracRaw = match[3] || '';
      const frac =
        fracRaw.length === 3
          ? Number(fracRaw) / 1000
          : fracRaw.length === 2
            ? Number(fracRaw) / 100
            : fracRaw.length === 1
              ? Number(fracRaw) / 10
              : 0;
      if (Number.isFinite(min) && Number.isFinite(sec)) {
        times.push(min * 60 + sec + frac);
      }
    }
    const text = line.replace(tagRe, '').trim();
    if (times.length > 0) {
      if (!text) continue;
      for (const t of times) {
        timed.push({ time: t, text });
      }
    } else if (!/^\[[a-z]{2,8}:.*\]$/i.test(line)) {
      plain.push({ time: -1, text: line });
    }
  }

  if (timed.length > 0) {
    timed.sort((a, b) => a.time - b.time);
    return timed;
  }
  return plain;
}

export function generateAudioWaveform(seed: string, count = 48): number[] {
  let h = 2166136261;
  for (let i = 0; i < seed.length; i++) {
    h ^= seed.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  const out: number[] = [];
  for (let i = 0; i < count; i++) {
    h ^= h << 13;
    h ^= h >>> 17;
    h ^= h << 5;
    const rand = (h >>> 0) / 4294967295;
    const pos = i / Math.max(1, count - 1);
    const envelope = Math.sin(pos * Math.PI) * 0.55 + 0.45;
    const phrase = Math.sin(pos * Math.PI * 5 + (h & 7)) * 0.2 + 0.8;
    const val = Math.round(Math.max(18, Math.min(100, (0.28 + rand * 0.72) * envelope * phrase * 100)));
    out.push(val);
  }
  return out;
}

function normalizeImageMime(raw: string, bytes: Uint8Array): string {
  const low = raw.trim().toLowerCase();
  if (low === 'image/png' || low === 'png') return 'image/png';
  if (low === 'image/webp' || low === 'webp') return 'image/webp';
  if (low === 'image/gif' || low === 'gif') return 'image/gif';
  if (low === 'image/jpeg' || low === 'image/jpg' || low === 'jpg' || low === 'jpeg') return 'image/jpeg';
  // Magic bytes fallback
  if (bytes.length >= 4 && bytes[0] === 0x89 && bytes[1] === 0x50 && bytes[2] === 0x4e && bytes[3] === 0x47) {
    return 'image/png';
  }
  if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xd8) {
    return 'image/jpeg';
  }
  if (bytes.length >= 12 && bytes[0] === 0x52 && bytes[1] === 0x49 && bytes[8] === 0x57 && bytes[9] === 0x45) {
    return 'image/webp';
  }
  return '';
}

function makeCoverBlobUrl(mime: string, data: Uint8Array): string | undefined {
  if (data.length < 32 || data.length > 4 * 1024 * 1024) return undefined;
  const safeMime = normalizeImageMime(mime, data);
  if (!safeMime) return undefined;
  if (typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') return undefined;
  const copy = new Uint8Array(data.byteLength);
  copy.set(data);
  return URL.createObjectURL(new Blob([copy], { type: safeMime }));
}

function decodeID3Text(encoding: number, bytes: Uint8Array): string {
  if (bytes.length === 0) return '';
  let end = bytes.length;
  if (encoding === 1 || encoding === 2) {
    while (end >= 2 && bytes[end - 1] === 0 && bytes[end - 2] === 0) end -= 2;
  } else {
    while (end > 0 && bytes[end - 1] === 0) end -= 1;
  }
  const slice = bytes.subarray(0, end);
  if (slice.length === 0) return '';
  try {
    if (encoding === 3) return new TextDecoder('utf-8').decode(slice).trim();
    if (encoding === 2) return new TextDecoder('utf-16be').decode(slice).trim();
    if (encoding === 1) {
      if (slice.length >= 2 && slice[0] === 0xfe && slice[1] === 0xff) {
        return new TextDecoder('utf-16be').decode(slice.subarray(2)).trim();
      }
      if (slice.length >= 2 && slice[0] === 0xff && slice[1] === 0xfe) {
        return new TextDecoder('utf-16le').decode(slice.subarray(2)).trim();
      }
      return new TextDecoder('utf-16le').decode(slice).trim();
    }
    return new TextDecoder('iso-8859-1').decode(slice).trim();
  } catch {
    return '';
  }
}

function findNullTerminator(bytes: Uint8Array, start: number, wide: boolean): number {
  if (wide) {
    for (let i = start; i + 1 < bytes.length; i += 2) {
      if (bytes[i] === 0 && bytes[i + 1] === 0) return i;
    }
    return bytes.length;
  }
  for (let i = start; i < bytes.length; i++) {
    if (bytes[i] === 0) return i;
  }
  return bytes.length;
}

function readU32BE(b: Uint8Array, off: number): number {
  return ((b[off] << 24) | (b[off + 1] << 16) | (b[off + 2] << 8) | b[off + 3]) >>> 0;
}

function readU32LE(b: Uint8Array, off: number): number {
  return (b[off] | (b[off + 1] << 8) | (b[off + 2] << 16) | (b[off + 3] << 24)) >>> 0;
}

function readSynchsafe(b: Uint8Array, off: number): number {
  return (
    ((b[off] & 0x7f) << 21) |
    ((b[off + 1] & 0x7f) << 14) |
    ((b[off + 2] & 0x7f) << 7) |
    (b[off + 3] & 0x7f)
  );
}

const MPEG1_L3_BITRATES = [0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0];
const MPEG1_SRATES = [44100, 48000, 32000, 0];
const MPEG2_L3_BITRATES = [0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0];
const MPEG2_SRATES = [22050, 24000, 16000, 0];

function probeMpegFrame(buf: Uint8Array, start: number): { bitrateKbps?: number; sampleRateHz?: number } {
  const limit = Math.min(buf.length - 4, start + 4096);
  for (let i = Math.max(0, start); i < limit; i++) {
    if (buf[i] === 0xff && (buf[i + 1] & 0xe0) === 0xe0) {
      const versionBits = (buf[i + 1] >> 3) & 0x03;
      const layerBits = (buf[i + 1] >> 1) & 0x03;
      const brIdx = (buf[i + 2] >> 4) & 0x0f;
      const srIdx = (buf[i + 2] >> 2) & 0x03;
      if (layerBits !== 1 || brIdx === 0 || brIdx === 15 || srIdx === 3) continue;
      if (versionBits === 3) {
        return { bitrateKbps: MPEG1_L3_BITRATES[brIdx], sampleRateHz: MPEG1_SRATES[srIdx] };
      }
      if (versionBits === 2) {
        return { bitrateKbps: MPEG2_L3_BITRATES[brIdx], sampleRateHz: MPEG2_SRATES[srIdx] };
      }
    }
  }
  return {};
}

function parseID3v2(buf: Uint8Array, meta: AudioMetadata): void {
  if (buf.length < 10 || buf[0] !== 0x49 || buf[1] !== 0x44 || buf[2] !== 0x33) return;
  const ver = buf[3];
  if (ver !== 3 && ver !== 4) return;
  const flags = buf[5];
  const tagSize = readSynchsafe(buf, 6);
  const tagEnd = Math.min(buf.length, 10 + tagSize);
  let pos = 10;
  // Skip extended header if present
  if ((flags & 0x40) !== 0 && pos + 4 <= tagEnd) {
    const extSize = ver === 4 ? readSynchsafe(buf, pos) : readU32BE(buf, pos) + 4;
    pos += Math.max(4, extSize);
  }

  while (pos + 10 <= tagEnd) {
    if (buf[pos] === 0) break;
    const frameId = String.fromCharCode(buf[pos], buf[pos + 1], buf[pos + 2], buf[pos + 3]);
    const frameSize = ver === 4 ? readSynchsafe(buf, pos + 4) : readU32BE(buf, pos + 4);
    pos += 10;
    if (frameSize <= 0 || pos + frameSize > tagEnd) break;
    const body = buf.subarray(pos, pos + frameSize);
    pos += frameSize;

    if (frameId === 'TIT2' && body.length > 1) {
      const val = decodeID3Text(body[0], body.subarray(1));
      if (val) meta.title = val;
    } else if (frameId === 'TPE1' && body.length > 1) {
      const val = decodeID3Text(body[0], body.subarray(1));
      if (val) meta.artist = val;
    } else if (frameId === 'TALB' && body.length > 1) {
      const val = decodeID3Text(body[0], body.subarray(1));
      if (val) meta.album = val;
    } else if ((frameId === 'TYER' || frameId === 'TDRC') && body.length > 1 && !meta.year) {
      const val = decodeID3Text(body[0], body.subarray(1)).slice(0, 4);
      if (/^\d{4}$/.test(val)) meta.year = val;
    } else if (frameId === 'USLT' && body.length > 4 && !meta.embeddedLyrics) {
      const enc = body[0];
      const wide = enc === 1 || enc === 2;
      const descEnd = findNullTerminator(body, 4, wide);
      const lyrStart = descEnd + (wide ? 2 : 1);
      if (lyrStart < body.length) {
        const lyr = decodeID3Text(enc, body.subarray(lyrStart));
        if (lyr) meta.embeddedLyrics = lyr;
      }
    } else if (frameId === 'APIC' && body.length > 4 && !meta.coverUrl) {
      const enc = body[0];
      const mimeEnd = findNullTerminator(body, 1, false);
      const mime = new TextDecoder('iso-8859-1').decode(body.subarray(1, mimeEnd));
      const descStart = mimeEnd + 2; // skip NUL + picture type byte
      const wide = enc === 1 || enc === 2;
      const descEnd = findNullTerminator(body, descStart, wide);
      const imgStart = descEnd + (wide ? 2 : 1);
      if (imgStart < body.length) {
        meta.coverUrl = makeCoverBlobUrl(mime, body.subarray(imgStart));
      }
    }
  }

  const mpeg = probeMpegFrame(buf, 10 + tagSize);
  if (mpeg.bitrateKbps) meta.bitrateKbps = mpeg.bitrateKbps;
  if (mpeg.sampleRateHz) meta.sampleRateHz = mpeg.sampleRateHz;
}

function parseFlac(buf: Uint8Array, meta: AudioMetadata): void {
  if (buf.length < 8 || buf[0] !== 0x66 || buf[1] !== 0x4c || buf[2] !== 0x61 || buf[3] !== 0x43) return;
  let pos = 4;
  while (pos + 4 <= buf.length) {
    const header = buf[pos];
    const isLast = (header & 0x80) !== 0;
    const blockType = header & 0x7f;
    const blockLen = (buf[pos + 1] << 16) | (buf[pos + 2] << 8) | buf[pos + 3];
    pos += 4;
    if (pos + blockLen > buf.length) break;
    const block = buf.subarray(pos, pos + blockLen);
    pos += blockLen;

    if (blockType === 0 && block.length >= 18) {
      // STREAMINFO
      const sr = (block[10] << 12) | (block[11] << 4) | (block[12] >> 4);
      const bps = (((block[12] & 0x01) << 4) | (block[13] >> 4)) + 1;
      if (sr > 0) meta.sampleRateHz = sr;
      if (bps > 0) meta.bitDepth = bps;
    } else if (blockType === 4 && block.length >= 8) {
      // VORBIS_COMMENT
      let cPos = 0;
      const vendorLen = readU32LE(block, cPos);
      cPos += 4 + vendorLen;
      if (cPos + 4 <= block.length) {
        const count = readU32LE(block, cPos);
        cPos += 4;
        const dec = new TextDecoder('utf-8');
        for (let i = 0; i < count && cPos + 4 <= block.length; i++) {
          const len = readU32LE(block, cPos);
          cPos += 4;
          if (cPos + len > block.length) break;
          const kv = dec.decode(block.subarray(cPos, cPos + len));
          cPos += len;
          const eq = kv.indexOf('=');
          if (eq <= 0) continue;
          const k = kv.slice(0, eq).toUpperCase();
          const v = kv.slice(eq + 1).trim();
          if (!v) continue;
          if (k === 'TITLE') meta.title = v;
          else if (k === 'ARTIST') meta.artist = v;
          else if (k === 'ALBUM') meta.album = v;
          else if ((k === 'DATE' || k === 'YEAR') && !meta.year) meta.year = v.slice(0, 4);
          else if ((k === 'LYRICS' || k === 'UNSYNCEDLYRICS') && !meta.embeddedLyrics) meta.embeddedLyrics = v;
        }
      }
    } else if (blockType === 6 && block.length > 32 && !meta.coverUrl) {
      // PICTURE
      let pPos = 4; // skip picture type
      const mimeLen = readU32BE(block, pPos);
      pPos += 4;
      if (pPos + mimeLen + 4 <= block.length) {
        const mime = new TextDecoder('iso-8859-1').decode(block.subarray(pPos, pPos + mimeLen));
        pPos += mimeLen;
        const descLen = readU32BE(block, pPos);
        pPos += 4 + descLen + 16; // skip desc + width/height/depth/colors
        if (pPos + 4 <= block.length) {
          const imgLen = readU32BE(block, pPos);
          pPos += 4;
          if (pPos + imgLen <= block.length) {
            meta.coverUrl = makeCoverBlobUrl(mime, block.subarray(pPos, pPos + imgLen));
          }
        }
      }
    }
    if (isLast) break;
  }
}

function parseMp4Ilst(buf: Uint8Array, start: number, end: number, meta: AudioMetadata): void {
  const dec = new TextDecoder('utf-8');
  let pos = start;
  while (pos + 8 <= end) {
    const size = readU32BE(buf, pos);
    if (size < 8 || pos + size > end) break;
    const atom = String.fromCharCode(buf[pos + 4], buf[pos + 5], buf[pos + 6], buf[pos + 7]);
    // Inside each ilst item, find 'data' child atom
    let cPos = pos + 8;
    const itemEnd = pos + size;
    while (cPos + 16 <= itemEnd) {
      const cSize = readU32BE(buf, cPos);
      if (cSize < 16 || cPos + cSize > itemEnd) break;
      const cName = String.fromCharCode(buf[cPos + 4], buf[cPos + 5], buf[cPos + 6], buf[cPos + 7]);
      if (cName === 'data') {
        const typeInd = readU32BE(buf, cPos + 8);
        const payload = buf.subarray(cPos + 16, cPos + cSize);
        if (atom === 'covr' && !meta.coverUrl) {
          const mime = typeInd === 14 ? 'image/png' : 'image/jpeg';
          meta.coverUrl = makeCoverBlobUrl(mime, payload);
        } else if (typeInd === 1) {
          const text = dec.decode(payload).trim();
          if (text) {
            if (atom === '\xa9nam') meta.title = text;
            else if (atom === '\xa9ART') meta.artist = text;
            else if (atom === '\xa9alb') meta.album = text;
            else if (atom === '\xa9day' && !meta.year) meta.year = text.slice(0, 4);
            else if (atom === '\xa9lyr' && !meta.embeddedLyrics) meta.embeddedLyrics = text;
          }
        }
      }
      cPos += cSize;
    }
    pos += size;
  }
}

function parseMp4(buf: Uint8Array, meta: AudioMetadata): void {
  if (buf.length < 12) return;
  const ftyp = String.fromCharCode(buf[4], buf[5], buf[6], buf[7]);
  if (ftyp !== 'ftyp') return;
  const walk = (start: number, end: number) => {
    let pos = start;
    while (pos + 8 <= end) {
      const size = readU32BE(buf, pos);
      if (size < 8) break;
      const boxEnd = Math.min(pos + size, end);
      const name = String.fromCharCode(buf[pos + 4], buf[pos + 5], buf[pos + 6], buf[pos + 7]);
      if (name === 'moov' || name === 'udta') {
        walk(pos + 8, boxEnd);
      } else if (name === 'meta' && pos + 12 < boxEnd) {
        walk(pos + 12, boxEnd);
      } else if (name === 'ilst') {
        parseMp4Ilst(buf, pos + 8, boxEnd, meta);
      }
      if (pos + size > end) break;
      pos += size;
    }
  };
  walk(0, buf.length);
}

export function parseAudioHeaderBytes(buf: Uint8Array, filename: string): AudioMetadata {
  const base = parseAudioFilename(filename);
  const meta: AudioMetadata = {
    title: base.title,
    artist: base.artist,
    album: '',
    year: '',
    format: base.format,
  };
  if (buf.length >= 10 && buf[0] === 0x49 && buf[1] === 0x44 && buf[2] === 0x33) {
    parseID3v2(buf, meta);
  } else if (buf.length >= 8 && buf[0] === 0x66 && buf[1] === 0x4c && buf[2] === 0x61 && buf[3] === 0x43) {
    parseFlac(buf, meta);
  } else if (buf.length >= 12 && buf[4] === 0x66 && buf[5] === 0x74 && buf[6] === 0x79 && buf[7] === 0x70) {
    parseMp4(buf, meta);
  } else if (buf.length >= 4 && buf[0] === 0xff && (buf[1] & 0xe0) === 0xe0) {
    const mpeg = probeMpegFrame(buf, 0);
    if (mpeg.bitrateKbps) meta.bitrateKbps = mpeg.bitrateKbps;
    if (mpeg.sampleRateHz) meta.sampleRateHz = mpeg.sampleRateHz;
  }
  return meta;
}

export async function loadAudioMetadata(
  url: string,
  filename: string,
  signal?: AbortSignal,
): Promise<AudioMetadata> {
  const base = parseAudioFilename(filename);
  const fallback: AudioMetadata = {
    title: base.title,
    artist: base.artist,
    album: '',
    year: '',
    format: base.format,
  };
  try {
    const resp = await fetch(url, {
      headers: { Range: `bytes=0-${MAX_TAG_BYTES - 1}` },
      signal,
    });
    if (!resp.ok && resp.status !== 206) return fallback;
    let bytes: Uint8Array;
    if (resp.body && typeof resp.body.getReader === 'function') {
      const reader = resp.body.getReader();
      const chunks: Uint8Array[] = [];
      let total = 0;
      try {
        while (total < MAX_TAG_BYTES) {
          const { done, value } = await reader.read();
          if (done || !value) break;
          const remaining = MAX_TAG_BYTES - total;
          const take = value.byteLength > remaining ? value.subarray(0, remaining) : value;
          chunks.push(take);
          total += take.byteLength;
          if (value.byteLength > remaining) {
            await reader.cancel().catch(() => {});
            break;
          }
        }
      } finally {
        reader.releaseLock();
      }
      bytes = new Uint8Array(total);
      let off = 0;
      for (const c of chunks) {
        bytes.set(c, off);
        off += c.byteLength;
      }
    } else {
      const ab = await resp.arrayBuffer();
      bytes = new Uint8Array(ab.slice(0, MAX_TAG_BYTES));
    }
    return parseAudioHeaderBytes(bytes, filename);
  } catch {
    return fallback;
  }
}
