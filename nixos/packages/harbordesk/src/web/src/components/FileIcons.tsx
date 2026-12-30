import { useEffect, useId, useState } from 'react';
import {
  Film,
  FileArchive,
  FileSpreadsheet,
  FileText,
  Music,
  Play,
  Presentation,
} from 'lucide-react';
import type { DemoFile } from '../types';

const EXT_COLORS: Record<string, string> = {
  PDF: '#EF4444',
  YML: '#8B5CF6',
  YAML: '#8B5CF6',
  JSON: '#F59E0B',
  MD: '#0EA5E9',
  ENV: '#EF4444',
  GO: '#06B6D4',
  TS: '#2563EB',
  TSX: '#2563EB',
  JS: '#EAB308',
  PY: '#10B981',
  ZIP: '#D97706',
  TAR: '#D97706',
  GZ: '#D97706',
  TGZ: '#D97706',
  DXF: '#0284C7',
  VSDX: '#2563EB',
  VSDM: '#2563EB',
  DOCX: '#2563EB',
  XLSX: '#16A34A',
  PPTX: '#EA580C',
  INI: '#64748B',
  SQL: '#0D9488',
  LOG: '#64748B',
  SH: '#10B981',
};

function fileExtension(name?: string, fallback?: string): string {
  if (name) {
    if (name.toLowerCase() === '.env') return 'ENV';
    const dot = name.lastIndexOf('.');
    if (dot >= 0 && dot < name.length - 1) {
      return name.slice(dot + 1).toUpperCase().slice(0, 5);
    }
  }
  return (fallback || 'FILE').toUpperCase().slice(0, 5);
}

export function FolderGraphic({
  className = 'w-[78px] h-[62px]',
}: {
  className?: string;
}) {
  return (
    <svg
      className={className}
      viewBox="4 4 48 38"
      fill="none"
      aria-hidden="true"
    >
      <path
        d="M4 9C4 6.24 6.24 4 9 4H20.5L25 9H47C49.76 9 52 11.24 52 14V37C52 39.76 49.76 42 47 42H9C6.24 42 4 39.76 4 37V9Z"
        fill="#2563EB"
      />
      <path
        d="M4 15C4 12.79 5.79 11 8 11H48C50.21 11 52 12.79 52 15V37C52 39.76 49.76 42 47 42H9C6.24 42 4 39.76 4 37V15Z"
        fill="#60A5FA"
        fillOpacity="0.95"
      />
      <rect
        x="11"
        y="17"
        width="34"
        height="3"
        rx="1.5"
        fill="white"
        fillOpacity="0.32"
      />
    </svg>
  );
}

export function DocGraphic({
  label,
  color,
  width = 54,
  height = 64,
}: {
  label: string;
  color: string;
  width?: number;
  height?: number;
}) {
  const badge = label.toUpperCase().slice(0, 5);
  return (
    <svg
      width={width}
      height={height}
      viewBox="5 0 34 52"
      fill="none"
      aria-hidden="true"
    >
      <path
        d="M6 4C6 2.34 7.34 1 9 1H27L38 12V48C38 49.66 36.66 51 35 51H9C7.34 51 6 49.66 6 48V4Z"
        fill="#F8FAFC"
        stroke="#CBD5E1"
        strokeWidth="1.5"
      />
      <path d="M27 1V10C27 11.1 27.9 12 29 12H38L27 1Z" fill="#E2E8F0" />
      <rect x="11" y="20" width="22" height="2.6" rx="1.3" fill="#CBD5E1" />
      <rect x="11" y="26" width="16" height="2.6" rx="1.3" fill="#CBD5E1" />
      <rect x="9" y="34" width="26" height="11" rx="3" fill={color} />
      <text
        x="22"
        y="42"
        textAnchor="middle"
        fill="white"
        fontSize="7.5"
        fontWeight="700"
        fontFamily="ui-monospace, monospace"
      >
        {badge}
      </text>
    </svg>
  );
}

export function PhotoThumb({
  className = 'w-full max-w-[116px] h-[72px]',
}: {
  className?: string;
}) {
  const gradId = `hdSky-${useId().replace(/:/g, '')}`;
  return (
    <div
      className={`${className} rounded-xl overflow-hidden bg-[var(--hover)] shadow-xs shrink-0`}
    >
      <svg
        viewBox="0 0 116 84"
        className="w-full h-full block"
        aria-hidden="true"
      >
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="#3B82F6" />
            <stop offset="100%" stopColor="#BFDBFE" />
          </linearGradient>
        </defs>
        <rect width="116" height="84" fill={`url(#${gradId})`} />
        <circle cx="88" cy="22" r="9" fill="#FEF08A" />
        <path
          d="M0 70 L32 34 L58 58 L82 40 L116 70 L116 84 L0 84 Z"
          fill="#1E3A5F"
          fillOpacity="0.88"
        />
      </svg>
    </div>
  );
}

