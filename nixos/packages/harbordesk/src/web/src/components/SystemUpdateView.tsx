import { SystemPlan } from './OpsPanel';
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowUpCircle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  GitBranch,
  GitCompare,
  History,
  Loader2,
  RefreshCw,
  Trash2,
} from 'lucide-react';
import {
  diffSystemGenerations,
  fetchSystemJob,
  fetchSystemOverview,
  startSystemGC,
  startSystemRollback,
  startSystemUpgrade,
  type HostSystemDiffResult,
  type HostSystemJobState,
  type HostSystemOverview,
  type HostUpgradeMode,
} from '../hostApi';
import { formatBytes } from '../lib/format';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import type { PageId } from '../types';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';
import { WorkspaceBackupsPanel } from './WorkspaceBackupsPanel';

interface SystemUpdateViewProps {
  onToast: (msg: string) => void;
  onOpenApp?: (page: PageId) => void;
}

function formatUptime(sec: number): string {
  if (!sec || sec < 0) return '—';
  const days = Math.floor(sec / 86400);
  const hours = Math.floor((sec % 86400) / 3600);
  const mins = Math.floor((sec % 3600) / 60);
  if (days > 0) return `${days} 天 ${hours} 小时`;
  if (hours > 0) return `${hours} 小时 ${mins} 分钟`;
  return `${mins} 分钟`;
}

function formatGenDate(raw: string): string {
  if (!raw) return '—';
  return raw.replace('T', ' ').replace(/\+.*$|Z$/, '').slice(0, 19);
}

const STAGE_STEPS = [
  { key: 'pull', label: '1. 拉取更新' },
  { key: 'build', label: '2. 预构建校验' },
  { key: 'diff', label: '3. nvd 对比' },
  { key: 'switch', label: '4. 切换生效' },
] as const;

const UPGRADE_STEP_MODES: Record<string, readonly string[]> = {
  pull: ['pull'],
  update: ['pull'],
  build: ['build', 'diff'],
  pull_build: ['pull', 'build', 'diff'],
  pull_switch: ['pull', 'build', 'diff', 'switch'],
  update_switch: ['pull', 'build', 'diff', 'switch'],
  set_channel_build: ['pull', 'build', 'diff'],
  set_channel: ['pull', 'build', 'diff', 'switch'],
  switch: ['build', 'diff', 'switch'],
};

function stepState(
  mode: string | undefined,
  stage: string | undefined,
  status: HostSystemJobState['status'],
  stepKey: string,
): 'done' | 'active' | 'idle' {
  const included = mode ? UPGRADE_STEP_MODES[mode] : undefined;
  if (!included || !included.includes(stepKey)) return 'idle';
  if (status === 'success') return 'done';
  const order = ['pull', 'update', 'build', 'diff', 'switch', 'done'];
  const curIdx = stage ? order.indexOf(stage) : -1;
  const stepIdx = order.indexOf(stepKey);
  if (status !== 'running' || curIdx < 0) return 'idle';
  if (stepIdx < curIdx) return 'done';
  if (stepIdx === curIdx || (stage === 'update' && stepKey === 'pull')) return 'active';
  return 'idle';
}

function deriveChannelPresets(currentChannel: string): string[] {
  const m = /^nixos-(\d{2})\.(05|11)$/.exec(currentChannel.trim());
  if (m) {
    const yy = Number(m[1]);
    const next = m[2] === '05' ? `nixos-${String(yy).padStart(2, '0')}.11` : `nixos-${String(yy + 1).padStart(2, '0')}.05`;
    return Array.from(new Set([currentChannel.trim(), next, 'nixos-unstable']));
  }
  return ['nixos-26.05', 'nixos-26.11', 'nixos-unstable'];
}

