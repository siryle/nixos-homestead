import { useCallback, useEffect, useState } from 'react';
import {
  AlertTriangle,
  ArrowUpCircle,
  CheckCircle2,
  GitBranch,
  GitCompare,
  History,
  Loader2,
  Power,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  Trash2,
} from 'lucide-react';
import {
  diffSystemGenerations,
  fetchSystemJob,
  fetchSystemOverview,
  sendSystemPower,
  startSystemGC,
  startSystemRollback,
  startSystemUpgrade,
  type HostSystemDiffResult,
  type HostSystemJobState,
  type HostSystemOverview,
  type HostUpgradeMode,
} from '../hostApi';
import { formatBytes } from '../lib/format';
import { buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';
import { RestartWorkbenchButton } from './RestartWorkbenchButton';

interface SystemUpdateViewProps {
  onToast: (msg: string) => void;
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

export function SystemUpdateView({ onToast }: SystemUpdateViewProps) {
  const [overview, setOverview] = useState<HostSystemOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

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
  const [gcDays, setGcDays] = useState(30);

  const [powerModal, setPowerModal] = useState<'reboot' | 'poweroff' | null>(null);

  const load = useCallback(async () => {
    try {
      const data = await fetchSystemOverview();
      setOverview(data);
      setError('');
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const jobRunning = overview?.job?.status === 'running';
  const powerPending = Boolean(overview?.power?.pending);

  useEffect(() => {
    if (!jobRunning) return;
    const timer = window.setInterval(() => {
      void fetchSystemJob()
        .then((job) => {
          setOverview((prev) => (prev ? { ...prev, job } : prev));
          if (job.status !== 'running') {
            void load();
          }
        })
        .catch(() => {
          // Helper may briefly restart during nixos-rebuild switch; keep polling.
        });
    }, 2000);
    return () => window.clearInterval(timer);
  }, [jobRunning, load]);

  useEffect(() => {
    if (!powerPending) return;
    const timer = window.setInterval(() => {
      setOverview((prev) => {
        if (!prev?.power?.pending) return prev;
        const next = Math.max(0, (prev.power.remainingSec ?? 0) - 1);
        return { ...prev, power: { ...prev.power, remainingSec: next } };
      });
    }, 1000);
    return () => window.clearInterval(timer);
  }, [powerPending]);

  async function runUpgrade(mode: HostUpgradeMode, confirm?: string) {
    setBusy(true);
    setError('');
    try {
      const job = await startSystemUpgrade(mode, confirm);
      setOverview((prev) => (prev ? { ...prev, job } : prev));
      setSwitchModal(null);
      setConfirmText('');
      onToast(`已启动任务：${mode}`);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function openDiff(fromGen: number) {
    setDiffBusy(true);
    setError('');
    try {
      const res = await diffSystemGenerations(fromGen, 0);
      setDiffResult(res);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setDiffBusy(false);
    }
  }

  async function submitRollback() {
    if (rollbackGen == null) return;
    setBusy(true);
    setError('');
    try {
      const job = await startSystemRollback(rollbackGen, confirmText);
      setOverview((prev) => (prev ? { ...prev, job } : prev));
      setRollbackGen(null);
      setConfirmText('');
      onToast('已启动 NixOS 回滚任务');
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function submitGC() {
    setBusy(true);
    setError('');
    try {
      const job = await startSystemGC(gcDays, confirmText);
      setOverview((prev) => (prev ? { ...prev, job } : prev));
      setGcOpen(false);
      setConfirmText('');
      onToast(`已启动旧世代清理（保留 ${gcDays} 天）`);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function submitPower(action: 'reboot' | 'poweroff' | 'cancel', confirm?: string) {
    setBusy(true);
    setError('');
    try {
      const power = await sendSystemPower(action, confirm);
      setOverview((prev) => (prev ? { ...prev, power } : prev));
      setPowerModal(null);
      setConfirmText('');
      onToast(
        action === 'cancel'
          ? '已取消电源操作'
          : action === 'reboot'
            ? '服务器将在 5 秒后重启'
            : '服务器将在 5 秒后关机',
      );
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  const actionsDisabled =
    busy || jobRunning || !overview?.helperConnected || !overview?.actionReady;
  const powerDisabled = busy || jobRunning || !overview?.helperConnected;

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

      {powerPending && overview?.power && (
        <div className="rounded-xl border border-[var(--danger)]/40 bg-[var(--danger-soft)] px-4 py-3 flex flex-wrap items-center justify-between gap-3 text-xs">
          <div className="flex items-center gap-2 text-[var(--danger)] font-medium">
            <AlertTriangle className="w-4 h-4 shrink-0" />
            <span>
              服务器将在 <strong className="font-mono-num">{overview.power.remainingSec ?? 0}</strong> 秒后
              {overview.power.action === 'poweroff' ? '关机' : '重启'}
            </span>
          </div>
          <button
            type="button"
            className={`h-8 ${buttonClass}`}
            disabled={busy}
            onClick={() => void submitPower('cancel')}
          >
            取消操作
          </button>
        </div>
      )}

      {/* Top status strip */}
      <section className="rounded-[14px] hd-card p-4 flex flex-wrap items-center justify-between gap-4">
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
          <button
            type="button"
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            disabled={powerDisabled}
            onClick={() => {
              setConfirmText('');
              setPowerModal('reboot');
            }}
          >
            <RotateCcw className="w-3.5 h-3.5" /> 重启服务器
          </button>
          <button
            type="button"
            className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] border border-[var(--danger)]/40 text-[var(--danger)] hover:bg-[var(--danger-soft)] text-xs font-medium disabled:opacity-40 cursor-pointer transition-colors"
            disabled={powerDisabled}
            onClick={() => {
              setConfirmText('');
              setPowerModal('poweroff');
            }}
          >
            <Power className="w-3.5 h-3.5" /> 关机
          </button>
        </div>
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
            className="h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer ml-auto"
            disabled={actionsDisabled || !overview?.git?.isRepo}
            onClick={() => {
              setConfirmText('');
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
              {(overview?.generations ?? []).slice(0, 12).map((gen) => (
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
                          className="h-7 px-2.5 rounded-lg border border-[var(--accent)]/40 text-[var(--accent)] hover:bg-[var(--accent-soft)] text-[11.5px] font-medium disabled:opacity-40 cursor-pointer transition-colors"
                          disabled={actionsDisabled}
                          onClick={() => {
                            setConfirmText('');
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
              {!loading && (!overview?.generations || overview.generations.length === 0) && (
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

      {/* Card 3: Power & Danger Zone */}
      <section className="rounded-[14px] hd-card p-5 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-sm font-semibold m-0 flex items-center gap-2">
            <ShieldAlert className="w-4 h-4 text-[var(--warning)]" />
            电源与危险操作
          </h2>
          {jobRunning && (
            <span className="px-2.5 py-0.5 rounded-full text-[11px] bg-[var(--warning-soft)] text-[var(--warning)] font-medium">
              升级任务执行期间已自动锁定关机与重启
            </span>
          )}
        </div>
        <div className="grid grid-cols-1 md:grid-cols-3 gap-3 text-xs">
          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/50 p-3.5 flex flex-col justify-between gap-3">
            <div>
              <div className="font-semibold">重启工作台</div>
              <p className="text-[11px] text-[var(--fg-3)] m-0 mt-1">
                仅重新加载 HarborDesk 进程，不影响 Docker 容器与系统服务。
              </p>
            </div>
            <div>
              <RestartWorkbenchButton />
            </div>
          </div>
          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/50 p-3.5 flex flex-col justify-between gap-3">
            <div>
              <div className="font-semibold">重启服务器</div>
              <p className="text-[11px] text-[var(--fg-3)] m-0 mt-1">
                延迟 5 秒后执行 systemctl reboot（期间可取消），需输入 REBOOT 确认。
              </p>
            </div>
            <div>
              <button
                type="button"
                className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
                disabled={powerDisabled}
                onClick={() => {
                  setConfirmText('');
                  setPowerModal('reboot');
                }}
              >
                <RotateCcw className="w-3.5 h-3.5" /> 重启服务器
              </button>
            </div>
          </div>
          <div className="rounded-xl border border-[var(--danger)]/25 bg-[var(--danger-soft)]/40 p-3.5 flex flex-col justify-between gap-3">
            <div>
              <div className="font-semibold text-[var(--danger)]">关闭服务器</div>
              <p className="text-[11px] text-[var(--fg-3)] m-0 mt-1">
                延迟 5 秒后安全关机（期间可取消），需输入 POWEROFF 确认。
              </p>
            </div>
            <div>
              <button
                type="button"
                className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] border border-[var(--danger)]/50 text-[var(--danger)] hover:bg-[var(--danger-soft)] text-xs font-medium disabled:opacity-40 cursor-pointer transition-colors"
                disabled={powerDisabled}
                onClick={() => {
                  setConfirmText('');
                  setPowerModal('poweroff');
                }}
              >
                <Power className="w-3.5 h-3.5" /> 关闭服务器
              </button>
            </div>
          </div>
        </div>
      </section>

      {/* Switch confirmation modal */}
      {switchModal && (
        <Modal
          title={switchModal.title}
          onClose={() => { if (!busy) setSwitchModal(null); }}
          footer={
            <>
              <button type="button" className={buttonClass} disabled={busy} onClick={() => setSwitchModal(null)}>取消</button>
              <button
                type="button"
                className="rounded-[10px] px-4 py-2 hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
                disabled={busy || confirmText !== 'SWITCH'}
                onClick={() => void runUpgrade(switchModal.mode, confirmText)}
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
          </div>
        </Modal>
      )}

      {/* Rollback confirmation modal */}
      {rollbackGen != null && (
        <Modal
          title={`回滚至系统世代 #${rollbackGen}`}
          onClose={() => { if (!busy) setRollbackGen(null); }}
          footer={
            <>
              <button type="button" className={buttonClass} disabled={busy} onClick={() => setRollbackGen(null)}>取消</button>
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
          </div>
        </Modal>
      )}

      {/* GC confirmation modal */}
      {gcOpen && (
        <Modal
          title="清理旧世代与 Nix Store 缓存"
          onClose={() => { if (!busy) setGcOpen(false); }}
          footer={
            <>
              <button type="button" className={buttonClass} disabled={busy} onClick={() => setGcOpen(false)}>取消</button>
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
                value={gcDays}
                onChange={(e) => setGcDays(Math.max(1, Math.min(365, Number(e.target.value) || 30)))}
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

      {/* Power confirmation modal */}
      {powerModal && (
        <Modal
          title={powerModal === 'poweroff' ? '确认关闭服务器' : '确认重启服务器'}
          onClose={() => { if (!busy) setPowerModal(null); }}
          footer={
            <>
              <button type="button" className={buttonClass} disabled={busy} onClick={() => setPowerModal(null)}>取消</button>
              <button
                type="button"
                className="rounded-[10px] px-4 py-2 bg-[var(--danger)] text-white text-xs font-semibold disabled:opacity-40 cursor-pointer"
                disabled={busy || confirmText !== (powerModal === 'poweroff' ? 'POWEROFF' : 'REBOOT')}
                onClick={() => void submitPower(powerModal, confirmText)}
              >
                {busy ? '正在提交…' : powerModal === 'poweroff' ? '确认关机' : '确认重启'}
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            <p className="text-[var(--fg-2)] m-0">
              {powerModal === 'poweroff'
                ? '确认后服务器将在 5 秒倒计时结束时安全关机，倒计时内可随时取消。'
                : '确认后服务器将在 5 秒倒计时结束时重启，期间所有容器与网络将短暂断开。'}
            </p>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium">
                请输入 <code className="font-mono">{powerModal === 'poweroff' ? 'POWEROFF' : 'REBOOT'}</code> 确认
              </span>
              <input
                className={`${fieldClass} h-9 font-mono`}
                value={confirmText}
                onChange={(e) => setConfirmText(e.target.value)}
                placeholder={powerModal === 'poweroff' ? 'POWEROFF' : 'REBOOT'}
              />
            </label>
          </div>
        </Modal>
      )}
    </div>
  );
}