export function VideoThumb({
  className = 'w-full max-w-[116px] h-[72px]',
  label = 'VIDEO',
}: {
  className?: string;
  label?: string;
}) {
  return (
    <div
      className={`${className} rounded-xl bg-gradient-to-br from-slate-900 to-blue-950 flex items-center justify-center relative shadow-xs shrink-0`}
    >
      <div className="w-9 h-9 rounded-full bg-white/15 flex items-center justify-center text-white">
        <Play className="w-4 h-4 fill-white ml-0.5" />
      </div>
      <span className="absolute bottom-1.5 right-1.5 text-[10px] font-mono-num px-1.5 py-0.5 rounded bg-black/60 text-white">
        {label}
      </span>
    </div>
  );
}

export function FileGlyph({
  kind,
  name,
  thumbUrl,
  size = 'md',
}: {
  kind: DemoFile['kind'];
  name?: string;
  thumbUrl?: string;
  size?: 'sm' | 'md';
}) {
  const [failed, setFailed] = useState(false);
  useEffect(() => setFailed(false), [thumbUrl]);

  if (size === 'sm') {
    if (kind === 'dir') {
      return (
        <svg
          width="20"
          height="20"
          viewBox="0 0 24 24"
          fill="#60A5FA"
          stroke="#2563EB"
          strokeWidth="1.4"
          className="shrink-0"
          aria-hidden="true"
        >
          <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7z" />
        </svg>
      );
    }
    if (kind === 'vid') return <Film className="w-5 h-5 text-indigo-500 shrink-0" />;
    if (kind === 'audio') return <Music className="w-5 h-5 text-pink-500 shrink-0" />;
    if (kind === 'archive')
      return <FileArchive className="w-5 h-5 text-amber-500 shrink-0" />;
    if (kind === 'img' && thumbUrl && !failed) {
      return (
        <img
          src={thumbUrl}
          alt=""
          loading="lazy"
          onError={() => setFailed(true)}
          className="w-5 h-5 rounded object-cover shrink-0 border border-[var(--border)]"
        />
      );
    }
    if (kind === 'xlsx') {
      return (
        <FileSpreadsheet
          className="w-5 h-5 shrink-0"
          style={{ color: EXT_COLORS.XLSX }}
        />
      );
    }
    if (kind === 'pptx') {
      return (
        <Presentation
          className="w-5 h-5 shrink-0"
          style={{ color: EXT_COLORS.PPTX }}
        />
      );
    }
    const smExt = fileExtension(
      name,
      kind === 'docx'
        ? 'DOCX'
        : kind === 'pdf'
          ? 'PDF'
          : kind === 'dxf'
            ? 'DXF'
            : kind === 'vsdx'
              ? 'VSDX'
              : '',
    );
    const smColor =
      smExt === 'DOCX' ||
      smExt === 'PDF' ||
      smExt === 'DXF' ||
      smExt === 'VSDX' ||
      smExt === 'VSDM'
        ? EXT_COLORS[smExt]
        : undefined;
    if (smColor) {
      return <FileText className="w-5 h-5 shrink-0" style={{ color: smColor }} />;
    }
    return <FileText className="w-5 h-5 text-[var(--fg-2)] shrink-0" />;
  }

  if (kind === 'dir') {
    return (
      <div className="w-full h-[72px] flex items-end justify-center">
        <FolderGraphic />
      </div>
    );
  }

  if ((kind === 'img' || kind === 'vid') && thumbUrl && !failed) {
    return (
      <div className="w-full max-w-[116px] mx-auto h-[72px] rounded-xl overflow-hidden relative bg-[var(--hover)] flex items-center justify-center shadow-xs">
        <img
          src={thumbUrl}
          onError={() => setFailed(true)}
          loading="lazy"
          alt=""
          className="w-full h-full object-cover"
        />
        {kind === 'vid' && (
          <span className="absolute inset-0 flex items-center justify-center bg-black/20">
            <span className="w-8 h-8 rounded-full bg-black/55 backdrop-blur-sm text-white flex items-center justify-center">
              <Play className="w-4 h-4 fill-white ml-0.5" />
            </span>
          </span>
        )}
      </div>
    );
  }

  if (kind === 'img') {
    return (
      <div className="w-full h-[72px] flex items-end justify-center">
        <PhotoThumb />
      </div>
    );
  }

  if (kind === 'vid') {
    return (
      <div className="w-full h-[72px] flex items-end justify-center">
        <VideoThumb label={fileExtension(name, 'VIDEO')} />
      </div>
    );
  }

  if (kind === 'audio') {
    return (
      <div className="w-full max-w-[116px] mx-auto h-[72px] rounded-xl bg-gradient-to-br from-pink-500/15 to-violet-500/20 flex items-center justify-center">
        <Music className="w-8 h-8 text-pink-500" />
      </div>
    );
  }

  const fallback =
    kind === 'yaml'
      ? 'YML'
      : kind === 'json'
        ? 'JSON'
        : kind === 'env'
          ? 'ENV'
          : kind === 'md'
            ? 'MD'
            : kind === 'pdf'
              ? 'PDF'
              : kind === 'archive'
                ? 'ZIP'
                : 'FILE';
  const label = fileExtension(name, fallback);
  const badgeColor =
    EXT_COLORS[label] || (kind === 'archive' ? '#D97706' : '#0EA5E9');

  return (
    <div className="w-full h-[72px] flex items-end justify-center">
      <DocGraphic label={label} color={badgeColor} />
    </div>
  );
}
