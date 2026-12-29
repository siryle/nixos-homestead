const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'] as const;

/**
 * Format a byte count using 1024-based binary units (B, KB, MB, GB, TB, PB).
 * Matches HarborDesk storage/file display conventions (e.g. 512 B, 1.0 KB, 2.45 GB).
 */
export function formatBytes(
  bytes?: number | null,
  options?: { zero?: string; compact?: boolean },
): string {
  const zero = options?.zero ?? '0 B';
  if (bytes == null || !Number.isFinite(bytes) || bytes <= 0) return zero;
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  let n = bytes;
  let idx = 0;
  while (n >= 1024 && idx < BYTE_UNITS.length - 1) {
    n /= 1024;
    idx++;
  }
  const compact = options?.compact ?? false;
  const decimals = compact
    ? n >= 100
      ? 0
      : 1
    : idx >= 3
      ? n >= 100
        ? 0
        : 2
      : 1;
  return `${n.toFixed(decimals)} ${BYTE_UNITS[idx]}`;
}

export function formatSpeed(bps?: number | null): { value: string; unit: string } {
  if (bps == null || !Number.isFinite(bps) || bps <= 0) {
    return { value: '0', unit: 'KB/s' };
  }
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s'] as const;
  let n = bps;
  let idx = 0;
  while (n >= 1024 && idx < units.length - 1) {
    n /= 1024;
    idx++;
  }
  if (idx === 0 && n < 1024) {
    return { value: String(Math.round(n)), unit: 'B/s' };
  }
  return {
    value: n >= 100 ? n.toFixed(0) : n.toFixed(1),
    unit: units[idx],
  };
}

export function formatRate(bytesPerSec?: number | null): string {
  if (bytesPerSec == null || !Number.isFinite(bytesPerSec) || bytesPerSec <= 0) {
    return '0 B/s';
  }
  if (bytesPerSec >= 1024 * 1024) {
    return `${(bytesPerSec / (1024 * 1024)).toFixed(1)} MB/s`;
  }
  if (bytesPerSec >= 1024) {
    return `${(bytesPerSec / 1024).toFixed(0)} KB/s`;
  }
  return `${Math.round(bytesPerSec)} B/s`;
}

export function formatDuration(ms?: number | null): string {
  if (ms == null || !Number.isFinite(ms) || ms < 0) return '—';
  if (ms < 1000) return `${Math.round(ms)} ms`;
  const sec = Math.round(ms / 1000);
  if (sec < 60) return `${sec} 秒`;
  const min = Math.floor(sec / 60);
  const rem = sec % 60;
  return `${min} 分 ${rem} 秒`;
}

export function formatTime(raw?: unknown, fallback = '—'): string {
  if (raw == null || raw === '' || raw === 0) return fallback;
  const d =
    typeof raw === 'number'
      ? new Date(raw * (raw > 1e12 ? 1 : 1000))
      : raw instanceof Date
        ? raw
        : new Date(String(raw));
  if (Number.isNaN(d.getTime())) return String(raw);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(
    d.getDate(),
  ).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(
    d.getMinutes(),
  ).padStart(2, '0')}`;
}
