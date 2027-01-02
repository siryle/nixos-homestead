import { BundleTarget } from './OpsPanel';
import { useEffect, useRef, useState } from 'react';
import { request } from '../api';
import { formatBytes, formatTime } from '../lib/format';
import type { DemoStack, LiveBackup, LiveWorkspace } from '../types';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';

type Action = (
  type: string,
  payload?: Record<string, unknown>,
) => Promise<void>;

export function BackupsPanel({
  backups,
  onAction,
}: {
  backups: LiveBackup[];
  onAction: Action;
}) {
  const [query, setQuery] = useState(''),
    [kind, setKind] = useState('all'),
    [selected, setSelected] = useState<string[]>([]);
  const [dialog, setDialog] = useState<{
    kind: 'create' | 'delete' | 'restore';
    backup?: LiveBackup;
  } | null>(null);
  const visible = backups.filter(
    (b) =>
      (kind === 'all' || b.kind === kind) &&
      `${b.name} ${b.volume ?? ''}`.toLowerCase().includes(query.toLowerCase()),
  );
  return (
    <div className="space-y-4 text-xs">
      <div className="flex flex-wrap gap-3 items-center">
        <h2 className="font-semibold text-sm mr-auto">
          应用栈与数据卷归档 · {backups.length} 项
        </h2>
        <button
          type="button"
          className={buttonClass}
          onClick={() => setDialog({ kind: 'create' })}
        >
          备份全部应用栈配置
        </button>
        <button
          type="button"
          disabled={!selected.some((id) => backups.some((b) => b.id === id))}
          className={buttonClass + ' text-[var(--danger)]'}
          onClick={() => setDialog({ kind: 'delete' })}
        >
          删除所选
        </button>
      </div>
      <div className="flex gap-3">
        <input
          aria-label="搜索备份"
          placeholder="名称或数据卷"
          className={fieldClass}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <select
          aria-label="备份类型"
          className={fieldClass}
          value={kind}
          onChange={(e) => setKind(e.target.value)}
        >
          <option value="all">所有类型</option>
          <option value="config">应用栈配置</option>
          <option value="volume">数据卷</option>
          <option value="application">应用迁移包</option>
        </select>
      </div>
      <div className="rounded-xl border border-[var(--border)] overflow-auto bg-[var(--surface)]">
        <table className="w-full text-left">
          <thead className="bg-[var(--surface-2)] text-[11px] text-[var(--fg-2)]">
            <tr>
              <th className="p-3 w-10 font-medium">
                <input
                  type="checkbox"
                  aria-label="选择当前列表全部备份"
                  checked={
                    visible.length > 0 &&
                    visible.every((b) => selected.includes(b.id))
                  }
                  onChange={(e) =>
                    setSelected(
                      e.target.checked ? visible.map((b) => b.id) : [],
                    )
                  }
                />
              </th>
              {['备份', '大小 / 时间', '操作'].map((t) => (
                <th
                  key={t}
                  className={
                    'p-3 font-medium ' +
                    (t === '操作' ? 'text-left w-px whitespace-nowrap' : '')
                  }
                >
                  {t}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {visible.map((b) => (
              <tr key={b.id} className="border-t border-[var(--border)]">
                <td className="p-3">
                  <input
                    type="checkbox"
                    aria-label={'选择 ' + b.name}
                    checked={selected.includes(b.id)}
                    onChange={(e) =>
                      setSelected((current) =>
                        e.target.checked
                          ? [...current, b.id]
                          : current.filter((id) => id !== b.id),
                      )
                    }
                  />
                </td>
                <td className="p-3">
                  <strong>{b.name}</strong>
                  <p className="text-[var(--fg-2)] mt-1">
                    {b.kind === 'application' ? '应用迁移包' : b.kind === 'config'
                      ? `${b.stacks ?? 0} 个应用栈配置`
                      : `数据卷：${b.volume}`}
                    {b.hot ? ' · 在线分层' : ''}
                    {b.encrypted ? ' · AES-256 加密' : ''}
                  </p>
                  {!!b.excludedMounts?.length && (
                    <p className="text-[var(--fg-3)]">
                      分层跳过：{b.excludedMounts.join('；')}
                    </p>
                  )}
                  {!!b.skipped?.length && (
                    <p className="text-[var(--warning)]">
                      未纳入：{b.skipped.join('、')}
                    </p>
                  )}
                </td>
                <td className="p-3 whitespace-nowrap">
                  {formatBytes(b.size)}
                  <p className="text-[var(--fg-2)]">
                    {formatTime(b.createdAt)}
                  </p>
                </td>
                <td className="p-3 w-px whitespace-nowrap text-left">
                  <div className="flex justify-start gap-2 whitespace-nowrap">
                    <a
                      className={buttonClass}
                      href={`/api/docker/backups/${encodeURIComponent(b.id)}/download`}
                    >
                      下载
                    </a>
                    <button
                      type="button"
                      className={buttonClass}
                      onClick={() => setDialog({ kind: 'restore', backup: b })}
                    >
                      {b.kind==='application'?'恢复演练':'恢复'}
                    </button>
                    {b.kind==='application'&&<BundleTarget id={b.id}/>}
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {!visible.length && (
          <p className="p-10 text-center text-[var(--fg-2)]">
            暂无备份。数据卷备份在数据卷页创建。
          </p>
        )}
      </div>
      {dialog && (
        <ActionDialog
          title={
            dialog.kind === 'create'
              ? '创建配置备份'
              : dialog.kind === 'restore'
                ? '恢复 ' + dialog.backup?.name
                : '删除所选备份'
          }
          onClose={() => setDialog(null)}
          danger={dialog.kind !== 'create'}
          message={
            dialog.kind === 'create'
              ? '只保存 Compose 与 .env，不包含业务数据。'
              : dialog.kind === 'delete'
                ? '将永久删除所选备份文件。'
                : dialog.backup?.kind==='application' ? '校验并解包至临时目录，完成后清理。请预留足够磁盘空间。' : dialog.backup?.kind === 'volume'
                  ? '请先停止关联容器并确认目标卷不存在；恢复会校验备份，目标卷已存在时会拒绝覆盖。'
                  : '恢复前会备份现有配置；仅恢复 Compose 与 .env，不会自动部署应用栈。'
          }
          onSubmit={async () => {
            if (dialog.kind === 'create') await onAction('backup.create');
            else if (dialog.kind === 'restore') {
              let passphrase = '';
              if (dialog.backup?.encrypted) {
                const entered = prompt('该迁移包已加密，请输入解密口令：');
                if (!entered) return;
                passphrase = entered;
              }
              await onAction(
                'backup.restore',
                passphrase
                  ? { id: dialog.backup!.id, passphrase }
                  : { id: dialog.backup!.id },
              );
            }
            else {
              await onAction('backup.delete', {
                ids: selected.filter((id) => backups.some((b) => b.id === id)),
              });
              setSelected([]);
            }
          }}
        />
      )}
    </div>
  );
}

export function DockerCliPanel() {
  const [command, setCommand] = useState('docker ps -a');
  const [history, setHistory] = useState<string[]>([]);
  const [running, setRunning] = useState(false);
  const [taskId, setTaskId] = useState<string | null>(null);
  const [status, setStatus] = useState<string>('');
  const [output, setOutput] = useState<string>('');
  const [error, setError] = useState<string>('');
  const streamRef = useRef<EventSource | null>(null);
  const finishedRef = useRef(false);
  const preRef = useRef<HTMLPreElement>(null);

  useEffect(() => {
    return () => {
      streamRef.current?.close();
      streamRef.current = null;
    };
  }, []);

  useEffect(() => {
    if (preRef.current && running) {
      preRef.current.scrollTop = preRef.current.scrollHeight;
    }
  }, [output, running]);

  async function runCommand(cmdText?: string) {
    const trimmed = (cmdText ?? command).trim();
    if (!trimmed || running) return;
    streamRef.current?.close();
    streamRef.current = null;
    finishedRef.current = false;
    setRunning(true);
    setError('');
    setOutput('');
    setStatus('running');
    setTaskId(null);
    setHistory((items) =>
      [trimmed, ...items.filter((c) => c !== trimmed)].slice(0, 10),
    );
    try {
      const res = await request<{ id?: string; error?: string }>(
        '/api/docker/terminal',
        {
          method: 'POST',
          body: JSON.stringify({ command: trimmed }),
        },
      );
      if (!res.id) {
        setRunning(false);
        setStatus('success');
        setOutput('命令已提交');
        return;
      }
      const fullTaskId = 'container:' + res.id;
      setTaskId(fullTaskId);
      const stream = new EventSource(
        `/api/harbordesk/tasks/${encodeURIComponent(fullTaskId)}/stream`,
      );
      streamRef.current = stream;
      stream.addEventListener('task', (event) => {
        let data: { status?: string; output?: string };
        try {
          data = JSON.parse((event as MessageEvent).data) as {
            status?: string;
            output?: string;
          };
        } catch {
          return;
        }
        if (typeof data.output === 'string') setOutput(data.output);
        if (data.status) setStatus(data.status);
        if (data.status !== 'queued' && data.status !== 'running') {
          finishedRef.current = true;
          setRunning(false);
          stream.close();
          if (streamRef.current === stream) streamRef.current = null;
        }
      });
      stream.onerror = () => {
        if (finishedRef.current) {
          stream.close();
          if (streamRef.current === stream) streamRef.current = null;
          return;
        }
        if (stream.readyState === EventSource.CONNECTING) {
          return;
        }
        setError('输出流连接中断');
        setRunning(false);
        stream.close();
        if (streamRef.current === stream) streamRef.current = null;
      };
    } catch (e) {
      setError((e as Error).message);
      setStatus('error');
      setRunning(false);
    }
  }

  async function cancelCommand() {
    if (!taskId) return;
    try {
      await request(
        `/api/harbordesk/tasks/${encodeURIComponent(taskId)}/cancel`,
        { method: 'POST', body: '{}' },
      );
    } catch (e) {
      setError((e as Error).message);
    }
  }

  const statusMeta =
    status === 'running' || status === 'queued'
      ? { label: '执行中', cls: 'bg-[var(--accent-soft)] text-[var(--accent)]' }
      : status === 'success'
        ? { label: '已完成', cls: 'bg-[var(--success-soft)] text-[var(--success)]' }
        : status === 'error'
          ? { label: '失败', cls: 'bg-[var(--danger-soft)] text-[var(--danger)]' }
          : status === 'canceled'
            ? { label: '已取消', cls: 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]' }
            : null;

  return (
    <div className="space-y-4 text-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold text-sm m-0">Docker CLI</h2>
        {statusMeta && (
          <span className={`px-2 py-0.5 rounded-full text-[11px] font-medium ${statusMeta.cls}`}>
            {statusMeta.label}
          </span>
        )}
      </div>
      <div className="flex flex-wrap gap-2">
        {[
          'docker ps -a',
          'docker version',
          'docker system df',
          'docker compose ls',
          'docker image ls',
          'docker network ls',
          'docker volume ls',
        ].map((c) => (
          <button
            key={c}
            type="button"
            className={`h-8 font-mono-num ${buttonClass}`}
            onClick={() => setCommand(c)}
          >
            {c}
          </button>
        ))}
      </div>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void runCommand();
        }}
        className="flex items-center gap-2.5"
      >
        <input
          required
          aria-label="Docker 命令"
          spellCheck={false}
          value={command}
          onChange={(e) => setCommand(e.target.value)}
          className={`${fieldClass} h-9 flex-1 min-w-0 font-mono-num`}
        />
        {running && taskId ? (
          <button
            type="button"
            onClick={() => void cancelCommand()}
            className="inline-flex items-center justify-center h-9 px-4 rounded-lg border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer transition-colors"
          >
            取消
          </button>
        ) : (
          <button
            type="submit"
            disabled={running || !command.trim()}
            className="inline-flex items-center justify-center h-9 px-4 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors"
          >
            执行
          </button>
        )}
      </form>
      {error && (
        <p role="alert" className="text-[var(--danger)] m-0">
          {error}
        </p>
      )}
      {(output || running || status) && (
        <div className="space-y-2">
          <div className="flex items-center justify-between gap-2">
            <span className="text-[11px] text-[var(--fg-3)]">命令输出</span>
            {!running && (
              <button
                type="button"
                onClick={() => {
                  setOutput('');
                  setStatus('');
                  setError('');
                }}
                className="text-[11px] text-[var(--fg-2)] hover:text-[var(--fg)] cursor-pointer"
              >
                清空输出
              </button>
            )}
          </div>
          <pre
            ref={preRef}
            className="min-h-[180px] max-h-[420px] overflow-auto rounded-2xl border border-[var(--border)] bg-[var(--code-bg)] p-4 text-xs font-mono-num leading-relaxed text-[var(--code-fg)] whitespace-pre-wrap break-words m-0"
          >
            {output || (running ? '正在执行…' : '（无输出）')}
          </pre>
        </div>
      )}
      {history.length > 0 && (
        <div className="space-y-1.5">
          <h3 className="text-[11px] font-medium text-[var(--fg-3)] m-0">
            本次会话历史
          </h3>
          <div className="flex flex-wrap gap-2">
            {history.map((c) => (
              <button
                key={c}
                type="button"
                className="text-[11.5px] font-mono-num text-[var(--accent)] hover:underline cursor-pointer"
                onClick={() => setCommand(c)}
              >
                {c}
              </button>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

export function UpdatesPanel({
  stacks,
  workspace,
  onAction,
}: {
  stacks: DemoStack[];
  workspace?: LiveWorkspace;
  onAction: Action;
}) {
  const [all, setAll] = useState(false),
    [confirm, setConfirm] = useState(false);
  const [manual, setManual] = useState<DemoStack | null>(null);
  const updates = workspace?.updates;
  return (
    <div className="space-y-4 text-xs">
      <div className="flex flex-wrap items-center gap-3">
        <button
          type="button"
          className={buttonClass}
          onClick={() => void onAction('updates.check').catch(() => {})}
        >
          检查更新
        </button>
        <button type="button" className={buttonClass} onClick={() => setConfirm(true)}>
          立即自动更新
        </button>
        <label className="inline-flex items-center gap-1.5 text-xs text-[var(--fg-2)] hover:text-[var(--fg)] cursor-pointer select-none">
          <input
            type="checkbox"
            checked={all}
            onChange={(e) => setAll(e.target.checked)}
          />
          显示所有应用栈
        </label>
      </div>
      <p className="text-[var(--fg-2)]">
        上次检查：
        {updates?.checkedAt
          ? formatTime(updates.checkedAt)
          : '尚未检查'}
        。自动更新遵循黑名单，手动升级会更新目标应用栈。
      </p>
      {Object.entries(updates?.errors ?? {}).map(([image, error]) => (
        <p key={image} role="alert" className="text-[var(--danger)]">
          {image}：{error}
        </p>
      ))}
      <div className="rounded-xl border border-[var(--border)] bg-[var(--surface)]">
        {stacks
          .filter((s) => all || s.hasUpdate)
          .map((s) => (
            <div
              key={s.name}
              className="p-4 border-b last:border-b-0 border-[var(--border)] flex flex-wrap items-center gap-3"
            >
              <div className="mr-auto">
                <strong>{s.name}</strong>
                <p className="text-[var(--fg-2)]">
                  {s.hasUpdate ? '发现更新' : '暂无可用更新'}
                  {s.blacklisted ? ' · 应用栈已排除自动更新' : ''}
                </p>
              </div>
              <button
                type="button"
                className={buttonClass}
                onClick={() =>
                  void onAction('stack.blacklist', { name: s.name }).catch(
                    () => {},
                  )
                }
              >
                {s.blacklisted ? '允许自动更新' : '排除应用栈'}
              </button>
              <button
                type="button"
                className={buttonClass}
                onClick={() => {
                  setManual(s);
                }}
              >
                手动升级
              </button>
            </div>
          ))}
        {!stacks.some((s) => all || s.hasUpdate) && (
          <p className="p-8 text-center text-[var(--fg-2)]">暂无可用更新</p>
        )}
      </div>
      {manual && (
        <ActionDialog
          title={'更新 ' + manual.name}
          message="拉取镜像后重新部署整个应用栈；升级前自动备份托管栈配置。"
          onClose={() => setManual(null)}
          onSubmit={() => onAction('stack.update', { name: manual.name })}
        />
      )}
      {confirm && (
        <ActionDialog
          title="立即执行自动更新"
          message="先检查镜像，再更新未被黑名单排除的服务并重新部署所属应用栈；升级前不自动备份配置。"
          onClose={() => setConfirm(false)}
          onSubmit={() => onAction('updates.auto')}
        />
      )}
    </div>
  );
}
