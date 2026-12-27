import { useState } from 'react';
import {
  Database,
  Download,
  Network,
  Plus,
  Search,
  Trash2,
} from 'lucide-react';
import type { DemoNetwork, DemoVolume } from '../types';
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
  networks: DemoNetwork[];
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
}

export function NetworksPanel({ networks, onAction }: NetworksPanelProps) {
  const [query, setQuery] = useState('');
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState('');
  const [error, setError] = useState('');
  const [removeTarget, setRemoveTarget] = useState<string | null>(null);

  const filtered = networks.filter((n) =>
    n.name.toLowerCase().includes(query.toLowerCase()),
  );

  async function handleCreate() {
    const trimmed = name.trim();
    if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(trimmed)) {
      setError('名称需为小写字母、数字、- 或 _，最多 63 位');
      return;
    }
    setError('');
    await onAction('network.create', { name: trimmed });
    setName('');
    setCreateOpen(false);
  }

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
          onClick={() => {
            setName('');
            setError('');
            setCreateOpen(true);
          }}
          className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold cursor-pointer"
        >
          <Plus className="w-3.5 h-3.5" /> 新建网络
        </button>
      </div>

      <div className="rounded-[14px] overflow-x-auto hd-card">
        <table
          className="w-full min-w-[600px] border-collapse text-sm"
          aria-label="网络列表"
        >
          <thead>
            <tr className="bg-[var(--surface-2)] text-left text-xs text-[var(--fg-2)] border-b border-[var(--border)]">
              <th className="py-2.5 px-4 font-medium">网络名称</th>
              <th className="py-2.5 px-3 font-medium">驱动</th>
              <th className="py-2.5 px-3 font-medium">子网</th>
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
                    <code className="px-2 py-0.5 rounded bg-[var(--surface-2)] border border-[var(--border)] text-[11px] font-mono-num">
                      {n.driver}
                    </code>
                  </td>
                  <td className="py-3 px-3 font-mono-num text-xs text-[var(--fg-2)] whitespace-nowrap">
                    {n.subnet || '—'}
                  </td>
                  <td className="py-3 px-3 font-mono-num text-xs whitespace-nowrap">
                    {n.containers}
                  </td>
                  <td className="py-3 px-4 w-px whitespace-nowrap text-left">
                    <div className="flex justify-start">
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
          subtitle="创建 Docker bridge 网络，名称仅包含小写字母、数字、短横线与下划线。"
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
              <span className="font-medium text-[var(--fg-2)]">网络名称</span>
              <input
                autoFocus
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="my-network"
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
            未使用的 Docker 网络会被移除。
          </p>
        </Modal>
      )}
    </div>
  );
}
