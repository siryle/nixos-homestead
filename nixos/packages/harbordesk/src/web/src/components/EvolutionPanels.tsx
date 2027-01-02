import { useCallback, useEffect, useState } from 'react';
import { request } from '../api';
import { formatBytes, formatTime } from '../lib/format';
import { buttonClass as btn, fieldClass as field } from './ManagementUI';
import { Modal } from './Modal';
import { call, card, line } from './PersonalCenter';

/* ===================== Item 6: Memory & OOM Governance ===================== */

type ContainerMemAdvice = {
  name: string;
  stack?: string;
  state: string;
  usageBytes: number;
  limitBytes: number;
  recommendedMiB: number;
  cpuPerc?: string;
  memPerc: number;
  oomKilled: boolean;
  restartCount: number;
  unlimited: boolean;
  risk: 'ok' | 'warn' | 'critical';
};

type GovernanceReport = {
  hostTotalBytes: number;
  hostAvailBytes: number;
  hostUsedBytes: number;
  hostSwapTotalBytes: number;
  hostSwapUsedBytes: number;
  pressureSomeAvg10: number;
  pressureFullAvg10: number;
  runningContainers: number;
  unlimitedCount: number;
  oomKilledCount: number;
  sumUsageBytes: number;
  sumLimitBytes: number;
  overcommitPct: number;
  containers: ContainerMemAdvice[];
  oomEvents: string[];
  recommendations: string[];
  throttlePolicy: { bgNice: boolean; bgCpuQuota: number; bgMemMiB: number };
  throttleCapability: {
    systemdUserScope: boolean;
    niceAvailable: boolean;
    ioniceAvailable: boolean;
  };
};

