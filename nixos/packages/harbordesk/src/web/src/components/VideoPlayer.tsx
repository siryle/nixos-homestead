import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Camera,
  Captions,
  Film,
  ListVideo,
  Loader2,
  Maximize,
  Minimize,
  Pause,
  PictureInPicture2,
  Play,
  SkipForward,
  Volume2,
  VolumeX,
  X,
} from 'lucide-react';
import { loadFileText } from '../lib/fileText';
import { formatAudioTime } from '../lib/audioMeta';
import {
  findActiveSubtitles,
  findMatchingSubtitles,
  formatResolutionLabel,
  loadResumePosition,
  loadVideoPrefs,
  needsTranscodeVideo,
  parseSubtitles,
  saveResumePosition,
  saveVideoPrefs,
  type SubtitleCue,
} from '../lib/videoSubtitles';
import { liveFileQuery } from '../liveAdapter';
import type { DemoFile } from '../types';

interface VideoPlayerProps {
  item: DemoFile;
  srcUrl: string;
  siblings?: DemoFile[];
  onSelectSibling?: (next: DemoFile) => void;
  onToast?: (msg: string) => void;
  loadSiblingText?: (file: DemoFile, signal: AbortSignal) => Promise<string>;
}

const SPEED_OPTIONS = [0.5, 0.75, 1, 1.25, 1.5, 2] as const;

