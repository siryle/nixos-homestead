import { useState } from 'react';
import { HardDrive, Plus, Search, Trash2, Upload } from 'lucide-react';
import type { DemoImage } from '../types';
import { Modal } from './Modal';
import { fieldClass } from './ManagementUI';

function formatMB(mb: number): string {
  if (mb >= 1024) return `${(mb / 1024).toFixed(2)} GB`;
  return `${mb} MB`;
}

function deriveRepoName(repo: string): string {
  if (!repo || repo === '<none>') return '';
  const parts = repo.split('/');
  return (parts[parts.length - 1] || '').toLowerCase();
}

interface ImagesPanelProps {
  images: DemoImage[];
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
}

export function ImagesPanel({ images, onAction }: ImagesPanelProps) {
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<'all' | 'used' | 'unused'>('all');
  const [pullOpen, setPullOpen] = useState(false);
  const [pullInput, setPullInput] = useState('');
  const [pruneOpen, setPruneOpen] = useState(false);
  const [pruneAll, setPruneAll] = useState(false);
  const [pushTarget, setPushTarget] = useState<DemoImage | null>(null);
  const [removeTarget, setRemoveTarget] = useState<DemoImage | null>(null);

  // Push modal form state
  const [platform, setPlatform] = useState<
    'github' | 'gitea' | 'dockerhub' | 'custom'
  >('github');
  const [server, setServer] = useState('ghcr.io');
  const [namespace, setNamespace] = useState('my-org');
  const [repoName, setRepoName] = useState('');
  const [tag, setTag] = useState('latest');
  const [cleanupTempTag, setCleanupTempTag] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const filtered = images.filter((i) => {
    const matchQ = `${i.repository}:${i.tag}`
      .toLowerCase()
      .includes(query.toLowerCase());
    if (!matchQ) return false;
    if (filter === 'used') return i.inUse;
    if (filter === 'unused') return !i.inUse;
    return true;
  });

  const unusedTotalMB = images
    .filter((i) => !i.inUse)
    .reduce((sum, i) => sum + i.sizeMb, 0);
  const danglingMB = images
    .filter(
      (i) => !i.inUse && (i.repository === '<none>' || i.tag === '<none>'),
    )
    .reduce((sum, i) => sum + i.sizeMb, 0);

  function openPush(img: DemoImage) {
    const untagged = img.repository === '<none>' || img.tag === '<none>';
    setPushTarget(img);
    setPlatform('github');
    setServer('ghcr.io');
    setNamespace('my-org');
    setRepoName(deriveRepoName(img.repository));
    setTag(img.tag === '<none>' ? 'latest' : img.tag);
    setCleanupTempTag(!untagged);
    setError('');
  }

  function changePlatform(next: 'github' | 'gitea' | 'dockerhub' | 'custom') {
    setPlatform(next);
    if (next === 'github') setServer('ghcr.io');
    else if (next === 'dockerhub') setServer('docker.io');
    else setServer('');
    setError('');
  }

  const isUntagged = pushTarget
    ? pushTarget.repository === '<none>' || pushTarget.tag === '<none>'
    : false;
  const activeServer = (
    platform === 'github'
      ? 'ghcr.io'
      : platform === 'dockerhub'
        ? 'docker.io'
        : server
  ).trim();
  const targetRef = `${activeServer || '<仓库地址>'}/${namespace.trim().toLowerCase() || '<命名空间>'}/${repoName.trim().toLowerCase() || '<镜像名>'}:${tag.trim() || 'latest'}`;
  const sourceRef = pushTarget
    ? isUntagged
      ? pushTarget.id
      : `${pushTarget.repository}:${pushTarget.tag}`
    : '';
  const needsTag = targetRef !== sourceRef;
  const effectiveCleanup = isUntagged ? false : cleanupTempTag;

  return (
    <div className="space-y-4">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex flex-wrap items-center gap-2">
          <label className="flex items-center gap-1.5 h-8 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)] w-52">
            <Search className="w-3.5 h-3.5 shrink-0" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索镜像…"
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
            onClick={() => {
              setPruneAll(false);
              setError('');
              setPruneOpen(true);
            }}
            className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg border border-[var(--border)] text-xs hover:bg-[var(--hover)] cursor-pointer"
          >
            <Trash2 className="w-3.5 h-3.5" /> 清理镜像
          </button>
          <button
            type="button"
            onClick={() => {
              setPullInput('');
              setError('');
              setPullOpen(true);
            }}
            className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" /> 拉取镜像
          </button>
        </div>
      </div>

      {/* Table */}
      <div className="rounded-[14px] overflow-x-auto hd-card">
        <table
          className="w-full min-w-[680px] border-collapse text-sm"
          aria-label="镜像列表"
        >
          <thead>
            <tr className="bg-[var(--surface-2)] text-left text-xs text-[var(--fg-2)] border-b border-[var(--border)]">
              <th className="py-2.5 px-4 font-medium">镜像名称</th>
              <th className="py-2.5 px-3 font-medium">标签</th>
              <th className="py-2.5 px-3 font-medium">大小</th>
              <th className="py-2.5 px-3 font-medium">使用状态</th>
              <th className="py-2.5 px-4 font-medium w-px whitespace-nowrap text-left">
                操作
              </th>
            </tr>
          </thead>
          <tbody>
            {filtered.map((img) => (
              <tr
                key={`${img.id}-${img.repository}-${img.tag}`}
                className="border-b last:border-b-0 border-[var(--border)] hover:bg-[var(--hover)]/55"
              >
                <td className="py-3 px-4">
                  <div className="flex items-center gap-2.5 min-w-0">
                    <HardDrive className="w-4 h-4 text-[var(--accent)] shrink-0" />
                    <div className="min-w-0">
                      <div className="text-[13px] font-semibold truncate">
                        {img.repository}
                      </div>
                      <div className="text-[11px] font-mono-num text-[var(--fg-2)]">
                        {img.id.slice(0, 23)}
                      </div>
                    </div>
                  </div>
                </td>
                <td className="py-3 px-3 whitespace-nowrap">
                  <code className="px-2 py-0.5 rounded bg-[var(--surface-2)] border border-[var(--border)] text-[11px] font-mono-num">
                    {img.tag}
                  </code>
                </td>
                <td className="py-3 px-3 font-mono-num text-xs whitespace-nowrap">
                  {formatMB(img.sizeMb)}
                </td>
                <td className="py-3 px-3 whitespace-nowrap">
                  {img.inUse ? (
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
                  <div className="flex items-center justify-start gap-[5px]">
                    <button
                      type="button"
                      title={`推送镜像 ${img.repository}:${img.tag}`}
                      aria-label={`推送镜像 ${img.repository}:${img.tag}`}
                      onClick={() => openPush(img)}
                      className="w-[29px] h-[29px] rounded-[7px] border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] grid place-items-center cursor-pointer"
                    >
                      <Upload className="w-[15px] h-[15px]" />
                    </button>
                    <button
                      type="button"
                      title={`删除镜像 ${img.repository}`}
                      aria-label={`删除镜像 ${img.repository}`}
                      disabled={img.inUse}
                      onClick={() => {
                        setError('');
                        setRemoveTarget(img);
                      }}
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

      {/* Pull Image Modal */}
      {pullOpen && (
        <Modal
          title="拉取 Docker 镜像"
          subtitle="支持 Docker Hub、GHCR 和私有镜像仓库。"
          onClose={() => !busy && setPullOpen(false)}
          footer={
            <>
              <button
                type="button"
                disabled={busy}
                onClick={() => setPullOpen(false)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={busy || !pullInput.trim()}
                onClick={async () => {
                  setBusy(true);
                  setError('');
                  try {
                    await onAction('image.pull', { image: pullInput.trim() });
                    setPullOpen(false);
                  } catch (e) {
                    setError(e instanceof Error ? e.message : String(e));
                  } finally {
                    setBusy(false);
                  }
                }}
                className="inline-flex items-center gap-1 h-8 px-3.5 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold disabled:opacity-40 cursor-pointer"
              >
                <Plus className="w-3.5 h-3.5" /> 开始拉取
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">镜像地址</span>
              <input
                autoFocus
                value={pullInput}
                onChange={(e) => setPullInput(e.target.value)}
                placeholder="nginx:stable"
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

      {/* Push Image Modal (aligned with StackPier Resources.tsx) */}
      {pushTarget && (
        <Modal
          title="推送本地镜像"
          subtitle="自动打标并推送到 GitHub (GHCR)、Gitea、Docker Hub 或自定义仓库。"
          onClose={() => !busy && setPushTarget(null)}
          footer={
            <>
              <button
                type="button"
                disabled={busy}
                onClick={() => setPushTarget(null)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={async () => {
                  if (!activeServer) {
                    setError('请填写目标仓库地址');
                    return;
                  }
                  if (!repoName.trim()) {
                    setError('请输入目标镜像名称');
                    return;
                  }
                  setBusy(true);
                  setError('');
                  try {
                    await onAction('image.push', {
                      targetRef,
                      sourceId: pushTarget.id,
                      sourceRepository: pushTarget.repository,
                      sourceTag: pushTarget.tag,
                      server: activeServer,
                      namespace: namespace.trim().toLowerCase(),
                      repository: repoName.trim().toLowerCase(),
                      tag: tag.trim() || 'latest',
                      cleanupTempTag,
                    });
                    setPushTarget(null);
                  } catch (e) {
                    setError(e instanceof Error ? e.message : String(e));
                  } finally {
                    setBusy(false);
                  }
                }}
                className="inline-flex items-center gap-1.5 h-8 px-3.5 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold cursor-pointer"
              >
                <Upload className="w-3.5 h-3.5" />{' '}
                {busy ? '正在提交…' : '开始推送'}
              </button>
            </>
          }
        >
          <div className="space-y-4 text-xs">
            <div className="flex items-center justify-between gap-2 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] px-3.5 py-2.5">
              <div className="min-w-0">
                <div className="text-[11px] text-[var(--fg-2)]">源本地镜像</div>
                <div className="font-mono-num font-semibold truncate">
                  {sourceRef}
                </div>
              </div>
              <span className="font-mono-num text-[var(--fg-2)] shrink-0">
                {formatMB(pushTarget.sizeMb)}
              </span>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">仓库平台</span>
                <select
                  value={platform}
                  onChange={(e) =>
                    changePlatform(
                      e.target.value as
                        'github' | 'gitea' | 'dockerhub' | 'custom',
                    )
                  }
                  className={`${fieldClass} h-9`}
                >
                  <option value="github">GitHub (GHCR)</option>
                  <option value="gitea">Gitea</option>
                  <option value="dockerhub">Docker Hub</option>
                  <option value="custom">自定义 OCI</option>
                </select>
              </label>
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">仓库地址</span>
                <input
                  value={activeServer}
                  readOnly={platform === 'github' || platform === 'dockerhub'}
                  onChange={(e) => setServer(e.target.value)}
                  placeholder={
                    platform === 'gitea'
                      ? 'git.home.example.com'
                      : 'registry.example.com'
                  }
                  className={`${fieldClass} h-9 font-mono-num read-only:opacity-75`}
                />
              </label>
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">
                  命名空间 / 组织名
                </span>
                <input
                  value={namespace}
                  onChange={(e) => setNamespace(e.target.value)}
                  className={`${fieldClass} h-9 font-mono-num`}
                />
              </label>
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">
                  目标镜像名称
                </span>
                <input
                  value={repoName}
                  onChange={(e) => setRepoName(e.target.value)}
                  placeholder="my-app"
                  className={`${fieldClass} h-9 font-mono-num`}
                />
              </label>
            </div>

            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">目标标签</span>
              <input
                value={tag}
                onChange={(e) => setTag(e.target.value)}
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>

            <label className="flex items-start gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={effectiveCleanup}
                disabled={isUntagged}
                onChange={(e) => setCleanupTempTag(e.target.checked)}
                className="mt-0.5"
              />
              <span>
                <span className="block font-medium text-[var(--fg)]">
                  推送完成后清理本次新建的临时本地标签
                </span>
                <span className="text-[var(--fg-2)]">
                  {isUntagged
                    ? '源镜像无本地标签，为避免删除原镜像将自动保留新建标签。'
                    : '若目标标签此前不存在，推送结束后执行 docker image rm 清理别名。'}
                </span>
              </span>
            </label>

            <div className="rounded-xl border border-[var(--border)] bg-[var(--code-bg)] text-[var(--code-fg)] p-3.5 font-mono-num text-[11px] space-y-1 overflow-x-auto">
              <div className="text-slate-400">将按顺序执行的 Docker 操作</div>
              {needsTag && (
                <div>
                  docker tag {pushTarget.id.slice(0, 19)} {targetRef}
                </div>
              )}
              <div>docker push {targetRef}</div>
              {effectiveCleanup && needsTag && (
                <div>docker image rm {targetRef} # 若本次新建</div>
              )}
            </div>

            {error && (
              <p role="alert" className="text-[var(--danger)] m-0">
                {error}
              </p>
            )}
          </div>
        </Modal>
      )}

      {/* Prune Unused Images Modal */}
      {pruneOpen && (
        <Modal
          title="清理未使用镜像"
          subtitle="Docker 会保留正在被容器引用的镜像。"
          onClose={() => !busy && setPruneOpen(false)}
          footer={
            <>
              <button
                type="button"
                disabled={busy}
                onClick={() => setPruneOpen(false)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={async () => {
                  setBusy(true);
                  setError('');
                  try {
                    await onAction('image.prune', { all: pruneAll });
                    setPruneOpen(false);
                  } catch (e) {
                    setError((e as Error).message);
                  } finally {
                    setBusy(false);
                  }
                }}
                className="inline-flex items-center gap-1.5 h-8 px-3.5 rounded-lg bg-[var(--danger-btn)] hover:bg-[var(--danger-btn-hover)] text-white text-xs font-semibold cursor-pointer transition-colors"
              >
                <Trash2 className="w-3.5 h-3.5" /> 确认清理
              </button>
            </>
          }
        >
          <div className="space-y-4 text-xs">
            <div className="flex items-center gap-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] p-4">
              <Trash2 className="w-6 h-6 text-[var(--danger)] shrink-0" />
              <div>
                <div className="text-lg font-semibold font-mono-num">
                  {formatMB(pruneAll ? unusedTotalMB : danglingMB)}
                </div>
                <div className="text-[var(--fg-2)]">
                  {pruneAll
                    ? '全部未引用镜像的估算大小'
                    : '悬空（<none>）镜像的估算大小'}
                </div>
              </div>
            </div>

            <label className="flex items-start gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={pruneAll}
                onChange={(e) => setPruneAll(e.target.checked)}
                className="mt-0.5"
              />
              <span>
                <span className="block font-medium text-[var(--fg)]">
                  同时清理带标签的未使用镜像
                </span>
                <span className="text-[var(--fg-2)]">
                  默认只清理悬空镜像。勾选后也会移除未被容器引用的旧版本镜像。
                </span>
              </span>
            </label>

            <p className="text-[var(--fg-2)] leading-relaxed m-0">
              旧镜像删除后将无法离线恢复该版本。共享镜像层可能使实际释放空间小于估算值。
            </p>
            {error && (
              <p role="alert" className="text-[var(--danger)] m-0">
                {error}
              </p>
            )}
          </div>
        </Modal>
      )}

      {/* Remove Single Image Confirm Modal */}
      {removeTarget && (
        <Modal
          title="删除这个镜像？"
          onClose={() => !busy && setRemoveTarget(null)}
          footer={
            <>
              <button
                type="button"
                disabled={busy}
                onClick={() => setRemoveTarget(null)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer disabled:opacity-40"
              >
                取消
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={async () => {
                  setBusy(true);
                  setError('');
                  try {
                    await onAction('image.remove', {
                      id: removeTarget.id,
                      repository: removeTarget.repository,
                      tag: removeTarget.tag,
                    });
                    setRemoveTarget(null);
                  } catch (e) {
                    setError((e as Error).message);
                  } finally {
                    setBusy(false);
                  }
                }}
                className="h-8 px-3.5 rounded-lg bg-[var(--danger-btn)] hover:bg-[var(--danger-btn-hover)] text-white text-xs font-semibold cursor-pointer transition-colors disabled:opacity-40"
              >
                {busy ? '删除中…' : '确认删除'}
              </button>
            </>
          }
        >
          <div className="space-y-2.5">
            <p className="text-sm text-[var(--fg)] m-0">
              <code className="font-mono-num">
                {removeTarget.repository}:{removeTarget.tag}
              </code>{' '}
              将从本地删除。需要使用时可重新拉取。
            </p>
            {error && (
              <p role="alert" className="text-xs text-[var(--danger)] m-0">
                {error}
              </p>
            )}
          </div>
        </Modal>
      )}
    </div>
  );
}
