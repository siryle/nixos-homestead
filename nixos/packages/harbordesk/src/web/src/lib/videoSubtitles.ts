export interface SubtitleCue {
  start: number;
  end: number;
  text: string;
}

export function needsTranscodeVideo(filename: string): boolean {
  return /\.(flv|avi|wmv|rmvb|rm|vob|mpg|mpeg|m2ts|asf)$/i.test(filename.trim());
}

export interface VideoPrefs {
  volume: number;
  muted: boolean;
  rate: number;
  fit: 'contain' | 'cover';
  subtitlesOn: boolean;
}

const VIDEO_PREFS_KEY = 'harbordesk-video-prefs-v1';
const VIDEO_RESUME_KEY = 'harbordesk-video-resume-v1';
const MAX_RESUME_ENTRIES = 100;

export function loadVideoPrefs(): VideoPrefs {
  const fallback: VideoPrefs = {
    volume: 0.85,
    muted: false,
    rate: 1,
    fit: 'contain',
    subtitlesOn: true,
  };
  try {
    const raw = window.localStorage.getItem(VIDEO_PREFS_KEY);
    if (!raw) return fallback;
    const p = JSON.parse(raw) as Partial<VideoPrefs>;
    return {
      volume:
        typeof p.volume === 'number' && Number.isFinite(p.volume)
          ? Math.max(0, Math.min(1, p.volume))
          : fallback.volume,
      muted: Boolean(p.muted),
      rate:
        typeof p.rate === 'number' && [0.5, 0.75, 1, 1.25, 1.5, 2].includes(p.rate)
          ? p.rate
          : fallback.rate,
      fit: p.fit === 'cover' ? 'cover' : 'contain',
      subtitlesOn: typeof p.subtitlesOn === 'boolean' ? p.subtitlesOn : true,
    };
  } catch {
    return fallback;
  }
}

export function saveVideoPrefs(prefs: VideoPrefs): void {
  try {
    window.localStorage.setItem(VIDEO_PREFS_KEY, JSON.stringify(prefs));
  } catch {
    // Ignore blocked storage.
  }
}

interface ResumeEntry {
  t: number;
  at: number;
}

export function loadResumePosition(fileId: string): number {
  if (!fileId) return 0;
  try {
    const raw = window.localStorage.getItem(VIDEO_RESUME_KEY);
    if (!raw) return 0;
    const map = JSON.parse(raw) as Record<string, ResumeEntry>;
    const entry = map[fileId];
    if (entry && typeof entry.t === 'number' && Number.isFinite(entry.t) && entry.t >= 10) {
      return entry.t;
    }
    return 0;
  } catch {
    return 0;
  }
}

export function saveResumePosition(fileId: string, currentTime: number, duration: number): void {
  if (!fileId || !Number.isFinite(currentTime)) return;
  try {
    const raw = window.localStorage.getItem(VIDEO_RESUME_KEY);
    const map: Record<string, ResumeEntry> = raw ? (JSON.parse(raw) as Record<string, ResumeEntry>) : {};
    const nearEnd = duration > 30 && currentTime >= duration - 15;
    if (currentTime < 10 || nearEnd) {
      delete map[fileId];
    } else {
      map[fileId] = { t: Math.floor(currentTime), at: Date.now() };
      const keys = Object.keys(map);
      if (keys.length > MAX_RESUME_ENTRIES) {
        keys.sort((a, b) => (map[a]?.at ?? 0) - (map[b]?.at ?? 0));
        for (const old of keys.slice(0, keys.length - MAX_RESUME_ENTRIES)) {
          delete map[old];
        }
      }
    }
    window.localStorage.setItem(VIDEO_RESUME_KEY, JSON.stringify(map));
  } catch {
    // Ignore blocked storage.
  }
}

export function formatResolutionLabel(width: number, height: number): string {
  if (!width || !height) return '';
  const maxDim = Math.max(width, height);
  const minDim = Math.min(width, height);
  if (maxDim >= 3800 || minDim >= 2100) return '4K · 2160p';
  if (maxDim >= 2500 || minDim >= 1400) return '2K · 1440p';
  if (maxDim >= 1880 || minDim >= 1040) return '1080p';
  if (maxDim >= 1240 || minDim >= 700) return '720p';
  return `${width}×${height}`;
}

function parseTimestamp(raw: string): number | null {
  const s = raw.trim().replace(',', '.');
  const parts = s.split(':');
  if (parts.length === 3) {
    const h = Number(parts[0]);
    const m = Number(parts[1]);
    const sec = Number(parts[2]);
    if (Number.isFinite(h) && Number.isFinite(m) && Number.isFinite(sec)) {
      return h * 3600 + m * 60 + sec;
    }
  } else if (parts.length === 2) {
    const m = Number(parts[0]);
    const sec = Number(parts[1]);
    if (Number.isFinite(m) && Number.isFinite(sec)) {
      return m * 60 + sec;
    }
  }
  return null;
}

function stripHtmlTags(s: string): string {
  return s.replace(/<\/?[a-zA-Z][^>]*>/g, '').trim();
}