export function VideoPlayer({
  item,
  srcUrl,
  siblings = [],
  onSelectSibling,
  onToast,
  loadSiblingText = loadFileText,
}: VideoPlayerProps) {
  const stageRef = useRef<HTMLDivElement | null>(null);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const timelineRef = useRef<HTMLDivElement | null>(null);
  const hideTimerRef = useRef<number | null>(null);
  const flashTimerRef = useRef<number | null>(null);
  const resumeAppliedRef = useRef(false);
  const latestProgressRef = useRef<{ id: string; t: number; d: number }>({ id: item.id, t: 0, d: 0 });
  const draggingRef = useRef(false);

  const [prefs, setPrefs] = useState(() => loadVideoPrefs());
  const [playing, setPlaying] = useState(false);
  const [buffering, setBuffering] = useState(false);
  const [currentTime, setCurrentTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [bufferedEnd, setBufferedEnd] = useState(0);
  const [resolution, setResolution] = useState('');
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [hudVisible, setHudVisible] = useState(true);
  const [hoverRatio, setHoverRatio] = useState<number | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');
  const [resumedFrom, setResumedFrom] = useState(0);
  const [statusFlash, setStatusFlash] = useState('');
  const [forceTranscode, setForceTranscode] = useState(false);

  const fileQuery = useMemo(() => liveFileQuery(item), [item]);
  const initialTranscode = useMemo(
    () => Boolean(fileQuery && needsTranscodeVideo(item.name)),
    [fileQuery, item.name],
  );
  const usingTranscode = initialTranscode || (forceTranscode && Boolean(fileQuery));
  const effectiveSrc = useMemo(() => {
    if (usingTranscode && fileQuery) {
      return `/api/files/video?${fileQuery}${forceTranscode ? '&force=1' : ''}`;
    }
    return srcUrl;
  }, [usingTranscode, fileQuery, forceTranscode, srcUrl]);

  // Subtitle tracks matched from sibling .srt/.vtt/.ass files
  const matchedSubs = useMemo(
    () => findMatchingSubtitles(item.name, siblings),
    [item.name, siblings],
  );
  const [subIdx, setSubIdx] = useState(0);
  const [cues, setCues] = useState<SubtitleCue[]>([]);

  // Same-folder video list for episode drawer & auto-next
  const episodes = useMemo(
    () => siblings.filter((s) => s.kind === 'vid'),
    [siblings],
  );
  const currentEpIdx = useMemo(
    () => episodes.findIndex((e) => e.id === item.id),
    [episodes, item.id],
  );

  const extLabel = useMemo(() => {
    const dot = item.name.lastIndexOf('.');
    return dot > 0 ? item.name.slice(dot + 1).toUpperCase() : 'VIDEO';
  }, [item.name]);

  const flashStatus = useCallback((msg: string) => {
    setStatusFlash(msg);
    if (flashTimerRef.current) window.clearTimeout(flashTimerRef.current);
    flashTimerRef.current = window.setTimeout(() => {
      flashTimerRef.current = null;
      setStatusFlash('');
    }, 1400);
  }, []);

  useEffect(() => {
    return () => {
      if (flashTimerRef.current) window.clearTimeout(flashTimerRef.current);
    };
  }, []);

  const updatePrefs = useCallback((patch: Partial<typeof prefs>) => {
    setPrefs((prev) => {
      const next = { ...prev, ...patch };
      saveVideoPrefs(next);
      return next;
    });
  }, []);

  // Reset per-video state when switching file
  useEffect(() => {
    resumeAppliedRef.current = false;
    setForceTranscode(false);
    setPlaying(false);
    setBuffering(initialTranscode);
    setCurrentTime(0);
    setDuration(0);
    setBufferedEnd(0);
    setResolution('');
    setErrorMsg('');
    setResumedFrom(0);
    setSubIdx(0);
    setCues([]);
    setHudVisible(true);
  }, [item.id, srcUrl, initialTranscode]);

  // Load selected external subtitle track
  useEffect(() => {
    const track = matchedSubs[subIdx];
    if (!track) {
      setCues([]);
      return;
    }
    const controller = new AbortController();
    loadSiblingText(track.file, controller.signal)
      .then((raw) => {
        if (!controller.signal.aborted) {
          setCues(parseSubtitles(raw, track.file.name));
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) setCues([]);
      });
    return () => controller.abort();
  }, [matchedSubs, subIdx, loadSiblingText]);

  // Sync volume, mute, rate to video element
  useEffect(() => {
    const el = videoRef.current;
    if (!el) return;
    el.volume = prefs.volume;
    el.muted = prefs.muted;
    el.playbackRate = prefs.rate;
  }, [prefs, effectiveSrc]);

  // Track fullscreen changes
  useEffect(() => {
    const onFs = () => {
      setIsFullscreen(Boolean(document.fullscreenElement));
    };
    document.addEventListener('fullscreenchange', onFs);
    return () => document.removeEventListener('fullscreenchange', onFs);
  }, []);

  // Auto-hide HUD while playing
  const bumpHud = useCallback(() => {
    setHudVisible(true);
    if (hideTimerRef.current) window.clearTimeout(hideTimerRef.current);
    if (playing && !drawerOpen) {
      hideTimerRef.current = window.setTimeout(() => {
        setHudVisible(false);
      }, 2500);
    }
  }, [playing, drawerOpen]);

  useEffect(() => {
    if (!playing || drawerOpen) {
      setHudVisible(true);
      if (hideTimerRef.current) window.clearTimeout(hideTimerRef.current);
      return;
    }
    hideTimerRef.current = window.setTimeout(() => setHudVisible(false), 2500);
    return () => {
      if (hideTimerRef.current) window.clearTimeout(hideTimerRef.current);
    };
  }, [playing, drawerOpen]);

  // Persist watch progress on unmount / episode switch using latestProgressRef so src reset cannot zero it out
  const lastSavedRef = useRef(0);
  useEffect(() => {
    latestProgressRef.current = { id: item.id, t: 0, d: 0 };
    return () => {
      const snap = latestProgressRef.current;
      if (snap.id === item.id && Number.isFinite(snap.t) && Number.isFinite(snap.d) && snap.d > 0) {
        saveResumePosition(item.id, snap.t, snap.d);
      }
    };
  }, [item.id]);

  const seekTo = useCallback(
    (sec: number) => {
      const el = videoRef.current;
      if (!el) return;
      const clamped = Math.max(0, duration > 0 ? Math.min(duration, sec) : sec);
      el.currentTime = clamped;
      setCurrentTime(clamped);
    },
    [duration],
  );

  const togglePlay = useCallback(() => {
    const el = videoRef.current;
    if (!el) return;
    if (el.paused) {
      void el.play().catch((err) => {
        setErrorMsg(err instanceof Error ? err.message : '浏览器无法播放此视频格式');
      });
    } else {
      el.pause();
    }
  }, []);

  const toggleFullscreen = useCallback(() => {
    const root = stageRef.current;
    if (!root) return;
    if (document.fullscreenElement) {
      void document.exitFullscreen?.().catch(() => {});
    } else if (root.requestFullscreen) {
      void root.requestFullscreen().catch(() => {});
    }
  }, []);

  const togglePiP = useCallback(() => {
    const el = videoRef.current as (HTMLVideoElement & { requestPictureInPicture?: () => Promise<unknown> }) | null;
    if (!el) return;
    const doc = document as Document & {
      pictureInPictureElement?: Element | null;
      exitPictureInPicture?: () => Promise<void>;
    };
    if (doc.pictureInPictureElement && doc.exitPictureInPicture) {
      void doc.exitPictureInPicture().catch(() => {});
    } else if (typeof el.requestPictureInPicture === 'function') {
      void el.requestPictureInPicture().catch(() => {
        onToast?.('当前浏览器不支持画中画模式');
      });
    } else {
      onToast?.('当前浏览器不支持画中画模式');
    }
  }, [onToast]);

  const captureSnapshot = useCallback(() => {
    const el = videoRef.current;
    if (!el || !el.videoWidth || !el.videoHeight) {
      onToast?.('请等待视频画面加载后再截图');
      return;
    }
    try {
      const canvas = document.createElement('canvas');
      canvas.width = el.videoWidth;
      canvas.height = el.videoHeight;
      const ctx = canvas.getContext('2d');
      if (!ctx) return;
      ctx.drawImage(el, 0, 0, canvas.width, canvas.height);
      const url = canvas.toDataURL('image/png');
      const a = document.createElement('a');
      const stem = item.name.replace(/\.[^.]+$/, '');
      a.href = url;
      a.download = `${stem}-${formatAudioTime(el.currentTime).replace(/:/g, '-')}.png`;
      a.click();
      flashStatus('已保存当前帧截图');
      onToast?.('已截取当前画面 PNG');
    } catch {
      onToast?.('跨域视频受浏览器限制无法直接截图');
    }
  }, [item.name, flashStatus, onToast]);

  const switchEpisode = useCallback(
    (dir: -1 | 1) => {
      if (!onSelectSibling || episodes.length <= 1 || currentEpIdx < 0) return;
      const nextIdx = currentEpIdx + dir;
      if (nextIdx >= 0 && nextIdx < episodes.length) {
        onSelectSibling(episodes[nextIdx]);
      }
    },
    [onSelectSibling, episodes, currentEpIdx],
  );

  const cycleSubtitles = useCallback(() => {
    if (matchedSubs.length === 0) {
      flashStatus('当前目录未找到外挂字幕 (.srt/.vtt/.ass)');
      return;
    }
    if (!prefs.subtitlesOn) {
      updatePrefs({ subtitlesOn: true });
      flashStatus(`字幕：${matchedSubs[subIdx]?.label ?? '已开启'}`);
    } else if (subIdx + 1 < matchedSubs.length) {
      const next = subIdx + 1;
      setSubIdx(next);
      flashStatus(`字幕：${matchedSubs[next].label}`);
    } else {
      updatePrefs({ subtitlesOn: false });
      setSubIdx(0);
      flashStatus('字幕已关闭');
    }
  }, [matchedSubs, prefs.subtitlesOn, subIdx, updatePrefs, flashStatus]);

  const cycleSpeed = useCallback(() => {
    const idx = SPEED_OPTIONS.indexOf(prefs.rate as (typeof SPEED_OPTIONS)[number]);
    const next = SPEED_OPTIONS[(idx + 1) % SPEED_OPTIONS.length];
    updatePrefs({ rate: next });
    flashStatus(`倍速 ${next.toFixed(next % 1 === 0 ? 1 : 2)}×`);
  }, [prefs.rate, updatePrefs, flashStatus]);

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
      const stage = stageRef.current;
      if (stage && modals.length > 0) {
        const topModal = modals[modals.length - 1];
        if (!topModal.contains(stage)) return;
      }
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      if (e.code === 'Space') {
        if (target && (target.tagName === 'BUTTON' || target.tagName === 'A' || target.tagName === 'SUMMARY')) {
          return;
        }
        e.preventDefault();
        togglePlay();
        bumpHud();
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault();
        seekTo(currentTime - 5);
        flashStatus('-5s');
        bumpHud();
      } else if (e.key === 'ArrowRight') {
        e.preventDefault();
        seekTo(currentTime + 5);
        flashStatus('+5s');
        bumpHud();
      } else if (e.key === 'j' || e.key === 'J') {
        e.preventDefault();
        seekTo(currentTime - 10);
        flashStatus('-10s');
        bumpHud();
      } else if (e.key === 'l' || e.key === 'L') {
        e.preventDefault();
        seekTo(currentTime + 10);
        flashStatus('+10s');
        bumpHud();
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        const vol = Math.min(1, Number((prefs.volume + 0.1).toFixed(2)));
        updatePrefs({ volume: vol, muted: false });
        flashStatus(`音量 ${Math.round(vol * 100)}%`);
        bumpHud();
      } else if (e.key === 'ArrowDown') {
        e.preventDefault();
        const vol = Math.max(0, Number((prefs.volume - 0.1).toFixed(2)));
        updatePrefs({ volume: vol });
        flashStatus(`音量 ${Math.round(vol * 100)}%`);
        bumpHud();
      } else if (e.key === 'm' || e.key === 'M') {
        e.preventDefault();
        updatePrefs({ muted: !prefs.muted });
        flashStatus(!prefs.muted ? '已静音' : '取消静音');
        bumpHud();
      } else if (e.key === 'f' || e.key === 'F') {
        e.preventDefault();
        toggleFullscreen();
      } else if (e.key === 'p' || e.key === 'P') {
        e.preventDefault();
        togglePiP();
      } else if (e.key === 'c' || e.key === 'C') {
        e.preventDefault();
        cycleSubtitles();
        bumpHud();
      } else if (e.key === '[') {
        e.preventDefault();
        switchEpisode(-1);
      } else if (e.key === ']') {
        e.preventDefault();
        switchEpisode(1);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [
    togglePlay,
    bumpHud,
    seekTo,
    currentTime,
    flashStatus,
    prefs.volume,
    prefs.muted,
    updatePrefs,
    toggleFullscreen,
    togglePiP,
    cycleSubtitles,
    switchEpisode,
  ]);

  const activeSubLines = useMemo(
    () => (prefs.subtitlesOn ? findActiveSubtitles(cues, currentTime) : []),
    [prefs.subtitlesOn, cues, currentTime],
  );

  const progressPct = duration > 0 ? Math.max(0, Math.min(100, (currentTime / duration) * 100)) : 0;
  const bufferedPct = duration > 0 ? Math.max(0, Math.min(100, (bufferedEnd / duration) * 100)) : 0;

  const handleTimelinePointer = (clientX: number) => {
    const rect = timelineRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0 || duration <= 0) return;
    const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
    seekTo(ratio * duration);
  };

  const showHud = hudVisible || !playing || drawerOpen || Boolean(errorMsg);
  const canNextEp = Boolean(onSelectSibling) && currentEpIdx >= 0 && currentEpIdx + 1 < episodes.length;

  return (
    <div
      ref={stageRef}
      data-video-player="true"
      onMouseMove={bumpHud}
      onMouseLeave={() => {
        if (playing && !drawerOpen) setHudVisible(false);
      }}
      className="relative flex-1 min-h-0 w-full flex items-center justify-center bg-[#07090e] rounded-xl overflow-hidden select-none text-slate-100"
    >
      <video
        ref={videoRef}
        src={effectiveSrc}
        playsInline
        preload="metadata"
        onClick={togglePlay}
        onDoubleClick={toggleFullscreen}
        onPlay={() => {
          setPlaying(true);
          setBuffering(false);
        }}
        onPause={() => {
          setPlaying(false);
          const el = videoRef.current;
          if (el) saveResumePosition(item.id, el.currentTime, el.duration);
        }}
        onWaiting={() => setBuffering(true)}
        onCanPlay={() => setBuffering(false)}
        onDurationChange={(e) => {
          const d = e.currentTarget.duration;
          if (Number.isFinite(d) && d > 0) {
            setDuration(d);
            latestProgressRef.current.d = d;
          }
        }}
        onLoadedMetadata={(e) => {
          const el = e.currentTarget;
          const d = el.duration;
          if (Number.isFinite(d) && d > 0) {
            setDuration(d);
            latestProgressRef.current.d = d;
          }
          if (el.videoWidth && el.videoHeight) {
            setResolution(formatResolutionLabel(el.videoWidth, el.videoHeight));
          }
          if (!resumeAppliedRef.current) {
            resumeAppliedRef.current = true;
            const saved = loadResumePosition(item.id);
            if (saved >= 10 && (!Number.isFinite(d) || saved < d - 15)) {
              el.currentTime = saved;
              setCurrentTime(saved);
              latestProgressRef.current.t = saved;
              setResumedFrom(saved);
            }
          }
        }}
        onProgress={(e) => {
          const b = e.currentTarget.buffered;
          if (b && b.length > 0) {
            setBufferedEnd(b.end(b.length - 1));
          }
        }}
        onTimeUpdate={(e) => {
          const el = e.currentTarget;
          setCurrentTime(el.currentTime);
          latestProgressRef.current = { id: item.id, t: el.currentTime, d: el.duration };
          const now = Date.now();
          if (now - lastSavedRef.current > 5000) {
            lastSavedRef.current = now;
            saveResumePosition(item.id, el.currentTime, el.duration);
          }
        }}
        onEnded={() => {
          setPlaying(false);
          saveResumePosition(item.id, 0, duration);
          if (canNextEp) {
            switchEpisode(1);
          }
        }}
        onError={() => {
          if (!usingTranscode && fileQuery) {
            setForceTranscode(true);
            setBuffering(true);
            setErrorMsg('');
            flashStatus('切换为兼容转码播放…');
            return;
          }
          setBuffering(false);
          setPlaying(false);
          setErrorMsg('浏览器无法解码此视频或音轨格式，请下载后使用本地播放器播放');
        }}
        className={`w-full h-full max-h-[82vh] ${
          prefs.fit === 'cover' ? 'object-cover' : 'object-contain'
        } cursor-pointer`}
      />

      {/* Top Floating HUD */}
      <div
        className={`pointer-events-none absolute inset-x-0 top-0 z-10 px-4 pt-3 pb-8 flex items-start justify-between gap-2 transition-opacity duration-200 ${
          showHud ? 'opacity-100' : 'opacity-0'
        }`}
        style={{
          background:
            'linear-gradient(180deg, rgba(4,7,14,0.82) 0%, rgba(4,7,14,0.34) 64%, transparent 100%)',
        }}
      >
        <div className="flex items-center gap-1.5 flex-wrap">
          {resolution && (
            <span className="px-2 py-0.5 rounded-md font-mono text-[10.5px] font-bold bg-blue-500/30 border border-blue-400/45 text-blue-100 backdrop-blur-md">
              {resolution}
            </span>
          )}
          <span className="px-2 py-0.5 rounded-md font-mono text-[10.5px] font-semibold bg-white/15 border border-white/15 text-white backdrop-blur-md">
            {extLabel}
          </span>
          {matchedSubs.length > 0 && prefs.subtitlesOn && (
            <span className="px-2 py-0.5 rounded-md text-[10.5px] font-medium bg-white/15 border border-white/15 text-slate-100 backdrop-blur-md">
              {matchedSubs[subIdx]?.label}
            </span>
          )}
        </div>

        {resumedFrom > 0 && (
          <div className="pointer-events-auto inline-flex items-center gap-2 px-3 py-1 rounded-full bg-slate-900/75 border border-white/15 backdrop-blur-md text-[11px] text-slate-200">
            <span>
              已定位至上次进度 <span className="font-mono">{formatAudioTime(resumedFrom)}</span>
            </span>
            <button
              type="button"
              onClick={() => {
                seekTo(0);
                setResumedFrom(0);
              }}
              className="text-blue-400 hover:text-blue-300 font-semibold cursor-pointer"
            >
              从头播放
            </button>
          </div>
        )}
      </div>

      {/* Center Play / Buffering / Transient Status Feedback */}
      {!errorMsg && (buffering || !playing || statusFlash) && (
        <div className="pointer-events-none absolute inset-0 z-10 grid place-items-center">
          {buffering ? (
            <div className="flex flex-col items-center gap-2">
              <div className="w-14 h-14 rounded-full bg-slate-900/75 border border-white/20 backdrop-blur-md grid place-items-center">
                <Loader2 className="w-6 h-6 animate-spin text-white" />
              </div>
              {usingTranscode && (
                <div className="px-3 py-1 rounded-full bg-slate-900/80 border border-white/15 backdrop-blur-md text-[11px] text-slate-100">
                  正在转码为兼容 MP4，首次打开约需数秒…
                </div>
              )}
            </div>
          ) : statusFlash ? (
            <div className="px-3.5 py-1.5 rounded-full bg-slate-900/80 border border-white/15 backdrop-blur-md text-xs font-semibold text-white shadow-lg">
              {statusFlash}
            </div>
          ) : !playing ? (
            <div className="w-16 h-16 rounded-full bg-slate-900/65 border border-white/25 backdrop-blur-md grid place-items-center shadow-2xl">
              <Play className="w-7 h-7 fill-white text-white ml-1" />
            </div>
          ) : null}
        </div>
      )}

      {/* Unsupported codec / playback error overlay */}
      {errorMsg && (
        <div className="absolute inset-0 z-20 flex items-center justify-center bg-black/75 p-6">
          <div className="max-w-md rounded-2xl border border-white/15 bg-slate-900/95 p-5 text-center space-y-2.5 shadow-2xl">
            <AlertTriangle className="w-7 h-7 text-amber-400 mx-auto" />
            <div className="text-sm font-semibold text-white">{item.name}</div>
            <p className="text-xs text-slate-300 leading-relaxed">{errorMsg}</p>
          </div>
        </div>
      )}

      {/* Floating Subtitle Layer */}
      {activeSubLines.length > 0 && !errorMsg && (
        <div
          className={`pointer-events-none absolute inset-x-4 z-10 flex justify-center transition-all duration-200 ${
            showHud ? 'bottom-[82px]' : 'bottom-6'
          }`}
        >
          <div className="max-w-[85%] rounded-lg bg-black/70 backdrop-blur-xs px-3.5 py-1.5 text-center text-sm sm:text-base font-semibold leading-snug text-white whitespace-pre-line shadow-lg">
            {activeSubLines.join('\n')}
          </div>
        </div>
      )}

      {/* Slide-over Episode Drawer */}
      {drawerOpen && episodes.length > 1 && (
        <aside className="absolute top-12 right-3 bottom-[84px] z-20 w-64 max-w-[80%] rounded-xl border border-white/15 bg-slate-950/90 backdrop-blur-xl flex flex-col overflow-hidden shadow-2xl">
          <div className="px-3 py-2.5 border-b border-white/10 flex items-center justify-between text-xs font-semibold text-white">
            <span className="inline-flex items-center gap-1.5">
              <Film className="w-3.5 h-3.5 text-blue-400" />
              同目录视频 ({episodes.length})
            </span>
            <button
              type="button"
              aria-label="关闭选集"
              onClick={() => setDrawerOpen(false)}
              className="w-6 h-6 rounded-md grid place-items-center text-slate-400 hover:bg-white/10 hover:text-white cursor-pointer"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          </div>
          <div className="flex-1 overflow-y-auto p-1.5 space-y-1">
            {episodes.map((ep, i) => {
              const active = ep.id === item.id;
              return (
                <button
                  key={ep.id}
                  type="button"
                  onClick={() => {
                    onSelectSibling?.(ep);
                    setDrawerOpen(false);
                  }}
                  className={`w-full text-left px-2.5 py-2 rounded-lg border transition-colors cursor-pointer ${
                    active
                      ? 'bg-blue-500/25 border-blue-400/45 text-white'
                      : 'border-transparent text-slate-200 hover:bg-white/10'
                  }`}
                >
                  <div className="text-[11.5px] font-medium truncate" title={ep.name}>
                    <span className="font-mono text-[10.5px] text-slate-400 mr-1.5">
                      {String(i + 1).padStart(2, '0')}
                    </span>
                    {ep.name}
                  </div>
                  {ep.size && (
                    <div className="mt-0.5 font-mono text-[10px] text-slate-400">{ep.size}</div>
                  )}
                </button>
              );
            })}
          </div>
        </aside>
      )}

      {/* Bottom Cinema Glass Dock */}
      <div
        className={`absolute inset-x-0 bottom-0 z-20 px-3.5 pt-7 pb-3 space-y-2 transition-opacity duration-200 ${
          showHud ? 'opacity-100' : 'opacity-0 pointer-events-none'
        }`}
        style={{
          background:
            'linear-gradient(0deg, rgba(4,7,14,0.92) 0%, rgba(4,7,14,0.62) 66%, transparent 100%)',
        }}
      >
        {/* Timeline Scrubber */}
        <div
          ref={timelineRef}
          role="slider"
          tabIndex={0}
          aria-label="视频播放进度"
          aria-valuemin={0}
          aria-valuemax={Math.round(duration)}
          aria-valuenow={Math.round(currentTime)}
          onMouseMove={(e) => {
            const rect = timelineRef.current?.getBoundingClientRect();
            if (!rect || rect.width <= 0) return;
            setHoverRatio(Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width)));
          }}
          onMouseLeave={() => setHoverRatio(null)}
          onPointerDown={(e) => {
            draggingRef.current = true;
            e.currentTarget.setPointerCapture?.(e.pointerId);
            handleTimelinePointer(e.clientX);
          }}
          onPointerMove={(e) => {
            if (!draggingRef.current) return;
            handleTimelinePointer(e.clientX);
          }}
          onPointerUp={(e) => {
            draggingRef.current = false;
            e.currentTarget.releasePointerCapture?.(e.pointerId);
          }}
          onPointerCancel={(e) => {
            draggingRef.current = false;
            e.currentTarget.releasePointerCapture?.(e.pointerId);
          }}
          className="group relative h-4 flex items-center cursor-pointer"
        >
          {hoverRatio !== null && duration > 0 && (
            <div
              style={{ left: `${hoverRatio * 100}%` }}
              className="pointer-events-none absolute bottom-5 -translate-x-1/2 px-2 py-0.5 rounded-md bg-slate-900/95 border border-white/15 font-mono text-[10.5px] text-white shadow-md whitespace-nowrap"
            >
              {formatAudioTime(hoverRatio * duration)}
            </div>
          )}
          <div className="relative w-full h-1 group-hover:h-1.5 rounded-full bg-white/25 transition-all">
            <div
              style={{ width: `${bufferedPct}%` }}
              className="absolute inset-y-0 left-0 rounded-full bg-white/30"
            />
            <div
              style={{ width: `${progressPct}%` }}
              className="absolute inset-y-0 left-0 rounded-full bg-blue-500"
            />
            <div
              style={{ left: `${progressPct}%` }}
              className="absolute top-1/2 -translate-x-1/2 -translate-y-1/2 w-3 h-3 rounded-full bg-white shadow ring-2 ring-blue-500/50"
            />
          </div>
        </div>

        {/* Control Buttons */}
        <div className="flex items-center justify-between gap-2 flex-wrap">
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={togglePlay}
              aria-label={playing ? '暂停' : '播放'}
              title="播放/暂停 (Space)"
              className="h-8 w-8 rounded-lg grid place-items-center text-white hover:bg-white/15 cursor-pointer"
            >
              {playing ? <Pause className="w-4 h-4 fill-current" /> : <Play className="w-4 h-4 fill-current ml-0.5" />}
            </button>
            {episodes.length > 1 && onSelectSibling && (
              <button
                type="button"
                disabled={!canNextEp}
                onClick={() => switchEpisode(1)}
                aria-label="下一集"
                title="下一集 (])"
                className="h-8 w-8 rounded-lg grid place-items-center text-white/90 hover:bg-white/15 disabled:opacity-35 cursor-pointer"
              >
                <SkipForward className="w-4 h-4" />
              </button>
            )}
            <button
              type="button"
              onClick={() => seekTo(currentTime - 10)}
              aria-label="后退 10 秒"
              title="后退 10 秒 (J)"
              className="h-8 px-1.5 rounded-lg font-mono text-[11px] font-semibold text-white/90 hover:bg-white/15 cursor-pointer"
            >
              -10
            </button>
            <button
              type="button"
              onClick={() => seekTo(currentTime + 10)}
              aria-label="前进 10 秒"
              title="前进 10 秒 (L)"
              className="h-8 px-1.5 rounded-lg font-mono text-[11px] font-semibold text-white/90 hover:bg-white/15 cursor-pointer"
            >
              +10
            </button>
            <button
              type="button"
              onClick={() => updatePrefs({ muted: !prefs.muted })}
              aria-label={prefs.muted ? '取消静音' : '静音'}
              title="静音 (M)"
              className="h-8 w-8 rounded-lg grid place-items-center text-white/90 hover:bg-white/15 cursor-pointer"
            >
              {prefs.muted || prefs.volume === 0 ? (
                <VolumeX className="w-4 h-4" />
              ) : (
                <Volume2 className="w-4 h-4" />
              )}
            </button>
            <input
              type="range"
              aria-label="视频音量"
              min={0}
              max={1}
              step={0.05}
              value={prefs.muted ? 0 : prefs.volume}
              onChange={(e) => {
                const v = Number(e.target.value);
                updatePrefs({ volume: v, muted: v === 0 });
              }}
              className="hidden sm:block w-16 accent-blue-400 cursor-pointer"
            />
            <span className="px-1.5 font-mono text-[11.5px] text-slate-200 whitespace-nowrap">
              {formatAudioTime(currentTime)}
              <span className="text-slate-400">
                {' / '}
                {duration > 0 ? formatAudioTime(duration) : '--:--'}
              </span>
            </span>
          </div>

          <div className="flex items-center gap-1">
            {matchedSubs.length > 0 && (
              <button
                type="button"
                onClick={cycleSubtitles}
                title="切换/开关外挂字幕 (C)"
                aria-label="切换字幕"
                className={`h-7 px-2 rounded-lg text-[11px] font-semibold inline-flex items-center gap-1 cursor-pointer ${
                  prefs.subtitlesOn
                    ? 'bg-blue-500/30 border border-blue-400/45 text-blue-100'
                    : 'text-white/85 hover:bg-white/15'
                }`}
              >
                <Captions className="w-3.5 h-3.5" />
                CC
              </button>
            )}
            <button
              type="button"
              onClick={cycleSpeed}
              title="切换播放倍速"
              aria-label="切换播放倍速"
              className="h-7 px-2 rounded-lg font-mono text-[11px] font-semibold text-white/90 hover:bg-white/15 cursor-pointer"
            >
              {prefs.rate.toFixed(prefs.rate % 1 === 0 ? 1 : 2)}×
            </button>
            <button
              type="button"
              onClick={() => updatePrefs({ fit: prefs.fit === 'cover' ? 'contain' : 'cover' })}
              title="切换画面适应 / 填充"
              className={`h-7 px-2 rounded-lg text-[11px] font-semibold cursor-pointer ${
                prefs.fit === 'cover'
                  ? 'bg-blue-500/30 border border-blue-400/45 text-blue-100'
                  : 'text-white/85 hover:bg-white/15'
              }`}
            >
              {prefs.fit === 'cover' ? '填充' : '适应'}
            </button>
            <button
              type="button"
              onClick={captureSnapshot}
              title="截取当前画面 PNG"
              aria-label="截取当前画面"
              className="h-7 w-7 rounded-lg grid place-items-center text-white/85 hover:bg-white/15 cursor-pointer"
            >
              <Camera className="w-3.5 h-3.5" />
            </button>
            {episodes.length > 1 && onSelectSibling && (
              <button
                type="button"
                onClick={() => setDrawerOpen((o) => !o)}
                title="同目录选集"
                aria-label="同目录选集"
                className={`h-7 px-2 rounded-lg text-[11px] font-semibold inline-flex items-center gap-1 cursor-pointer ${
                  drawerOpen
                    ? 'bg-blue-500/30 border border-blue-400/45 text-blue-100'
                    : 'text-white/85 hover:bg-white/15'
                }`}
              >
                <ListVideo className="w-3.5 h-3.5" />
                选集
              </button>
            )}
            <button
              type="button"
              onClick={togglePiP}
              title="画中画 (P)"
              aria-label="画中画"
              className="h-7 w-7 rounded-lg grid place-items-center text-white/85 hover:bg-white/15 cursor-pointer"
            >
              <PictureInPicture2 className="w-3.5 h-3.5" />
            </button>
            <button
              type="button"
              onClick={toggleFullscreen}
              title={isFullscreen ? '退出全屏 (F)' : '全屏 (F)'}
              aria-label={isFullscreen ? '退出全屏' : '全屏'}
              className="h-7 w-7 rounded-lg grid place-items-center text-white/85 hover:bg-white/15 cursor-pointer"
            >
              {isFullscreen ? <Minimize className="w-4 h-4" /> : <Maximize className="w-4 h-4" />}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