export function SystemUpdateView({ onToast, onOpenApp }: SystemUpdateViewProps) {
  const [overview, setOverview] = useState<HostSystemOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [modalError, setModalError] = useState('');
  const [busy, setBusy] = useState(false);
  const pollingRef = useRef(false);
  const jobAbortRef = useRef<AbortController | null>(null);
  const mountedRef = useRef(true);
  const loadSeqRef = useRef(0);
  const loadAbortRef = useRef<AbortController | null>(null);
  const diffSeqRef = useRef(0);
  const diffAbortRef = useRef<AbortController | null>(null);

  const [switchModal, setSwitchModal] = useState<{
    mode: HostUpgradeMode;
    title: string;
    desc: string;
  } | null>(null);
  const [confirmText, setConfirmText] = useState('');

  const [rollbackGen, setRollbackGen] = useState<number | null>(null);
  const [diffResult, setDiffResult] = useState<HostSystemDiffResult | null>(null);
  const [diffBusy, setDiffBusy] = useState(false);

  const [gcOpen, setGcOpen] = useState(false);
  const [gcDaysInput, setGcDaysInput] = useState('30');
  const clampGcDays = (raw: string) => {
    const parsed = Number(raw);
    if (!raw.trim() || !Number.isFinite(parsed)) return 30;
    return Math.max(1, Math.min(365, Math.round(parsed)));
  };
  const gcDays = clampGcDays(gcDaysInput);

  const [channelOpen, setChannelOpen] = useState(false);
  const [targetChannel, setTargetChannel] = useState('nixos-26.11');
  const [channelSwitchNow, setChannelSwitchNow] = useState(false);
  const [diffExpanded, setDiffExpanded] = useState(false);

  const validChannel = /^(nixos-[0-9]{2}\.(05|11)|nixos-unstable)$/.test(targetChannel.trim());
  const currentChannel = overview?.flake?.channel?.trim() || '';
  const channelPresets = deriveChannelPresets(currentChannel);
  const isChannelChange =
    validChannel &&
    Boolean(currentChannel) &&
    targetChannel.trim() !== currentChannel;
  const job = overview?.job;
  const jobDiffKey = `${job?.id ?? ''}:${job?.mode ?? ''}:${job?.status ?? ''}:${Boolean(job?.diffSummary)}`;
  useEffect(() => {
    const isPreviewBuild =
      job?.status === 'success' &&
      (job.mode === 'build' || Boolean(job.mode?.endsWith('_build')));
    setDiffExpanded(Boolean(job?.diffSummary) && isPreviewBuild);
  }, [jobDiffKey, job?.diffSummary, job?.mode, job?.status]);


  const load = useCallback(async () => {
    loadAbortRef.current?.abort();
    const controller = new AbortController();
    loadAbortRef.current = controller;
    const seq = ++loadSeqRef.current;
    try {
      const data = await fetchSystemOverview(controller.signal);
      if (controller.signal.aborted || seq !== loadSeqRef.current) return;
      setOverview(data);
      setError('');
    } catch (e) {
      if (controller.signal.aborted || seq !== loadSeqRef.current) return;
      setError((e as Error).message);
    } finally {
      if (!controller.signal.aborted && seq === loadSeqRef.current) {
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    void load();
    return () => {
      mountedRef.current = false;
      loadAbortRef.current?.abort();
      diffAbortRef.current?.abort();
      jobAbortRef.current?.abort();
    };
  }, [load]);

  const visible = useWindowVisible();
  const jobRunning = overview?.job?.status === 'running';

  useVisibilityPoll(
    () => {
      if (pollingRef.current) return;
      pollingRef.current = true;
      jobAbortRef.current?.abort();
      const ac = new AbortController();
      jobAbortRef.current = ac;
      void fetchSystemJob(ac.signal)
        .then((job) => {
          if (ac.signal.aborted || !mountedRef.current) return;
          setOverview((prev) => (prev ? { ...prev, job } : prev));
          if (job.status !== 'running') {
            void load();
          }
        })
        .catch(() => {
          // Helper may briefly restart during nixos-rebuild switch; keep polling.
        })
        .finally(() => {
          if (jobAbortRef.current === ac) {
            jobAbortRef.current = null;
          }
          pollingRef.current = false;
        });
    },
    2000,
    jobRunning && visible,
  );

  async function runUpgrade(
    mode: HostUpgradeMode,
    confirm?: string,
    fromModal = false,
    channel?: string,
  ) {
    setBusy(true);
    if (fromModal) setModalError('');
    else setError('');
    try {
      const job = await startSystemUpgrade(mode, confirm, channel);
      setOverview((prev) => (prev ? { ...prev, job } : prev));
      setSwitchModal(null);
      setChannelOpen(false);
      setConfirmText('');
      setModalError('');
      onToast(`已启动任务：${mode}`);
    } catch (e) {
      const msg = (e as Error).message;
      if (fromModal) setModalError(msg);
      else setError(msg);
    } finally {
      setBusy(false);
    }
  }

  async function openDiff(fromGen: number) {
    diffAbortRef.current?.abort();
    const controller = new AbortController();
    diffAbortRef.current = controller;
    const seq = ++diffSeqRef.current;
    setDiffBusy(true);
    setError('');
    try {
      const res = await diffSystemGenerations(fromGen, 0, controller.signal);
      if (controller.signal.aborted || seq !== diffSeqRef.current) return;
      setDiffResult(res);
    } catch (e) {
      if (controller.signal.aborted || seq !== diffSeqRef.current) return;
      setError((e as Error).message);
    } finally {
      if (!controller.signal.aborted && seq === diffSeqRef.current) {
        setDiffBusy(false);
      }
    }
  }

  async function submitRollback() {
    if (rollbackGen == null) return;
    setBusy(true);
    setModalError('');
    try {
      const job = await startSystemRollback(rollbackGen, confirmText);
      setOverview((prev) => (prev ? { ...prev, job } : prev));
      setRollbackGen(null);
      setConfirmText('');
      setModalError('');
      onToast('已启动 NixOS 回滚任务');
    } catch (e) {
      setModalError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function submitGC() {
    const days = clampGcDays(gcDaysInput);
    setGcDaysInput(String(days));
    setBusy(true);
    setModalError('');
    try {
      const job = await startSystemGC(days, confirmText);
      setOverview((prev) => (prev ? { ...prev, job } : prev));
      setGcOpen(false);
      setConfirmText('');
      setModalError('');
      onToast(`已启动旧世代清理（保留 ${days} 天）`);
    } catch (e) {
      setModalError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  const actionsDisabled =
    busy || jobRunning || !overview?.helperConnected || !overview?.actionReady;

  return (
    <div className="space-y-5">
      {error && (
        <div
          role="alert"
          className="rounded-xl border border-[var(--danger)]/30 bg-[var(--danger-soft)] px-4 py-2.5 text-xs text-[var(--danger)]"
        >
          {error}
        </div>
      )}

      {overview?.notice && (
        <div className="rounded-xl border border-[var(--warning)]/30 bg-[var(--warning-soft)] px-4 py-2.5 text-xs text-[var(--warning)]">
          {overview.notice}
        </div>
      )}

      {/* Top status strip */}
      <section aria-label="系统状态" className="rounded-[14px] hd-card p-4 flex flex-wrap items-center justify-between gap-4">
        <div className="grid grid-cols-2 md:grid-cols-4 gap-x-6 gap-y-2 text-xs min-w-0">
          <div>
            <div className="text-[11px] text-[var(--fg-3)]">当前世代</div>
            <div className="font-semibold font-mono-num mt-0.5 flex items-center gap-1.5">
              <span className="w-2 h-2 rounded-full bg-[var(--success)]" />
              {overview?.activeGen ? `Gen #${overview.activeGen}` : '—'}
            </div>
          </div>
          <div>
            <div className="text-[11px] text-[var(--fg-3)]">NixOS / 内核</div>
            <div className="font-medium font-mono-num mt-0.5 truncate">
              {overview?.kernelVersion ? `${overview.nixosVersion?.replace('NixOS ', '') || 'NixOS'} (${overview.kernelVersion})` : '—'}
            </div>
          </div>
          <div>
            <div className="text-[11px] text-[var(--fg-3)]">根分区可用</div>
            <div className="font-medium font-mono-num mt-0.5">
              {overview?.rootTotalBytes
                ? `${formatBytes(overview.rootFreeBytes)} / ${formatBytes(overview.rootTotalBytes)}`
                : '—'}
            </div>
          </div>
          <div>
            <div className="text-[11px] text-[var(--fg-3)]">运行时间</div>
            <div className="font-medium font-mono-num mt-0.5">
              {overview ? formatUptime(overview.uptimeSec) : '—'}
            </div>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            disabled={loading}
            onClick={() => void load()}
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} /> 刷新
          </button>
        </div>
      </section>

      <section className="rounded-[14px] hd-card p-5 space-y-4">
        <div className="space-y-1">
          <h2 className="text-sm font-semibold m-0">工作台备份与灾难恢复</h2>
          <p className="text-xs text-[var(--fg-2)] leading-6 m-0">
            升级前建议备份工作台并下载到独立介质（含密钥与应用配置）；业务文件和 Docker 数据卷请在
            {onOpenApp ? (
              <button
                type="button"
                onClick={() => onOpenApp('backup')}
                className="mx-0.5 text-[var(--accent)] hover:underline font-medium cursor-pointer"
              >
                「数据备份」
              </button>
            ) : (
              '「数据备份」'
            )}
            应用中另行备份。更换系统盘后，可在新版离线 ISO 中选择恢复已有 NAS。
          </p>
        </div>
        <WorkspaceBackupsPanel embedded />
      </section>
      {/* Card 1: NixOS & Package Upgrade */}
      <section className="rounded-[14px] hd-card p-5 space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="text-sm font-semibold m-0 flex items-center gap-2">
              <ArrowUpCircle className="w-4 h-4 text-[var(--accent)]" />
              NixOS 系统与软件包更新
            </h2>
            <p className="text-[11.5px] text-[var(--fg-3)] m-0 mt-1 font-mono-num">
              {overview?.flakeRoot ?? '/etc/nixos/nixos-homestead'}/nixos#{overview?.flakeAttr ?? 'homeserver'}
              {overview?.git?.isRepo && (
                <>
                  {' · '}
                  <span className="inline-flex items-center gap-1">
                    <GitBranch className="w-3 h-3" />
                    {overview.git.branch || 'main'}@{overview.git.commit || 'HEAD'}
                  </span>
                </>
              )}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
            {overview?.git?.isRepo ? (
              overview.git.dirty ? (
                <span className="px-2 py-0.5 rounded-full bg-[var(--warning-soft)] text-[var(--warning)] font-medium">
                  存在未提交修改
                </span>
              ) : (
                <span className="px-2 py-0.5 rounded-full bg-[var(--success-soft)] text-[var(--success)] font-medium">
                  Git 工作区干净
                </span>
              )
            ) : (
              <span className="px-2 py-0.5 rounded-full bg-[var(--surface-2)] text-[var(--fg-3)] border border-[var(--border)]">
                非 Git 仓库
              </span>
            )}
            {overview?.tools?.nvd && (
              <span className="px-2 py-0.5 rounded-full bg-[var(--accent-soft)] text-[var(--accent)] font-medium">
                nvd 已就绪
              </span>
            )}
          </div>
        </div>

        {/* 4-step pipeline */}
        <div className="flex flex-wrap items-center gap-2 text-[11px]">
          {STAGE_STEPS.map((st, idx) => {
            const state = stepState(overview?.job?.mode, overview?.job?.stage, overview?.job?.status ?? 'idle', st.key);
            return (
              <div key={st.key} className="flex items-center gap-2">
                <span
                  className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full border font-medium ${
                    state === 'done'
                      ? 'border-[var(--success)]/30 bg-[var(--success-soft)] text-[var(--success)]'
                      : state === 'active'
                        ? 'border-[var(--selected-border)] bg-[var(--accent-soft)] text-[var(--accent)]'
                        : 'border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-3)]'
                  }`}
                >
                  {state === 'done' && <CheckCircle2 className="w-3 h-3" />}
                  {state === 'active' && <Loader2 className="w-3 h-3 animate-spin" />}
                  {st.label}
                </span>
                {idx < STAGE_STEPS.length - 1 && <span className="text-[var(--fg-3)]">→</span>}
              </div>
            );
          })}
        </div>

        {/* NixOS channel & update mode guide */}
        <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/60 p-3 space-y-2.5 text-[11.5px]">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[var(--fg-2)]">
              <span>
                跟踪通道：
                <strong className="ml-1 font-mono text-[var(--fg)]">
                  {overview?.flake?.mode === 'channel'
                    ? overview.flake.channel
                    : overview?.flake?.mode === 'pinned'
                      ? `固定提交 (${overview.flake.lockedRev || 'SHA'})`
                      : overview?.flake?.nixpkgsUrl || '未知'}
                </strong>
              </span>
              {overview?.flake?.lockedRev && (
                <span>
                  锁定：<code className="font-mono text-[var(--fg)]">{overview.flake.lockedRev}</code>
                  {overview.flake.lockedDate ? ` (${overview.flake.lockedDate.slice(0, 10)})` : ''}
                </span>
              )}
              {overview?.flake?.stateVersion && (
                <span>
                  stateVersion：<code className="font-mono text-[var(--fg)]">{overview.flake.stateVersion}</code>
                  <span className="text-[var(--fg-3)] ml-1">(保持不变)</span>
                </span>
              )}
            </div>
            <button
              type="button"
              className={`h-7 px-2.5 text-[11px] ${buttonClass}`}
              disabled={actionsDisabled}
              onClick={() => {
                setTargetChannel(currentChannel || channelPresets[0]);
                setChannelSwitchNow(false);
                setConfirmText('');
                setModalError('');
                setChannelOpen(true);
              }}
            >
              切换通道 / 大版本
            </button>
          </div>
          {overview?.flake?.mode === 'pinned' && (
            <div className="text-[var(--warning)] bg-[var(--warning-soft)] border border-[var(--warning)]/25 rounded-lg px-2.5 py-1.5">
              当前 <code className="font-mono">flake.nix</code> 固定在具体 commit SHA，“更新 flake.lock 并切换”不会拉取新的 NixOS 安全补丁或组件更新。点击右上角「切换通道 / 大版本」可切换至 <code className="font-mono">nixos-26.11</code> 跟踪分支。
            </div>
          )}
          <div className="grid grid-cols-1 md:grid-cols-3 gap-2 text-[11px] text-[var(--fg-3)]">
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-solid)]/60 px-2.5 py-1.5">
              <strong className="text-[var(--fg-2)]">本项目更新</strong>：HarborDesk 与模块配置，使用「拉取更新并切换」。
            </div>
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-solid)]/60 px-2.5 py-1.5">
              <strong className="text-[var(--fg-2)]">小版本 / 组件滚动更新</strong>：安全补丁、内核与软件升级，使用「更新 flake.lock 并切换」。
            </div>
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-solid)]/60 px-2.5 py-1.5">
              <strong className="text-[var(--fg-2)]">大版本升级</strong>：如 <code className="font-mono">26.11 → 27.05</code>，使用「切换通道 / 大版本」（支持先预构建预览）。
            </div>
          </div>
        </div>

        {/* Action buttons */}
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            className={`h-8 ${buttonClass}`}
            disabled={actionsDisabled || !overview?.git?.isRepo}
            onClick={() => void runUpgrade('pull')}
          >
            仅 git pull
          </button>
          <button
            type="button"
            className={`h-8 ${buttonClass}`}
            disabled={actionsDisabled || !overview?.git?.isRepo}
            onClick={() => void runUpgrade('pull_build')}
          >
            拉取并预构建
          </button>
          <button
            type="button"
            className={`h-8 ${buttonClass}`}
            disabled={actionsDisabled}
            onClick={() => void runUpgrade('build')}
          >
            仅预构建校验
          </button>
          <button
            type="button"
            className={`h-8 ${buttonClass}`}
            disabled={actionsDisabled}
            onClick={() => {
              setConfirmText('');
              setModalError('');
              setSwitchModal({
                mode: 'update_switch',
                title: '更新软件源并切换',
                desc: '将执行 nix flake update 更新 nixpkgs 锁文件，预构建并运行测试后切换系统。切换期间 HarborDesk 将短暂重连。',
              });
            }}
          >
            更新 flake.lock 并切换
          </button>
          <button
            type="button"
            className="inline-flex items-center justify-center h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs leading-none font-semibold disabled:opacity-40 cursor-pointer ml-auto"
            disabled={actionsDisabled || !overview?.git?.isRepo}
            onClick={() => {
              setConfirmText('');
              setModalError('');
              setSwitchModal({
                mode: 'pull_switch',
                title: 'Git 拉取并切换系统',
                desc: '将执行 git pull --ff-only、nixos-rebuild build（含前端与 Go 测试）和 nvd 差异对比，全部通过后再执行 switch。',
              });
            }}
          >
            拉取更新并切换
          </button>
        </div>

        {/* Job status & dark terminal log */}
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--fg-3)]">
            <span>
              任务状态：
              <strong className="text-[var(--fg)] ml-1">
                {overview?.job?.status === 'running'
                  ? `执行中 (${overview.job.mode} / ${overview.job.stage || 'init'})`
                  : overview?.job?.status === 'success'
                    ? `已完成 (${overview.job.mode})`
                    : overview?.job?.status === 'error'
                      ? `失败 (${overview.job.error || '请查看日志'})`
                      : '空闲'}
              </strong>
            </span>
            {overview?.job?.resultPath && (
              <span className="font-mono-num truncate max-w-md" title={overview.job.resultPath}>
                {overview.job.resultPath}
              </span>
            )}
          </div>
          {Boolean(overview?.job?.preflightWarnings?.length) && (
            <div
              role="region"
              aria-label="预检与跨版本安全警告"
              className="rounded-xl border border-[var(--warning)]/35 bg-[var(--warning-soft)] px-3.5 py-2.5 text-xs text-[var(--warning)] space-y-1.5"
            >
              <div className="flex items-center gap-1.5 font-semibold">
                <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
                <span>预检 / 跨版本安全提醒</span>
              </div>
              <ul className="m-0 pl-5 space-y-1 text-[11.5px] leading-relaxed">
                {overview!.job!.preflightWarnings!.map((w, idx) => (
                  <li key={`${idx}-${w}`}>{w}</li>
                ))}
              </ul>
            </div>
          )}
          {overview?.job?.diffSummary && (
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/50 overflow-hidden">
              <button
                type="button"
                aria-expanded={diffExpanded}
                onClick={() => setDiffExpanded((v) => !v)}
                className="w-full flex items-center justify-between gap-2 px-3.5 py-2 text-xs font-medium text-[var(--fg)] hover:bg-[var(--hover)]/60 cursor-pointer transition-colors"
              >
                <span className="inline-flex items-center gap-1.5">
                  {diffExpanded ? (
                    <ChevronDown className="w-3.5 h-3.5 text-[var(--fg-3)]" />
                  ) : (
                    <ChevronRight className="w-3.5 h-3.5 text-[var(--fg-3)]" />
                  )}
                  <GitCompare className="w-3.5 h-3.5 text-[var(--accent)]" />
                  <span>nvd 变更摘要</span>
                </span>
                <span className="text-[11px] text-[var(--fg-3)]">
                  {diffExpanded ? '收起' : '展开'}
                </span>
              </button>
              {diffExpanded && (
                <pre
                  className="p-3.5 text-[11.5px] leading-relaxed font-mono overflow-auto max-h-64 m-0 whitespace-pre-wrap break-all border-t border-[var(--border)]"
                  style={{ background: 'var(--code-bg)', color: 'var(--code-fg)' }}
                >
                  {overview.job.diffSummary}
                </pre>
              )}
            </div>
          )}
          <pre
            className="rounded-xl p-3.5 text-[11.5px] leading-relaxed font-mono overflow-auto max-h-60 m-0"
            style={{ background: 'var(--code-bg)', color: 'var(--code-fg)' }}
          >
            {overview?.job?.logTail?.length
              ? overview.job.logTail.join('\n')
              : '暂无构建日志。升级与回滚任务会在独立 systemd 单元中运行，切换过程中重启 HarborDesk 也不会中断。'}
          </pre>
        </div>
      </section>

      <SystemPlan/>
      {/* Card 2: Generations, nvd Diff, Rollback & GC */}
      <section className="rounded-[14px] hd-card p-5 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-sm font-semibold m-0 flex items-center gap-2">
              <History className="w-4 h-4 text-[var(--accent)]" />
              系统世代与一键回滚
            </h2>
            <p className="text-[11.5px] text-[var(--fg-3)] m-0 mt-0.5">
              回滚仅恢复操作系统与软件包版本，不回滚 HarborDesk 数据库或容器数据
            </p>
          </div>
          <button
            type="button"
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            disabled={actionsDisabled}
            onClick={() => {
              setConfirmText('');
              setModalError('');
              setGcOpen(true);
            }}
          >
            <Trash2 className="w-3.5 h-3.5" /> 清理旧世代 (GC)
          </button>
        </div>

        <div className="overflow-x-auto">
          <table className="w-full text-xs border-collapse">
            <thead>
              <tr className="border-b border-[var(--border)] text-[11px] text-[var(--fg-3)] text-left">
                <th className="py-2 pr-3 font-medium">世代</th>
                <th className="py-2 pr-3 font-medium">状态</th>
                <th className="py-2 pr-3 font-medium">创建时间</th>
                <th className="py-2 pr-3 font-medium">版本 / 内核</th>
                <th className="py-2 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody>
              {(Array.isArray(overview?.generations) ? overview.generations : []).slice(0, 12).map((gen) => (
                <tr key={gen.number} className="border-b border-[var(--border)] last:border-b-0">
                  <td className="py-2.5 pr-3 font-mono-num font-semibold">#{gen.number}</td>
                  <td className="py-2.5 pr-3">
                    {gen.current ? (
                      <span className="px-2 py-0.5 rounded-full text-[11px] bg-[var(--success-soft)] text-[var(--success)] font-medium">
                        当前运行
                      </span>
                    ) : (
                      <span className="px-2 py-0.5 rounded-full text-[11px] bg-[var(--surface-2)] text-[var(--fg-3)]">
                        历史世代
                      </span>
                    )}
                  </td>
                  <td className="py-2.5 pr-3 font-mono-num text-[var(--fg-2)] whitespace-nowrap">
                    {formatGenDate(gen.date)}
                  </td>
                  <td className="py-2.5 pr-3 font-mono-num text-[var(--fg-2)] truncate max-w-xs">
                    {[gen.nixosVersion, gen.kernelVersion].filter(Boolean).join(' · ') || '—'}
                  </td>
                  <td className="py-2.5 text-right whitespace-nowrap">
                    {gen.current ? (
                      <span className="text-[11px] text-[var(--fg-3)]">当前世代</span>
                    ) : (
                      <div className="inline-flex items-center gap-1.5">
                        <button
                          type="button"
                          className={`inline-flex items-center gap-1 h-7 px-2.5 ${buttonClass}`}
                          disabled={diffBusy || !overview?.helperConnected}
                          onClick={() => void openDiff(gen.number)}
                        >
                          <GitCompare className="w-3 h-3" /> 对比差异
                        </button>
                        <button
                          type="button"
                          className="inline-flex items-center justify-center h-7 px-2.5 rounded-lg border border-[var(--accent)]/40 text-[var(--accent)] hover:bg-[var(--accent-soft)] text-[11.5px] leading-none font-medium disabled:opacity-40 cursor-pointer transition-colors"
                          disabled={actionsDisabled}
                          onClick={() => {
                            setConfirmText('');
                            setModalError('');
                            setRollbackGen(gen.number);
                          }}
                        >
                          回滚至此世代
                        </button>
                      </div>
                    )}
                  </td>
                </tr>
              ))}
              {!loading && (!Array.isArray(overview?.generations) || overview.generations.length === 0) && (
                <tr>
                  <td colSpan={5} className="py-6 text-center text-[var(--fg-3)]">
                    未读取到系统世代记录
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>

      {/* Switch confirmation modal */}
      {switchModal && (
        <Modal
          title={switchModal.title}
          onClose={() => { if (!busy) { setSwitchModal(null); setModalError(''); } }}
          footer={
            <>
              <button type="button" className={buttonClass} disabled={busy} onClick={() => { setSwitchModal(null); setModalError(''); }}>取消</button>
              <button
                type="button"
                className="rounded-[10px] px-4 py-2 hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
                disabled={busy || confirmText !== 'SWITCH'}
                onClick={() => void runUpgrade(switchModal.mode, confirmText, true)}
              >
                {busy ? '正在提交…' : '确认执行'}
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            <p className="text-[var(--fg-2)] m-0">{switchModal.desc}</p>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium">请输入 <code className="font-mono">SWITCH</code> 确认切换</span>
              <input
                className={`${fieldClass} h-9 font-mono`}
                value={confirmText}
                onChange={(e) => setConfirmText(e.target.value)}
                placeholder="SWITCH"
              />
            </label>
            {modalError && (
              <p role="alert" className="m-0 text-[var(--danger)]">{modalError}</p>
            )}
          </div>
        </Modal>
      )}

      {/* Rollback confirmation modal */}
      {rollbackGen != null && (
        <Modal
          title={`回滚至系统世代 #${rollbackGen}`}
          onClose={() => { if (!busy) { setRollbackGen(null); setModalError(''); } }}
          footer={
            <>
              <button type="button" className={buttonClass} disabled={busy} onClick={() => { setRollbackGen(null); setModalError(''); }}>取消</button>
              <button
                type="button"
                className="rounded-[10px] px-4 py-2 hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
                disabled={busy || confirmText !== 'ROLLBACK'}
                onClick={() => void submitRollback()}
              >
                {busy ? '正在提交…' : '确认回滚'}
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            <p className="text-[var(--fg-2)] m-0">
              将把 NixOS 切换回世代 <strong>#{rollbackGen}</strong> 并激活对应配置。此操作不会回滚业务数据库或容器数据。
            </p>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium">请输入 <code className="font-mono">ROLLBACK</code> 确认回滚</span>
              <input
                className={`${fieldClass} h-9 font-mono`}
                value={confirmText}
                onChange={(e) => setConfirmText(e.target.value)}
                placeholder="ROLLBACK"
              />
            </label>
            {modalError && (
              <p role="alert" className="m-0 text-[var(--danger)]">{modalError}</p>
            )}
          </div>
        </Modal>
      )}

      {/* GC confirmation modal */}
      {gcOpen && (
        <Modal
          title="清理旧世代与 Nix Store 缓存"
          onClose={() => { if (!busy) { setGcOpen(false); setModalError(''); } }}
          footer={
            <>
              <button type="button" className={buttonClass} disabled={busy} onClick={() => { setGcOpen(false); setModalError(''); }}>取消</button>
              <button
                type="button"
                className="rounded-[10px] px-4 py-2 hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
                disabled={busy || confirmText !== 'GC'}
                onClick={() => void submitGC()}
              >
                {busy ? '正在提交…' : '开始清理'}
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            <p className="text-[var(--fg-2)] m-0">
              将运行 <code className="font-mono">nix-collect-garbage --delete-older-than {gcDays}d</code> 并刷新启动项。当前运行世代不会被删除。
            </p>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium">保留天数（1–365）</span>
              <input
                type="number"
                min={1}
                max={365}
                className={`${fieldClass} h-9 font-mono-num`}
                value={gcDaysInput}
                onChange={(e) => setGcDaysInput(e.target.value)}
                onBlur={() => setGcDaysInput(String(clampGcDays(gcDaysInput)))}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium">请输入 <code className="font-mono">GC</code> 确认清理</span>
              <input
                className={`${fieldClass} h-9 font-mono`}
                value={confirmText}
                onChange={(e) => setConfirmText(e.target.value)}
                placeholder="GC"
              />
            </label>
            {modalError && (
              <p role="alert" className="m-0 text-[var(--danger)]">{modalError}</p>
            )}
          </div>
        </Modal>
      )}

      {/* Channel / Major upgrade modal */}
      {channelOpen && (
        <Modal
          title="切换 NixOS 通道 / 大版本升级"
          onClose={() => { if (!busy) { setChannelOpen(false); setModalError(''); } }}
          footer={
            <>
              <button type="button" className={buttonClass} disabled={busy} onClick={() => { setChannelOpen(false); setModalError(''); }}>取消</button>
              <button
                type="button"
                className={buttonClass}
                disabled={busy || !validChannel}
                onClick={() => void runUpgrade('set_channel_build', undefined, true, targetChannel.trim())}
              >
                {busy ? '正在提交…' : '仅预构建预览'}
              </button>
              <button
                type="button"
                className="rounded-[10px] px-4 py-2 hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
                disabled={busy || !validChannel || !channelSwitchNow || confirmText !== 'SWITCH'}
                onClick={() => void runUpgrade('set_channel', 'SWITCH', true, targetChannel.trim())}
              >
                {busy ? '正在提交…' : '更新并切换系统'}
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            <p className="text-[var(--fg-2)] m-0 leading-relaxed">
              通过修改 <code className="font-mono">nixos/flake.nix</code> 的 <code className="font-mono">nixpkgs</code> 分支实现小版本跟踪或大版本升级。数据盘与 <code className="font-mono">system.stateVersion</code> 保持不变；若预构建或切换失败，会自动恢复原 <code className="font-mono">flake.nix</code> 与 <code className="font-mono">flake.lock</code>。
            </p>
            <div className="flex flex-wrap gap-1.5">
              {channelPresets.map((preset) => (
                <button
                  key={preset}
                  type="button"
                  className={`px-2.5 py-1 rounded-full border text-[11px] font-mono cursor-pointer ${
                    targetChannel === preset
                      ? 'border-[var(--selected-border)] bg-[var(--accent-soft)] text-[var(--accent)]'
                      : 'border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]'
                  }`}
                  onClick={() => setTargetChannel(preset)}
                >
                  {preset}
                </button>
              ))}
            </div>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium">目标通道（仅允许 <code className="font-mono">nixos-YY.05</code> / <code className="font-mono">nixos-YY.11</code> / <code className="font-mono">nixos-unstable</code>）</span>
              <input
                className={`${fieldClass} h-9 font-mono`}
                value={targetChannel}
                onChange={(e) => setTargetChannel(e.target.value)}
                placeholder={currentChannel || channelPresets[0]}
              />
            </label>
            {!validChannel && targetChannel.trim() !== '' && (
              <p className="m-0 text-[var(--danger)] text-[11px]">通道格式无效。</p>
            )}
            {isChannelChange && (
              <div className="rounded-xl border border-[var(--warning)]/35 bg-[var(--warning-soft)] px-3 py-2 text-[11.5px] text-[var(--warning)] flex items-start gap-2">
                <AlertTriangle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                <span className="leading-relaxed">
                  正在从 <code className="font-mono">{currentChannel}</code> 切换至{' '}
                  <code className="font-mono">{targetChannel.trim()}</code>，建议先点击「仅预构建预览」并确认{' '}
                  <code className="font-mono">system.stateVersion</code>、可用磁盘空间、
                  <code className="font-mono">lecoo-ec-hwmon</code> 与{' '}
                  <code className="font-mono">go.overrideAttrs</code> 预检项。
                </span>
              </div>
            )}
            <label className="flex items-center gap-2 text-[var(--fg-2)] cursor-pointer select-none">
              <input
                type="checkbox"
                checked={channelSwitchNow}
                onChange={(e) => setChannelSwitchNow(e.target.checked)}
              />
              <span>预构建通过后直接切换生效（建议大版本升级前先备份配置或先点「仅预构建预览」）</span>
            </label>
            {channelSwitchNow && (
              <label className="flex flex-col gap-1.5">
                <span className="font-medium">请输入 <code className="font-mono">SWITCH</code> 确认切换</span>
                <input
                  className={`${fieldClass} h-9 font-mono`}
                  value={confirmText}
                  onChange={(e) => setConfirmText(e.target.value)}
                  placeholder="SWITCH"
                />
              </label>
            )}
            {modalError && (
              <p role="alert" className="m-0 text-[var(--danger)]">{modalError}</p>
            )}
          </div>
        </Modal>
      )}

      {/* nvd Diff modal */}
      {diffResult && (
        <Modal
          title={`世代差异对比（#${diffResult.from} → #${diffResult.to} · ${diffResult.tool}）`}
          onClose={() => setDiffResult(null)}
          footer={
            <button type="button" className={buttonClass} onClick={() => setDiffResult(null)}>关闭</button>
          }
        >
          <pre
            className="rounded-xl p-3.5 text-[11.5px] leading-relaxed font-mono overflow-auto max-h-96 m-0 whitespace-pre-wrap break-all"
            style={{ background: 'var(--code-bg)', color: 'var(--code-fg)' }}
          >
            {diffResult.output}
          </pre>
        </Modal>
      )}

    </div>
  );
}
