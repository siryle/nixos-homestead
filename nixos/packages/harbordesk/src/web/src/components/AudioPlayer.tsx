import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Disc3,
  ListMusic,
  Loader2,
  Music,
  Pause,
  Play,
  Repeat,
  Repeat1,
  Shuffle,
  SkipBack,
  SkipForward,
  Volume2,
  VolumeX,
  FileText,
} from 'lucide-react';
import { loadFileText } from '../lib/fileText';
import { formatBytes } from '../lib/format';
import { liveFileQuery } from '../liveAdapter';
import {
  fileStem,
  formatAudioTime,
  formatSampleRate,
  generateAudioWaveform,
  isCueFile,
  loadAudioMetadata,
  loadAudioPrefs,
  needsTranscodeAudio,
  parseAudioFilename,
  parseCueSheet,
  parseLrc,
  resolveCueAudioFile,
  saveAudioPrefs,
  type AudioLoopMode,
  type AudioMetadata,
  type CueSheet,
  type LyricLine,
} from '../lib/audioMeta';
import type { DemoFile } from '../types';

interface AudioPlayerProps {
  item: DemoFile;
  srcUrl?: string;
  siblings?: DemoFile[];
  onSelectSibling?: (next: DemoFile) => void;
  /** Optional helper to build a playable transcoded URL (defaults to FileShelf /api/files/audio). */
  buildTranscodeUrl?: (file: DemoFile) => string;
  /** Optional helper to read UTF-8/GB18030 text content for .cue / .lrc siblings. */
  loadSiblingText?: (file: DemoFile, signal: AbortSignal) => Promise<string>;
}

const PLAYBACK_RATES = [0.75, 1, 1.25, 1.5, 2] as const;

const LOOP_LABELS: Record<AudioLoopMode, string> = {
  list: '列表循环',
  one: '单曲循环',
  shuffle: '随机播放',
};

function defaultTranscodeUrl(file: DemoFile): string {
  const q = liveFileQuery(file);
  if (q) return '/api/files/audio?' + q;
  return file.rawUrl ?? '';
}

function playableUrlFor(
  file: DemoFile,
  overrideUrl: string | undefined,
  buildTranscodeUrl: (f: DemoFile) => string,
): string {
  if (needsTranscodeAudio(file.name)) {
    return buildTranscodeUrl(file);
  }
  return overrideUrl || file.rawUrl || '';
}

