import { request } from '../api';
import { liveFileQuery } from '../liveAdapter';
import type { DemoFile } from '../types';

/** Read UTF-8/GB18030 text content for sibling .cue / .lrc / .srt / .vtt / .ass files. */
export async function loadFileText(file: DemoFile, signal: AbortSignal): Promise<string> {
  const q = liveFileQuery(file);
  if (q) {
    const res = await request<{ content: string }>('/api/files/content?' + q, { signal });
    return res.content ?? '';
  }
  if (file.rawUrl) {
    const r = await fetch(file.rawUrl, { signal });
    if (r.ok) return r.text();
  }
  return '';
}
