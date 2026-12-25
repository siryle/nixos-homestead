import { useCallback, useEffect, useState } from 'react';
import {
  Activity,
  HardDrive,
  Layers,
  Lock,
  Plus,
  RefreshCw,
  ShieldAlert,
} from 'lucide-react';
import {
  fetchDiskSMART,
  fetchDisksOverview,
  initDiskDryRun,
  initDiskExecute,
  mountManagedDisk,
  mountMergerFSPool,
  saveMergerFSPool,
  saveSMBShare,
  startDiskSelfTest,
  unmountManagedDisk,
  unmountMergerFSPool,
  type HostDiskDevice,
  type HostDiskInitPlan,
  type HostDiskOverview,
  type HostMergerFSPool,
  type HostSMARTDetail,
} from '../hostApi';
import { request } from '../api';
import { formatBytes } from '../lib/format';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';

type DiskTab = 'disks' | 'mounts' | 'init' | 'smart';

export function DisksView({ onToast }: { onToast: (msg: string) => void }) {
  const [tab, setTab] = useState<DiskTab>('disks');
  const [overview, setOverview] = useState<HostDiskOverview | null>(null);
  const [error, setError] = useState('');
  const [smartModal, setSmartModal] = useState<HostSMARTDetail | null>(null);
  const [smartLoading, setSmartLoading] = useState(false);

  // Init wizard state
  const [initDev, setInitDev] = useState('');
  const [initFS, setInitFS] = useState<'ext4' | 'xfs'>('xfs');
  const [initLabel, setInitLabel] = useState('');
  const [initMount, setInitMount] = useState('/srv/pools/data2');
  const [initPlan, setInitPlan] = useState<HostDiskInitPlan | null>(null);
  const [confirmName, setConfirmName] = useState('');
  const [linkFileShelf, setLinkFileShelf] = useState(true);
  const [linkSMB, setLinkSMB] = useState(false);
  const [linkSMBUser, setLinkSMBUser] = useState('sean');
  const [busy, setBusy] = useState(false);
  const [confirmState, setConfirmState] = useState<{
    title: string;
    message: string;
    label: string;
    danger?: boolean;
    onSubmit: () => Promise<void>;
  } | null>(null);

  // mergerfs modal state
  const [mergerOpen, setMergerOpen] = useState(false);
  const [editingPoolId, setEditingPoolId] = useState<string | undefined>();
  const [poolMountPoint, setPoolMountPoint] = useState('/srv/pools/merged');
  const [poolBranches, setPoolBranches] = useState<string[]>([]);
  const [poolCustomBranch, setPoolCustomBranch] = useState('');
  const [poolPolicy, setPoolPolicy] = useState('epmfs');
  const [poolMinFree, setPoolMinFree] = useState('4G');
  const [poolLinkFileShelf, setPoolLinkFileShelf] = useState(false);
  const [poolLinkSMB, setPoolLinkSMB] = useState(false);
  const [poolLinkSMBUser, setPoolLinkSMBUser] = useState('sean');

  const load = useCallback(async () => {
    try {
      const ov = await fetchDisksOverview();
      setOverview(ov);
      setError('');
      const idle = ov.disks.find((d) => d.idle && !d.protected);
      if (idle) setInitDev((cur) => cur || idle.path);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function openSMART(dev: HostDiskDevice) {
    setSmartLoading(true);
    try {
      const detail = await fetchDiskSMART(dev.path);
      setSmartModal(detail);
    } catch (e) {
      onToast(`读取 SMART 失败：${e instanceof Error ? e.message : String(e)}`);
    } finally {
      setSmartLoading(false);
    }
  }

  async function handleDryRun(e: React.FormEvent) {
    e.preventDefault();
    if (!initDev) return;
    setBusy(true);
    try {
      const plan = await initDiskDryRun({
        device: initDev,
        fsType: initFS,
        label: initLabel.trim(),
        mountPoint: initMount.trim(),
      });
      setInitPlan(plan);
      setConfirmName('');
    } catch (err) {
      onToast(`预演校验失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  async function handleExecuteInit() {
    if (!initPlan) return;
    setBusy(true);
    try {
      const res = await initDiskExecute({
        device: initPlan.device,
        fsType: initPlan.fsType as 'ext4' | 'xfs',
        label: initPlan.label,
        mountPoint: initPlan.mountPoint,
        confirmName: confirmName.trim(),
      });
      const notes: string[] = [];
      if (linkFileShelf) {
        try {
          await request('/api/admin/mounts', {
            method: 'POST',
            body: JSON.stringify({
              name: res.mount.name,
              kind: 'local',
              path: res.mount.mountPoint,
              readOnly: false,
              config: {},
            }),
          });
          notes.push('已加入文件空间挂载卷');
          window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
        } catch (mErr) {
          notes.push(`文件空间挂载失败：${mErr instanceof Error ? mErr.message : String(mErr)}`);
        }
      }
      if (linkSMB) {
        try {
          await saveSMBShare({
            name: res.mount.name,
            path: res.mount.mountPoint,
            readOnly: false,
            browseable: true,
            validUsers: [linkSMBUser.trim() || 'sean'],
            createMask: '0660',
            directoryMask: '0770',
          });
          notes.push('已创建文件共享');
        } catch (sErr) {
          notes.push(`文件共享创建失败：${sErr instanceof Error ? sErr.message : String(sErr)}`);
        }
      }
      setInitPlan(null);
      setConfirmName('');
      onToast(`已初始化并挂载 ${res.mount.mountPoint}${notes.length ? `（${notes.join('；')}）` : ''}`);
      setTab('mounts');
      await load();
    } catch (err) {
      onToast(`初始化失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  const disks = overview?.disks ?? [];
  const managedMounts = overview?.managedMounts ?? [];
  const mergerfsPools = overview?.mergerfsPools ?? [];
  const idleDisks = disks.filter((d) => d.idle && !d.protected);
  const protectedCount = disks.filter((d) => d.protected).length;
  const totalBytes = disks.reduce((acc, d) => acc + (d.sizeBytes || 0), 0);

  const candidateBranches = Array.from(
    new Set([
      ...managedMounts.map((m) => m.mountPoint),
      ...disks.flatMap((d) =>
        d.partitions
          .map((p) => p.mountPoint || '')
          .filter((mp) => mp.startsWith('/srv/pools/') || mp.startsWith('/mnt/')),
      ),
    ]),
  ).sort();

  function openNewMergerPool() {
    setEditingPoolId(undefined);
    setPoolMountPoint('/srv/pools/merged');
    setPoolBranches(candidateBranches.slice(0, 2));
    setPoolCustomBranch('');
    setPoolPolicy('epmfs');
    setPoolMinFree('4G');
    setPoolLinkFileShelf(false);
    setPoolLinkSMB(false);
    setMergerOpen(true);
  }

  function openEditMergerPool(pool: HostMergerFSPool) {
    setEditingPoolId(pool.id);
    setPoolMountPoint(pool.mountPoint);
    setPoolBranches(pool.branches);
    setPoolCustomBranch('');
    setPoolPolicy(pool.createPolicy || 'epmfs');
    setPoolMinFree(pool.minFreeSpace || '4G');
    setPoolLinkFileShelf(false);
    setPoolLinkSMB(false);
    setMergerOpen(true);
  }

  function togglePoolBranch(path: string) {
    setPoolBranches((prev) =>
      prev.includes(path) ? prev.filter((item) => item !== path) : [...prev, path],
    );
  }

  function addCustomBranch() {
    const cleaned = poolCustomBranch.trim();
    if (!cleaned) return;
    if (!poolBranches.includes(cleaned)) {
      setPoolBranches((prev) => [...prev, cleaned]);
    }
    setPoolCustomBranch('');
  }

  async function handleSaveMergerPool(e: React.FormEvent) {
    e.preventDefault();
    const extra = poolCustomBranch.trim();
    const branches = extra && !poolBranches.includes(extra)
      ? [...poolBranches, extra]
      : poolBranches;
    if (branches.length < 2) {
      onToast('请至少选择或添加 2 个不同的分支目录');
      return;
    }
    setBusy(true);
    try {
      const pool = await saveMergerFSPool({
        id: editingPoolId,
        branches,
        mountPoint: poolMountPoint.trim(),
        createPolicy: poolPolicy,
        minFreeSpace: poolMinFree.trim() || '4G',
        mountNow: true,
      });
      const notes: string[] = [];
      if (!editingPoolId && poolLinkFileShelf) {
        try {
          await request('/api/admin/mounts', {
            method: 'POST',
            body: JSON.stringify({
              name: pool.name,
              kind: 'local',
              path: pool.mountPoint,
              readOnly: false,
              config: {},
            }),
          });
          notes.push('已加入文件空间挂载卷');
          window.dispatchEvent(new Event('harbordesk:snapshot-refresh'));
        } catch (mErr) {
          notes.push(`文件空间挂载失败：${mErr instanceof Error ? mErr.message : String(mErr)}`);
        }
      }
      if (!editingPoolId && poolLinkSMB) {
        try {
          await saveSMBShare({
            name: pool.name,
            path: pool.mountPoint,
            readOnly: false,
            browseable: true,
            validUsers: [poolLinkSMBUser.trim() || 'sean'],
            createMask: '0660',
            directoryMask: '0770',
          });
          notes.push('已创建文件共享');
        } catch (sErr) {
          notes.push(`文件共享创建失败：${sErr instanceof Error ? sErr.message : String(sErr)}`);
        }
      }
      setMergerOpen(false);
      setPoolCustomBranch('');
      onToast(`已${editingPoolId ? '更新' : '创建'}并挂载 mergerfs 池 ${pool.mountPoint}${notes.length ? `（${notes.join('；')}）` : ''}`);
      await load();
    } catch (err) {
      onToast(`保存 mergerfs 池失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  }

  const sidebarItems = [
    { id: 'disks' as const, label: '物理磁盘', icon: HardDrive, count: disks.length },
    { id: 'mounts' as const, label: '分区与挂载', icon: ShieldAlert, count: managedMounts.length + mergerfsPools.length },
    { id: 'init' as const, label: '初始化新盘向导', icon: Plus },
    { id: 'smart' as const, label: 'SMART 自检', icon: Activity },
  ];

  return (
    <WindowSidebarLayout
      items={sidebarItems}
      activeId={tab}
      onSelect={setTab}
      ariaLabel="磁盘管理导航"
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">
            {sidebarItems.find((i) => i.id === tab)?.label ?? '磁盘管理'}
          </h1>
          <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full bg-[var(--success-soft)] text-[var(--success)] text-[11px] font-medium">
            <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)]" />
            {protectedCount} 盘受保护
          </span>
          <span className="px-2 py-0.5 rounded-full text-[11px] font-medium border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]">
            ext4 / xfs · mergerfs
          </span>
        </div>
        <button type="button" onClick={() => void load()} className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}>
          <RefreshCw className="w-3.5 h-3.5" /> 刷新 SMART
        </button>
      </header>

      <div className="flex-1 min-h-0 overflow-auto p-6 space-y-5">
        {error && (
          <div role="alert" className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-3.5 text-xs text-[var(--danger)]">
            {error}
          </div>
        )}
        {overview?.notice && (
          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/70 p-3.5 text-xs text-[var(--fg-2)]">
            {overview.notice}
          </div>
        )}

        <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
          <div className="rounded-[14px] hd-card px-4 py-3">
            <div className="text-[11px] text-[var(--fg-3)]">在位物理磁盘</div>
            <div className="text-sm font-semibold font-mono-num mt-0.5">{disks.length} 块</div>
            <div className="text-[11px] text-[var(--fg-3)] mt-0.5">总容量 {formatBytes(totalBytes, { zero: '—' })}</div>
          </div>
          <div className="rounded-[14px] hd-card px-4 py-3">
            <div className="text-[11px] text-[var(--fg-3)]">受保护关键盘</div>
            <div className="text-sm font-semibold font-mono-num text-[var(--danger)] mt-0.5">{protectedCount} 块锁定</div>
            <div className="text-[11px] text-[var(--fg-3)] mt-0.5">禁格式化 / 禁分区</div>
          </div>
          <div className="rounded-[14px] hd-card px-4 py-3">
            <div className="text-[11px] text-[var(--fg-3)]">可初始化空闲盘</div>
            <div className="text-sm font-semibold font-mono-num text-[var(--accent)] mt-0.5">{idleDisks.length} 块</div>
            <div className="text-[11px] text-[var(--fg-3)] mt-0.5">接入新盘后自动识别</div>
          </div>
          <div className="rounded-[14px] hd-card px-4 py-3">
            <div className="text-[11px] text-[var(--fg-3)]">挂载与联合池</div>
            <div className="text-sm font-semibold font-mono-num mt-0.5">ext4 / xfs · mergerfs</div>
            <div className="text-[11px] text-[var(--fg-3)] mt-0.5">
              UUID 持久化 · {mergerfsPools.length} 个联合池
            </div>
          </div>
        </div>

        {tab === 'disks' && (
          <section className="rounded-[14px] hd-card overflow-hidden">
            <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
              <div>
                <h2 className="text-sm font-semibold m-0">物理磁盘与保护状态</h2>
                <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                  harbordesk-syshelper 服务端硬拦截承载 /、/boot、/nix/store、SWAP、/srv/storage、/srv/data-ssd 的整块盘
                </p>
              </div>
              <span className="px-2 py-0.5 rounded-full border border-[var(--border)] bg-[var(--surface-2)] text-[11px] font-mono-num">
                smartctl -n standby -j
              </span>
            </div>
            <div className="p-4 space-y-3">
              {disks.map((d) => (
                <div
                  key={d.path}
                  className={`rounded-xl border p-4 space-y-2.5 ${
                    d.idle && !d.protected
                      ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)]/25'
                      : 'border-[var(--border)] bg-[var(--surface-2)]/35'
                  }`}
                >
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-sm font-semibold font-mono-num">{d.path}</span>
                        <span className="px-1.5 py-0.5 rounded border border-[var(--border)] bg-[var(--surface)] text-[10px] font-semibold">
                          {d.kind || 'DISK'}
                        </span>
                        {d.protected ? (
                          <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-[var(--danger-soft)] text-[var(--danger)] text-[10.5px] font-medium">
                            <Lock className="w-3 h-3" /> 受保护 · {d.protectReason}
                          </span>
                        ) : d.idle ? (
                          <span className="px-2 py-0.5 rounded-full bg-[var(--accent-soft)] text-[var(--accent)] text-[10.5px] font-medium">
                            空闲盘 · 未挂载
                          </span>
                        ) : (
                          <span className="px-2 py-0.5 rounded-full bg-[var(--success-soft)] text-[var(--success)] text-[10.5px] font-medium">
                            托管数据盘
                          </span>
                        )}
                      </div>
                      <div className="text-[11px] font-mono-num text-[var(--fg-2)] mt-1">
                        {d.model || '未知型号'}
                        {d.serial ? ` · S/N ${d.serial}` : ''} · {formatBytes(d.sizeBytes)}
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        disabled={smartLoading || !overview?.helperConnected}
                        onClick={() => void openSMART(d)}
                        className={`h-8 ${buttonClass}`}
                      >
                        SMART 详情
                      </button>
                      {d.idle && !d.protected && (
                        <button
                          type="button"
                          onClick={() => {
                            setInitDev(d.path);
                            setTab('init');
                          }}
                          className="h-8 px-3 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer"
                        >
                          初始化并挂载
                        </button>
                      )}
                    </div>
                  </div>
                  <div className="flex flex-wrap gap-x-4 gap-y-1 text-[11px] font-mono-num text-[var(--fg-2)]">
                    <span>健康 <b>{d.standby ? '休眠中' : d.health || 'UNKNOWN'}</b></span>
                    <span>温度 <b>{d.tempC != null ? `${Math.round(d.tempC)} °C` : '—'}</b></span>
                    {d.powerOnHours != null && <span>通电 <b>{d.powerOnHours} h</b></span>}
                    {d.percentUsed != null && <span>磨损 <b>{d.percentUsed}%</b></span>}
                  </div>
                  {d.partitions.length > 0 && (
                    <div className="flex flex-wrap gap-1.5 pt-2 border-t border-[var(--border)] text-[10.5px] font-mono-num">
                      {d.partitions.map((p) => (
                        <span key={p.path} className="px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface)]">
                          {p.name} · {p.fsType || 'raw'} {formatBytes(p.sizeBytes)}
                          {p.mountPoint ? ` → ${p.mountPoint}` : ''}
                        </span>
                      ))}
                    </div>
                  )}
                </div>
              ))}
            </div>
          </section>
        )}

        {tab === 'mounts' && (
          <div className="space-y-5">
            <section className="rounded-[14px] hd-card overflow-hidden">
              <div className="px-5 py-3.5 border-b border-[var(--border)]">
                <h2 className="text-sm font-semibold m-0">网页托管数据盘挂载（storage.json）</h2>
                <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                  开机由 harbordesk-storage-mount.service 按 UUID + nofail 自动挂回，不修改 /etc/fstab
                </p>
              </div>
              <div className="overflow-x-auto">
                <table className="w-full text-xs">
                  <thead className="bg-[var(--surface-2)]/70 text-[var(--fg-3)]">
                    <tr>
                      <th className="text-left px-4 py-2.5 font-medium">挂载点</th>
                      <th className="text-left px-4 py-2.5 font-medium">UUID</th>
                      <th className="text-left px-4 py-2.5 font-medium">文件系统</th>
                      <th className="text-left px-4 py-2.5 font-medium">状态</th>
                      <th className="text-right px-4 py-2.5 font-medium">操作</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--border)] font-mono-num">
                    {managedMounts.length === 0 ? (
                      <tr>
                        <td colSpan={5} className="px-4 py-8 text-center text-[var(--fg-3)] font-sans">
                          尚未通过网页端初始化任何额外数据盘
                        </td>
                      </tr>
                    ) : (
                      managedMounts.map((mm) => (
                        <tr key={mm.id}>
                          <td className="px-4 py-2.5">{mm.mountPoint}</td>
                          <td className="px-4 py-2.5 text-[11px]">{mm.deviceUuid}</td>
                          <td className="px-4 py-2.5">{mm.fsType}</td>
                          <td className="px-4 py-2.5">{mm.mounted ? '已挂载' : '未挂载'}</td>
                          <td className="px-4 py-2.5 text-right space-x-2 font-sans">
                            {!mm.mounted ? (
                              <button
                                type="button"
                                onClick={() =>
                                  void mountManagedDisk(mm.id)
                                    .then(() => {
                                      onToast(`已挂载 ${mm.mountPoint}`);
                                      return load();
                                    })
                                    .catch((err) => onToast(`挂载失败：${err instanceof Error ? err.message : String(err)}`))
                                }
                                className="text-[var(--accent)] hover:underline cursor-pointer"
                              >
                                挂载
                              </button>
                            ) : (
                              <button
                                type="button"
                                onClick={() =>
                                  setConfirmState({
                                    title: `卸载 ${mm.mountPoint}`,
                                    message: `确定卸载 ${mm.mountPoint} 吗？`,
                                    label: '确认卸载',
                                    danger: true,
                                    onSubmit: async () => {
                                      await unmountManagedDisk(mm.id, false);
                                      onToast(`已卸载 ${mm.mountPoint}`);
                                      await load();
                                    },
                                  })
                                }
                                className="text-[var(--danger)] hover:underline cursor-pointer"
                              >
                                卸载
                              </button>
                            )}
                          </td>
                        </tr>
                      ))
                    )}
                  </tbody>
                </table>
              </div>
            </section>

            <section className="rounded-[14px] hd-card overflow-hidden">
              <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
                <div>
                  <h2 className="text-sm font-semibold m-0 inline-flex items-center gap-1.5">
                    <Layers className="w-4 h-4 text-[var(--accent)]" /> mergerfs 联合存储池
                  </h2>
                  <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                    将多个独立 ext4/xfs 分区或目录聚合为单一挂载点，不改变底层盘数据；卸载或移除池不会删除任何文件
                  </p>
                </div>
                <button
                  type="button"
                  disabled={!overview?.helperConnected || overview?.mergerfsReady === false}
                  onClick={openNewMergerPool}
                  className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
                >
                  <Plus className="w-3.5 h-3.5" /> 新建联合池
                </button>
              </div>
              {overview?.mergerfsReady === false && (
                <div className="px-5 py-2.5 text-[11px] text-[var(--warning)] bg-[var(--warning-soft)]/50 border-b border-[var(--border)]">
                  当前环境未检测到 mergerfs，部署更新后的 NixOS 模块后即可创建与挂载联合存储池。
                </div>
              )}
              <div className="overflow-x-auto">
                <table className="w-full text-xs">
                  <thead className="bg-[var(--surface-2)]/70 text-[var(--fg-3)]">
                    <tr>
                      <th className="text-left px-4 py-2.5 font-medium">挂载点</th>
                      <th className="text-left px-4 py-2.5 font-medium">分支目录</th>
                      <th className="text-left px-4 py-2.5 font-medium">写入策略</th>
                      <th className="text-left px-4 py-2.5 font-medium">容量</th>
                      <th className="text-left px-4 py-2.5 font-medium">状态</th>
                      <th className="text-right px-4 py-2.5 font-medium">操作</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--border)]">
                    {mergerfsPools.length === 0 ? (
                      <tr>
                        <td colSpan={6} className="px-4 py-8 text-center text-[var(--fg-3)]">
                          尚未创建 mergerfs 联合存储池
                        </td>
                      </tr>
                    ) : (
                      mergerfsPools.map((pool) => (
                        <tr key={pool.id}>
                          <td className="px-4 py-2.5 font-mono-num font-medium">{pool.mountPoint}</td>
                          <td className="px-4 py-2.5">
                            <div className="flex flex-wrap gap-1 font-mono-num text-[10.5px]">
                              {pool.branches.map((br) => (
                                <span key={br} className="px-1.5 py-0.5 rounded border border-[var(--border)] bg-[var(--surface-2)]">
                                  {br}
                                </span>
                              ))}
                            </div>
                          </td>
                          <td className="px-4 py-2.5 font-mono-num text-[11px]">
                            {pool.createPolicy} · 保留 {pool.minFreeSpace}
                          </td>
                          <td className="px-4 py-2.5 font-mono-num text-[11px]">
                            {pool.mounted && pool.totalBytes ? `${formatBytes(pool.usedBytes)} / ${formatBytes(pool.totalBytes)}` : '—'}
                          </td>
                          <td className="px-4 py-2.5">
                            {pool.mounted ? (
                              <span className="px-2 py-0.5 rounded-full bg-[var(--success-soft)] text-[var(--success)] text-[10.5px] font-medium">已挂载</span>
                            ) : (
                              <span className="px-2 py-0.5 rounded-full bg-[var(--surface-2)] text-[var(--fg-3)] text-[10.5px] font-medium">未挂载</span>
                            )}
                          </td>
                          <td className="px-4 py-2.5 text-right space-x-2.5 whitespace-nowrap">
                            {!pool.mounted ? (
                              <button
                                type="button"
                                onClick={() =>
                                  void mountMergerFSPool(pool.id)
                                    .then(() => {
                                      onToast(`已挂载 ${pool.mountPoint}`);
                                      return load();
                                    })
                                    .catch((err) => onToast(`挂载失败：${err instanceof Error ? err.message : String(err)}`))
                                }
                                className="text-[var(--accent)] hover:underline cursor-pointer"
                              >
                                挂载
                              </button>
                            ) : (
                              <button
                                type="button"
                                onClick={() =>
                                  setConfirmState({
                                    title: `卸载联合池 ${pool.mountPoint}`,
                                    message: `确定卸载 mergerfs 联合池 ${pool.mountPoint} 吗？（底层分支文件不会被删除）`,
                                    label: '确认卸载',
                                    danger: true,
                                    onSubmit: async () => {
                                      await unmountMergerFSPool(pool.id, false);
                                      onToast(`已卸载 ${pool.mountPoint}`);
                                      await load();
                                    },
                                  })
                                }
                                className="text-[var(--warning)] hover:underline cursor-pointer"
                              >
                                卸载
                              </button>
                            )}
                            <button
                              type="button"
                              onClick={() => openEditMergerPool(pool)}
                              className="text-[var(--fg-2)] hover:text-[var(--fg)] hover:underline cursor-pointer"
                            >
                              编辑
                            </button>
                            <button
                              type="button"
                              onClick={() =>
                                setConfirmState({
                                  title: `移除联合池 ${pool.mountPoint}`,
                                  message: `确定移除 mergerfs 联合池配置 ${pool.mountPoint} 吗？底层分区与文件不会被删除。`,
                                  label: '确认移除',
                                  danger: true,
                                  onSubmit: async () => {
                                    await unmountMergerFSPool(pool.id, true);
                                    onToast(`已移除联合池 ${pool.mountPoint}`);
                                    await load();
                                  },
                                })
                              }
                              className="text-[var(--danger)] hover:underline cursor-pointer"
                            >
                              移除
                            </button>
                          </td>
                        </tr>
                      ))
                    )}
                  </tbody>
                </table>
              </div>
            </section>
          </div>
        )}

        {tab === 'init' && (
          <section className="rounded-[14px] hd-card overflow-hidden max-w-2xl">
            <form onSubmit={(e) => void handleDryRun(e)}>
              <div className="px-5 py-3.5 border-b border-[var(--border)]">
                <h2 className="text-sm font-semibold m-0">初始化新盘向导（GPT → ext4/xfs → UUID 挂载）</h2>
                <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                  仅列出未挂载且非受保护的空闲盘；执行前会先进行 Dry-run 预演并要求手输设备名二次确认
                </p>
              </div>
              <div className="p-5 space-y-4 text-xs">
                {idleDisks.length === 0 ? (
                  <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 p-4 text-[var(--fg-2)]">
                    当前没有可初始化的空闲盘（现有系统盘与主数据盘均处于硬保护锁定状态）。接入新磁盘后点击右上角刷新即可识别。
                  </div>
                ) : (
                  <>
                    <label className="flex flex-col gap-1.5">
                      <span className="font-medium text-[var(--fg-2)]">目标空闲盘</span>
                      <select value={initDev} onChange={(e) => setInitDev(e.target.value)} className={`${fieldClass} font-mono-num`}>
                        {idleDisks.map((d) => (
                          <option key={d.path} value={d.path}>
                            {d.path} — {d.model || d.kind} ({formatBytes(d.sizeBytes)})
                          </option>
                        ))}
                      </select>
                    </label>
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                      <label className="flex flex-col gap-1.5">
                        <span className="font-medium text-[var(--fg-2)]">文件系统</span>
                        <select value={initFS} onChange={(e) => setInitFS(e.target.value as 'ext4' | 'xfs')} className={fieldClass}>
                          <option value="xfs">xfs（推荐大文件存储）</option>
                          <option value="ext4">ext4（通用稳定）</option>
                        </select>
                      </label>
                      <label className="flex flex-col gap-1.5">
                        <span className="font-medium text-[var(--fg-2)]">卷标（可选）</span>
                        <input value={initLabel} onChange={(e) => setInitLabel(e.target.value)} placeholder="DATA2" className={`${fieldClass} font-mono-num`} />
                      </label>
                    </div>
                    <label className="flex flex-col gap-1.5">
                      <span className="font-medium text-[var(--fg-2)]">挂载点（须在 /srv/pools/&lt;名称&gt; 或 /mnt/&lt;名称&gt;）</span>
                      <input required value={initMount} onChange={(e) => setInitMount(e.target.value)} placeholder="/srv/pools/movies" className={`${fieldClass} font-mono-num`} />
                    </label>
                  </>
                )}
              </div>
              {idleDisks.length > 0 && (
                <div className="px-5 py-3 border-t border-[var(--border)] bg-[var(--surface-2)]/50 flex justify-end">
                  <button
                    type="submit"
                    disabled={busy || !overview?.helperConnected || !overview?.formatReady}
                    className="h-8 px-4 rounded-[10px] hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
                  >
                    {busy ? '预演校验中…' : '下一步：Dry-run 预演'}
                  </button>
                </div>
              )}
            </form>
          </section>
        )}

        {tab === 'smart' && (
          <section className="rounded-[14px] hd-card overflow-hidden">
            <div className="px-5 py-3.5 border-b border-[var(--border)]">
              <h2 className="text-sm font-semibold m-0">SMART 自检</h2>
              <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                {overview?.smartctlReady ? 'smartmontools 已就绪' : '当前环境未安装 smartmontools，部署 NixOS 模块后可用'}
              </p>
            </div>
            <div className="divide-y divide-[var(--border)]">
              {disks.map((d) => (
                <div key={d.path} className="px-5 py-3 flex flex-wrap items-center justify-between gap-3 text-xs">
                  <div>
                    <div className="font-semibold font-mono-num">{d.path}</div>
                    <div className="text-[11px] text-[var(--fg-3)]">{d.model}</div>
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      disabled={!overview?.helperConnected || !overview?.smartctlReady}
                      onClick={() =>
                        void startDiskSelfTest(d.path, 'short')
                          .then((r) => onToast(r.output || '已启动短期自检'))
                          .catch((err) => onToast(`启动自检失败：${err instanceof Error ? err.message : String(err)}`))
                      }
                      className={`h-8 ${buttonClass}`}
                    >
                      短期自检
                    </button>
                    <button
                      type="button"
                      disabled={!overview?.helperConnected || !overview?.smartctlReady}
                      onClick={() =>
                        void startDiskSelfTest(d.path, 'long')
                          .then((r) => onToast(r.output || '已启动长期自检'))
                          .catch((err) => onToast(`启动自检失败：${err instanceof Error ? err.message : String(err)}`))
                      }
                      className={`h-8 ${buttonClass}`}
                    >
                      长期自检
                    </button>
                  </div>
                </div>
              ))}
            </div>
          </section>
        )}
      </div>

      {smartModal && (
        <Modal title={`SMART 详情 · ${smartModal.device}`} onClose={() => setSmartModal(null)}>
          <div className="space-y-3 text-xs">
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-2">
              <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)] p-2.5">
                <div className="text-[10.5px] text-[var(--fg-3)]">健康状态</div>
                <div className="font-semibold mt-0.5">{smartModal.standby ? '休眠中' : smartModal.health || 'UNKNOWN'}</div>
              </div>
              <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)] p-2.5">
                <div className="text-[10.5px] text-[var(--fg-3)]">温度</div>
                <div className="font-mono-num font-semibold mt-0.5">{smartModal.tempC != null ? `${Math.round(smartModal.tempC)} °C` : '—'}</div>
              </div>
              <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)] p-2.5">
                <div className="text-[10.5px] text-[var(--fg-3)]">通电时间</div>
                <div className="font-mono-num font-semibold mt-0.5">{smartModal.powerOnHours != null ? `${smartModal.powerOnHours} h` : '—'}</div>
              </div>
              {smartModal.percentUsed != null && (
                <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)] p-2.5">
                  <div className="text-[10.5px] text-[var(--fg-3)]">已用寿命</div>
                  <div className="font-mono-num font-semibold mt-0.5">{smartModal.percentUsed}%</div>
                </div>
              )}
              {smartModal.mediaErrors != null && (
                <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)] p-2.5">
                  <div className="text-[10.5px] text-[var(--fg-3)]">介质错误</div>
                  <div className="font-mono-num font-semibold mt-0.5">{smartModal.mediaErrors}</div>
                </div>
              )}
              {smartModal.reallocated != null && (
                <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)] p-2.5">
                  <div className="text-[10.5px] text-[var(--fg-3)]">重映射扇区</div>
                  <div className="font-mono-num font-semibold mt-0.5">{smartModal.reallocated}</div>
                </div>
              )}
            </div>
            {smartModal.attributes && smartModal.attributes.length > 0 && (
              <div className="max-h-60 overflow-auto rounded-lg border border-[var(--border)]">
                <table className="w-full text-[11px] font-mono-num">
                  <thead className="bg-[var(--surface-2)] text-[var(--fg-3)]">
                    <tr>
                      <th className="text-left px-3 py-1.5">ID</th>
                      <th className="text-left px-3 py-1.5">属性</th>
                      <th className="text-right px-3 py-1.5">原始值</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--border)]">
                    {smartModal.attributes.map((a) => (
                      <tr key={a.id}>
                        <td className="px-3 py-1">{a.id}</td>
                        <td className="px-3 py-1">{a.name}</td>
                        <td className="px-3 py-1 text-right">{a.raw}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {smartModal.error && <p className="text-[var(--danger)] m-0">{smartModal.error}</p>}
          </div>
        </Modal>
      )}

      {initPlan && (
        <Modal title="确认初始化磁盘（高危操作）" onClose={() => !busy && setInitPlan(null)}>
          <div className="space-y-3.5 text-xs">
            <div className="rounded-lg border border-[var(--danger)]/40 bg-[var(--danger-soft)] p-3 text-[var(--danger)] space-y-1">
              <div className="font-semibold">此操作将永久擦除 {initPlan.device} 上的全部数据！</div>
              <div>
                型号：{initPlan.model || '未知'} · 容量：{formatBytes(initPlan.sizeBytes)}
                {initPlan.serial ? ` · S/N ${initPlan.serial}` : ''}
              </div>
            </div>
            <ol className="list-decimal pl-5 space-y-1 text-[var(--fg-2)]">
              {initPlan.steps.map((s, i) => (
                <li key={i}>{s}</li>
              ))}
            </ol>
            {initPlan.warnings?.map((w, i) => (
              <div key={i} className="text-[var(--warning)] font-medium">{w}</div>
            ))}
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/55 p-3 space-y-2">
              <div className="font-medium text-[var(--fg-2)]">完成后自动联动（可选）</div>
              <label className="flex items-center gap-2 cursor-pointer">
                <input type="checkbox" checked={linkFileShelf} onChange={(e) => setLinkFileShelf(e.target.checked)} />
                同时添加为文件空间挂载卷
              </label>
              <label className="flex items-center gap-2 cursor-pointer">
                <input type="checkbox" checked={linkSMB} onChange={(e) => setLinkSMB(e.target.checked)} />
                同时开启局域网文件共享（SMB）
              </label>
              {linkSMB && (
                <input
                  value={linkSMBUser}
                  onChange={(e) => setLinkSMBUser(e.target.value)}
                  placeholder="授权 SMB 用户名（如 sean）"
                  className={`${fieldClass} font-mono-num`}
                />
              )}
            </div>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">
                请输入完整设备路径 <b className="font-mono-num text-[var(--fg)]">{initPlan.device}</b> 以确认执行
              </span>
              <input
                value={confirmName}
                onChange={(e) => setConfirmName(e.target.value)}
                placeholder={initPlan.device}
                className={`${fieldClass} font-mono-num`}
              />
            </label>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" disabled={busy} onClick={() => setInitPlan(null)} className={buttonClass}>
                取消
              </button>
              <button
                type="button"
                disabled={busy || confirmName.trim() !== initPlan.device}
                onClick={() => void handleExecuteInit()}
                className="h-8 px-4 rounded-[10px] bg-red-600 hover:bg-red-700 text-white text-xs font-semibold disabled:opacity-40 cursor-pointer"
              >
                {busy ? '正在执行…' : '确认擦除并初始化'}
              </button>
            </div>
          </div>
        </Modal>
      )}

      {mergerOpen && (
        <Modal
          title={editingPoolId ? '编辑 mergerfs 联合存储池' : '新建 mergerfs 联合存储池'}
          onClose={() => !busy && setMergerOpen(false)}
        >
          <form onSubmit={(e) => void handleSaveMergerPool(e)} className="space-y-3.5 text-xs">
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">聚合挂载点（须在 /srv/pools/&lt;名称&gt; 或 /mnt/&lt;名称&gt;）</span>
              <input
                required
                disabled={Boolean(editingPoolId)}
                value={poolMountPoint}
                onChange={(e) => setPoolMountPoint(e.target.value)}
                placeholder="/srv/pools/merged"
                className={`${fieldClass} font-mono-num disabled:opacity-60`}
              />
            </label>

            <div className="space-y-1.5">
              <div className="font-medium text-[var(--fg-2)]">分支目录（至少 2 个，支持 /srv/pools/*、/mnt/*、/srv/storage/&lt;子目录&gt;）</div>
              {candidateBranches.length > 0 && (
                <div className="flex flex-wrap gap-2 rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/50 p-2.5">
                  {candidateBranches.map((br) => (
                    <label key={br} className="inline-flex items-center gap-1.5 font-mono-num text-[11px] cursor-pointer">
                      <input
                        type="checkbox"
                        checked={poolBranches.includes(br)}
                        onChange={() => togglePoolBranch(br)}
                      />
                      {br}
                    </label>
                  ))}
                </div>
              )}
              <div className="flex gap-2">
                <input
                  value={poolCustomBranch}
                  onChange={(e) => setPoolCustomBranch(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      addCustomBranch();
                    }
                  }}
                  placeholder="手动添加分支路径，例如 /srv/storage/media"
                  className={`${fieldClass} font-mono-num flex-1`}
                />
                <button type="button" onClick={addCustomBranch} className={buttonClass}>
                  添加
                </button>
              </div>
              {poolBranches.length > 0 && (
                <div className="flex flex-wrap gap-1.5 pt-1">
                  {poolBranches.map((br) => (
                    <span
                      key={br}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface)] font-mono-num text-[11px]"
                    >
                      {br}
                      <button
                        type="button"
                        onClick={() => togglePoolBranch(br)}
                        className="text-[var(--fg-3)] hover:text-[var(--danger)] cursor-pointer"
                        aria-label={`移除 ${br}`}
                      >
                        ×
                      </button>
                    </span>
                  ))}
                </div>
              )}
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">写入策略（category.create）</span>
                <select value={poolPolicy} onChange={(e) => setPoolPolicy(e.target.value)} className={fieldClass}>
                  <option value="epmfs">epmfs（保留目录结构 + 剩余空间最大，推荐）</option>
                  <option value="mfs">mfs（全局剩余空间最大）</option>
                  <option value="ff">ff（按分支顺序第一个）</option>
                  <option value="lfs">lfs（剩余空间最小）</option>
                  <option value="lus">lus（已用空间最少）</option>
                  <option value="pfrd">pfrd（按剩余空间比例随机）</option>
                  <option value="rand">rand（随机分布）</option>
                </select>
              </label>
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">最小保留空间（minfreespace）</span>
                <input
                  value={poolMinFree}
                  onChange={(e) => setPoolMinFree(e.target.value)}
                  placeholder="4G"
                  className={`${fieldClass} font-mono-num`}
                />
              </label>
            </div>

            {!editingPoolId && (
              <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)]/55 p-3 space-y-2">
                <div className="font-medium text-[var(--fg-2)]">完成后自动联动（可选）</div>
                <label className="flex items-center gap-2 cursor-pointer">
                  <input type="checkbox" checked={poolLinkFileShelf} onChange={(e) => setPoolLinkFileShelf(e.target.checked)} />
                  同时添加为文件空间挂载卷
                </label>
                <label className="flex items-center gap-2 cursor-pointer">
                  <input type="checkbox" checked={poolLinkSMB} onChange={(e) => setPoolLinkSMB(e.target.checked)} />
                  同时开启局域网文件共享（SMB）
                </label>
                {poolLinkSMB && (
                  <input
                    value={poolLinkSMBUser}
                    onChange={(e) => setPoolLinkSMBUser(e.target.value)}
                    placeholder="授权 SMB 用户名（如 sean）"
                    className={`${fieldClass} font-mono-num`}
                  />
                )}
              </div>
            )}

            <div className="flex justify-end gap-2 pt-2">
              <button type="button" disabled={busy} onClick={() => setMergerOpen(false)} className={buttonClass}>
                取消
              </button>
              <button
                type="submit"
                disabled={busy}
                className="h-8 px-4 rounded-[10px] hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
              >
                {busy ? '正在挂载…' : editingPoolId ? '保存并重新挂载' : '创建并挂载'}
              </button>
            </div>
          </form>
        </Modal>
      )}

      {confirmState && (
        <ActionDialog
          title={confirmState.title}
          message={confirmState.message}
          label={confirmState.label}
          danger={confirmState.danger}
          onClose={() => setConfirmState(null)}
          onSubmit={confirmState.onSubmit}
        />
      )}
    </WindowSidebarLayout>
  );
}