export function AudioPlayer({
  item,
  srcUrl,
  siblings = [],
  onSelectSibling,
  buildTranscodeUrl = defaultTranscodeUrl,
  loadSiblingText = loadFileText,
}: AudioPlayerProps) {
  const rootRef = useRef<HTMLDivElement | null>(null);
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const waveRef = useRef<HTMLDivElement | null>(null);
  const activeLyricRef = useRef<HTMLButtonElement | null>(null);
  const pendingCueSeekRef = useRef<{ time: number; autoPlay: boolean } | null>(null);
  const waveDraggingRef = useRef(false);

  const [prefs, setPrefs] = useState(() => loadAudioPrefs());
  const [playing, setPlaying] = useState(false);
  const [buffering, setBuffering] = useState(false);
  const [currentTime, setCurrentTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [audioError, setAudioError] = useState('');
  const [meta, setMeta] = useState<AudioMetadata>(() => {
    const parsed = parseAudioFilename(item.name);
    return { title: parsed.title, artist: parsed.artist, album: '', year: '', format: parsed.format };
  });
  const [cueSheet, setCueSheet] = useState<CueSheet | null>(null);
  const [cueAudioFile, setCueAudioFile] = useState<DemoFile | null>(null);
  const [cueLoading, setCueLoading] = useState(false);
  const [cueError, setCueError] = useState('');
  const [activeCueIdx, setActiveCueIdx] = useState(0);
  const [lyrics, setLyrics] = useState<LyricLine[]>([]);
  const [subPanel, setSubPanel] = useState<'lyrics' | 'queue' | null>(null);

  const isCueItem = isCueFile(item.name);

  // Sibling audio files (exclude .cue entries from folder queue when playing normal tracks)
  const folderPlaylist = useMemo(
    () => siblings.filter((s) => s.kind === 'audio' && !isCueFile(s.name)),
    [siblings],
  );

  // Companion .cue file when user opens a lossless .ape/.flac/.wav directly
  const companionCue = useMemo(() => {
    if (isCueItem) return item;
    const stem = fileStem(item.name);
    return siblings.find((s) => isCueFile(s.name) && fileStem(s.name) === stem) ?? null;
  }, [isCueItem, item, siblings]);

  // Companion cover image in the same folder
  const folderCoverUrl = useMemo(() => {
    const cover = siblings.find(
      (s) =>
        s.kind === 'img' &&
        s.rawUrl &&
        /^(cover|folder|front|album|artwork)\.(jpe?g|png|webp)$/i.test(s.name),
    );
    return cover?.rawUrl;
  }, [siblings]);

  // Resolve the actual audio file being played (either item itself, or the audio file referenced by .cue)
  const effectiveFile = isCueItem ? cueAudioFile : item;
  const effectiveSrc = useMemo(() => {
    if (!effectiveFile) return '';
    return playableUrlFor(
      effectiveFile,
      effectiveFile.id === item.id ? srcUrl : undefined,
      buildTranscodeUrl,
    );
  }, [effectiveFile, item.id, srcUrl, buildTranscodeUrl]);

  const transcodingAudio = Boolean(effectiveFile && needsTranscodeAudio(effectiveFile.name));

  // Load CUE sheet whenever opening a .cue or an audio file that has a companion .cue
  useEffect(() => {
    setCueSheet(null);
    setCueAudioFile(null);
    setCueError('');
    setActiveCueIdx(0);
    if (!companionCue) {
      setCueLoading(false);
      return;
    }
    const controller = new AbortController();
    setCueLoading(true);
    loadSiblingText(companionCue, controller.signal)
      .then((raw) => {
        if (controller.signal.aborted) return;
        const parsed = parseCueSheet(raw);
        if (parsed.tracks.length === 0) {
          if (isCueItem) setCueError('CUE 文件中未找到有效音轨');
          return;
        }
        setCueSheet(parsed);
        if (isCueItem) {
          const matched = resolveCueAudioFile(companionCue.name, parsed, siblings);
          if (!matched) {
            setCueError(
              `未在当前目录找到 CUE 关联的音频文件${parsed.files[0] ? `（${parsed.files[0]}）` : ''}`,
            );
          } else {
            setCueAudioFile(matched);
          }
          setSubPanel('queue');
        } else {
          setCueAudioFile(item);
        }
      })
      .catch(() => {
        if (!controller.signal.aborted && isCueItem) {
          setCueError('读取 CUE 文件失败');
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setCueLoading(false);
      });
    return () => controller.abort();
  }, [companionCue, isCueItem, item, siblings, loadSiblingText]);

  // Load audio tags & embedded cover art (for native formats or transcoded FLAC)
  useEffect(() => {
    let createdBlobUrl: string | undefined;
    const baseTarget = effectiveFile ?? item;
    const parsed = parseAudioFilename(baseTarget.name);
    setMeta({
      title: parsed.title,
      artist: parsed.artist,
      album: '',
      year: '',
      format: parsed.format,
    });
    if (!effectiveFile || !effectiveSrc || needsTranscodeAudio(effectiveFile.name)) {
      return;
    }
    const controller = new AbortController();
    void loadAudioMetadata(effectiveSrc, effectiveFile.name, controller.signal).then((m) => {
      if (controller.signal.aborted) {
        if (m.coverUrl) URL.revokeObjectURL(m.coverUrl);
        return;
      }
      createdBlobUrl = m.coverUrl;
      setMeta(m);
    });
    return () => {
      controller.abort();
      if (createdBlobUrl) URL.revokeObjectURL(createdBlobUrl);
    };
  }, [effectiveFile, effectiveSrc, item]);

  // Load sibling .lrc lyrics (or embedded lyrics from tags)
  useEffect(() => {
    const baseTarget = effectiveFile ?? item;
    const stem = fileStem(baseTarget.name);
    const lrcFile = siblings.find(
      (s) => /\.lrc$/i.test(s.name) && fileStem(s.name) === stem,
    );
    if (!lrcFile) {
      setLyrics(meta.embeddedLyrics ? parseLrc(meta.embeddedLyrics) : []);
      return;
    }
    const controller = new AbortController();
    loadSiblingText(lrcFile, controller.signal)
      .then((raw) => {
        if (!controller.signal.aborted) {
          const parsed = parseLrc(raw);
          setLyrics(parsed.length > 0 ? parsed : meta.embeddedLyrics ? parseLrc(meta.embeddedLyrics) : []);
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setLyrics(meta.embeddedLyrics ? parseLrc(meta.embeddedLyrics) : []);
        }
      });
    return () => controller.abort();
  }, [effectiveFile, item, siblings, meta.embeddedLyrics, loadSiblingText]);

  // Reset playback state when source changes
  useEffect(() => {
    setPlaying(false);
    setCurrentTime(0);
    setDuration(0);
    setAudioError('');
    setBuffering(Boolean(effectiveSrc && transcodingAudio));
  }, [effectiveSrc, transcodingAudio]);

  // Sync audio element volume / muted / rate
  useEffect(() => {
    const el = audioRef.current;
    if (!el) return;
    el.volume = prefs.volume;
    el.muted = prefs.muted;
    el.playbackRate = prefs.rate;
  }, [prefs, effectiveSrc]);

  const updatePrefs = useCallback((patch: Partial<typeof prefs>) => {
    setPrefs((prev) => {
      const next = { ...prev, ...patch };
      saveAudioPrefs(next);
      return next;
    });
  }, []);

  const hasCueTracks = Boolean(cueSheet && cueSheet.tracks.length > 0);
  const currentCueTrack = hasCueTracks ? cueSheet!.tracks[activeCueIdx] ?? cueSheet!.tracks[0] : null;

  // Track-relative window when playing CUE sheet
  const windowStart = currentCueTrack ? currentCueTrack.startSec : 0;
  const windowEnd = currentCueTrack
    ? currentCueTrack.endSec ?? (duration > currentCueTrack.startSec ? duration : currentCueTrack.startSec)
    : duration;
  const windowDuration = Math.max(0, windowEnd - windowStart);
  const windowElapsed = Math.max(0, Math.min(windowDuration || currentTime, currentTime - windowStart));

  const seekTo = useCallback((sec: number) => {
    const el = audioRef.current;
    if (!el) return;
    const clamped = Math.max(0, duration > 0 ? Math.min(duration, sec) : sec);
    el.currentTime = clamped;
    setCurrentTime(clamped);
  }, [duration]);

  const jumpToCueTrack = useCallback(
    (index: number, autoPlay = true) => {
      if (!cueSheet || !cueSheet.tracks[index]) return;
      const track = cueSheet.tracks[index];
      setActiveCueIdx(index);
      const el = audioRef.current;
      if (el) {
        if (el.readyState < 1) {
          pendingCueSeekRef.current = { time: track.startSec, autoPlay };
          setCurrentTime(track.startSec);
          if (autoPlay) {
            void el.play().catch(() => {});
          }
          return;
        }
        pendingCueSeekRef.current = null;
        el.currentTime = track.startSec;
        setCurrentTime(track.startSec);
        if (autoPlay) {
          void el.play().catch(() => {});
        }
      }
    },
    [cueSheet],
  );

  const currentFolderIdx = useMemo(
    () => folderPlaylist.findIndex((f) => f.id === (effectiveFile ?? item).id),
    [folderPlaylist, effectiveFile, item],
  );

  const switchTrack = useCallback(
    (dir: -1 | 1) => {
      if (hasCueTracks && cueSheet) {
        const len = cueSheet.tracks.length;
        let nextIdx: number;
        if (prefs.loopMode === 'shuffle' && len > 1) {
          nextIdx = Math.floor(Math.random() * len);
          if (nextIdx === activeCueIdx) nextIdx = (activeCueIdx + 1) % len;
        } else {
          nextIdx = (activeCueIdx + dir + len) % len;
        }
        jumpToCueTrack(nextIdx, true);
        return;
      }
      if (!onSelectSibling || folderPlaylist.length <= 1 || currentFolderIdx < 0) return;
      const len = folderPlaylist.length;
      let nextIdx: number;
      if (prefs.loopMode === 'shuffle' && len > 1) {
        nextIdx = Math.floor(Math.random() * len);
        if (nextIdx === currentFolderIdx) nextIdx = (currentFolderIdx + 1) % len;
      } else {
        nextIdx = (currentFolderIdx + dir + len) % len;
      }
      onSelectSibling(folderPlaylist[nextIdx]);
    },
    [hasCueTracks, cueSheet, prefs.loopMode, activeCueIdx, jumpToCueTrack, onSelectSibling, folderPlaylist, currentFolderIdx],
  );

  const togglePlay = useCallback(() => {
    const el = audioRef.current;
    if (!el || !effectiveSrc) return;
    if (el.paused) {
      void el.play().catch((err) => {
        setAudioError(err instanceof Error ? err.message : '音频播放失败');
      });
    } else {
      el.pause();
    }
  }, [effectiveSrc]);

  // Keep active CUE track synchronized with currentTime + handle single-track CUE loop
  const handleTimeUpdate = useCallback(() => {
    const el = audioRef.current;
    if (!el) return;
    const t = el.currentTime;
    setCurrentTime(t);
    if (hasCueTracks && cueSheet) {
      const tracks = cueSheet.tracks;
      const cur = tracks[activeCueIdx];
      if (cur && cur.endSec !== undefined && t >= cur.endSec - 0.15) {
        if (prefs.loopMode === 'one') {
          el.currentTime = cur.startSec;
          return;
        }
        if (prefs.loopMode === 'shuffle' && tracks.length > 1) {
          let nextIdx = Math.floor(Math.random() * tracks.length);
          if (nextIdx === activeCueIdx) nextIdx = (activeCueIdx + 1) % tracks.length;
          jumpToCueTrack(nextIdx, true);
          return;
        }
      }
      let matched = 0;
      for (let i = 0; i < tracks.length; i++) {
        if (t + 0.15 >= tracks[i].startSec) matched = i;
      }
      if (matched !== activeCueIdx) setActiveCueIdx(matched);
    }
  }, [hasCueTracks, cueSheet, activeCueIdx, prefs.loopMode, jumpToCueTrack]);

  const handleEnded = useCallback(() => {
    const el = audioRef.current;
    if (prefs.loopMode === 'one') {
      if (hasCueTracks && currentCueTrack && el) {
        el.currentTime = currentCueTrack.startSec;
        void el.play().catch(() => {});
      } else if (el) {
        el.currentTime = 0;
        void el.play().catch(() => {});
      }
      return;
    }
    if (hasCueTracks && cueSheet) {
      if (prefs.loopMode === 'shuffle' && cueSheet.tracks.length > 1) {
        let nextIdx = Math.floor(Math.random() * cueSheet.tracks.length);
        if (nextIdx === activeCueIdx) nextIdx = (activeCueIdx + 1) % cueSheet.tracks.length;
        jumpToCueTrack(nextIdx, true);
        return;
      }
      if (activeCueIdx + 1 < cueSheet.tracks.length) {
        jumpToCueTrack(activeCueIdx + 1, true);
        return;
      }
      if (prefs.loopMode === 'list' && cueSheet.tracks.length > 0) {
        jumpToCueTrack(0, true);
        return;
      }
    }
    if (onSelectSibling && folderPlaylist.length > 1) {
      switchTrack(1);
      return;
    }
    setPlaying(false);
  }, [prefs.loopMode, hasCueTracks, currentCueTrack, cueSheet, activeCueIdx, jumpToCueTrack, onSelectSibling, folderPlaylist.length, switchTrack]);

  // Display title / artist / album
  const displayTitle = currentCueTrack?.title || meta.title || item.name;
  const displayArtist = currentCueTrack?.performer || cueSheet?.performer || meta.artist || '';
  const displayAlbum = cueSheet?.title || meta.album || '';
  const coverUrl = meta.coverUrl || folderCoverUrl;

  // Active lyric index + auto-scroll
  const activeLyricIdx = useMemo(() => {
    if (lyrics.length === 0) return -1;
    let matched = -1;
    for (let i = 0; i < lyrics.length; i++) {
      if (lyrics[i].time >= 0 && lyrics[i].time <= currentTime + 0.25) {
        matched = i;
      }
    }
    return matched;
  }, [lyrics, currentTime]);

  useEffect(() => {
    if (subPanel === 'lyrics' && activeLyricRef.current && typeof activeLyricRef.current.scrollIntoView === 'function') {
      activeLyricRef.current.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    }
  }, [activeLyricIdx, subPanel]);

  // MediaSession integration for OS/hardware media keys + unmount cleanup
  useEffect(() => {
    if (typeof navigator === 'undefined' || !('mediaSession' in navigator) || !navigator.mediaSession) {
      return;
    }
    try {
      if (typeof MediaMetadata !== 'undefined') {
        navigator.mediaSession.metadata = new MediaMetadata({
          title: displayTitle,
          artist: displayArtist,
          album: displayAlbum,
          artwork: coverUrl ? [{ src: coverUrl }] : [],
        });
      }
      navigator.mediaSession.setActionHandler('play', () => audioRef.current?.play().catch(() => {}));
      navigator.mediaSession.setActionHandler('pause', () => audioRef.current?.pause());
      navigator.mediaSession.setActionHandler('previoustrack', () => switchTrack(-1));
      navigator.mediaSession.setActionHandler('nexttrack', () => switchTrack(1));
    } catch {
      // Ignore unsupported browser implementations.
    }
    return () => {
      try {
        navigator.mediaSession.metadata = null;
        navigator.mediaSession.setActionHandler('play', null);
        navigator.mediaSession.setActionHandler('pause', null);
        navigator.mediaSession.setActionHandler('previoustrack', null);
        navigator.mediaSession.setActionHandler('nexttrack', null);
      } catch {
        // Ignore unsupported browser implementations.
      }
    };
  }, [displayTitle, displayArtist, displayAlbum, coverUrl, switchTrack]);

  useEffect(() => {
    return () => {
      audioRef.current?.pause();
    };
  }, []);

  // Keyboard shortcuts
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.tagName === 'SELECT' ||
          target.isContentEditable)
      ) {
        return;
      }
      const modals = Array.from(document.querySelectorAll('[role="dialog"][aria-modal="true"]'));
      const root = rootRef.current;
      if (root && modals.length > 0) {
        const topModal = modals[modals.length - 1];
        if (!topModal.contains(root)) return;
      }
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      if (e.code === 'Space') {
        if (target && (target.tagName === 'BUTTON' || target.tagName === 'A' || target.tagName === 'SUMMARY')) {
          return;
        }
        e.preventDefault();
        togglePlay();
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault();
        seekTo(currentTime - 5);
      } else if (e.key === 'ArrowRight') {
        e.preventDefault();
        seekTo(currentTime + 5);
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        updatePrefs({ volume: Math.min(1, Number((prefs.volume + 0.1).toFixed(2))), muted: false });
      } else if (e.key === 'ArrowDown') {
        e.preventDefault();
        updatePrefs({ volume: Math.max(0, Number((prefs.volume - 0.1).toFixed(2))) });
      } else if (e.key === 'm' || e.key === 'M') {
        e.preventDefault();
        updatePrefs({ muted: !prefs.muted });
      } else if (e.key === '[') {
        e.preventDefault();
        switchTrack(-1);
      } else if (e.key === ']') {
        e.preventDefault();
        switchTrack(1);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [togglePlay, seekTo, currentTime, updatePrefs, prefs.volume, prefs.muted, switchTrack]);

  const waveBars = useMemo(
    () => generateAudioWaveform(`${(effectiveFile ?? item).name}:${activeCueIdx}`, 48),
    [effectiveFile, item, activeCueIdx],
  );

  const progressRatio = windowDuration > 0 ? Math.max(0, Math.min(1, windowElapsed / windowDuration)) : 0;
  const playedBarCount = Math.round(progressRatio * waveBars.length);

  const handleWavePointer = (clientX: number) => {
    const rect = waveRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0 || windowDuration <= 0) return;
    const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
    seekTo(windowStart + ratio * windowDuration);
  };

  const canSwitchTrack =
    (hasCueTracks && (cueSheet?.tracks.length ?? 0) > 1) ||
    (Boolean(onSelectSibling) && folderPlaylist.length > 1);

  const queueCount = hasCueTracks ? cueSheet!.tracks.length : folderPlaylist.length;
  const queueIndexLabel = hasCueTracks
    ? `曲目 ${activeCueIdx + 1} / ${cueSheet!.tracks.length}`
    : folderPlaylist.length > 1 && currentFolderIdx >= 0
      ? `第 ${currentFolderIdx + 1} / ${folderPlaylist.length} 首`
      : '';

  const cycleLoop = () => {
    const order: AudioLoopMode[] = ['list', 'one', 'shuffle'];
    const next = order[(order.indexOf(prefs.loopMode) + 1) % order.length];
    updatePrefs({ loopMode: next });
  };

  const cycleRate = () => {
    const idx = PLAYBACK_RATES.indexOf(prefs.rate as (typeof PLAYBACK_RATES)[number]);
    const next = PLAYBACK_RATES[(idx + 1) % PLAYBACK_RATES.length];
    updatePrefs({ rate: next });
  };

  const LoopIcon = prefs.loopMode === 'one' ? Repeat1 : prefs.loopMode === 'shuffle' ? Shuffle : Repeat;

  return (
    <div
      ref={rootRef}
      data-audio-player="true"
      className="relative flex-1 min-h-0 flex items-center justify-center p-4 sm:p-6 overflow-auto"
    >
      {/* Subtle ambient background wash */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0"
        style={{
          background:
            'radial-gradient(circle at 28% 22%, color-mix(in srgb, var(--accent) 12%, transparent), transparent 56%), radial-gradient(circle at 76% 78%, color-mix(in srgb, var(--accent) 8%, transparent), transparent 58%)',
        }}
      />

      <audio
        ref={audioRef}
        src={effectiveSrc || undefined}
        preload="metadata"
        onPlay={() => {
          setPlaying(true);
          setBuffering(false);
        }}
        onPause={() => setPlaying(false)}
        onWaiting={() => setBuffering(true)}
        onCanPlay={() => setBuffering(false)}
        onDurationChange={(e) => {
          const d = e.currentTarget.duration;
          if (Number.isFinite(d) && d > 0) setDuration(d);
        }}
        onLoadedMetadata={(e) => {
          const el = e.currentTarget;
          const d = el.duration;
          if (Number.isFinite(d) && d > 0) setDuration(d);
          if (pendingCueSeekRef.current) {
            const pending = pendingCueSeekRef.current;
            pendingCueSeekRef.current = null;
            el.currentTime = pending.time;
            setCurrentTime(pending.time);
            if (pending.autoPlay) {
              void el.play().catch(() => {});
            }
          }
          setBuffering(false);
        }}
        onTimeUpdate={handleTimeUpdate}
        onEnded={handleEnded}
        onError={() => {
          setBuffering(false);
          setPlaying(false);
          setAudioError(
            transcodingAudio
              ? '无损音频解码或播放失败，请确认宿主机 ffmpeg 正常且源文件未损坏'
              : '浏览器无法播放此音频文件，可尝试下载后使用本地播放器打开',
          );
        }}
      />

      <section className="relative z-10 w-full max-w-[560px] rounded-[20px] border border-[var(--border)] bg-[var(--surface)]/95 backdrop-blur-md shadow-xl p-5 sm:p-6 space-y-5">
        {/* Hero: Cover + Vinyl Disc + Metadata */}
        <div className="grid grid-cols-1 sm:grid-cols-[164px_minmax(0,1fr)] gap-5 items-center">
          <div className="relative mx-auto sm:mx-0 w-[144px] h-[144px] shrink-0">
            {/* Subtle vinyl disc sleeve behind cover */}
            <div
              aria-hidden="true"
              className="absolute top-[7px] -right-[16px] w-[130px] h-[130px] rounded-full border border-white/10 shadow-lg transition-transform duration-500 motion-reduce:animate-none"
              style={{
                background:
                  'radial-gradient(circle at 50% 50%, var(--surface) 0 15%, transparent 15.5%), radial-gradient(circle at 50% 50%, color-mix(in srgb, var(--accent) 70%, #0f172a) 15.5% 24%, transparent 24.5%), repeating-radial-gradient(circle at 50% 50%, rgba(255,255,255,0.06) 0 1px, transparent 1px 4px), linear-gradient(135deg, #1e293b, #0f172a)',
                transform: playing ? 'translateX(6px)' : 'translateX(0)',
                animation: playing ? 'spin 16s linear infinite' : undefined,
              }}
            />
            {/* Front album artwork */}
            <div className="relative z-10 w-[144px] h-[144px] rounded-[15px] overflow-hidden border border-black/10 dark:border-white/15 shadow-lg">
              {coverUrl ? (
                <img
                  src={coverUrl}
                  alt={displayTitle}
                  className="w-full h-full object-cover block"
                />
              ) : (
                <div
                  className="w-full h-full p-3 flex flex-col justify-between text-white"
                  style={{
                    background:
                      'radial-gradient(circle at 82% 18%, rgba(255,255,255,0.26), transparent 46%), linear-gradient(145deg, #1e3a5f 0%, #2563eb 54%, #0f172a 100%)',
                  }}
                >
                  <span className="self-start px-1.5 py-0.5 rounded bg-white/20 text-[10px] font-mono font-bold tracking-wider">
                    {meta.format}
                  </span>
                  <div className="m-auto w-12 h-12 rounded-full border border-white/30 bg-white/10 grid place-items-center">
                    {hasCueTracks ? <Disc3 className="w-6 h-6" /> : <Music className="w-6 h-6" />}
                  </div>
                  <span className="text-[10px] text-white/85 truncate">
                    {displayArtist || displayAlbum || item.name}
                  </span>
                </div>
              )}
            </div>
          </div>

          {/* Track details */}
          <div className="min-w-0 space-y-2 text-center sm:text-left">
            <h2
              className="text-[17px] font-bold leading-snug tracking-tight text-[var(--fg)] line-clamp-2 break-words"
              title={displayTitle}
            >
              {displayTitle}
            </h2>
            {(displayArtist || displayAlbum) && (
              <div className="text-[13px] font-medium text-[var(--fg-2)] truncate">
                {[displayArtist, displayAlbum].filter(Boolean).join(' · ')}
              </div>
            )}
            <div className="flex items-center justify-center sm:justify-start gap-1.5 flex-wrap font-mono text-[11px]">
              <span className="px-2 py-0.5 rounded-md font-semibold bg-[var(--accent-soft)] text-[var(--accent)]">
                {meta.format}
                {hasCueTracks ? ' + CUE' : ''}
              </span>
              {meta.bitrateKbps ? (
                <span className="px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]">
                  {meta.bitrateKbps} kbps
                </span>
              ) : null}
              {meta.sampleRateHz ? (
                <span className="px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]">
                  {formatSampleRate(meta.sampleRateHz)}
                  {meta.bitDepth ? ` / ${meta.bitDepth}-bit` : ''}
                </span>
              ) : null}
              {((effectiveFile ?? item).sizeBytes ?? 0) > 0 || (effectiveFile ?? item).size ? (
                <span className="px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]">
                  {(effectiveFile ?? item).size || formatBytes((effectiveFile ?? item).sizeBytes ?? 0)}
                </span>
              ) : null}
            </div>
            {(cueLoading || buffering) && !audioError && !cueError && (
              <div className="inline-flex items-center gap-1.5 text-[11px] text-[var(--accent)]">
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
                <span>
                  {cueLoading
                    ? '正在解析 CUE 分轨信息…'
                    : transcodingAudio
                      ? '正在无损解码音频，首次打开约需数秒…'
                      : '正在缓冲音频…'}
                </span>
              </div>
            )}
          </div>
        </div>

        {(cueError || audioError) && (
          <div
            role="alert"
            className="flex items-center gap-2 rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-3.5 py-2.5 text-xs text-[var(--danger)]"
          >
            <AlertTriangle className="w-4 h-4 shrink-0" />
            <span>{cueError || audioError}</span>
          </div>
        )}

        {/* Expandable Lyrics Panel */}
        {subPanel === 'lyrics' && (
          <div className="border-t border-[var(--border)] pt-3">
            {lyrics.length === 0 ? (
              <div className="py-5 text-center text-xs text-[var(--fg-3)]">
                当前目录未找到同名 .lrc 歌词文件
              </div>
            ) : (
              <div className="max-h-40 overflow-y-auto space-y-1 pr-1">
                {lyrics.map((line, i) => {
                  const active = i === activeLyricIdx;
                  return (
                    <button
                      key={`${line.time}-${i}`}
                      ref={active ? activeLyricRef : undefined}
                      type="button"
                      disabled={line.time < 0}
                      onClick={() => {
                        if (line.time >= 0) seekTo(line.time);
                      }}
                      className={`block w-full text-left px-2.5 py-1 rounded-lg text-xs transition-colors ${
                        active
                          ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-semibold text-[13px]'
                          : 'text-[var(--fg-2)] hover:bg-[var(--hover)]'
                      } ${line.time >= 0 ? 'cursor-pointer' : 'cursor-default'}`}
                    >
                      {line.text}
                    </button>
                  );
                })}
              </div>
            )}
          </div>
        )}

        {/* Expandable Queue / CUE Tracklist Panel */}
        {subPanel === 'queue' && (
          <div className="border-t border-[var(--border)] pt-3">
            <div className="max-h-44 overflow-y-auto space-y-1 pr-1">
              {hasCueTracks && cueSheet ? (
                cueSheet.tracks.map((tr, i) => {
                  const active = i === activeCueIdx;
                  const trDur =
                    tr.endSec !== undefined
                      ? tr.endSec - tr.startSec
                      : duration > tr.startSec
                        ? duration - tr.startSec
                        : 0;
                  return (
                    <button
                      key={`${tr.number}-${tr.startSec}`}
                      type="button"
                      onClick={() => jumpToCueTrack(i, true)}
                      className={`w-full flex items-center justify-between gap-3 px-2.5 py-1.5 rounded-lg text-xs text-left transition-colors cursor-pointer ${
                        active
                          ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-semibold'
                          : 'text-[var(--fg)] hover:bg-[var(--hover)]'
                      }`}
                    >
                      <span className="flex items-center gap-2 min-w-0">
                        <span className="font-mono text-[11px] opacity-70 w-5 shrink-0">
                          {String(tr.number).padStart(2, '0')}
                        </span>
                        <span className="truncate">{tr.title}</span>
                        {tr.performer && tr.performer !== cueSheet.performer && (
                          <span className="text-[11px] text-[var(--fg-3)] truncate">
                            {tr.performer}
                          </span>
                        )}
                      </span>
                      <span className="font-mono text-[11px] opacity-75 shrink-0">
                        {trDur > 0 ? formatAudioTime(trDur) : formatAudioTime(tr.startSec)}
                      </span>
                    </button>
                  );
                })
              ) : folderPlaylist.length === 0 ? (
                <div className="py-5 text-center text-xs text-[var(--fg-3)]">
                  当前目录暂无其他音频文件
                </div>
              ) : (
                folderPlaylist.map((f, i) => {
                  const active = f.id === (effectiveFile ?? item).id;
                  return (
                    <button
                      key={f.id}
                      type="button"
                      onClick={() => onSelectSibling?.(f)}
                      className={`w-full flex items-center justify-between gap-3 px-2.5 py-1.5 rounded-lg text-xs text-left transition-colors cursor-pointer ${
                        active
                          ? 'bg-[var(--accent-soft)] text-[var(--accent)] font-semibold'
                          : 'text-[var(--fg)] hover:bg-[var(--hover)]'
                      }`}
                    >
                      <span className="flex items-center gap-2 min-w-0">
                        <span className="font-mono text-[11px] opacity-70 w-5 shrink-0">
                          {String(i + 1).padStart(2, '0')}
                        </span>
                        <span className="truncate">{f.name}</span>
                      </span>
                      <span className="font-mono text-[11px] opacity-70 shrink-0">
                        {f.size || (f.sizeBytes ? formatBytes(f.sizeBytes) : '')}
                      </span>
                    </button>
                  );
                })
              )}
            </div>
          </div>
        )}

        {/* Interactive Waveform Progress Bar */}
        <div className="space-y-1.5">
          <div
            ref={waveRef}
            role="slider"
            tabIndex={0}
            aria-label="播放进度"
            aria-valuemin={0}
            aria-valuemax={Math.round(windowDuration)}
            aria-valuenow={Math.round(windowElapsed)}
            onPointerDown={(e) => {
              waveDraggingRef.current = true;
              e.currentTarget.setPointerCapture?.(e.pointerId);
              handleWavePointer(e.clientX);
            }}
            onPointerMove={(e) => {
              if (!waveDraggingRef.current) return;
              handleWavePointer(e.clientX);
            }}
            onPointerUp={(e) => {
              waveDraggingRef.current = false;
              e.currentTarget.releasePointerCapture?.(e.pointerId);
            }}
            onPointerCancel={(e) => {
              waveDraggingRef.current = false;
              e.currentTarget.releasePointerCapture?.(e.pointerId);
            }}
            className="h-9 flex items-center gap-[3px] cursor-pointer select-none"
          >
            {waveBars.map((h, i) => (
              <span
                key={i}
                style={{ height: `${Math.max(4, Math.round(h * 0.32))}px` }}
                className={`flex-1 rounded-full transition-colors duration-100 ${
                  i < playedBarCount
                    ? 'bg-[var(--accent)]'
                    : 'bg-[var(--fg)]/15 hover:bg-[var(--fg)]/28'
                }`}
              />
            ))}
          </div>
          <div className="flex items-center justify-between font-mono text-[11px] text-[var(--fg-3)]">
            <span>{formatAudioTime(windowElapsed)}</span>
            <span className="hidden sm:inline font-sans text-[10.5px]">
              空格播放 · ←/→ 快退快进 5s · 点击波形跳转
            </span>
            <span>{windowDuration > 0 ? formatAudioTime(windowDuration) : '--:--'}</span>
          </div>
        </div>

        {/* Transport Bar */}
        <div className="flex items-center justify-between gap-2 flex-wrap">
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={cycleLoop}
              title={`循环模式：${LOOP_LABELS[prefs.loopMode]}`}
              aria-label={`循环模式：${LOOP_LABELS[prefs.loopMode]}`}
              className="w-8 h-8 rounded-full grid place-items-center text-[var(--accent)] bg-[var(--accent-soft)] hover:opacity-90 cursor-pointer"
            >
              <LoopIcon className="w-4 h-4" />
            </button>
            <button
              type="button"
              onClick={cycleRate}
              title="切换播放倍速"
              aria-label="切换播放倍速"
              className="h-7 px-2 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] font-mono text-[11px] font-semibold text-[var(--fg-2)] hover:text-[var(--fg)] cursor-pointer"
            >
              {prefs.rate.toFixed(prefs.rate % 1 === 0 ? 1 : 2)}×
            </button>
          </div>

          <div className="flex items-center gap-1.5 sm:gap-2">
            <button
              type="button"
              disabled={!canSwitchTrack}
              onClick={() => switchTrack(-1)}
              title="上一首 ([)"
              aria-label="上一首"
              className="w-8 h-8 rounded-full grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] disabled:opacity-35 disabled:cursor-not-allowed cursor-pointer"
            >
              <SkipBack className="w-4 h-4" />
            </button>
            <button
              type="button"
              onClick={() => seekTo(currentTime - 10)}
              title="后退 10 秒"
              aria-label="后退 10 秒"
              className="w-8 h-8 rounded-full grid place-items-center font-mono text-[11px] font-semibold text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] cursor-pointer"
            >
              -10
            </button>
            <button
              type="button"
              disabled={!effectiveSrc}
              onClick={togglePlay}
              aria-label={playing ? '暂停' : '播放'}
              className="w-11 h-11 rounded-full bg-[var(--accent)] text-white grid place-items-center shadow-md hover:opacity-95 active:scale-95 transition-transform disabled:opacity-45 cursor-pointer"
            >
              {buffering ? (
                <Loader2 className="w-5 h-5 animate-spin" />
              ) : playing ? (
                <Pause className="w-5 h-5 fill-current" />
              ) : (
                <Play className="w-5 h-5 fill-current ml-0.5" />
              )}
            </button>
            <button
              type="button"
              onClick={() => seekTo(currentTime + 10)}
              title="前进 10 秒"
              aria-label="前进 10 秒"
              className="w-8 h-8 rounded-full grid place-items-center font-mono text-[11px] font-semibold text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] cursor-pointer"
            >
              +10
            </button>
            <button
              type="button"
              disabled={!canSwitchTrack}
              onClick={() => switchTrack(1)}
              title="下一首 (])"
              aria-label="下一首"
              className="w-8 h-8 rounded-full grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] disabled:opacity-35 disabled:cursor-not-allowed cursor-pointer"
            >
              <SkipForward className="w-4 h-4" />
            </button>
          </div>

          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={() => updatePrefs({ muted: !prefs.muted })}
              title={prefs.muted ? '取消静音 (M)' : '静音 (M)'}
              aria-label={prefs.muted ? '取消静音' : '静音'}
              className="w-8 h-8 rounded-full grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] cursor-pointer"
            >
              {prefs.muted || prefs.volume === 0 ? (
                <VolumeX className="w-4 h-4" />
              ) : (
                <Volume2 className="w-4 h-4" />
              )}
            </button>
            <input
              type="range"
              aria-label="音量"
              min={0}
              max={1}
              step={0.05}
              value={prefs.muted ? 0 : prefs.volume}
              onChange={(e) => {
                const v = Number(e.target.value);
                updatePrefs({ volume: v, muted: v === 0 });
              }}
              className="w-16 sm:w-20 accent-[var(--accent)] cursor-pointer"
            />
          </div>
        </div>

        {/* Bottom Switcher: Lyrics / Queue + Status */}
        <div className="flex items-center justify-between gap-2 pt-3 border-t border-[var(--border)] text-[11px] text-[var(--fg-3)]">
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={() => setSubPanel((p) => (p === 'lyrics' ? null : 'lyrics'))}
              className={`h-7 px-2.5 rounded-lg border text-[11px] font-medium inline-flex items-center gap-1.5 cursor-pointer ${
                subPanel === 'lyrics'
                  ? 'bg-[var(--accent-soft)] border-[var(--accent)]/35 text-[var(--accent)] font-semibold'
                  : 'bg-[var(--surface-2)] border-[var(--border)] text-[var(--fg-2)] hover:text-[var(--fg)]'
              }`}
            >
              <FileText className="w-3.5 h-3.5" />
              歌词{lyrics.length > 0 ? ` (${lyrics.length})` : ''}
            </button>
            {queueCount > 0 && (
              <button
                type="button"
                onClick={() => setSubPanel((p) => (p === 'queue' ? null : 'queue'))}
                className={`h-7 px-2.5 rounded-lg border text-[11px] font-medium inline-flex items-center gap-1.5 cursor-pointer ${
                  subPanel === 'queue'
                    ? 'bg-[var(--accent-soft)] border-[var(--accent)]/35 text-[var(--accent)] font-semibold'
                    : 'bg-[var(--surface-2)] border-[var(--border)] text-[var(--fg-2)] hover:text-[var(--fg)]'
                }`}
              >
                <ListMusic className="w-3.5 h-3.5" />
                {hasCueTracks ? `CUE 分轨 (${queueCount})` : `歌单 (${queueCount})`}
              </button>
            )}
          </div>
          <span className="font-mono">
            {[LOOP_LABELS[prefs.loopMode], queueIndexLabel].filter(Boolean).join(' · ')}
          </span>
        </div>
      </section>
    </div>
  );
}
