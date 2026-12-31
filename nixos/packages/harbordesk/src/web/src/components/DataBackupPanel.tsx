import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Archive,
  Clock,
  Cloud,
  HardDriveDownload,
  History,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Trash2,
  Usb,
  Pencil,
  CheckCircle2,
  AlertTriangle,
  Unlock,
} from 'lucide-react';
import { request } from '../api';
import { formatDuration, formatTime } from '../lib/format';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';
import { ScheduleField } from './ScheduleField';

interface DataBackupStatus {
  resticReady: boolean;
  resticVersion?: string;
  rcloneReady: boolean;
  rcloneVersion?: string;
  jobCount: number;
  enabledCount: number;
  runningJobIds: string[];
}

type BackupTargetType = 'local' | 's3' | 'sftp' | 'rest' | 'rclone';
type RcloneBackendType = 's3' | 'sftp' | 'webdav' | 'custom';

interface BackupTargetConfigView {
  type: BackupTargetType;
  s3Provider?: string;
  s3Endpoint?: string;
  s3Region?: string;
  s3Bucket?: string;
  s3Prefix?: string;
  s3AccessKey?: string;
  hasS3SecretKey?: boolean;
  sftpHost?: string;
  sftpPort?: number;
  sftpUser?: string;
  sftpPath?: string;
  sftpKeyPath?: string;
  hasSftpPassword?: boolean;
  restUrl?: string;
  restUsername?: string;
  hasRestPassword?: boolean;
  rcloneRemote?: string;
  rclonePath?: string;
  rcloneBackend?: RcloneBackendType;
  webdavUrl?: string;
  webdavVendor?: string;
  webdavUser?: string;
  hasWebdavPassword?: boolean;
}

interface DataBackupJob {
  id: string;
  name: string;
  kind: 'restic' | 'rclone';
  enabled: boolean;
  sourcePaths: string[];
  target: string;
  targetConfig?: BackupTargetConfigView;
  schedule: string;
  nextRunAt?: string;
  excludes: string[];
  hasPassword: boolean;
  resticKeepDaily: number;
  resticKeepWeekly: number;
  resticKeepMonthly: number;
  rcloneMode: 'copy' | 'sync';
  hasRcloneConfig: boolean;
  weeklyVerify: boolean;
  notifyOnSuccess: boolean;
  notifyOnFailure: boolean;
  running: boolean;
  lastRunAt?: string;
  lastSuccessAt?: string;
  overdue?: boolean;
  verifiedAt?: string;
  verifyFailed?: boolean;
  verifyReport?: string;
  lastStatus?: string;
  lastSummary?: string;
  lastError?: string;
  credentialError?: string;
  lastDurationMs?: number;
}

interface DataBackupRunRecord {
  id: string;
  jobId: string;
  jobName: string;
  kind: string;
  trigger: string;
  dryRun?: boolean;
  startedAt: string;
  finishedAt: string;
  durationMs: number;
  status: string;
  summary?: string;
  error?: string;
  output?: string;
  target?: string;
}

interface ResticSnapshot {
  id: string;
  short_id: string;
  time: string;
  hostname: string;
  paths: string[];
  tags?: string[];
}

interface ExternalVolume {
  id: string;
  disk: string;
  model: string;
  label: string;
  mountPoint: string;
  name: string;
  external: boolean;
  mounted: boolean;
  writable: boolean;
  readOnly: boolean;
}

interface JobFormState {
  id?: string;
  name: string;
  kind: 'restic' | 'rclone';
  enabled: boolean;
  sourcePathsText: string;
  target: string;
  targetType: BackupTargetType;
  s3Provider: string;
  s3Endpoint: string;
  s3Region: string;
  s3Bucket: string;
  s3Prefix: string;
  s3AccessKey: string;
  s3SecretKey: string;
  hasS3SecretKey: boolean;
  sftpHost: string;
  sftpPort: number;
  sftpUser: string;
  sftpPath: string;
  sftpKeyPath: string;
  sftpPassword: string;
  hasSftpPassword: boolean;
  restUrl: string;
  restUsername: string;
  restPassword: string;
  hasRestPassword: boolean;
  rcloneRemote: string;
  rclonePath: string;
  rcloneBackend: RcloneBackendType;
  webdavUrl: string;
  webdavVendor: string;
  webdavUser: string;
  webdavPassword: string;
  hasWebdavPassword: boolean;
  clearTargetSecret: boolean;
  schedule: string;
  excludesText: string;
  resticPassword: string;
  hasPassword: boolean;
  resticKeepDaily: number;
  resticKeepWeekly: number;
  resticKeepMonthly: number;
  rcloneMode: 'copy' | 'sync';
  rcloneConfig: string;
  hasRcloneConfig: boolean;
  clearRcloneConfig: boolean;
  weeklyVerify: boolean;
  notifyOnSuccess: boolean;
  notifyOnFailure: boolean;
}

const EMPTY_JOB_FORM: JobFormState = {
  name: '',
  kind: 'restic',
  enabled: true,
  sourcePathsText: '/srv/storage',
  target: '',
  targetType: 'local',
  s3Provider: 'Other',
  s3Endpoint: '',
  s3Region: '',
  s3Bucket: '',
  s3Prefix: '',
  s3AccessKey: '',
  s3SecretKey: '',
  hasS3SecretKey: false,
  sftpHost: '',
  sftpPort: 22,
  sftpUser: '',
  sftpPath: '/srv/backup/restic',
  sftpKeyPath: '',
  sftpPassword: '',
  hasSftpPassword: false,
  restUrl: '',
  restUsername: '',
  restPassword: '',
  hasRestPassword: false,
  rcloneRemote: 'cloud',
  rclonePath: 'nas-backup',
  rcloneBackend: 's3',
  webdavUrl: '',
  webdavVendor: 'other',
  webdavUser: '',
  webdavPassword: '',
  hasWebdavPassword: false,
  clearTargetSecret: false,
  schedule: '0 3 * * *',
  excludesText: '.DS_Store\n@eaDir\n*.tmp',
  resticPassword: '',
  hasPassword: false,
  resticKeepDaily: 7,
  resticKeepWeekly: 4,
  resticKeepMonthly: 6,
  rcloneMode: 'copy',
  rcloneConfig: '',
  hasRcloneConfig: false,
  clearRcloneConfig: false,
  weeklyVerify: false,
  notifyOnSuccess: false,
  notifyOnFailure: true,
};

function inferTargetType(kind: 'restic' | 'rclone', target: string): BackupTargetType {
  const t = target.trim();
  if (t.startsWith('s3:')) return 's3';
  if (t.startsWith('sftp:') || t.startsWith('sftp://')) return 'sftp';
  if (t.startsWith('rest:')) return 'rest';
  if (t.startsWith('rclone:')) return 'rclone';
  if (kind === 'rclone' && !t.startsWith('/')) return 'rclone';
  return 'local';
}

function previewTargetURL(f: JobFormState): string {
  if (f.targetType === 'local') return f.target.trim();
  if (f.targetType === 's3') {
    const bucket = f.s3Bucket.trim() || '<bucket>';
    const prefix = f.s3Prefix.trim().replace(/^\/+|\/+$/g, '');
    const suffix = prefix ? `${bucket}/${prefix}` : bucket;
    if (f.kind === 'rclone') return `hd_s3:${suffix}`;
    const rawEp = f.s3Endpoint.trim() || 's3.amazonaws.com';
    const ep = rawEp.includes('://') ? rawEp : `https://${rawEp}`;
    return `s3:${ep.replace(/\/+$/, '')}/${suffix}`;
  }
  if (f.targetType === 'sftp') {
    const user = f.sftpUser.trim() || '<user>';
    const host = f.sftpHost.trim() || '<host>';
    const port = f.sftpPort || 22;
    const p = f.sftpPath.trim() || '/backup';
    if (f.kind === 'rclone') return `hd_sftp:${p.replace(/^\/+/, '')}`;
    return `sftp://${user}@${host}:${port}${p.startsWith('/') ? '/' + p : '/' + p}`;
  }
  if (f.targetType === 'rest') {
    const u = (f.restUrl.trim() || 'https://<host>:8000').replace(/\/+$/, '');
    return `rest:${u}/`;
  }
  const remote = f.rcloneRemote.trim() || 'cloud';
  let rp = f.rclonePath.trim().replace(/^\/+/, '');
  if (f.rcloneBackend === 's3') {
    const b = f.s3Bucket.trim() || '<bucket>';
    const px = f.s3Prefix.trim().replace(/^\/+|\/+$/g, '');
    rp = px ? `${b}/${px}` : b;
  } else if (f.rcloneBackend === 'sftp') {
    rp = (f.sftpPath.trim() || 'backup').replace(/^\/+/, '');
  }
  const ref = `${remote}:${rp || '<path>'}`;
  return f.kind === 'restic' ? `rclone:${ref}` : ref;
}

function buildTargetPayload(f: JobFormState) {
  if (f.targetType === 'local') {
    return { type: 'local' as const };
  }
  if (f.targetType === 's3') {
    return {
      type: 's3' as const,
      s3Provider: f.s3Provider,
      s3Endpoint: f.s3Endpoint.trim(),
      s3Region: f.s3Region.trim(),
      s3Bucket: f.s3Bucket.trim(),
      s3Prefix: f.s3Prefix.trim(),
      s3AccessKey: f.s3AccessKey.trim(),
      ...(f.s3SecretKey ? { s3SecretKey: f.s3SecretKey } : {}),
    };
  }
  if (f.targetType === 'sftp') {
    return {
      type: 'sftp' as const,
      sftpHost: f.sftpHost.trim(),
      sftpPort: Number(f.sftpPort) || 22,
      sftpUser: f.sftpUser.trim(),
      sftpPath: f.sftpPath.trim(),
      sftpKeyPath: f.sftpKeyPath.trim(),
      ...(f.sftpPassword ? { sftpPassword: f.sftpPassword } : {}),
    };
  }
  if (f.targetType === 'rest') {
    return {
      type: 'rest' as const,
      restUrl: f.restUrl.trim(),
      restUsername: f.restUsername.trim(),
      ...(f.restPassword ? { restPassword: f.restPassword } : {}),
    };
  }
  return {
    type: 'rclone' as const,
    rcloneRemote: f.rcloneRemote.trim() || 'cloud',
    rclonePath: f.rclonePath.trim(),
    rcloneBackend: f.rcloneBackend,
    ...(f.rcloneBackend === 's3'
      ? {
          s3Provider: f.s3Provider,
          s3Endpoint: f.s3Endpoint.trim(),
          s3Region: f.s3Region.trim(),
          s3Bucket: f.s3Bucket.trim(),
          s3Prefix: f.s3Prefix.trim(),
          s3AccessKey: f.s3AccessKey.trim(),
          ...(f.s3SecretKey ? { s3SecretKey: f.s3SecretKey } : {}),
        }
      : {}),
    ...(f.rcloneBackend === 'sftp'
      ? {
          sftpHost: f.sftpHost.trim(),
          sftpPort: Number(f.sftpPort) || 22,
          sftpUser: f.sftpUser.trim(),
          sftpPath: f.sftpPath.trim(),
          sftpKeyPath: f.sftpKeyPath.trim(),
          ...(f.sftpPassword ? { sftpPassword: f.sftpPassword } : {}),
        }
      : {}),
    ...(f.rcloneBackend === 'webdav'
      ? {
          webdavUrl: f.webdavUrl.trim(),
          webdavVendor: f.webdavVendor,
          webdavUser: f.webdavUser.trim(),
          ...(f.webdavPassword ? { webdavPassword: f.webdavPassword } : {}),
        }
      : {}),
  };
}