function parseSrtOrVtt(raw: string): SubtitleCue[] {
  const clean = raw.replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
  const blocks = clean.split(/\n{2,}/);
  const cues: SubtitleCue[] = [];

  for (const block of blocks) {
    const lines = block.split('\n').map((l) => l.trim()).filter(Boolean);
    if (lines.length === 0) continue;
    let timeLineIdx = -1;
    for (let i = 0; i < Math.min(2, lines.length); i++) {
      if (lines[i].includes('-->')) {
        timeLineIdx = i;
        break;
      }
    }
    if (timeLineIdx < 0) continue;
    const [left, rightFull] = lines[timeLineIdx].split('-->');
    if (!left || !rightFull) continue;
    const right = rightFull.trim().split(/\s+/)[0] ?? '';
    const start = parseTimestamp(left);
    const end = parseTimestamp(right);
    if (start === null || end === null || end <= start) continue;
    const text = lines
      .slice(timeLineIdx + 1)
      .map(stripHtmlTags)
      .filter(Boolean)
      .join('\n');
    if (text) cues.push({ start, end, text });
  }
  cues.sort((a, b) => a.start - b.start);
  return cues;
}

function parseAss(raw: string): SubtitleCue[] {
  const clean = raw.replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
  const cues: SubtitleCue[] = [];
  for (const line of clean.split('\n')) {
    if (!line.startsWith('Dialogue:')) continue;
    const body = line.slice('Dialogue:'.length).trim();
    // Standard ASS format has 9 commas before Text field
    const cols: string[] = [];
    let pos = 0;
    for (let i = 0; i < 9; i++) {
      const comma = body.indexOf(',', pos);
      if (comma < 0) {
        pos = -1;
        break;
      }
      cols.push(body.slice(pos, comma).trim());
      pos = comma + 1;
    }
    if (pos < 0 || cols.length < 3) continue;
    const start = parseTimestamp(cols[1]);
    const end = parseTimestamp(cols[2]);
    if (start === null || end === null || end <= start) continue;
    const text = body
      .slice(pos)
      .replace(/\{\\[^}]*p[1-9]\d*[^}]*\}[\s\S]*?(?:\{\\[^}]*p0[^}]*\}|$)/g, '')
      .replace(/\{[^}]*\}/g, '')
      .replace(/\\[Nn]/g, '\n')
      .replace(/\\h/g, ' ')
      .trim();
    if (text) cues.push({ start, end, text });
  }
  cues.sort((a, b) => a.start - b.start);
  return cues;
}

export function parseSubtitles(raw: string, filename = ''): SubtitleCue[] {
  if (!raw.trim()) return [];
  if (/\.(ass|ssa)$/i.test(filename) || /^\s*\[Script Info\]/im.test(raw)) {
    return parseAss(raw);
  }
  return parseSrtOrVtt(raw);
}

export function findActiveSubtitles(cues: readonly SubtitleCue[], currentTime: number): string[] {
  if (cues.length === 0) return [];
  const active: string[] = [];
  for (const c of cues) {
    if (c.start > currentTime + 0.05) break;
    if (currentTime >= c.start && currentTime <= c.end) {
      active.push(c.text);
    }
  }
  return active;
}

export function subtitleLabel(videoFilename: string, subFilename: string): string {
  const vDot = videoFilename.lastIndexOf('.');
  const vStem = (vDot > 0 ? videoFilename.slice(0, vDot) : videoFilename).toLowerCase();
  const sDot = subFilename.lastIndexOf('.');
  const ext = sDot > 0 ? subFilename.slice(sDot) : '';
  const sStem = sDot > 0 ? subFilename.slice(0, sDot) : subFilename;
  let suffix = sStem.toLowerCase().startsWith(vStem)
    ? sStem.slice(vStem.length).replace(/^[._\-\s]+/, '')
    : sStem;
  const low = suffix.toLowerCase();
  if (!low) return `默认字幕 (${ext.toUpperCase().replace('.', '')})`;
  if (/(chs|sc|zh[-_]?cn|gb|简)/.test(low)) return `简体中文 (${ext.toUpperCase().replace('.', '')})`;
  if (/(cht|tc|zh[-_]?tw|zh[-_]?hk|big5|繁)/.test(low)) return `繁体中文 (${ext.toUpperCase().replace('.', '')})`;
  if (/(eng|en)/.test(low)) return `English (${ext.toUpperCase().replace('.', '')})`;
  if (/(chi|zh|cn|中)/.test(low)) return `中文 (${ext.toUpperCase().replace('.', '')})`;
  if (suffix.length > 18) suffix = suffix.slice(0, 18) + '…';
  return `${suffix} (${ext.toUpperCase().replace('.', '')})`;
}

export function findMatchingSubtitles<T extends { name: string }>(
  videoFilename: string,
  siblings: readonly T[],
): { file: T; label: string }[] {
  const subRe = /\.(srt|vtt|ass|ssa)$/i;
  const vDot = videoFilename.lastIndexOf('.');
  const vStem = (vDot > 0 ? videoFilename.slice(0, vDot) : videoFilename).trim().toLowerCase();
  if (!vStem) return [];

  const matched: { file: T; label: string; score: number }[] = [];
  for (const s of siblings) {
    if (!subRe.test(s.name)) continue;
    const sDot = s.name.lastIndexOf('.');
    const sStem = (sDot > 0 ? s.name.slice(0, sDot) : s.name).trim().toLowerCase();
    if (sStem === vStem) {
      matched.push({ file: s, label: subtitleLabel(videoFilename, s.name), score: 0 });
    } else if (sStem.startsWith(vStem + '.') || sStem.startsWith(vStem + '_') || sStem.startsWith(vStem + '-')) {
      matched.push({ file: s, label: subtitleLabel(videoFilename, s.name), score: 1 });
    }
  }
  matched.sort((a, b) => a.score - b.score || a.file.name.localeCompare(b.file.name));
  return matched.map(({ file, label }) => ({ file, label }));
}
