import { useEffect, useState } from 'react';
import {
  Code2,
  Copy,
  Database,
  Download,
  Network,
  Plus,
  Search,
  Trash2,
} from 'lucide-react';
import { request } from '../api';
import { copyText } from '../lib/clipboard';
import type { DemoNetwork, DemoVolume, MacvlanParentOption } from '../types';
import { Modal } from './Modal';
import { fieldClass } from './ManagementUI';

interface VolumesPanelProps {
  volumes: DemoVolume[];
  unusedVols: string[];
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
  onOpenCleanup: () => void;
}

export function VolumesPanel({
  volumes,
  unusedVols,
  onAction,
  onOpenCleanup,
}: VolumesPanelProps) {
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<'all' | 'used' | 'unused'>('all');
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState('');
  const [error, setError] = useState('');
  const [confirmVol, setConfirmVol] = useState<{
    kind: 'backup' | 'remove';
    name: string;
  } | null>(null);

  const filtered = volumes.filter((v) => {
    if (!v.name.toLowerCase().includes(query.toLowerCase())) return false;
    if (filter === 'used') return v.inUse;
    if (filter === 'unused') return !v.inUse;
    return true;
  });

  async function handleCreate() {
    const trimmed = name.trim();
    if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(trimmed)) {
      setError('名称需为小写字母、数字、- 或 _，最多 63 位');
      return;
    }
    setError('');
    await onAction('volume.create', { name: trimmed });
    setName('');
    setCreateOpen(false);
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex flex-wrap items-center gap-2">
          <label className="flex items-center gap-1.5 h-8 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)] w-52">
            <Search className="w-3.5 h-3.5 shrink-0" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索数据卷…"
              className="w-full bg-transparent outline-none text-xs text-[var(--fg)]"
            />
          </label>
          <select
            value={filter}
            onChange={(e) =>
              setFilter(e.target.value as 'all' | 'used' | 'unused')
            }
            className="h-8 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs outline-none"
          >
            <option value="all">全部状态</option>
            <option value="used">使用中</option>
            <option value="unused">未使用</option>
          </select>
        </div>

        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={onOpenCleanup}
            className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg border border-[var(--border)] text-xs hover:bg-[var(--hover)] cursor-pointer"
          >
            <Trash2 className="w-3.5 h-3.5" /> 清理未使用数据卷（
            {unusedVols.length}）
          </button>
          <button
            type="button"
            onClick={() => {
              setName('');
              setError('');
              setCreateOpen(true);
            }}
            className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" /> 新建数据卷
          </button>
        </div>
      </div>

      <div className="rounded-[14px] overflow-x-auto hd-card">
        <table
          className="w-full min-w-[600px] border-collapse text-sm"
          aria-label="数据卷列表"
        >
          <thead>
            <tr className="bg-[var(--surface-2)] text-left text-xs text-[var(--fg-2)] border-b border-[var(--border)]">
              <th className="py-2.5 px-4 font-medium">数据卷名称</th>
              <th className="py-2.5 px-3 font-medium">驱动</th>
              <th className="py-2.5 px-3 font-medium">使用状态</th>
              <th className="py-2.5 px-4 font-medium w-px whitespace-nowrap text-left">
                操作
              </th>
            </tr>
          </thead>
          <tbody>
            {filtered.map((v) => (
              <tr
                key={v.name}
                className="border-b last:border-b-0 border-[var(--border)] hover:bg-[var(--hover)]/55"
              >
                <td className="py-3 px-4">
                  <div className="flex items-center gap-2.5">
                    <Database className="w-4 h-4 text-[var(--accent)] shrink-0" />
                    <strong className="text-[13px] font-semibold font-mono-num">
                      {v.name}
                    </strong>
                  </div>
                </td>
                <td className="py-3 px-3 whitespace-nowrap">
                  <code className="px-2 py-0.5 rounded bg-[var(--surface-2)] border border-[var(--border)] text-[11px] font-mono-num">
                    {v.driver}
                  </code>
                </td>
                <td className="py-3 px-3 whitespace-nowrap">
                  {v.inUse ? (
                    <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium bg-[var(--success-soft)] text-[var(--success)]">
                      <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)]" />{' '}
                      使用中
                    </span>
                  ) : (
                    <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
                      <span className="w-1.5 h-1.5 rounded-full bg-[var(--fg-3)]" />{' '}
                      未使用
                    </span>
                  )}
                </td>
                <td className="py-3 px-4 w-px whitespace-nowrap text-left">
                  <div className="flex items-center justify-start gap-2">
                    <button
                      type="button"
                      onClick={() =>
                        setConfirmVol({ kind: 'backup', name: v.name })
                      }
                      className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg border border-[var(--border)] text-xs text-[var(--accent)] hover:bg-[var(--accent-soft)] cursor-pointer"
                    >
                      <Download className="w-3.5 h-3.5" /> 备份
                    </button>
                    <button
                      type="button"
                      title={`删除数据卷 ${v.name}`}
                      aria-label={`删除数据卷 ${v.name}`}
                      disabled={v.inUse}
                      onClick={() =>
                        setConfirmVol({ kind: 'remove', name: v.name })
                      }
                      className="w-[29px] h-[29px] rounded-[7px] border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)] hover:border-[var(--danger)]/35 grid place-items-center disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
                    >
                      <Trash2 className="w-[15px] h-[15px]" />
                    </button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <p className="text-xs text-[var(--fg-2)] m-0">
        数据卷备份包含实际文件。数据库服务请先停止，或使用数据库原生工具导出后再备份。
      </p>

      {createOpen && (
        <Modal
          title="新建数据卷"
          subtitle="名称仅包含小写字母、数字、短横线与下划线。"
          onClose={() => setCreateOpen(false)}
          footer={
            <>
              <button
                type="button"
                onClick={() => setCreateOpen(false)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                onClick={() => void handleCreate().catch(() => {})}
                className="inline-flex items-center gap-1 h-8 px-3.5 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold cursor-pointer"
              >
                <Plus className="w-3.5 h-3.5" /> 创建
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            <label className="block space-y-1.5">
              <span className="font-medium text-[var(--fg-2)]">数据卷名称</span>
              <input
                autoFocus
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="my-app-data"
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            {error && (
              <p role="alert" className="text-[var(--danger)] m-0">
                {error}
              </p>
            )}
          </div>
        </Modal>
      )}

      {confirmVol && (
        <Modal
          title={
            confirmVol.kind === 'backup'
              ? `备份 ${confirmVol.name}？`
              : `永久删除 ${confirmVol.name}？`
          }
          onClose={() => setConfirmVol(null)}
          footer={
            <>
              <button
                type="button"
                onClick={() => setConfirmVol(null)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                onClick={() => {
                  const target = confirmVol;
                  void onAction(
                    target.kind === 'backup'
                      ? 'volume.backup'
                      : 'volume.remove',
                    { name: target.name },
                  )
                    .then(() => setConfirmVol(null))
                    .catch(() => {});
                }}
                className={`h-8 px-3.5 rounded-lg text-white text-xs font-semibold cursor-pointer ${
                  confirmVol.kind === 'remove'
                    ? 'bg-[var(--danger-btn)] hover:bg-[var(--danger-btn-hover)]'
                    : 'bg-[var(--accent)] hover:bg-[var(--accent-hover)]'
                }`}
              >
                {confirmVol.kind === 'backup' ? '开始备份' : '确认删除'}
              </button>
            </>
          }
        >
          <p className="text-sm text-[var(--fg)] m-0 leading-relaxed">
            {confirmVol.kind === 'backup'
              ? '请先停止使用此数据卷的容器，以保证数据一致性。备份会保存到工作台数据目录。'
              : '此数据卷中的所有数据将永久删除，请先创建并下载备份。'}
          </p>
        </Modal>
      )}
    </div>
  );
}

interface NetworksPanelProps {
  live?: boolean;
  networks: DemoNetwork[];
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
  onToast?: (msg: string) => void;
}

const DEMO_PARENTS: MacvlanParentOption[] = [
  {
    name: 'eno1',
    driver: 'igc',
    mac: '84:47:09:86:b9:07',
    speedMbps: 2500,
    state: 'UP',
    ipv4: '10.10.10.10',
    subnet: '10.10.10.0/24',
    gateway: '10.10.10.254',
    suggestedIpRange: '10.10.10.192/27',
    defaultRoute: true,
    shimName: 'shim-eno1',
  },
];

function buildMacvlanComposeSnippet(n: DemoNetwork): string {
  const isDynamic = n.mode === 'dynamic' || !n.ipRange;
  const sampleIp = isDynamic
    ? '10.10.10.65'
    : n.ipRange
      ? n.ipRange.split('/')[0]
      : '10.10.10.65';
  const note = isDynamic
    ? '必填，请指定局域网内未被占用的空闲 IP（已禁止自动分配）'
    : `可选，须位于 ${n.ipRange || n.subnet} 内`;
  return `services:
  app:
    image: nginx:alpine
    restart: unless-stopped
    networks:
      ${n.name}:
        ipv4_address: ${sampleIp} # ${note}

networks:
  ${n.name}:
    external: true
`;
}

export function NetworksPanel({ live = false, networks, onAction, onToast }: NetworksPanelProps) {
  const [query, setQuery] = useState('');
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState('');
  const [driver, setDriver] = useState<'bridge' | 'macvlan'>('bridge');
  const [ipMode, setIpMode] = useState<'dynamic' | 'range'>('dynamic');
  const [parents, setParents] = useState<MacvlanParentOption[]>([]);
  const [parentsLoading, setParentsLoading] = useState(false);
  const [parent, setParent] = useState('');
  const [subnet, setSubnet] = useState('');
  const [gateway, setGateway] = useState('');
  const [ipRange, setIpRange] = useState('');
  const [hostAccess, setHostAccess] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [removeTarget, setRemoveTarget] = useState<string | null>(null);
  const [snippetNet, setSnippetNet] = useState<DemoNetwork | null>(null);

  const filtered = networks.filter((n) =>
    n.name.toLowerCase().includes(query.toLowerCase()),
  );

  function applyParentDefaults(opt: MacvlanParentOption) {
    setParent(opt.name);
    setSubnet(opt.subnet || '');
    setGateway(opt.gateway || '');
    setIpRange(opt.suggestedIpRange || '');
  }

  useEffect(() => {
    if (!createOpen || driver !== 'macvlan') return;
    if (!live) {
      setParents(DEMO_PARENTS);
      if (!parent && DEMO_PARENTS.length > 0) {
        applyParentDefaults(DEMO_PARENTS[0]);
      }
      return;
    }
    let cancelled = false;
    setParentsLoading(true);
    void request<MacvlanParentOption[]>('/api/docker/networks/parents')
      .then((list) => {
        if (cancelled) return;
        const safe = Array.isArray(list) ? list : [];
        setParents(safe);
        if (!parent && safe.length > 0) {
          applyParentDefaults(safe[0]);
        }
      })
      .catch((e) => {
        if (!cancelled) {
          setError(`读取物理网卡失败：${e instanceof Error ? e.message : String(e)}`);
        }
      })
      .finally(() => {
        if (!cancelled) setParentsLoading(false);
      });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [createOpen, driver, live]);

  function openCreateModal() {
    setName('');
    setDriver('bridge');
    setIpMode('dynamic');
    setParent('');
    setSubnet('');
    setGateway('');
    setIpRange('');
    setHostAccess(true);
    setError('');
    setCreateOpen(true);
  }

  async function handleCreate() {
    const trimmed = name.trim();
    if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(trimmed)) {
      setError('名称需为小写字母、数字、- 或 _，最多 63 位');
      return;
    }
    if (driver === 'macvlan') {
      if (!parent.trim()) {
        setError('请选择父网卡');
        return;
      }
      if (!/^\d{1,3}(\.\d{1,3}){3}\/\d{1,2}$/.test(subnet.trim())) {
        setError('请输入有效的 IPv4 子网 CIDR，例如 10.10.10.0/24');
        return;
      }
      if (ipMode === 'range') {
        if (hostAccess && !ipRange.trim()) {
          setError('固定范围模式下，启用宿主机互通必须填写容器 IP 范围（CIDR）');
          return;
        }
        if (ipRange.trim() && !/^\d{1,3}(\.\d{1,3}){3}\/\d{1,2}$/.test(ipRange.trim())) {
          setError('容器 IP 范围须为有效的 IPv4 CIDR，例如 10.10.10.64/27');
          return;
        }
      }
    }
    setError('');
    setSubmitting(true);
    try {
      await onAction('network.create', {
        name: trimmed,
        driver,
        mode: driver === 'macvlan' ? ipMode : undefined,
        parent: driver === 'macvlan' ? parent.trim() : undefined,
        subnet: subnet.trim() || undefined,
        gateway: gateway.trim() || undefined,
        ipRange:
          driver === 'macvlan' && ipMode === 'range'
            ? ipRange.trim() || undefined
            : undefined,
        hostAccess: driver === 'macvlan' ? hostAccess : false,
      });
      setName('');
      setCreateOpen(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setSubmitting(false);
    }
  }

  const selectedParent = parents.find((p) => p.name === parent);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <label className="flex items-center gap-1.5 h-8 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)] w-52">
          <Search className="w-3.5 h-3.5 shrink-0" />
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="搜索网络…"
            className="w-full bg-transparent outline-none text-xs text-[var(--fg)]"
          />
        </label>
        <button
          type="button"
          onClick={openCreateModal}
          className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold cursor-pointer"
        >
          <Plus className="w-3.5 h-3.5" /> 新建网络
        </button>
      </div>

      <div className="rounded-[14px] overflow-x-auto hd-card">
        <table
          className="w-full min-w-[760px] border-collapse text-sm"
          aria-label="网络列表"
        >
          <thead>
            <tr className="bg-[var(--surface-2)] text-left text-xs text-[var(--fg-2)] border-b border-[var(--border)]">
              <th className="py-2.5 px-4 font-medium">网络名称</th>
              <th className="py-2.5 px-3 font-medium">驱动</th>
              <th className="py-2.5 px-3 font-medium">父网卡 / 宿主机互通</th>
              <th className="py-2.5 px-3 font-medium">子网 / IP 范围</th>
              <th className="py-2.5 px-3 font-medium">已连接容器</th>
              <th className="py-2.5 px-4 font-medium w-px whitespace-nowrap text-left">
                操作
              </th>
            </tr>
          </thead>
          <tbody>
            {filtered.map((n) => {
              const locked =
                n.containers > 0 || ['bridge', 'host', 'none'].includes(n.name);
              const isMacvlan = n.driver === 'macvlan';
              return (
                <tr
                  key={n.id}
                  className="border-b last:border-b-0 border-[var(--border)] hover:bg-[var(--hover)]/55"
                >
                  <td className="py-3 px-4">
                    <div className="flex items-center gap-2.5">
                      <Network className="w-4 h-4 text-[var(--accent)] shrink-0" />
                      <strong className="text-[13px] font-semibold font-mono-num">
                        {n.name}
                      </strong>
                    </div>
                  </td>
                  <td className="py-3 px-3 whitespace-nowrap">
                    <code
                      className={`px-2 py-0.5 rounded border text-[11px] font-mono-num ${
                        isMacvlan
                          ? 'bg-[var(--accent-soft)] border-[var(--selected-border)] text-[var(--accent)] font-semibold'
                          : 'bg-[var(--surface-2)] border-[var(--border)]'
                      }`}
                    >
                      {n.driver}
                    </code>
                  </td>
                  <td className="py-3 px-3 text-xs whitespace-nowrap">
                    {isMacvlan ? (
                      <div className="space-y-0.5">
                        <div className="font-mono-num text-[var(--fg)]">
                          {n.parent || '—'}
                        </div>
                        {n.hostAccess ? (
                          <div className="flex flex-wrap items-center gap-1">
                            <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10px] font-medium bg-[var(--success-soft)] text-[var(--success)]">
                              <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)]" />
                              互通已启用{n.shimName ? ` · ${n.shimName}` : ''}
                            </span>
                            {n.mode === 'dynamic' && (
                              <span
                                title={
                                  n.dynamicCidrs?.length
                                    ? `活跃 /32 路由：${n.dynamicCidrs.join(', ')}`
                                    : '动态 /32 模式：容器启动后自动添加 /32 互通路由'
                                }
                                className="inline-flex items-center px-1.5 py-0.5 rounded-full text-[10px] font-medium bg-[var(--accent-soft)] text-[var(--accent)]"
                              >
                                动态 /32
                                {n.dynamicCidrs?.length
                                  ? ` · ${n.dynamicCidrs.length}`
                                  : ''}
                              </span>
                            )}
                          </div>
                        ) : (
                          <span className="inline-flex items-center px-1.5 py-0.5 rounded-full text-[10px] bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
                            未启用宿主机互通
                          </span>
                        )}
                      </div>
                    ) : (
                      <span
                        className="text-[var(--fg-3)]"
                        title="仅 macvlan 网络显示父网卡与宿主机互通状态"
                      >
                        {n.driver === 'host'
                          ? '宿主机网络'
                          : n.driver === 'bridge'
                            ? '仅 macvlan'
                            : '—'}
                      </span>
                    )}
                  </td>
                  <td className="py-3 px-3 font-mono-num text-xs text-[var(--fg-2)] whitespace-nowrap">
                    <div>{n.subnet || '—'}</div>
                    {isMacvlan && n.mode === 'dynamic' ? (
                      <div className="text-[11px] text-[var(--fg-3)]">
                        手动指定 IP（动态 /32）
                        {n.gateway ? ` · 网关 ${n.gateway}` : ''}
                      </div>
                    ) : (
                      (n.ipRange || n.gateway) && (
                        <div className="text-[11px] text-[var(--fg-3)]">
                          {n.ipRange ? `池 ${n.ipRange}` : ''}
                          {n.ipRange && n.gateway ? ' · ' : ''}
                          {n.gateway ? `网关 ${n.gateway}` : ''}
                        </div>
                      )
                    )}
                  </td>
                  <td className="py-3 px-3 font-mono-num text-xs whitespace-nowrap">
                    {n.containers}
                  </td>
                  <td className="py-3 px-4 w-px whitespace-nowrap text-left">
                    <div className="flex items-center justify-start gap-1.5">
                      {isMacvlan && (
                        <button
                          type="button"
                          title={`查看 ${n.name} Compose 引用示例`}
                          aria-label={`查看 ${n.name} Compose 引用示例`}
                          onClick={() => setSnippetNet(n)}
                          className="w-[29px] h-[29px] rounded-[7px] border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--accent-soft)] hover:text-[var(--accent)] grid place-items-center cursor-pointer"
                        >
                          <Code2 className="w-[15px] h-[15px]" />
                        </button>
                      )}
                      <button
                        type="button"
                        title={`删除网络 ${n.name}`}
                        aria-label={`删除网络 ${n.name}`}
                        disabled={locked}
                        onClick={() => setRemoveTarget(n.name)}
                        className="w-[29px] h-[29px] rounded-[7px] border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)] hover:border-[var(--danger)]/35 grid place-items-center disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
                      >
                        <Trash2 className="w-[15px] h-[15px]" />
                      </button>
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>

      {createOpen && (
        <Modal
          title="新建网络"
          subtitle="支持隔离 bridge 网桥，或参考 Unraid 的 macvlan（宿主机网段 + 可选宿主机互通）。"
          onClose={() => !submitting && setCreateOpen(false)}
          footer={
            <>
              <button
                type="button"
                disabled={submitting}
                onClick={() => setCreateOpen(false)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer disabled:opacity-50"
              >
                取消
              </button>
              <button
                type="button"
                disabled={submitting}
                onClick={() => void handleCreate()}
                className="inline-flex items-center gap-1 h-8 px-3.5 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold cursor-pointer disabled:opacity-60"
              >
                <Plus className="w-3.5 h-3.5" /> {submitting ? '创建中…' : '创建'}
              </button>
            </>
          }
        >
          <div className="space-y-3.5 text-xs">
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <label className="block space-y-1.5">
                <span className="font-medium text-[var(--fg-2)]">网络名称</span>
                <input
                  autoFocus
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={driver === 'macvlan' ? 'lan' : 'my-network'}
                  className={`${fieldClass} h-9 font-mono-num`}
                />
              </label>
              <label className="block space-y-1.5">
                <span className="font-medium text-[var(--fg-2)]">网络驱动</span>
                <select
                  aria-label="网络驱动"
                  value={driver}
                  onChange={(e) => {
                    setError('');
                    setDriver(e.target.value as 'bridge' | 'macvlan');
                  }}
                  className={`${fieldClass} h-9`}
                >
                  <option value="bridge">bridge（隔离网桥）</option>
                  <option value="macvlan">macvlan（宿主机网段）</option>
                </select>
              </label>
            </div>

            {driver === 'bridge' ? (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <label className="block space-y-1.5">
                  <span className="font-medium text-[var(--fg-2)]">子网 CIDR（可选）</span>
                  <input
                    value={subnet}
                    onChange={(e) => setSubnet(e.target.value)}
                    placeholder="自动分配，如 172.30.0.0/16"
                    className={`${fieldClass} h-9 font-mono-num`}
                  />
                </label>
                <label className="block space-y-1.5">
                  <span className="font-medium text-[var(--fg-2)]">网关（可选）</span>
                  <input
                    value={gateway}
                    onChange={(e) => setGateway(e.target.value)}
                    placeholder="自动分配，如 172.30.0.1"
                    className={`${fieldClass} h-9 font-mono-num`}
                  />
                </label>
              </div>
            ) : (
              <>
                <label className="block space-y-1.5">
                  <span className="font-medium text-[var(--fg-2)]">父网卡（物理有线接口）</span>
                  <select
                    aria-label="父网卡"
                    value={parent}
                    disabled={parentsLoading}
                    onChange={(e) => {
                      const next = parents.find((p) => p.name === e.target.value);
                      if (next) applyParentDefaults(next);
                      else setParent(e.target.value);
                    }}
                    className={`${fieldClass} h-9 font-mono-num`}
                  >
                    {parents.length === 0 && (
                      <option value="">{parentsLoading ? '正在检测网卡…' : '未检测到可用有线网卡'}</option>
                    )}
                    {parents.map((p) => (
                      <option key={p.name} value={p.name}>
                        {p.name}
                        {p.ipv4 ? ` (${p.ipv4})` : ' (无 IPv4)'}
                        {p.speedMbps ? ` · ${p.speedMbps}Mbps` : ''}
                        {p.defaultRoute ? ' · 默认路由' : ''}
                      </option>
                    ))}
                  </select>
                </label>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <label className="block space-y-1.5">
                    <span className="font-medium text-[var(--fg-2)]">子网 CIDR</span>
                    <input
                      value={subnet}
                      onChange={(e) => setSubnet(e.target.value)}
                      placeholder="10.10.10.0/24"
                      className={`${fieldClass} h-9 font-mono-num`}
                    />
                  </label>
                  <label className="block space-y-1.5">
                    <span className="font-medium text-[var(--fg-2)]">网关</span>
                    <input
                      value={gateway}
                      onChange={(e) => setGateway(e.target.value)}
                      placeholder="10.10.10.254"
                      className={`${fieldClass} h-9 font-mono-num`}
                    />
                  </label>
                </div>

                <label className="block space-y-1.5">
                  <span className="font-medium text-[var(--fg-2)]">IP 分配方式</span>
                  <select
                    aria-label="IP 分配方式"
                    value={ipMode}
                    onChange={(e) => {
                      setError('');
                      setIpMode(e.target.value as 'dynamic' | 'range');
                    }}
                    className={`${fieldClass} h-9`}
                  >
                    <option value="dynamic">逐容器手动指定 IP（动态 /32，推荐）</option>
                    <option value="range">固定 IP 范围池（CIDR 自动分配）</option>
                  </select>
                </label>

                {ipMode === 'dynamic' ? (
                  <div className="p-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/50 text-[11px] text-[var(--fg-2)] leading-relaxed">
                    无需划分连续 IP 段。Docker 会锁定自动分配池（仅保留宿主机{' '}
                    <code className="font-mono-num">
                      {selectedParent?.ipv4 ? `${selectedParent.ipv4}/32` : '/32'}
                    </code>
                    ），防止忘记写 IP 时误撞局域网设备；每个容器手动指定{' '}
                    <code className="font-mono-num">ipv4_address</code> 后，系统会实时为该容器维护精确的{' '}
                    <code className="font-mono-num">/32</code> 路由、ARP 与防火墙规则，并在容器停止后自动回收。
                  </div>
                ) : (
                  <label className="block space-y-1.5">
                    <span className="font-medium text-[var(--fg-2)]">
                      容器 IP 范围 CIDR{hostAccess ? '（必填）' : '（建议填写）'}
                    </span>
                    <input
                      value={ipRange}
                      onChange={(e) => setIpRange(e.target.value)}
                      placeholder="10.10.10.64/27"
                      className={`${fieldClass} h-9 font-mono-num`}
                    />
                    <span className="block text-[11px] text-[var(--fg-3)] leading-relaxed">
                      请确保此范围与路由器 DHCP 地址池错开，且不包含网关和宿主机 IP
                      {selectedParent?.ipv4 ? `（${selectedParent.ipv4}）` : ''}。
                    </span>
                  </label>
                )}

                <label className="flex items-start gap-2.5 p-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/60 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={hostAccess}
                    onChange={(e) => setHostAccess(e.target.checked)}
                    className="mt-0.5"
                  />
                  <span className="space-y-1">
                    <strong className="block text-[var(--fg)]">
                      允许与宿主机互通（参考 Unraid shim 模式）
                    </strong>
                    <span className="block text-[11px] text-[var(--fg-2)] leading-relaxed">
                      自动在宿主机创建{' '}
                      <code className="font-mono-num">{selectedParent?.shimName || 'shim-<iface>'}</code>{' '}
                      并配置{ipMode === 'dynamic' ? '按容器动态 /32 ' : '精确容器段'}路由、ARP 防冲突规则与防火墙放行（支持容器访问宿主机 HarborDesk / SMB / host 模式服务）。重启后自动恢复。
                    </span>
                  </span>
                </label>

                <p className="text-[11px] text-[var(--fg-2)] m-0 leading-relaxed">
                  提示：macvlan 容器直接使用自己的局域网 IP 访问，Compose 中无需且不应配置{' '}
                  <code className="font-mono-num">ports:</code> 端口映射。
                </p>
              </>
            )}

            {error && (
              <p role="alert" className="text-[var(--danger)] m-0">
                {error}
              </p>
            )}
          </div>
        </Modal>
      )}

      {snippetNet && (
        <Modal
          title={`Compose 引用示例 · ${snippetNet.name}`}
          subtitle="将服务加入该外部 macvlan 网络即可获得宿主机网段独立 IP。"
          onClose={() => setSnippetNet(null)}
          footer={
            <>
              <button
                type="button"
                onClick={() => {
                  void copyText(buildMacvlanComposeSnippet(snippetNet))
                    .then(() => onToast?.('已复制 Compose 示例'))
                    .catch(() => onToast?.('复制失败，请手动选择'));
                }}
                className="inline-flex items-center gap-1 h-8 px-3 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold cursor-pointer"
              >
                <Copy className="w-3.5 h-3.5" /> 复制
              </button>
              <button
                type="button"
                onClick={() => setSnippetNet(null)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer"
              >
                关闭
              </button>
            </>
          }
        >
          <pre className="m-0 p-3.5 rounded-xl bg-[var(--code-bg)] text-slate-200 text-xs font-mono-num overflow-auto">
            {buildMacvlanComposeSnippet(snippetNet)}
          </pre>
        </Modal>
      )}

      {removeTarget && (
        <Modal
          title={`移除网络 ${removeTarget}？`}
          onClose={() => setRemoveTarget(null)}
          footer={
            <>
              <button
                type="button"
                onClick={() => setRemoveTarget(null)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                onClick={() => {
                  const target = removeTarget;
                  void onAction('network.remove', { name: target })
                    .then(() => setRemoveTarget(null))
                    .catch(() => {});
                }}
                className="h-8 px-3.5 rounded-lg bg-[var(--danger-btn)] hover:bg-[var(--danger-btn-hover)] text-white text-xs font-semibold cursor-pointer transition-colors"
              >
                确认移除
              </button>
            </>
          }
        >
          <p className="text-sm text-[var(--fg)] m-0">
            未使用的 Docker 网络会被移除；若启用了 macvlan 宿主机互通，相关路由和不再被占用的 shim 接口会同步清理。
          </p>
        </Modal>
      )}
    </div>
  );
}