export function MemoryGovernanceCard() {
  const [data, setData] = useState<GovernanceReport | null>(null);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    setBusy(true);
    try {
      setData(await call<GovernanceReport>('governance'));
      setErr('');
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <section className={card}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <b>内存预算治理与 OOM 归因</b>
        <button type="button" className={btn} disabled={busy} onClick={() => void load()}>
          {busy ? '分析中…' : '刷新分析'}
        </button>
      </div>
      {err && <p className="text-[var(--danger)] m-0">{err}</p>}
      {data && (
        <div className="grid gap-3">
          <div className="grid grid-cols-2 lg:grid-cols-4 gap-2">
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/70 p-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">宿主机内存余量</div>
              <div className="text-sm font-semibold font-mono-num">
                {formatBytes(data.hostAvailBytes)} / {formatBytes(data.hostTotalBytes)}
              </div>
              <div className="text-[10.5px] text-[var(--fg-3)]">
                Swap {formatBytes(data.hostSwapUsedBytes)} / {formatBytes(data.hostSwapTotalBytes)}
              </div>
            </div>
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/70 p-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">无上限容器 / 运行数</div>
              <div className="text-sm font-semibold font-mono-num">
                {data.unlimitedCount} / {data.runningContainers}
              </div>
              <div className="text-[10.5px] text-[var(--fg-3)]">
                已设上限总和占比 {data.overcommitPct.toFixed(1)}%
              </div>
            </div>
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/70 p-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">OOM 终止容器</div>
              <div
                className={`text-sm font-semibold font-mono-num ${
                  data.oomKilledCount > 0 ? 'text-[var(--danger)]' : 'text-[var(--success)]'
                }`}
              >
                {data.oomKilledCount} 个
              </div>
              <div className="text-[10.5px] text-[var(--fg-3)]">
                PSI some {data.pressureSomeAvg10.toFixed(1)}% · full {data.pressureFullAvg10.toFixed(1)}%
              </div>
            </div>
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/70 p-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">后台限流状态</div>
              <div className="text-sm font-semibold font-mono-num">
                {data.throttlePolicy.bgNice ||
                data.throttlePolicy.bgCpuQuota > 0 ||
                data.throttlePolicy.bgMemMiB > 0
                  ? '已启用'
                  : '未启用'}
              </div>
              <div className="text-[10.5px] text-[var(--fg-3)]">
                CPU {data.throttlePolicy.bgCpuQuota || '不限'}% · 内存{' '}
                {data.throttlePolicy.bgMemMiB || '不限'} MiB
              </div>
            </div>
          </div>

          {data.recommendations.length > 0 && (
            <div className="rounded-lg border border-[var(--warning)]/35 bg-[var(--warning-soft)]/30 p-2.5 space-y-1">
              {data.recommendations.map((rec, i) => (
                <p key={i} className="m-0">
                  • {rec}
                </p>
              ))}
            </div>
          )}

          {data.oomEvents.length > 0 && (
            <div className="rounded-lg border border-[var(--danger)]/35 bg-[var(--danger-soft)]/30 p-2.5 space-y-1 max-h-36 overflow-auto">
              <b className="text-[var(--danger)]">近期 OOM 事件归因</b>
              {data.oomEvents.map((ev, i) => (
                <p key={i} className="m-0 font-mono-num text-[11px] break-all">
                  {ev}
                </p>
              ))}
            </div>
          )}

          {data.containers.length > 0 && (
            <div className="overflow-auto max-h-60 rounded-lg border border-[var(--border)]">
              <table className="w-full text-left text-[11px]">
                <thead className="bg-[var(--surface-2)] text-[var(--fg-2)]">
                  <tr>
                    <th className="p-2">容器 / 应用栈</th>
                    <th className="p-2">实占内存</th>
                    <th className="p-2">配置上限</th>
                    <th className="p-2">建议 mem_limit</th>
                    <th className="p-2">状态</th>
                  </tr>
                </thead>
                <tbody>
                  {data.containers.slice(0, 15).map((c) => (
                    <tr key={c.name} className="border-t border-[var(--border)]">
                      <td className="p-2 font-mono-num">
                        {c.name}{' '}
                        {c.stack && <span className="text-[var(--fg-3)]">({c.stack})</span>}
                      </td>
                      <td className="p-2 font-mono-num">
                        {formatBytes(c.usageBytes)} ({c.memPerc.toFixed(1)}%)
                      </td>
                      <td className="p-2 font-mono-num">
                        {c.unlimited ? (
                          <span className="text-[var(--warning)]">无上限</span>
                        ) : (
                          formatBytes(c.limitBytes)
                        )}
                      </td>
                      <td className="p-2 font-mono-num">{c.recommendedMiB} MiB</td>
                      <td className="p-2">
                        {c.oomKilled ? (
                          <span className="text-[var(--danger)] font-semibold">OOM 终止</span>
                        ) : c.risk === 'warn' ? (
                          <span className="text-[var(--warning)]">需关注</span>
                        ) : (
                          <span className="text-[var(--success)]">正常</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </section>
  );
}

/* ===================== Item 6: Stack Revisions Diff & Rollback ===================== */

type StackRev = {
  id: string;
  createdAt: string;
  reason: string;
  description?: string;
  composeSha256: string;
  envSha256: string;
  envKeys: number;
  composeLines: number;
};

type StackRevDiff = {
  stack: string;
  revisionId: string;
  createdAt: string;
  reason: string;
  composeDiff: string[] | null;
  envChanges: string[] | null;
  same: boolean;
};

export function StackRevisionsPanel({
  stackName,
  onRolledBack,
  onToast,
}: {
  stackName: string;
  onRolledBack: (next: { compose: string; env: string; description: string }) => void;
  onToast: (msg: string) => void;
}) {
  const [revs, setRevs] = useState<StackRev[]>([]);
  const [diff, setDiff] = useState<StackRevDiff | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  const load = useCallback(async () => {
    setBusy(true);
    try {
      const list = await request<StackRev[]>(
        `/api/docker/stacks/${encodeURIComponent(stackName)}/revisions`,
      );
      setRevs(list || []);
      setErr('');
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }, [stackName]);

  useEffect(() => {
    void load();
  }, [load]);

  async function showDiff(id: string) {
    setBusy(true);
    try {
      const d = await request<StackRevDiff>(
        `/api/docker/stacks/${encodeURIComponent(stackName)}/revisions/${encodeURIComponent(id)}/diff`,
      );
      setDiff(d);
      setErr('');
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  async function rollback(id: string) {
    if (!confirm(`确认将 ${stackName} 的 Compose 与 .env 回滚到版本 ${id}？（回滚前自动保留当前快照，不会自动重启容器）`))
      return;
    setBusy(true);
    try {
      const res = await request<{
        ok: boolean;
        compose: string;
        env: string;
        description: string;
      }>(
        `/api/docker/stacks/${encodeURIComponent(stackName)}/revisions/${encodeURIComponent(id)}/rollback`,
        { method: 'POST', body: JSON.stringify({ confirm: stackName }) },
      );
      onRolledBack({
        compose: res.compose,
        env: res.env,
        description: res.description,
      });
      onToast(`已将 ${stackName} 配置回滚至版本 ${id}，可核对后重新部署`);
      setDiff(null);
      await load();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-3 text-xs">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[var(--fg-2)]">
          每次创建、编辑或回滚自动留存不可变快照（最多 30 版）；.env 差异对比仅展示脱敏键名
        </span>
        <button type="button" className={btn} disabled={busy} onClick={() => void load()}>
          刷新
        </button>
      </div>
      {err && <p className="text-[var(--danger)] m-0">{err}</p>}
      {revs.length === 0 ? (
        <p className="text-[var(--fg-3)] py-6 text-center">
          暂无历史版本，保存编辑后将自动记录。
        </p>
      ) : (
        <div className="rounded-xl border border-[var(--border)] overflow-hidden">
          {revs.map((r, i) => (
            <div
              key={r.id}
              className={`flex flex-wrap items-center justify-between gap-2 px-3 py-2.5 ${
                i > 0 ? 'border-t border-[var(--border)]' : ''
              }`}
            >
              <div className="min-w-0">
                <div className="font-semibold font-mono-num">
                  {r.id} · {r.reason}
                </div>
                <div className="text-[11px] text-[var(--fg-3)] font-mono-num">
                  {formatTime(r.createdAt)} · Compose {r.composeLines} 行 · .env {r.envKeys} 项
                </div>
              </div>
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  className={btn}
                  disabled={busy}
                  onClick={() => void showDiff(r.id)}
                >
                  对比当前
                </button>
                <button
                  type="button"
                  className={btn}
                  disabled={busy}
                  onClick={() => void rollback(r.id)}
                >
                  回滚此版
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {diff && (
        <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)] p-3 space-y-2">
          <div className="flex items-center justify-between">
            <b>
              版本 {diff.revisionId} 与当前配置差异（恢复该版将产生以下变更）
            </b>
            <button type="button" className={btn} onClick={() => setDiff(null)}>
              收起
            </button>
          </div>
          {diff.same ? (
            <p className="text-[var(--success)] m-0">与当前配置完全一致。</p>
          ) : (
            <>
              {diff.composeDiff && diff.composeDiff.length > 0 && (
                <pre className="m-0 p-2.5 rounded-lg bg-[var(--code-bg)] text-[var(--code-fg)] overflow-auto max-h-56 text-[11px] font-mono-num">
                  {diff.composeDiff.map((l, idx) => (
                    <div
                      key={idx}
                      className={
                        l.startsWith('+')
                          ? 'text-emerald-400'
                          : l.startsWith('-')
                            ? 'text-rose-400'
                            : ''
                      }
                    >
                      {l}
                    </div>
                  ))}
                </pre>
              )}
              {diff.envChanges && diff.envChanges.length > 0 && (
                <div className="space-y-1">
                  <div className="text-[11px] text-[var(--fg-2)]">.env 变更（已脱敏）：</div>
                  <pre className="m-0 p-2 rounded-lg bg-[var(--surface)] border border-[var(--border)] text-[11px] font-mono-num">
                    {diff.envChanges.join('\n')}
                  </pre>
                </div>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}

/* ===================== Item 1: Hot / Layered / Encrypted Export Modal ===================== */

export function HotBundleExportModal({
  stackName,
  onClose,
  onSubmit,
}: {
  stackName: string;
  onClose: () => void;
  onSubmit: (opts: {
    hot: boolean;
    sqlDump: boolean;
    images: boolean;
    excludePaths: string[];
    maxMountMiB: number;
    passphrase: string;
  }) => Promise<void>;
}) {
  const [hot, setHot] = useState(true);
  const [sqlDump, setSqlDump] = useState(true);
  const [images, setImages] = useState(false);
  const [excludes, setExcludes] = useState('/media, /downloads, /photos');
  const [maxMiB, setMaxMiB] = useState(512);
  const [passphrase, setPassphrase] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  async function go() {
    if (passphrase && passphrase.length < 6) {
      setErr('加密口令至少需要 6 个字符（留空则不加密）');
      return;
    }
    setBusy(true);
    setErr('');
    try {
      await onSubmit({
        hot,
        sqlDump,
        images,
        excludePaths: excludes
          .split(',')
          .map((x) => x.trim())
          .filter(Boolean),
        maxMountMiB: Math.max(0, maxMiB),
        passphrase,
      });
      onClose();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal title={`在线分层 / 加密导出 · ${stackName}`} onClose={onClose}>
      <div className="grid gap-3 text-xs">
        <p className="text-[var(--fg-2)] m-0">
          适合 Vaultwarden、Gitea、Trilium、Immich 等有状态应用：保持容器运行，对 SQLite 执行在线一致性快照，对 Postgres/MySQL/MariaDB 执行逻辑导出，大体积媒体目录按阈值分层交由 Restic 保护。
        </p>
        <label className={line}>
          <input type="checkbox" checked={hot} onChange={(e) => setHot(e.target.checked)} />
          在线不停机模式（Hot）：不停止运行中容器
        </label>
        <label className={line}>
          <input type="checkbox" checked={sqlDump} onChange={(e) => setSqlDump(e.target.checked)} />
          数据库一致性导出（PostgreSQL / MySQL / MariaDB / SQLite 在线快照）
        </label>
        <label className={line}>
          <input type="checkbox" checked={images} onChange={(e) => setImages(e.target.checked)} />
          附带容器镜像归档（images.tar，体积较大）
        </label>
        <label className="grid gap-1">
          <span>分层跳过大目录阈值（MiB，0 表示不限）</span>
          <input
            type="number"
            min={0}
            max={1048576}
            className={field}
            value={maxMiB}
            onChange={(e) => setMaxMiB(Number(e.target.value))}
          />
        </label>
        <label className="grid gap-1">
          <span>排除挂载路径关键字（英文逗号分隔）</span>
          <input
            className={field}
            value={excludes}
            onChange={(e) => setExcludes(e.target.value)}
            placeholder="/media, /photos, /cache"
          />
        </label>
        <label className="grid gap-1">
          <span>AES-256-GCM 加密口令（推荐填写，至少 6 位；留空则明文 .zip）</span>
          <input
            type="password"
            className={field}
            value={passphrase}
            onChange={(e) => setPassphrase(e.target.value)}
            placeholder="留空不加密，填写则生成 .hdb 认证加密包"
          />
        </label>
        {err && <p className="text-[var(--danger)] m-0">{err}</p>}
        <div className="flex justify-end gap-2">
          <button type="button" className={btn} onClick={onClose}>
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            className="h-8 px-3.5 rounded-lg bg-[var(--accent-btn)] text-white text-xs font-semibold cursor-pointer"
            onClick={() => void go()}
          >
            {busy ? '提交中…' : '开始导出'}
          </button>
        </div>
      </div>
    </Modal>
  );
}

/* ===================== Item 8: SnapRAID + Cross-Disk Directory Migration ===================== */

type SnapRAIDInfo = {
  installed: boolean;
  configured: boolean;
  parityFiles: string[];
  contentFiles: string[];
  dataDisks: Record<string, string>;
  excludes: string[];
  lastOperation?: string;
  lastOk?: boolean;
  lastSummary?: string;
  lastUpdatedAt?: string;
  timers: string[];
  suggestedNixExpr: string;
};

type MigrationImpact = {
  kind: string;
  name: string;
  detail: string;
  running?: boolean;
};

type MigrationPlan = {
  source: string;
  destParent: string;
  destPath: string;
  sourceDisks: string[];
  destDisks: string[];
  files: number;
  bytes: number;
  destFreeBytes: number;
  activeWriters: boolean;
  impacts: MigrationImpact[];
  checklist: string[];
  confirmation: string;
};

type MigrationResult = {
  source: string;
  destPath: string;
  copiedFiles: number;
  copiedBytes: number;
  verifiedHash: boolean;
  checklist: string[];
};

export function DiskEvolutionPanel({ onToast }: { onToast: (msg: string) => void }) {
  const [snap, setSnap] = useState<SnapRAIDInfo | null>(null);
  const [src, setSrc] = useState('');
  const [dst, setDst] = useState('/srv/data-ssd/files');
  const [plan, setPlan] = useState<MigrationPlan | null>(null);
  const [allowActive, setAllowActive] = useState(false);
  const [result, setResult] = useState<MigrationResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  const loadSnap = useCallback(async () => {
    try {
      setSnap(await call<SnapRAIDInfo>('snapraid'));
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  }, []);

  useEffect(() => {
    void loadSnap();
  }, [loadSnap]);

  async function preflight() {
    setBusy(true);
    setErr('');
    setResult(null);
    try {
      const p = await call<MigrationPlan>('migratePreflight', { Path: src, Target: dst });
      setPlan(p);
    } catch (e) {
      setPlan(null);
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  async function executeCopy() {
    if (!plan) return;
    if (
      !confirm(
        `确认执行逐文件 SHA-256 校验拷贝？\n源：${plan.source}\n目标：${plan.destPath}\n（原目录保持不变，不自动修改 Compose 或 SMB 配置）`,
      )
    )
      return;
    setBusy(true);
    setErr('');
    try {
      const r = await call<MigrationResult>('migrateCopy', {
        Path: plan.source,
        Target: plan.destParent,
        Query: plan.confirmation,
        Recursive: allowActive,
      });
      setResult(r);
      onToast(`已完成校验拷贝 ${r.copiedFiles} 个文件至 ${r.destPath}`);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-4 text-xs">
      <section className={card}>
        <div className="flex items-center justify-between gap-2">
          <b>SnapRAID 校验阵列状态（NixOS 声明式托管）</b>
          <button type="button" className={btn} onClick={() => void loadSnap()}>
            刷新
          </button>
        </div>
        {snap ? (
          <div className="grid gap-2">
            <p className="m-0">
              工具状态：{snap.installed ? '已安装 snapraid' : '未启用（需在 NixOS 开启 homestead.snapraid）'} · 配置：
              {snap.configured ? '已配置 /etc/snapraid.conf' : '未配置（当前保持双盘独立 XFS）'}
            </p>
            {snap.lastSummary && (
              <p className="m-0 text-[var(--fg-2)]">
                最近记录（{snap.lastOperation || '—'}）：{snap.lastSummary}
                {snap.lastUpdatedAt ? ` · ${formatTime(snap.lastUpdatedAt)}` : ''}
              </p>
            )}
            {snap.configured && (
              <div className="grid gap-1 font-mono-num text-[11px] bg-[var(--surface-2)] p-2.5 rounded-lg">
                <div>校验文件：{snap.parityFiles.join('、') || '—'}</div>
                <div>
                  数据盘：
                  {Object.entries(snap.dataDisks)
                    .map(([k, v]) => `${k}=${v}`)
                    .join(' · ') || '—'}
                </div>
                {snap.timers.length > 0 && <div>定时任务：{snap.timers.join('；')}</div>}
              </div>
            )}
            {!snap.configured && (
              <details className="rounded-lg border border-[var(--border)] p-2.5 bg-[var(--surface-2)]/50">
                <summary className="cursor-pointer font-medium">
                  未来加盘启用 SnapRAID：复制 NixOS 声明式配置片段
                </summary>
                <pre className="mt-2 mb-1 p-2 rounded bg-[var(--code-bg)] text-[var(--code-fg)] overflow-auto text-[11px]">
                  {snap.suggestedNixExpr}
                </pre>
                <button
                  type="button"
                  className={btn}
                  onClick={() => {
                    void navigator.clipboard?.writeText(snap.suggestedNixExpr);
                    onToast('已复制 NixOS SnapRAID 配置片段');
                  }}
                >
                  复制配置
                </button>
              </details>
            )}
          </div>
        ) : (
          <p className="m-0 text-[var(--fg-3)]">加载中…</p>
        )}
      </section>

      <section className={card}>
        <b>跨物理盘目录迁移预检与校验拷贝</b>
        <p className="m-0 text-[var(--fg-2)]">
          自动识别受影响的 Docker 绑定挂载、Compose 栈、SMB 共享、文件空间挂载与备份任务，仅允许拷贝至不同物理磁盘的新目录，并对每个文件执行 SHA-256 逐一校验。
        </p>
        <div className="grid grid-cols-1 md:grid-cols-2 gap-2">
          <label className="grid gap-1">
            <span>源目录绝对路径</span>
            <input
              className={field}
              placeholder="例如 /srv/storage/appdata/demo"
              value={src}
              onChange={(e) => {
                setSrc(e.target.value);
                setPlan(null);
              }}
            />
          </label>
          <label className="grid gap-1">
            <span>目标父目录（必须位于另一块物理盘）</span>
            <input
              className={field}
              placeholder="例如 /srv/data-ssd/files"
              value={dst}
              onChange={(e) => {
                setDst(e.target.value);
                setPlan(null);
              }}
            />
          </label>
        </div>
        <div className={line}>
          <button
            type="button"
            className={btn}
            disabled={busy || !src.trim() || !dst.trim()}
            onClick={() => void preflight()}
          >
            {busy ? '扫描中…' : '1. 影响面预检'}
          </button>
          {plan && (
            <button
              type="button"
              disabled={busy || (plan.activeWriters && !allowActive)}
              className="h-8 px-3 rounded-lg bg-[var(--accent-btn)] text-white text-xs font-semibold cursor-pointer disabled:opacity-45"
              onClick={() => void executeCopy()}
            >
              2. 执行 SHA-256 校验拷贝
            </button>
          )}
        </div>
        {err && <p className="text-[var(--danger)] m-0">{err}</p>}

        {plan && (
          <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/60 p-3 space-y-2">
            <div className="font-semibold">
              {plan.source}（{plan.sourceDisks.join(',') || '?'}）→ {plan.destPath}（
              {plan.destDisks.join(',') || '?'}）
            </div>
            <div>
              共 {plan.files} 个文件 · {formatBytes(plan.bytes)} · 目标盘剩余{' '}
              {formatBytes(plan.destFreeBytes)}
            </div>
            {plan.activeWriters && (
              <div className="rounded border border-[var(--warning)]/40 bg-[var(--warning-soft)]/30 p-2 space-y-1">
                <div className="text-[var(--warning)] font-semibold">
                  检测到运行中容器正在挂载该目录，强烈建议先停止对应容器再拷贝。
                </div>
                <label className={line}>
                  <input
                    type="checkbox"
                    checked={allowActive}
                    onChange={(e) => setAllowActive(e.target.checked)}
                  />
                  我确认该目录当前无写入，允许只读方式执行拷贝
                </label>
              </div>
            )}
            <div>
              <b>受影响引用（{plan.impacts.length} 处）</b>
              {plan.impacts.length === 0 ? (
                <p className="m-0 text-[var(--fg-3)]">未发现 Docker/SMB/挂载/备份引用。</p>
              ) : (
                <ul className="m-0 pl-4 space-y-0.5">
                  {plan.impacts.map((imp, i) => (
                    <li key={i}>
                      [{imp.kind}] <b>{imp.name}</b>：{imp.detail}
                    </li>
                  ))}
                </ul>
              )}
            </div>
            <div className="text-[var(--fg-2)] space-y-0.5">
              {plan.checklist.map((step, i) => (
                <div key={i}>{step}</div>
              ))}
            </div>
          </div>
        )}

        {result && (
          <div className="rounded-lg border border-[var(--success)]/40 bg-[var(--success-soft)]/25 p-3 space-y-1">
            <b className="text-[var(--success)]">
              校验拷贝完成：{result.copiedFiles} 个文件（{formatBytes(result.copiedBytes)}），全部 SHA-256 一致
            </b>
            <div>目标路径：{result.destPath}（原目录保留未删）</div>
          </div>
        )}
      </section>
    </div>
  );
}