function splitList(text: string, allowComma = false): string[] {
  return text
    .split(allowComma ? /[\r\n,，]+/ : /\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean);
}

type BackupTab = 'jobs' | 'usb' | 'history';

export function DataBackupPanel({
  onToast,
  layout = 'panel',
}: {
  onToast: (msg: string) => void;
  layout?: 'panel' | 'window';
}) {
  const visible = useWindowVisible();
  const [tab, setTab] = useState<BackupTab>('jobs');
  const [status, setStatus] = useState<DataBackupStatus | null>(null);
  const [jobs, setJobs] = useState<DataBackupJob[]>([]);
  const [history, setHistory] = useState<DataBackupRunRecord[]>([]);
  const [usbVolumes, setUsbVolumes] = useState<ExternalVolume[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [runningIds, setRunningIds] = useState<Record<string, boolean>>({});
  const [unlockingId, setUnlockingId] = useState<string | null>(null);

  // USB one-click backup state
  const [usbMount, setUsbMount] = useState('');
  const [usbSources, setUsbSources] = useState('/srv/storage');
  const [usbSubDir, setUsbSubDir] = useState('harbordesk-usb-backup');
  const [usbEngine, setUsbEngine] = useState<'rclone' | 'restic'>('rclone');
  const [usbPassword, setUsbPassword] = useState('');
  const [usbBusy, setUsbBusy] = useState(false);

  // Job editor modal
  const [jobModal, setJobModal] = useState<JobFormState | null>(null);
  const [jobModalError, setJobModalError] = useState('');
  const [savingJob, setSavingJob] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<DataBackupJob | null>(null);

  // Snapshots / restore modal
  const [snapJob, setSnapJob] = useState<DataBackupJob | null>(null);
  const [snapshots, setSnapshots] = useState<ResticSnapshot[]>([]);
  const [snapsLoading, setSnapsLoading] = useState(false);
  const [snapsError, setSnapsError] = useState('');
  const [restoreSnapId, setRestoreSnapId] = useState('');
  const [restoreDir, setRestoreDir] = useState('/srv/storage/Restored');
  const [restoreError, setRestoreError] = useState('');
  const [restoring, setRestoring] = useState(false);

  const abortRef = useRef<AbortController | null>(null);
  const optimisticJobsRef = useRef<
    Map<string, { prevLastRunAt?: string; sawRunning: boolean; startedAt: number }>
  >(new Map());
  const snapReqSeq = useRef(0);
  const [checkingId, setCheckingId] = useState<string | null>(null);
  const [snapFiles, setSnapFiles] = useState<Array<{ name: string; type: string; path: string; size?: number }>>([]);
  const [snapFilesLoading, setSnapFilesLoading] = useState(false);
  const [snapFilesError, setSnapFilesError] = useState('');

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  const loadAll = useCallback(async (opts?: { silent?: boolean }) => {
    abortRef.current?.abort();
    const ac = new AbortController();
    abortRef.current = ac;
    if (!opts?.silent) setLoading(true);
    try {
      const [stRes, jobsRes, histRes, mediaRes] = await Promise.allSettled([
        request<DataBackupStatus>('/api/harbordesk/data-backups/status', { signal: ac.signal }),
        request<{ items: DataBackupJob[] }>('/api/harbordesk/data-backups/jobs', { signal: ac.signal }),
        request<{ items: DataBackupRunRecord[] }>('/api/harbordesk/data-backups/history', { signal: ac.signal }),
        request<ExternalVolume[]>('/api/host/disks/media', { signal: ac.signal }),
      ]);
      if (ac.signal.aborted) return;
      const errs: string[] = [];
      const serverRunningIds = new Set<string>(
        stRes.status === 'fulfilled' && Array.isArray(stRes.value?.runningJobIds)
          ? stRes.value.runningJobIds
          : [],
      );
      if (stRes.status === 'fulfilled' && stRes.value) setStatus(stRes.value);
      else if (stRes.status === 'rejected') errs.push((stRes.reason as Error)?.message || '状态读取失败');
      if (jobsRes.status === 'fulfilled') {
        const list = Array.isArray(jobsRes.value?.items) ? jobsRes.value.items : [];
        setJobs(list);
        setRunningIds((prev) => {
          const next = { ...prev };
          let changed = false;
          const byId = new Map(list.map((j) => [j.id, j]));
          for (const [id, entry] of Array.from(optimisticJobsRef.current.entries())) {
            const j = byId.get(id);
            const serverRunning = Boolean(j?.running) || serverRunningIds.has(id);
            if (serverRunning) {
              entry.sawRunning = true;
            } else if (
              !j ||
              entry.sawRunning ||
              j.lastRunAt !== entry.prevLastRunAt ||
              Date.now() - entry.startedAt > 15000
            ) {
              optimisticJobsRef.current.delete(id);
              if (next[id]) {
                delete next[id];
                changed = true;
              }
            }
          }
          for (const id of Object.keys(next)) {
            if (!optimisticJobsRef.current.has(id) && !serverRunningIds.has(id) && !byId.get(id)?.running) {
              delete next[id];
              changed = true;
            }
          }
          return changed ? next : prev;
        });
      } else if (jobsRes.status === 'rejected') {
        errs.push((jobsRes.reason as Error)?.message || '任务读取失败');
      }
      if (histRes.status === 'fulfilled') {
        setHistory(Array.isArray(histRes.value?.items) ? histRes.value.items : []);
      } else if (histRes.status === 'rejected') {
        errs.push((histRes.reason as Error)?.message || '历史读取失败');
      }
      if (mediaRes.status === 'fulfilled' && Array.isArray(mediaRes.value)) {
        const mountedUSB = mediaRes.value.filter(
          (v) => v.external && v.mounted && !v.readOnly,
        );
        setUsbVolumes(mountedUSB);
        setUsbMount((cur) => {
          if (cur && mountedUSB.some((v) => v.mountPoint === cur)) return cur;
          return mountedUSB[0]?.mountPoint ?? '';
        });
      }
      setError(errs.join('；'));
    } catch (e) {
      if (!ac.signal.aborted && (e as Error)?.name !== 'AbortError') {
        setError((e as Error).message);
      }
    } finally {
      if (!ac.signal.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAll();
    const onMediaRefresh = () => {
      if (visible) void loadAll({ silent: true });
    };
    const onTasksChanged = () => {
      if (visible) void loadAll({ silent: true });
    };
    window.addEventListener('harbordesk:media-refresh', onMediaRefresh);
    window.addEventListener('harbordesk:snapshot-refresh', onTasksChanged);
    return () => {
      window.removeEventListener('harbordesk:media-refresh', onMediaRefresh);
      window.removeEventListener('harbordesk:snapshot-refresh', onTasksChanged);
    };
  }, [loadAll, visible]);

  const anyRunning =
    (status?.runningJobIds?.length ?? 0) > 0 ||
    jobs.some((j) => j.running) ||
    Object.values(runningIds).some(Boolean);

  useEffect(() => {
    if (!visible || !anyRunning) return;
    const timer = window.setInterval(() => {
      if (!document.hidden) void loadAll({ silent: true });
    }, 3000);
    return () => window.clearInterval(timer);
  }, [visible, anyRunning, loadAll]);

  function openCreateModal(kind: 'restic' | 'rclone' = 'restic') {
    setJobModalError('');
    setJobModal({
      ...EMPTY_JOB_FORM,
      kind,
      targetType: kind === 'restic' ? 'local' : 's3',
      target: kind === 'restic' ? '/mnt/backup/restic-repo' : '',
    });
  }

  function openEditModal(job: DataBackupJob) {
    setJobModalError('');
    const tc = job.targetConfig;
    const inferred = tc?.type ?? inferTargetType(job.kind, job.target);
    const hasLegacyCustomRclone = !tc && job.hasRcloneConfig;
    setJobModal({
      ...EMPTY_JOB_FORM,
      id: job.id,
      name: job.name,
      kind: job.kind,
      enabled: job.enabled,
      sourcePathsText: job.sourcePaths.join('\n'),
      target: job.target,
      targetType: inferred,
      s3Provider: tc?.s3Provider || 'Other',
      s3Endpoint: tc?.s3Endpoint || '',
      s3Region: tc?.s3Region || '',
      s3Bucket: tc?.s3Bucket || '',
      s3Prefix: tc?.s3Prefix || '',
      s3AccessKey: tc?.s3AccessKey || '',
      hasS3SecretKey: Boolean(tc?.hasS3SecretKey),
      sftpHost: tc?.sftpHost || '',
      sftpPort: tc?.sftpPort || 22,
      sftpUser: tc?.sftpUser || '',
      sftpPath: tc?.sftpPath || '/srv/backup/restic',
      sftpKeyPath: tc?.sftpKeyPath || '',
      hasSftpPassword: Boolean(tc?.hasSftpPassword),
      restUrl: tc?.restUrl || '',
      restUsername: tc?.restUsername || '',
      hasRestPassword: Boolean(tc?.hasRestPassword),
      rcloneRemote: tc?.rcloneRemote || 'cloud',
      rclonePath: tc?.rclonePath || 'nas-backup',
      rcloneBackend: tc?.rcloneBackend || (hasLegacyCustomRclone ? 'custom' : 's3'),
      webdavUrl: tc?.webdavUrl || '',
      webdavVendor: tc?.webdavVendor || 'other',
      webdavUser: tc?.webdavUser || '',
      hasWebdavPassword: Boolean(tc?.hasWebdavPassword),
      schedule: job.schedule || 'off',
      excludesText: (job.excludes ?? []).join('\n'),
      resticPassword: '',
      hasPassword: job.hasPassword,
      resticKeepDaily: job.resticKeepDaily || 0,
      resticKeepWeekly: job.resticKeepWeekly || 0,
      resticKeepMonthly: job.resticKeepMonthly || 0,
      rcloneMode: job.rcloneMode || 'copy',
      rcloneConfig: '',
      hasRcloneConfig: job.hasRcloneConfig,
      clearRcloneConfig: false,
      weeklyVerify: !!job.weeklyVerify,
      notifyOnSuccess: job.notifyOnSuccess,
      notifyOnFailure: job.notifyOnFailure,
    });
  }

  async function saveJob() {
    if (!jobModal || savingJob) return;
    const trimmedName = jobModal.name.trim();
    const sources = splitList(jobModal.sourcePathsText);
    const trimmedTarget =
      jobModal.targetType === 'local' ? jobModal.target.trim() : previewTargetURL(jobModal);
    if (!trimmedName || sources.length === 0 || (jobModal.targetType === 'local' && !trimmedTarget)) {
      setJobModalError('请填写任务名称、源目录和目标位置');
      onToast('请填写任务名称、源目录和目标位置');
      return;
    }
    setJobModalError('');
    setSavingJob(true);
    try {
      const payload = {
        name: trimmedName,
        kind: jobModal.kind,
        enabled: jobModal.enabled,
        sourcePaths: sources,
        target: trimmedTarget,
        targetConfig: buildTargetPayload(jobModal),
        ...(jobModal.clearTargetSecret ? { clearTargetSecret: true } : {}),
        schedule: jobModal.schedule,
        excludes: splitList(jobModal.excludesText),
        ...(jobModal.kind === 'restic' && jobModal.resticPassword
          ? { resticPassword: jobModal.resticPassword }
          : {}),
        resticKeepDaily: Number(jobModal.resticKeepDaily) || 0,
        resticKeepWeekly: Number(jobModal.resticKeepWeekly) || 0,
        resticKeepMonthly: Number(jobModal.resticKeepMonthly) || 0,
        rcloneMode: jobModal.rcloneMode,
        ...(jobModal.clearRcloneConfig
          ? { clearRcloneConfig: true }
          : jobModal.rcloneConfig.trim()
            ? { rcloneConfig: jobModal.rcloneConfig }
            : {}),
        weeklyVerify: jobModal.weeklyVerify,
        notifyOnSuccess: jobModal.notifyOnSuccess,
        notifyOnFailure: jobModal.notifyOnFailure,
      };
      if (jobModal.id) {
        await request(`/api/harbordesk/data-backups/jobs/${encodeURIComponent(jobModal.id)}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        });
        onToast(`已更新备份任务「${payload.name}」`);
      } else {
        await request('/api/harbordesk/data-backups/jobs', {
          method: 'POST',
          body: JSON.stringify(payload),
        });
        onToast(`已创建备份任务「${payload.name}」`);
      }
      setJobModal(null);
      await loadAll();
    } catch (e) {
      const msg = `保存任务失败：${(e as Error).message}`;
      setJobModalError(msg);
      onToast(msg);
    } finally {
      setSavingJob(false);
    }
  }

  async function runJobNow(job: DataBackupJob, dryRun = false) {
    if (runningIds[job.id] || job.running) return;
    optimisticJobsRef.current.set(job.id, {
      prevLastRunAt: job.lastRunAt,
      sawRunning: false,
      startedAt: Date.now(),
    });
    setRunningIds((prev) => ({ ...prev, [job.id]: true }));
    try {
      const res = await request<{ task?: { id: string }; summary?: string }>(
        `/api/harbordesk/data-backups/jobs/${encodeURIComponent(job.id)}/run?async=1`,
        { method: 'POST', body: JSON.stringify({ dryRun }) },
      );
      if (res.task) {
        window.dispatchEvent(new CustomEvent('harbordesk:task', { detail: res.task }));
        onToast(`已提交任务「${job.name}${dryRun ? '（演练）' : ''}」，可在操作中心查看进度`);
      } else {
        onToast(res.summary || `${job.name} 执行完成`);
        optimisticJobsRef.current.delete(job.id);
        setRunningIds((prev) => {
          const next = { ...prev };
          delete next[job.id];
          return next;
        });
      }
      await loadAll();
    } catch (e) {
      onToast(`执行失败：${(e as Error).message}`);
      optimisticJobsRef.current.delete(job.id);
      setRunningIds((prev) => {
        const next = { ...prev };
        delete next[job.id];
        return next;
      });
      await loadAll();
    }
  }

  async function checkJobRepo(job: DataBackupJob, sample = false) {
    if (checkingId) return;
    setCheckingId(job.id);
    try {
      const qs = sample ? '?sample=1&async=1' : '?async=1';
      const res = await request<{ ok?: boolean; output?: string; task?: { id: string } }>(
        `/api/harbordesk/data-backups/jobs/${encodeURIComponent(job.id)}/check${qs}`,
        { method: 'POST', body: '{}' },
      );
      if (res.task) {
        window.dispatchEvent(new CustomEvent('harbordesk:task', { detail: res.task }));
        onToast(`已提交${sample ? '抽样恢复验证' : '仓库完整性校验'}任务：${job.name}`);
      } else {
        onToast(sample ? res.output || '验证完成' : res.output?.trim() ? `校验通过：${job.name}` : `已完成仓库完整性校验：${job.name}`);
      }
    } catch (e) {
      onToast(`仓库校验失败：${(e as Error).message}`);
    } finally {
      setCheckingId(null);
      void loadAll({ silent: true });
    }
  }

  async function loadSnapshotFiles(job: DataBackupJob, snapId: string) {
    if (!snapId) return;
    const seq = ++snapReqSeq.current;
    setSnapFilesLoading(true);
    setSnapFilesError('');
    setSnapFiles([]);
    try {
      const res = await request<{ items: Array<{ name: string; type: string; path: string; size?: number }> }>(
        `/api/harbordesk/data-backups/jobs/${encodeURIComponent(job.id)}/snapshot-files?snapshotId=${encodeURIComponent(snapId)}`,
      );
      if (snapReqSeq.current === seq) {
        setSnapFiles(Array.isArray(res?.items) ? res.items : []);
      }
    } catch (e) {
      if (snapReqSeq.current === seq) {
        setSnapFilesError((e as Error).message);
      }
    } finally {
      if (snapReqSeq.current === seq) setSnapFilesLoading(false);
    }
  }

  async function unlockJob(job: DataBackupJob) {
    if (unlockingId) return;
    setUnlockingId(job.id);
    try {
      await request(`/api/harbordesk/data-backups/jobs/${encodeURIComponent(job.id)}/unlock`, {
        method: 'POST',
        body: '{}',
      });
      onToast(`已解除 Restic 仓库锁：${job.name}`);
      await loadAll();
    } catch (e) {
      onToast(`解锁失败：${(e as Error).message}`);
    } finally {
      setUnlockingId(null);
    }
  }

  async function openSnapshots(job: DataBackupJob) {
    const seq = ++snapReqSeq.current;
    setSnapJob(job);
    setSnapshots([]);
    setSnapFiles([]);
    setSnapFilesError('');
    setSnapsError('');
    setRestoreError('');
    setRestoreSnapId('');
    setSnapsLoading(true);
    try {
      const res = await request<{ items: ResticSnapshot[] }>(
        `/api/harbordesk/data-backups/jobs/${encodeURIComponent(job.id)}/snapshots`,
      );
      if (snapReqSeq.current !== seq) return;
      const list = Array.isArray(res?.items) ? res.items : [];
      setSnapshots(list);
      if (list.length > 0) {
        setRestoreSnapId(list[list.length - 1].short_id || list[list.length - 1].id);
      }
    } catch (e) {
      if (snapReqSeq.current !== seq) return;
      setSnapsError((e as Error).message);
    } finally {
      if (snapReqSeq.current === seq) setSnapsLoading(false);
    }
  }

  async function runRestore() {
    if (!snapJob || !restoreSnapId || !restoreDir.trim() || restoring) return;
    if (!window.confirm(`确认将快照 ${restoreSnapId} 恢复至 ${restoreDir.trim()}？若目标目录已有同名文件将被覆盖。`)) {
      return;
    }
    setRestoreError('');
    setRestoring(true);
    try {
      const res = await request<{ task?: { id: string } }>(
        `/api/harbordesk/data-backups/jobs/${encodeURIComponent(snapJob.id)}/restore?async=1`,
        {
          method: 'POST',
          body: JSON.stringify({
            snapshotId: restoreSnapId,
            targetDir: restoreDir.trim(),
          }),
        },
      );
      if (res.task) {
        window.dispatchEvent(new CustomEvent('harbordesk:task', { detail: res.task }));
        onToast(`已提交快照 ${restoreSnapId} 恢复任务至 ${restoreDir.trim()}，可在操作中心查看进度`);
      } else {
        onToast(`已将快照 ${restoreSnapId} 恢复至 ${restoreDir.trim()}`);
      }
      setSnapJob(null);
      await loadAll();
    } catch (e) {
      const msg = `快照恢复失败：${(e as Error).message}`;
      setRestoreError(msg);
      onToast(msg);
    } finally {
      setRestoring(false);
    }
  }

  async function handleUsbBackup(dryRun = false) {
    if (!usbMount || usbBusy) return;
    const sources = splitList(usbSources, true);
    if (sources.length === 0) {
      onToast('请填写至少一个要备份的源目录');
      return;
    }
    if (usbEngine === 'restic' && !usbPassword.trim()) {
      onToast('使用 Restic 加密备份到 USB 时请填写仓库密码');
      return;
    }
    setUsbBusy(true);
    try {
      const res = await request<{ task?: { id: string }; summary?: string }>(
        '/api/harbordesk/data-backups/usb-backup?async=1',
        {
          method: 'POST',
          body: JSON.stringify({
            targetMount: usbMount,
            subDir: usbSubDir.trim() || 'harbordesk-usb-backup',
            sourcePaths: sources,
            engine: usbEngine,
            resticPassword: usbEngine === 'restic' ? usbPassword : '',
            dryRun,
          }),
        },
      );
      if (res.task) {
        window.dispatchEvent(new CustomEvent('harbordesk:task', { detail: res.task }));
        onToast(`已提交 USB 一键备份${dryRun ? '演练' : ''}任务，完成后自动落盘（sync）`);
      } else {
        onToast(
          dryRun
            ? res.summary || 'USB 备份演练完成'
            : `${res.summary || 'USB 一键备份完成'}（缓存已落盘，可安全弹出外接盘）`,
        );
      }
      if (usbEngine === 'restic') {
        setUsbPassword('');
      }
      await loadAll();
    } catch (e) {
      onToast(`USB 备份失败：${(e as Error).message}`);
      await loadAll();
    } finally {
      setUsbBusy(false);
    }
  }

  const backups = history.filter(
    (rec) => !rec.dryRun && ['rclone', 'restic', 'usb'].includes(rec.kind) && rec.status !== 'canceled',
  );
  const successes = backups.filter((rec) => rec.status === 'ok').length;
  const overdueCount = jobs.filter((j) => j.overdue).length;
  const isWindow = layout === 'window';
  const showJobs = !isWindow || tab === 'jobs';
  const showUsb = !isWindow || tab === 'usb';
  const showHistory = !isWindow || tab === 'history';

  const windowTitle: Record<BackupTab, string> = {
    jobs: '用户数据备份',
    usb: 'USB 一键备份',
    history: '备份与验证记录',
  };

  const mainContent = (
    <div className="space-y-4 text-xs">
      {error && (
        <div role="alert" className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-3 text-[var(--danger)]">
          加载备份任务失败：{error}
        </div>
      )}

      {/* User Data Backup Overview & Jobs */}
      {showJobs && (
        isWindow ? (
          <div className="space-y-3">
            {jobs.length === 0 ? (
              <div className="hd-card rounded-[14px] p-8 text-center space-y-3">
                <div className="mx-auto w-11 h-11 rounded-2xl bg-[var(--accent-soft)] text-[var(--accent)] flex items-center justify-center">
                  <Archive className="w-5 h-5" />
                </div>
                <div className="space-y-1">
                  <h2 className="text-sm font-semibold">尚未配置数据备份任务</h2>
                  <p className="text-xs text-[var(--fg-3)] max-w-md mx-auto">
                    支持 Restic 加密版本快照与 Rclone 云端/本地同步，定期守护 <span className="font-mono">/srv/storage</span> 核心数据。
                  </p>
                </div>
                <div>
                  <button
                    type="button"
                    onClick={() => openCreateModal('restic')}
                    className="h-8 px-4 rounded-lg bg-[var(--accent)] text-white text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer"
                  >
                    <Plus className="w-3.5 h-3.5" />
                    新建备份任务
                  </button>
                </div>
              </div>
            ) : (
              jobs.map((job) => {
                const isBusy = job.running || Boolean(runningIds[job.id]);
                return (
                  <article key={job.id} className="hd-card rounded-[14px] p-4 space-y-3">
                    <div className="flex items-start justify-between gap-3 flex-wrap">
                      <div className="flex items-center gap-2 flex-wrap">
                        {job.kind === 'restic' ? (
                          <Archive className="w-4 h-4 text-[var(--accent)] shrink-0" />
                        ) : (
                          <Cloud className="w-4 h-4 text-[var(--accent)] shrink-0" />
                        )}
                        <h2 className="text-sm font-semibold m-0">{job.name}</h2>
                        <span className="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--accent-soft)] text-[var(--accent)]">
                          {job.kind === 'restic' ? 'Restic 加密快照' : `Rclone ${job.rcloneMode || 'copy'}`}
                        </span>
                        {!job.enabled && (
                          <span className="px-2 py-0.5 rounded-full text-[11px] bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]">
                            已停用
                          </span>
                        )}
                        {job.overdue && (
                          <span className="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--danger-soft)] text-[var(--danger)]">
                            备份超期
                          </span>
                        )}
                        {job.lastStatus === 'ok' && (
                          <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--success-soft)] text-[var(--success)]">
                            <CheckCircle2 className="w-3 h-3" /> 成功
                          </span>
                        )}
                        {job.lastStatus === 'error' && (
                          <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--danger-soft)] text-[var(--danger)]">
                            <AlertTriangle className="w-3 h-3" /> 失败
                          </span>
                        )}
                        {job.credentialError && (
                          <button
                            type="button"
                            onClick={() => openEditModal(job)}
                            className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-[var(--danger-soft)] text-[var(--danger)] cursor-pointer hover:underline"
                            title={job.credentialError}
                          >
                            <AlertTriangle className="w-3 h-3" /> 凭据需重新填写
                          </button>
                        )}
                        {job.lastStatus === 'canceled' && (
                          <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
                            已取消
                          </span>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                        <button
                          type="button"
                          disabled={isBusy}
                          onClick={() => void runJobNow(job, false)}
                          className="h-7 px-3 rounded-lg bg-[var(--accent)] text-white text-xs font-semibold inline-flex items-center gap-1.5 disabled:opacity-45 cursor-pointer"
                        >
                          <Play className="w-3 h-3" /> {isBusy ? '执行中…' : '立即备份'}
                        </button>
                        <button
                          type="button"
                          disabled={isBusy}
                          onClick={() => void runJobNow(job, true)}
                          className="h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium hover:bg-[var(--hover)] disabled:opacity-45 cursor-pointer"
                        >
                          演练
                        </button>
                        {job.kind === 'restic' && (
                          <>
                            <button
                              type="button"
                              disabled={isBusy}
                              onClick={() => void openSnapshots(job)}
                              className="h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium inline-flex items-center gap-1 hover:bg-[var(--hover)] disabled:opacity-45 cursor-pointer"
                            >
                              <RotateCcw className="w-3 h-3" /> 快照与恢复
                            </button>
                            <button
                              type="button"
                              disabled={isBusy || !!checkingId}
                              onClick={() => void checkJobRepo(job, true)}
                              title="抽检仓库并在临时目录恢复一个不超过 32 MiB 的文件，验证后清理"
                              className="h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium hover:bg-[var(--hover)] disabled:opacity-45 cursor-pointer"
                            >
                              抽样恢复
                            </button>
                            <button
                              type="button"
                              disabled={isBusy || !!checkingId}
                              title="执行 restic check --read-data-subset=5% 完整性校验"
                              onClick={() => void checkJobRepo(job)}
                              className="h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium hover:bg-[var(--hover)] disabled:opacity-45 cursor-pointer"
                            >
                              {checkingId === job.id ? '校验中…' : '校验'}
                            </button>
                            <button
                              type="button"
                              disabled={isBusy || unlockingId === job.id}
                              title="清理因异常中断遗留的 Restic 仓库锁"
                              onClick={() => void unlockJob(job)}
                              className="h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium inline-flex items-center gap-1 hover:bg-[var(--hover)] disabled:opacity-45 cursor-pointer"
                            >
                              <Unlock className="w-3 h-3" /> {unlockingId === job.id ? '解锁中…' : '解锁'}
                            </button>
                          </>
                        )}
                        <button
                          type="button"
                          disabled={isBusy}
                          aria-label={`编辑 ${job.name}`}
                          onClick={() => openEditModal(job)}
                          className="h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium inline-flex items-center gap-1 hover:bg-[var(--hover)] disabled:opacity-45 cursor-pointer"
                        >
                          <Pencil className="w-3 h-3" /> 编辑
                        </button>
                        <button
                          type="button"
                          disabled={isBusy}
                          aria-label={`删除 ${job.name}`}
                          onClick={() => setDeleteTarget(job)}
                          className="h-7 px-2 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:text-[var(--danger)] hover:border-[var(--danger)]/40 disabled:opacity-45 cursor-pointer"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>

                    <div className="grid grid-cols-1 md:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-2.5 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] px-3 py-2.5 text-xs">
                      <div className="min-w-0">
                        <div className="text-[10px] text-[var(--fg-3)]">源目录</div>
                        <div className="font-mono font-medium truncate mt-0.5" title={job.sourcePaths.join(', ')}>
                          {job.sourcePaths.join(', ')}
                        </div>
                      </div>
                      <span className="px-2 py-0.5 rounded-md text-[10px] font-semibold bg-[var(--accent-soft)] text-[var(--accent)] whitespace-nowrap">
                        {job.kind === 'restic' ? '加密快照 →' : `${job.rcloneMode === 'sync' ? '同步' : '备份'} →`}
                      </span>
                      <div className="min-w-0">
                        <div className="text-[10px] text-[var(--fg-3)]">目标仓库 / 目录</div>
                        <div className="font-mono font-medium truncate mt-0.5" title={job.target}>
                          {job.target}
                        </div>
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-[var(--fg-3)]">
                      <span className="inline-flex items-center gap-1">
                        <Clock className="w-3 h-3" />
                        计划：{job.schedule === 'off' ? '仅手动' : job.schedule}
                        {job.nextRunAt ? `（下次：${job.nextRunAt}）` : ''}
                      </span>
                      <span>上次成功：{job.lastSuccessAt ? formatTime(job.lastSuccessAt) : '暂无记录'}</span>
                      {job.verifiedAt && (
                        <span className={job.verifyFailed ? 'text-[var(--danger)]' : 'break-all'}>
                          验证于 {formatTime(job.verifiedAt)} · {job.verifyReport}
                        </span>
                      )}
                      {job.lastRunAt && (
                        <span>
                          最近尝试：{formatTime(job.lastRunAt)}（{formatDuration(job.lastDurationMs)}）
                        </span>
                      )}
                      {job.lastError && (
                        <span className="text-[var(--danger)] truncate max-w-[360px]" title={job.lastError}>
                          错误：{job.lastError}
                        </span>
                      )}
                    </div>
                  </article>
                );
              })
            )}
          </div>
        ) : (
      <section className="rounded-[14px] hd-card overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2.5 px-5 py-3.5 border-b border-[var(--border)]">
          <div className="flex flex-wrap items-center gap-2">
            <Archive className="w-4 h-4 text-[var(--accent)]" />
            <h2 className="text-sm font-semibold m-0">用户数据备份（Restic / Rclone）</h2>
            {status && (
              <>
                <span
                  className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10.5px] font-medium ${
                    status.resticReady
                      ? 'bg-[var(--success-soft)] text-[var(--success)]'
                      : 'bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]'
                  }`}
                  title={status.resticVersion || 'restic'}
                >
                  Restic {status.resticReady ? '已就绪' : '未安装'}
                </span>
                <span
                  className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10.5px] font-medium ${
                    status.rcloneReady
                      ? 'bg-[var(--success-soft)] text-[var(--success)]'
                      : 'bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]'
                  }`}
                  title={status.rcloneVersion || 'rclone'}
                >
                  Rclone {status.rcloneReady ? '已就绪' : '未安装'}
                </span>
              </>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={loading}
              onClick={() => void loadAll()}
              className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} /> 刷新
            </button>
            <button
              type="button"
              onClick={() => openCreateModal('restic')}
              className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold cursor-pointer transition-colors"
            >
              <Plus className="w-3.5 h-3.5" /> 新建备份任务
            </button>
          </div>
        </div>

        <div className="divide-y divide-[var(--border)]">
          {jobs.length === 0 ? (
            <div className="px-5 py-8 text-center text-[var(--fg-3)]">
              尚未配置数据备份任务。可新建 Restic 加密版本快照或 Rclone 云端同步任务，保护 <span className="font-mono-num">/srv/storage</span> 数据。
            </div>
          ) : (
            jobs.map((job) => {
              const isBusy = job.running || Boolean(runningIds[job.id]);
              return (
                <div
                  key={job.id}
                  className="px-5 py-3.5 flex flex-wrap items-center justify-between gap-3 hover:bg-[var(--hover)]/35 transition-colors"
                >
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      {job.kind === 'restic' ? (
                        <Archive className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
                      ) : (
                        <Cloud className="w-3.5 h-3.5 text-[var(--accent)] shrink-0" />
                      )}
                      <span className="font-semibold text-[var(--fg)]">{job.name}</span>
                      <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]">
                        {job.kind === 'restic' ? 'Restic 加密快照' : `Rclone ${job.rcloneMode || 'copy'}`}
                      </span>
                      {!job.enabled && (
                        <span className="px-2 py-0.5 rounded-full text-[10.5px] bg-[var(--surface-2)] text-[var(--fg-3)]">
                          已停用
                        </span>
                      )}
                      {job.lastStatus === 'ok' && (
                        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10.5px] bg-[var(--success-soft)] text-[var(--success)]">
                          <CheckCircle2 className="w-3 h-3" /> 成功
                        </span>
                      )}
                      {job.lastStatus === 'error' && (
                        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10.5px] bg-[var(--danger-soft)] text-[var(--danger)]">
                          <AlertTriangle className="w-3 h-3" /> 失败
                        </span>
                      )}
                      {job.credentialError && (
                        <button
                          type="button"
                          onClick={() => openEditModal(job)}
                          className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10.5px] bg-[var(--danger-soft)] text-[var(--danger)] cursor-pointer hover:underline"
                          title={job.credentialError}
                        >
                          <AlertTriangle className="w-3 h-3" /> 凭据需重新填写
                        </button>
                      )}
                      {job.lastStatus === 'canceled' && (
                        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10.5px] bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
                          已取消
                        </span>
                      )}
                    </div>
                    <div className="text-[11px] text-[var(--fg-2)] font-mono-num truncate">
                      {job.sourcePaths.join(', ')} → {job.target}
                    </div>
                    <div className="flex flex-wrap items-center gap-3 text-[11px] text-[var(--fg-3)]">
                      <span className="inline-flex items-center gap-1">
                        <Clock className="w-3 h-3" />
                        计划：{job.schedule === 'off' ? '仅手动' : job.schedule}
                        {job.nextRunAt ? `（下次：${job.nextRunAt}）` : ''}
                      </span>
                      {job.overdue && <strong className="text-[var(--danger)]">备份超期</strong>}
                      <span>上次成功：{job.lastSuccessAt ? formatTime(job.lastSuccessAt) : '暂无记录'}</span>
                      {job.verifiedAt && <span className={job.verifyFailed ? 'text-[var(--danger)]' : 'break-all'}>验证于 {formatTime(job.verifiedAt)} · {job.verifyReport}</span>}
                      {job.lastRunAt && (
                        <span>
                          最近尝试：{formatTime(job.lastRunAt)}（{formatDuration(job.lastDurationMs)}）
                        </span>
                      )}
                      {job.lastError && (
                        <span className="text-[var(--danger)] truncate max-w-[320px]" title={job.lastError}>
                          错误：{job.lastError}
                        </span>
                      )}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                    <button
                      type="button"
                      disabled={isBusy}
                      onClick={() => void runJobNow(job, false)}
                      className={`inline-flex items-center gap-1 h-7 px-2.5 ${buttonClass}`}
                    >
                      <Play className="w-3 h-3" /> {isBusy ? '执行中…' : '立即备份'}
                    </button>
                    <button
                      type="button"
                      disabled={isBusy}
                      onClick={() => void runJobNow(job, true)}
                      className={`h-7 px-2.5 ${buttonClass}`}
                    >
                      演练
                    </button>
                    {job.kind === 'restic' && (
                      <>
                        <button
                          type="button"
                          disabled={isBusy}
                          onClick={() => void openSnapshots(job)}
                          className={`inline-flex items-center gap-1 h-7 px-2.5 ${buttonClass}`}
                        >
                          <RotateCcw className="w-3 h-3" /> 快照与恢复
                        </button>
                        <button
                          type="button"
                          disabled={isBusy || !!checkingId}
                          onClick={() => void checkJobRepo(job,true)}
                          title="抽检仓库并在临时目录恢复一个不超过 32 MiB 的文件，验证后清理"
                          className={`h-7 px-2.5 ${buttonClass}`}>抽样恢复</button>
                        <button type="button" disabled={isBusy || !!checkingId}
                          title="执行 restic check --read-data-subset=5% 完整性校验"
                          onClick={() => void checkJobRepo(job)}
                          className={`h-7 px-2.5 ${buttonClass}`}
                        >
                          {checkingId === job.id ? '校验中…' : '校验'}
                        </button>
                        <button
                          type="button"
                          disabled={isBusy || unlockingId === job.id}
                          title="清理因异常中断遗留的 Restic 仓库锁"
                          onClick={() => void unlockJob(job)}
                          className={`inline-flex items-center gap-1 h-7 px-2.5 ${buttonClass}`}
                        >
                          <Unlock className="w-3 h-3" /> {unlockingId === job.id ? '解锁中…' : '解锁'}
                        </button>
                      </>
                    )}
                    <button
                      type="button"
                      disabled={isBusy}
                      aria-label={`编辑 ${job.name}`}
                      onClick={() => openEditModal(job)}
                      className={`inline-flex items-center gap-1 h-7 px-2.5 ${buttonClass}`}
                    >
                      <Pencil className="w-3 h-3" /> 编辑
                    </button>
                    <button
                      type="button"
                      disabled={isBusy}
                      aria-label={`删除 ${job.name}`}
                      onClick={() => setDeleteTarget(job)}
                      className="inline-flex items-center gap-1 h-7 px-2.5 rounded-[10px] border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs font-medium cursor-pointer disabled:opacity-40"
                    >
                      <Trash2 className="w-3 h-3" />
                    </button>
                  </div>
                </div>
              );
            })
          )}
        </div>
      </section>
        )
      )}

      {/* USB One-Click Backup */}
      {showUsb && (
      <section className="rounded-[14px] hd-card p-5 space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Usb className="w-4 h-4 text-[var(--accent)]" />
            <h2 className="text-sm font-semibold m-0">USB 外接盘一键备份</h2>
          </div>
        </div>

        {usbVolumes.length === 0 ? (
          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/50 px-4 py-6 text-center text-[var(--fg-3)]">
            当前未检测到已挂载且可写的外接 USB 存储卷
          </div>
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-3 items-end">
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">目标 USB 挂载卷</span>
              <select
                aria-label="目标 USB 挂载卷"
                value={usbMount}
                onChange={(e) => setUsbMount(e.target.value)}
                className={`${fieldClass} h-9 font-mono-num`}
              >
                {usbVolumes.map((v) => (
                  <option key={v.mountPoint} value={v.mountPoint}>
                    {v.label || v.name || v.disk} ({v.mountPoint})
                  </option>
                ))}
              </select>
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">源目录（逗号或换行分隔）</span>
              <textarea
                rows={1}
                aria-label="USB 备份源目录"
                value={usbSources}
                onChange={(e) => setUsbSources(e.target.value)}
                placeholder="/srv/storage"
                className={`${fieldClass} h-9 py-1.5 font-mono-num resize-y`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">备份方式与子目录</span>
              <div className="flex gap-1.5">
                <select
                  aria-label="USB 备份引擎"
                  value={usbEngine}
                  onChange={(e) => setUsbEngine(e.target.value as 'rclone' | 'restic')}
                  className={`${fieldClass} h-9 w-28 shrink-0`}
                >
                  <option value="rclone">明文复制</option>
                  <option value="restic">Restic 加密</option>
                </select>
                <input
                  type="text"
                  aria-label="USB 备份子目录"
                  value={usbSubDir}
                  onChange={(e) => setUsbSubDir(e.target.value)}
                  placeholder="harbordesk-usb-backup"
                  className={`${fieldClass} h-9 font-mono-num min-w-0 flex-1`}
                />
              </div>
            </label>
            <div className="flex items-center gap-2">
              <button
                type="button"
                disabled={usbBusy || !usbMount}
                onClick={() => void handleUsbBackup(true)}
                className={`h-9 px-3 ${buttonClass}`}
              >
                演练
              </button>
              <button
                type="button"
                disabled={usbBusy || !usbMount}
                onClick={() => void handleUsbBackup(false)}
                className="inline-flex items-center gap-1.5 h-9 px-3.5 rounded-[10px] bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold cursor-pointer disabled:opacity-40 transition-colors"
              >
                <HardDriveDownload className="w-3.5 h-3.5" />
                {usbBusy ? '备份中…' : '一键备份'}
              </button>
            </div>
            {usbMount && <div className="col-span-full text-xs text-[var(--fg-2)] break-all space-y-1">
              {splitList(usbSources,true).map((src,i,all)=><div key={i}>{src} → {usbMount}/{usbSubDir.trim() || 'harbordesk-usb-backup'}{usbEngine==='rclone' && all.length>1 ? '/'+src.split('/').filter(Boolean).pop() : ''}</div>)}
            </div>}
            {usbEngine === 'restic' && (
              <label className="flex flex-col gap-1.5 md:col-span-2">
                <span className="font-medium text-[var(--fg-2)]">USB Restic 仓库密码</span>
                <input
                  type="password"
                  autoComplete="new-password"
                  value={usbPassword}
                  onChange={(e) => setUsbPassword(e.target.value)}
                  placeholder="设置或输入该 USB 仓库密码"
                  className={`${fieldClass} h-9 font-mono-num`}
                />
              </label>
            )}
          </div>
        )}
      </section>
      )}

      {/* Run History */}
      {showHistory && (history.length > 0 ? (
        <section className="rounded-[14px] hd-card overflow-hidden">
          <div className="px-5 py-3 border-b border-[var(--border)]">
            <h3 className="text-xs font-semibold text-[var(--fg-2)] m-0">最近备份与验证记录</h3>
            {backups.length > 0 && (
              <p className="mt-1 text-xs text-[var(--fg-3)]">
                最近 {backups.length} 次正式备份成功 {successes} 次（{Math.round(successes * 100 / backups.length)}%）
              </p>
            )}
          </div>
          <div className="overflow-x-auto">
            <table className="w-full text-xs border-collapse">
              <thead className="bg-[var(--surface-2)]/70 text-[var(--fg-3)]">
                <tr>
                  <th className="text-left px-4 py-2 font-medium">任务</th>
                  <th className="text-left px-3 py-2 font-medium">类型</th>
                  <th className="text-left px-3 py-2 font-medium">状态</th>
                  <th className="text-left px-3 py-2 font-medium">耗时</th>
                  <th className="text-left px-3 py-2 font-medium">完成时间</th>
                  <th className="text-left px-4 py-2 font-medium">结果摘要</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border)]">
                {history.slice(0, 15).map((rec) => (
                  <tr key={rec.id}>
                    <td className="px-4 py-2 font-medium whitespace-nowrap">
                      {rec.jobName}
                      {rec.dryRun ? '（演练）' : ''}
                    </td>
                    <td className="px-3 py-2 font-mono-num whitespace-nowrap text-[var(--fg-2)]">
                      {rec.kind === 'verify' ? (rec.trigger === 'sample' ? '恢复验证' : '仓库抽检') : rec.kind}
                    </td>
                    <td className="px-3 py-2 whitespace-nowrap">
                      <span
                        className={`px-2 py-0.5 rounded-full text-[10.5px] font-medium ${
                          rec.status === 'ok'
                            ? 'bg-[var(--success-soft)] text-[var(--success)]'
                            : rec.status === 'canceled'
                              ? 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]'
                              : 'bg-[var(--danger-soft)] text-[var(--danger)]'
                        }`}
                      >
                        {rec.status === 'ok' ? '成功' : rec.status === 'canceled' ? '已取消' : '失败'}
                      </span>
                    </td>
                    <td className="px-3 py-2 font-mono-num whitespace-nowrap text-[var(--fg-2)]">
                      {formatDuration(rec.durationMs)}
                    </td>
                    <td className="px-3 py-2 font-mono-num whitespace-nowrap text-[var(--fg-2)]">
                      {formatTime(rec.finishedAt)}
                    </td>
                    <td
                      className={`px-4 py-2 max-w-[300px] truncate ${
                        rec.error ? 'text-[var(--danger)]' : 'text-[var(--fg-2)]'
                      }`}
                      title={rec.error || rec.summary || rec.output || ''}
                    >
                      {rec.error || rec.summary || '—'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      ) : isWindow ? (
        <div className="hd-card rounded-[14px] py-10 text-center text-xs text-[var(--fg-3)]">
          暂无备份与验证记录
        </div>
      ) : null)}
    </div>
  );

  const modals = (
    <>
      {/* Create/Edit Job Modal */}
      {jobModal && (
        <Modal
          title={jobModal.id ? `编辑数据备份任务 · ${jobModal.name}` : '新建用户数据备份任务'}
          subtitle="支持 Restic 加密去重版本快照与 Rclone 云端/异地同步，凭据加密存储于本地数据库。"
          onClose={() => !savingJob && setJobModal(null)}
          footer={
            <>
              <button
                type="button"
                disabled={savingJob}
                onClick={() => setJobModal(null)}
                className={`h-8 ${buttonClass}`}
              >
                取消
              </button>
              <button
                type="button"
                disabled={savingJob}
                onClick={() => void saveJob()}
                className="h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer disabled:opacity-40"
              >
                {savingJob ? '保存中…' : '保存任务'}
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            {jobModalError && (
              <div role="alert" className="rounded-lg border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-3 py-2 text-[var(--danger)]">
                {jobModalError}
              </div>
            )}
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">任务名称</span>
                <input
                  value={jobModal.name}
                  onChange={(e) => {
                    const name = e.target.value;
                    setJobModal((prev) => (prev ? { ...prev, name } : prev));
                  }}
                  placeholder="例如 家庭照片与文档每日快照"
                  className={`${fieldClass} h-9`}
                />
              </label>
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">备份引擎</span>
                <select
                  value={jobModal.kind}
                  onChange={(e) => {
                    const nextKind = e.target.value as 'restic' | 'rclone';
                    setJobModal((prev) => {
                      if (!prev) return prev;
                      const nextType: BackupTargetType =
                        nextKind === 'rclone' && prev.targetType === 'rest'
                          ? 's3'
                          : prev.targetType;
                      return { ...prev, kind: nextKind, targetType: nextType };
                    });
                  }}
                  className={`${fieldClass} h-9`}
                >
                  <option value="restic">Restic（加密 + 去重 + 多版本快照）</option>
                  <option value="rclone">Rclone（云端对象存储 / 网盘 / 本地镜像）</option>
                </select>
              </label>
            </div>

            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">源目录（每行一个，仅限 /srv/storage、/srv/pools、/mnt、/srv/data-ssd）</span>
              <textarea
                rows={3}
                value={jobModal.sourcePathsText}
                onChange={(e) => {
                  const sourcePathsText = e.target.value;
                  setJobModal((prev) => (prev ? { ...prev, sourcePathsText } : prev));
                }}
                placeholder="/srv/storage/Documents&#10;/srv/storage/Photos"
                className={`${fieldClass} font-mono-num py-2`}
              />
            </label>

            <div className="space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-medium text-[var(--fg-2)]">目标位置</span>
                <div className="inline-flex flex-wrap gap-1 p-0.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]">
                  {(
                    jobModal.kind === 'restic'
                      ? ([
                          ['local', '本地目录'],
                          ['s3', 'S3 对象存储'],
                          ['sftp', 'SFTP'],
                          ['rest', 'REST Server'],
                          ['rclone', 'Rclone 远端'],
                        ] as const)
                      : ([
                          ['local', '本地目录'],
                          ['s3', 'S3 对象存储'],
                          ['sftp', 'SFTP'],
                          ['rclone', 'WebDAV / Rclone'],
                        ] as const)
                  ).map(([val, label]) => {
                    const active = jobModal.targetType === val;
                    return (
                      <button
                        key={val}
                        type="button"
                        onClick={() =>
                          setJobModal((prev) =>
                            prev
                              ? {
                                  ...prev,
                                  targetType: val,
                                  clearTargetSecret: false,
                                  ...(val === 'rclone' &&
                                  prev.kind === 'rclone' &&
                                  prev.rcloneBackend === 's3'
                                    ? { rcloneBackend: 'webdav' }
                                    : {}),
                                }
                              : prev,
                          )
                        }
                        className={`px-2.5 py-1 rounded-md text-[11px] font-medium transition-colors cursor-pointer ${
                          active
                            ? 'bg-[var(--surface)] text-[var(--accent)] font-semibold shadow-xs'
                            : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
                        }`}
                      >
                        {label}
                      </button>
                    );
                  })}
                </div>
              </div>

              {jobModal.targetType === 'local' && (
                <label className="flex flex-col gap-1.5">
                  <input
                    value={jobModal.target}
                    onChange={(e) => {
                      const target = e.target.value;
                      setJobModal((prev) => (prev ? { ...prev, target } : prev));
                    }}
                    placeholder={
                      jobModal.kind === 'restic'
                        ? '/mnt/backup/restic-repo 或 /srv/storage/backup'
                        : '/mnt/hd-.../backup'
                    }
                    className={`${fieldClass} h-9 font-mono-num`}
                  />
                </label>
              )}

              {jobModal.targetType !== 'local' && (
                <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/45 p-3 space-y-2.5">
                  {jobModal.targetType === 'rclone' && (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">远端协议类型</span>
                        <select
                          aria-label="Rclone 远端协议类型"
                          value={jobModal.rcloneBackend}
                          onChange={(e) => {
                            const rcloneBackend = e.target.value as RcloneBackendType;
                            setJobModal((prev) =>
                              prev ? { ...prev, rcloneBackend, clearTargetSecret: false } : prev,
                            );
                          }}
                          className={`${fieldClass} h-9`}
                        >
                          <option value="s3">S3 兼容对象存储（可视化）</option>
                          <option value="sftp">SFTP 服务器（可视化，支持密码/私钥）</option>
                          <option value="webdav">WebDAV 网盘 / 服务（可视化）</option>
                          <option value="custom">高级：自定义 rclone.conf</option>
                        </select>
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">Remote 名称</span>
                        <input
                          value={jobModal.rcloneRemote}
                          onChange={(e) => {
                            const rcloneRemote = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, rcloneRemote } : prev));
                          }}
                          placeholder="cloud"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                    </div>
                  )}

                  {(jobModal.targetType === 's3' ||
                    (jobModal.targetType === 'rclone' && jobModal.rcloneBackend === 's3')) && (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">S3 服务商</span>
                        <select
                          value={jobModal.s3Provider}
                          onChange={(e) => {
                            const s3Provider = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, s3Provider } : prev));
                          }}
                          className={`${fieldClass} h-9`}
                        >
                          <option value="AWS">Amazon S3 (AWS)</option>
                          <option value="Cloudflare">Cloudflare R2</option>
                          <option value="Aliyun">阿里云 OSS</option>
                          <option value="TencentCOS">腾讯云 COS</option>
                          <option value="Backblaze">Backblaze B2</option>
                          <option value="Minio">MinIO 自建</option>
                          <option value="Other">其他 S3 兼容</option>
                        </select>
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">Region（可选）</span>
                        <input
                          value={jobModal.s3Region}
                          onChange={(e) => {
                            const s3Region = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, s3Region } : prev));
                          }}
                          placeholder="如 us-east-1 / auto / cn-hangzhou"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1 sm:col-span-2">
                        <span className="text-[11px] text-[var(--fg-2)]">Endpoint 地址</span>
                        <input
                          value={jobModal.s3Endpoint}
                          onChange={(e) => {
                            const s3Endpoint = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, s3Endpoint } : prev));
                          }}
                          placeholder="https://s3.example.com 或 s3.amazonaws.com"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">Bucket 名称</span>
                        <input
                          value={jobModal.s3Bucket}
                          onChange={(e) => {
                            const s3Bucket = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, s3Bucket } : prev));
                          }}
                          placeholder="my-nas-backup"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">路径前缀（可选）</span>
                        <input
                          value={jobModal.s3Prefix}
                          onChange={(e) => {
                            const s3Prefix = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, s3Prefix } : prev));
                          }}
                          placeholder="homelab/restic"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">Access Key ID</span>
                        <input
                          value={jobModal.s3AccessKey}
                          onChange={(e) => {
                            const s3AccessKey = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, s3AccessKey } : prev));
                          }}
                          placeholder="AKIA..."
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">Secret Access Key</span>
                        <input
                          type="password"
                          autoComplete="new-password"
                          value={jobModal.s3SecretKey}
                          onChange={(e) => {
                            const s3SecretKey = e.target.value;
                            setJobModal((prev) =>
                              prev ? { ...prev, s3SecretKey, clearTargetSecret: false } : prev,
                            );
                          }}
                          placeholder={jobModal.hasS3SecretKey ? '已加密保存（留空保持不变）' : '输入 Secret Key'}
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                    </div>
                  )}

                  {(jobModal.targetType === 'sftp' ||
                    (jobModal.targetType === 'rclone' && jobModal.rcloneBackend === 'sftp')) && (
                    <div className="grid grid-cols-1 sm:grid-cols-4 gap-2.5">
                      <label className="flex flex-col gap-1 sm:col-span-3">
                        <span className="text-[11px] text-[var(--fg-2)]">SFTP 主机</span>
                        <input
                          value={jobModal.sftpHost}
                          onChange={(e) => {
                            const sftpHost = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, sftpHost } : prev));
                          }}
                          placeholder="backup.example.com"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">端口</span>
                        <input
                          type="number"
                          min={1}
                          max={65535}
                          value={jobModal.sftpPort}
                          onChange={(e) => {
                            const sftpPort = Number(e.target.value) || 22;
                            setJobModal((prev) => (prev ? { ...prev, sftpPort } : prev));
                          }}
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1 sm:col-span-2">
                        <span className="text-[11px] text-[var(--fg-2)]">用户名</span>
                        <input
                          value={jobModal.sftpUser}
                          onChange={(e) => {
                            const sftpUser = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, sftpUser } : prev));
                          }}
                          placeholder="backup"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1 sm:col-span-2">
                        <span className="text-[11px] text-[var(--fg-2)]">远端路径</span>
                        <input
                          value={jobModal.sftpPath}
                          onChange={(e) => {
                            const sftpPath = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, sftpPath } : prev));
                          }}
                          placeholder="/srv/backup/restic"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1 sm:col-span-2">
                        <span className="text-[11px] text-[var(--fg-2)]">SSH 私钥路径（可选）</span>
                        <input
                          value={jobModal.sftpKeyPath}
                          onChange={(e) => {
                            const sftpKeyPath = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, sftpKeyPath } : prev));
                          }}
                          placeholder="/root/.ssh/id_ed25519"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      {(jobModal.targetType === 'rclone' || jobModal.kind === 'rclone') && (
                        <label className="flex flex-col gap-1 sm:col-span-2">
                          <span className="text-[11px] text-[var(--fg-2)]">密码（可选，与私钥二选一）</span>
                          <input
                            type="password"
                            autoComplete="new-password"
                            value={jobModal.sftpPassword}
                            onChange={(e) => {
                              const sftpPassword = e.target.value;
                              setJobModal((prev) =>
                                prev ? { ...prev, sftpPassword, clearTargetSecret: false } : prev,
                              );
                            }}
                            placeholder={jobModal.hasSftpPassword ? '已加密保存（留空保持不变）' : '输入 SFTP 密码'}
                            className={`${fieldClass} h-9 font-mono-num`}
                          />
                        </label>
                      )}
                      {jobModal.targetType === 'sftp' && jobModal.kind === 'restic' && (
                        <div className="sm:col-span-4 text-[11px] text-[var(--fg-3)]">
                          Restic 直连 SFTP 需使用 SSH 私钥免密认证；若需账号密码登录，请切换到「Rclone 远端 → SFTP」。
                        </div>
                      )}
                    </div>
                  )}

                  {jobModal.targetType === 'rest' && (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                      <label className="flex flex-col gap-1 sm:col-span-2">
                        <span className="text-[11px] text-[var(--fg-2)]">REST Server 地址</span>
                        <input
                          value={jobModal.restUrl}
                          onChange={(e) => {
                            const restUrl = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, restUrl } : prev));
                          }}
                          placeholder="https://backup.example.com:8000/nas"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">认证用户名（可选）</span>
                        <input
                          value={jobModal.restUsername}
                          onChange={(e) => {
                            const restUsername = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, restUsername } : prev));
                          }}
                          placeholder="留空则无认证"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">认证密码（可选，通过环境变量传递）</span>
                        <input
                          type="password"
                          autoComplete="new-password"
                          value={jobModal.restPassword}
                          onChange={(e) => {
                            const restPassword = e.target.value;
                            setJobModal((prev) =>
                              prev ? { ...prev, restPassword, clearTargetSecret: false } : prev,
                            );
                          }}
                          placeholder={jobModal.hasRestPassword ? '已加密保存（留空保持不变）' : '输入认证密码'}
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                    </div>
                  )}

                  {jobModal.targetType === 'rclone' && jobModal.rcloneBackend === 'webdav' && (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                      <label className="flex flex-col gap-1 sm:col-span-2">
                        <span className="text-[11px] text-[var(--fg-2)]">WebDAV 地址</span>
                        <input
                          value={jobModal.webdavUrl}
                          onChange={(e) => {
                            const webdavUrl = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, webdavUrl } : prev));
                          }}
                          placeholder="https://dav.example.com/dav"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">服务类型</span>
                        <select
                          value={jobModal.webdavVendor}
                          onChange={(e) => {
                            const webdavVendor = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, webdavVendor } : prev));
                          }}
                          className={`${fieldClass} h-9`}
                        >
                          <option value="other">通用 / Alist / 群晖</option>
                          <option value="nextcloud">Nextcloud</option>
                          <option value="owncloud">ownCloud</option>
                        </select>
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">远端目录路径</span>
                        <input
                          value={jobModal.rclonePath}
                          onChange={(e) => {
                            const rclonePath = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, rclonePath } : prev));
                          }}
                          placeholder="nas-backup"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">用户名</span>
                        <input
                          value={jobModal.webdavUser}
                          onChange={(e) => {
                            const webdavUser = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, webdavUser } : prev));
                          }}
                          placeholder="alice"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">密码</span>
                        <input
                          type="password"
                          autoComplete="new-password"
                          value={jobModal.webdavPassword}
                          onChange={(e) => {
                            const webdavPassword = e.target.value;
                            setJobModal((prev) =>
                              prev ? { ...prev, webdavPassword, clearTargetSecret: false } : prev,
                            );
                          }}
                          placeholder={jobModal.hasWebdavPassword ? '已加密保存（留空保持不变）' : '输入密码或应用密码'}
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                    </div>
                  )}

                  {jobModal.targetType === 'rclone' && jobModal.rcloneBackend === 'custom' && (
                    <div className="space-y-2">
                      <label className="flex flex-col gap-1">
                        <span className="text-[11px] text-[var(--fg-2)]">远端路径</span>
                        <input
                          value={jobModal.rclonePath}
                          onChange={(e) => {
                            const rclonePath = e.target.value;
                            setJobModal((prev) => (prev ? { ...prev, rclonePath } : prev));
                          }}
                          placeholder="nas-backup"
                          className={`${fieldClass} h-9 font-mono-num`}
                        />
                      </label>
                      <div className="flex flex-col gap-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-[11px] text-[var(--fg-2)]">自定义 rclone.conf（加密保存）</span>
                          {jobModal.hasRcloneConfig && (
                            <label className="inline-flex items-center gap-1.5 text-[11px] text-[var(--fg-3)] cursor-pointer select-none">
                              <input
                                type="checkbox"
                                checked={jobModal.clearRcloneConfig}
                                onChange={(e) => {
                                  const checked = e.target.checked;
                                  setJobModal((prev) =>
                                    prev
                                      ? {
                                          ...prev,
                                          clearRcloneConfig: checked,
                                          rcloneConfig: checked ? '' : prev.rcloneConfig,
                                        }
                                      : prev,
                                  );
                                }}
                              />
                              清除已保存配置
                            </label>
                          )}
                        </div>
                        <textarea
                          rows={3}
                          disabled={jobModal.clearRcloneConfig}
                          value={jobModal.rcloneConfig}
                          onChange={(e) => {
                            const rcloneConfig = e.target.value;
                            setJobModal((prev) =>
                              prev
                                ? {
                                    ...prev,
                                    rcloneConfig,
                                    clearRcloneConfig: rcloneConfig ? false : prev.clearRcloneConfig,
                                  }
                                : prev,
                            );
                          }}
                          placeholder={
                            jobModal.clearRcloneConfig
                              ? '保存后将清除已保存的 rclone.conf'
                              : jobModal.hasRcloneConfig
                                ? '已保存自定义 rclone.conf（留空保持不变）'
                                : '[cloud]\ntype = onedrive\n...'
                          }
                          className={`${fieldClass} font-mono-num py-2 disabled:opacity-55`}
                        />
                      </div>
                    </div>
                  )}

                  <div className="flex items-center gap-1.5 text-[11px] text-[var(--fg-3)] pt-0.5 border-t border-[var(--border)]">
                    <span className="shrink-0">生成地址：</span>
                    <code className="font-mono-num text-[var(--fg-2)] break-all">
                      {previewTargetURL(jobModal)}
                    </code>
                  </div>
                </div>
              )}
            </div>

            <div className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">定时计划</span>
              <ScheduleField
                value={jobModal.schedule}
                onChange={(schedule) => setJobModal({ ...jobModal, schedule })}
              />
            </div>

            {jobModal.kind === 'restic' ? (
              <>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">Restic 仓库加密密码</span>
                  <input
                    type="password"
                    autoComplete="new-password"
                    value={jobModal.resticPassword}
                    onChange={(e) => {
                      const resticPassword = e.target.value;
                      setJobModal((prev) => (prev ? { ...prev, resticPassword } : prev));
                    }}
                    placeholder={
                      jobModal.hasPassword ? '已保存（留空保持不变）' : '请设置强密码并妥善保管'
                    }
                    className={`${fieldClass} h-9 font-mono-num`}
                  />
                </label>
                <div className="grid grid-cols-3 gap-2.5">
                  <label className="flex flex-col gap-1.5">
                    <span className="font-medium text-[var(--fg-2)]">保留日快照</span>
                    <input
                      type="number"
                      min={0}
                      max={365}
                      value={jobModal.resticKeepDaily}
                      onChange={(e) =>
                        setJobModal({ ...jobModal, resticKeepDaily: Number(e.target.value) })
                      }
                      className={`${fieldClass} h-9 font-mono-num`}
                    />
                  </label>
                  <label className="flex flex-col gap-1.5">
                    <span className="font-medium text-[var(--fg-2)]">保留周快照</span>
                    <input
                      type="number"
                      min={0}
                      max={104}
                      value={jobModal.resticKeepWeekly}
                      onChange={(e) =>
                        setJobModal({ ...jobModal, resticKeepWeekly: Number(e.target.value) })
                      }
                      className={`${fieldClass} h-9 font-mono-num`}
                    />
                  </label>
                  <label className="flex flex-col gap-1.5">
                    <span className="font-medium text-[var(--fg-2)]">保留月快照</span>
                    <input
                      type="number"
                      min={0}
                      max={120}
                      value={jobModal.resticKeepMonthly}
                      onChange={(e) =>
                        setJobModal({ ...jobModal, resticKeepMonthly: Number(e.target.value) })
                      }
                      className={`${fieldClass} h-9 font-mono-num`}
                    />
                  </label>
                </div>
              </>
            ) : (
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">Rclone 同步模式</span>
                <select
                  value={jobModal.rcloneMode}
                  onChange={(e) =>
                    setJobModal({ ...jobModal, rcloneMode: e.target.value as 'copy' | 'sync' })
                  }
                  className={`${fieldClass} h-9`}
                >
                  <option value="copy">copy（推荐：只增不删，避免误删同步到云端）</option>
                  <option value="sync">sync（严格镜像：目标端多余文件会被删除）</option>
                </select>
              </label>
            )}

            {/* Keep exclusion rules directly below engine options; custom rclone.conf is now inside Target -> Rclone 远端 -> 自定义 */}

            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">排除规则（每行一个）</span>
              <textarea
                rows={2}
                value={jobModal.excludesText}
                onChange={(e) => setJobModal({ ...jobModal, excludesText: e.target.value })}
                className={`${fieldClass} font-mono-num py-2`}
              />
            </label>

            <div className="flex flex-wrap items-center gap-4 pt-1">
              <label className="inline-flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  checked={jobModal.enabled}
                  onChange={(e) => setJobModal({ ...jobModal, enabled: e.target.checked })}
                />
                启用定时调度
              </label>
              {jobModal.kind === 'restic' && <label className="inline-flex items-center gap-2 cursor-pointer">
                <input type="checkbox" checked={jobModal.weeklyVerify} onChange={e=>setJobModal({...jobModal,weeklyVerify:e.target.checked})}/>
                每周抽检 5% 并验证恢复
              </label>}
              <label className="inline-flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  checked={jobModal.notifyOnFailure}
                  onChange={(e) =>
                    setJobModal({ ...jobModal, notifyOnFailure: e.target.checked })
                  }
                />
                失败时发送告警
              </label>
              <label className="inline-flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  checked={jobModal.notifyOnSuccess}
                  onChange={(e) =>
                    setJobModal({ ...jobModal, notifyOnSuccess: e.target.checked })
                  }
                />
                成功时也发送通知
              </label>
            </div>
          </div>
        </Modal>
      )}

      {/* Restic Snapshots & Restore Modal */}
      {snapJob && (
        <Modal
          title={`Restic 快照列表 · ${snapJob.name}`}
          subtitle={`仓库：${snapJob.target}`}
          onClose={() => !restoring && setSnapJob(null)}
          footer={
            <>
              <button
                type="button"
                disabled={restoring}
                onClick={() => setSnapJob(null)}
                className={`h-8 ${buttonClass}`}
              >
                关闭
              </button>
              <button
                type="button"
                disabled={restoring || !restoreSnapId || !restoreDir.trim()}
                onClick={() => void runRestore()}
                className="h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer disabled:opacity-40"
              >
                {restoring ? '正在恢复…' : '恢复所选快照'}
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            {restoreError && (
              <div role="alert" className="rounded-lg border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-3 py-2 text-[var(--danger)]">
                {restoreError}
              </div>
            )}
            {snapsLoading ? (
              <p className="text-[var(--fg-3)]">正在读取 Restic 快照…</p>
            ) : snapsError ? (
              <p role="alert" className="text-[var(--danger)]">{snapsError}</p>
            ) : snapshots.length === 0 ? (
              <p className="text-[var(--fg-3)]">仓库中暂无快照，请先执行一次备份。</p>
            ) : (
              <>
                <div className="max-h-56 overflow-auto rounded-lg border border-[var(--border)] divide-y divide-[var(--border)]">
                  {snapshots
                    .slice()
                    .reverse()
                    .map((sn) => {
                      const sid = sn.short_id || sn.id;
                      const selected = restoreSnapId === sid;
                      return (
                        <label
                          key={sn.id}
                          className={`flex items-start gap-2.5 px-3 py-2.5 cursor-pointer ${
                            selected ? 'bg-[var(--accent-soft)]' : 'hover:bg-[var(--hover)]/50'
                          }`}
                        >
                          <input
                            type="radio"
                            name="restic-snap"
                            checked={selected}
                            onChange={() => {
                              snapReqSeq.current++;
                              setRestoreSnapId(sid);
                              setSnapFiles([]);
                              setSnapFilesError('');
                              setSnapFilesLoading(false);
                            }}
                            className="mt-0.5"
                          />
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center justify-between gap-2">
                              <span className="font-mono-num font-semibold">{sid}</span>
                              <span className="text-[11px] text-[var(--fg-3)] font-mono-num">
                                {formatTime(sn.time)}
                              </span>
                            </div>
                            <div className="text-[11px] text-[var(--fg-2)] font-mono-num truncate">
                              {(sn.paths ?? []).join(', ')}
                            </div>
                          </div>
                        </label>
                      );
                    })}
                </div>
                <div className="flex flex-wrap items-end justify-between gap-2">
                  <label className="flex flex-col gap-1.5 flex-1 min-w-[200px]">
                    <span className="font-medium text-[var(--fg-2)]">恢复目标目录（建议新建目录，避免覆盖原文件）</span>
                    <input
                      value={restoreDir}
                      onChange={(e) => setRestoreDir(e.target.value)}
                      placeholder="/srv/storage/Restored"
                      className={`${fieldClass} h-9 font-mono-num`}
                    />
                  </label>
                  <button
                    type="button"
                    disabled={!restoreSnapId || snapFilesLoading}
                    onClick={() => snapJob && void loadSnapshotFiles(snapJob, restoreSnapId)}
                    className={`h-9 px-3 shrink-0 ${buttonClass}`}
                  >
                    {snapFilesLoading ? '读取中…' : '浏览文件'}
                  </button>
                </div>
                {snapFilesError && (
                  <p role="alert" className="text-[var(--danger)] m-0">{snapFilesError}</p>
                )}
                {snapFiles.length > 0 && (
                  <div className="max-h-40 overflow-auto rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/40 p-2 font-mono-num text-[11px] space-y-0.5">
                    {snapFiles.map((f) => (
                      <div key={f.path} className="truncate text-[var(--fg-2)]">
                        {f.type === 'dir' ? '📁 ' : '📄 '}
                        {f.path}
                      </div>
                    ))}
                  </div>
                )}
              </>
            )}
          </div>
        </Modal>
      )}

      {deleteTarget && (
        <ActionDialog
          danger
          title={`删除备份任务 · ${deleteTarget.name}`}
          label="确认删除"
          message="仅移除调度任务配置，不会删除目标仓库中已生成的备份数据。"
          onClose={() => setDeleteTarget(null)}
          onSubmit={async () => {
            await request(
              `/api/harbordesk/data-backups/jobs/${encodeURIComponent(deleteTarget.id)}`,
              { method: 'DELETE' },
            );
            onToast(`已删除备份任务「${deleteTarget.name}」`);
            setDeleteTarget(null);
            await loadAll();
          }}
        />
      )}
    </>
  );

  if (!isWindow) {
    return (
      <>
        {mainContent}
        {modals}
      </>
    );
  }

  const sidebarFooter = (
    <div className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-2.5 text-[11px] space-y-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[var(--fg-2)] font-medium">Restic</span>
        <span className={status?.resticReady ? 'text-[var(--success)] font-semibold' : 'text-[var(--fg-3)]'}>
          {status?.resticReady ? '就绪' : '未安装'}
        </span>
      </div>
      <div className="flex items-center justify-between gap-2">
        <span className="text-[var(--fg-2)] font-medium">Rclone</span>
        <span className={status?.rcloneReady ? 'text-[var(--success)] font-semibold' : 'text-[var(--fg-3)]'}>
          {status?.rcloneReady ? '就绪' : '未安装'}
        </span>
      </div>
      {backups.length > 0 && (
        <div className="pt-1 border-t border-[var(--border)] text-[10.5px] text-[var(--fg-3)]">
          近 {backups.length} 次成功率 {Math.round((successes * 100) / backups.length)}%
        </div>
      )}
      {overdueCount > 0 && (
        <div className="text-[10.5px] font-semibold text-[var(--danger)]">
          {overdueCount} 项备份超期
        </div>
      )}
    </div>
  );

  return (
    <WindowSidebarLayout
      ariaLabel="数据备份导航"
      activeId={tab}
      onSelect={setTab}
      footer={sidebarFooter}
      items={[
        { id: 'jobs', label: '备份任务', icon: Archive, count: jobs.length },
        { id: 'usb', label: 'USB 一键备份', icon: Usb, count: usbVolumes.length },
        { id: 'history', label: '执行与验证记录', icon: History, count: history.length },
      ]}
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">{windowTitle[tab]}</h1>
          {status && (
            <>
              <span
                className={`inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold ${
                  status.resticReady
                    ? 'bg-[var(--success-soft)] text-[var(--success)]'
                    : 'bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]'
                }`}
                title={status.resticVersion || 'restic'}
              >
                Restic {status.resticReady ? '已就绪' : '未安装'}
              </span>
              <span
                className={`inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold ${
                  status.rcloneReady
                    ? 'bg-[var(--success-soft)] text-[var(--success)]'
                    : 'bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]'
                }`}
                title={status.rcloneVersion || 'rclone'}
              >
                Rclone {status.rcloneReady ? '已就绪' : '未安装'}
              </span>
            </>
          )}
          {overdueCount > 0 && (
            <span className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-semibold bg-[var(--danger-soft)] text-[var(--danger)]">
              <AlertTriangle className="w-3 h-3" />
              {overdueCount} 项超期
            </span>
          )}
        </div>
        <div className="flex items-center gap-2 flex-wrap">
          <button
            type="button"
            disabled={loading}
            onClick={() => void loadAll()}
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} /> 刷新
          </button>
          <button
            type="button"
            onClick={() => openCreateModal('restic')}
            className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[var(--accent)] text-white text-xs font-semibold hover:opacity-90 cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" /> 新建备份任务
          </button>
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto [scrollbar-gutter:stable] p-5">
        {mainContent}
      </div>
      {modals}
    </WindowSidebarLayout>
  );
}
