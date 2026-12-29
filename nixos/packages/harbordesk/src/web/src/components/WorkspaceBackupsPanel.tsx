import { useCallback, useEffect, useRef, useState } from 'react';
import { request } from '../api';
import { formatBytes, formatTime } from '../lib/format';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import { ActionDialog, buttonClass } from './ManagementUI';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { Modal } from './Modal';

interface Backup {
  id: string;
  name: string;
  size: number;
  createdAt: string;
}

export function WorkspaceBackupsPanel({ embedded = false }: { embedded?: boolean } = {}) {
  const visible = useWindowVisible();
  const [items, setItems] = useState<Backup[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [remove, setRemove] = useState<Backup | null>(null);
  const [restore, setRestore] = useState(false);
  const abortRef = useRef<AbortController | null>(null);

  const load = useCallback((clearErr = false) => {
    if (clearErr) setError('');
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    void request<Backup[]>('/api/harbordesk/backups', {
      signal: controller.signal,
    })
      .then((data) => {
        if (!controller.signal.aborted) {
          setItems(Array.isArray(data) ? data : []);
          setError('');
        }
      })
      .catch((e) => {
        if (!controller.signal.aborted) {
          setError((e as Error).message);
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
  }, []);

  useEffect(() => {
    load();
    const onRefresh = () => load();
    window.addEventListener('harbordesk:snapshot-refresh', onRefresh);
    window.addEventListener('harbordesk:files-refresh', onRefresh);
    return () => {
      abortRef.current?.abort();
      window.removeEventListener('harbordesk:snapshot-refresh', onRefresh);
      window.removeEventListener('harbordesk:files-refresh', onRefresh);
    };
  }, [load]);

  useVisibilityPoll(() => load(), 15000, visible);

  async function createBackup() {
    setBusy(true);
    setError('');
    try {
      const result = await request<{ task: { id: string } }>(
        '/api/harbordesk/backups',
        { method: 'POST', body: '{}' },
      );
      window.dispatchEvent(
        new CustomEvent('harbordesk:task', { detail: result.task }),
      );
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  const containerCls = embedded
    ? 'space-y-3 text-xs'
    : 'space-y-4 rounded-xl border border-[var(--border)] bg-[var(--surface)] p-5 text-xs';

  return (
    <section className={containerCls}>
      <div className="flex flex-wrap items-center gap-3">
        {!embedded && <h2 className="text-sm font-semibold mr-auto">工作台配置备份</h2>}
        <div className={embedded ? 'flex flex-wrap items-center gap-2 ml-auto' : 'flex flex-wrap items-center gap-2'}>
          <button
            type="button"
            className={buttonClass}
            disabled={busy}
            onClick={() => void createBackup()}
          >
            {busy ? '正在提交…' : '备份工作台'}
          </button>
          <button
            type="button"
            className={buttonClass}
            onClick={() => setRestore(true)}
          >
            恢复工作台
          </button>
        </div>
      </div>

      {error && (
        <div role="alert" className="flex flex-wrap items-center justify-between gap-2 text-[var(--danger)]">
          <span>{error}</span>
          <button
            type="button"
            className="text-xs underline cursor-pointer"
            onClick={() => load(true)}
          >
            重试
          </button>
        </div>
      )}

      {items.map((item) => (
        <div
          key={item.id}
          className="flex flex-wrap items-center gap-3 border-t border-[var(--border)] pt-3"
        >
          <div className="mr-auto">
            <strong>{item.name}</strong>
            <p className="text-[var(--fg-2)] mt-1">
              {formatTime(item.createdAt)} · {formatBytes(item.size)}
            </p>
          </div>
          <a
            className={buttonClass}
            href={`/api/harbordesk/backups/${encodeURIComponent(item.id)}`}
          >
            下载
          </a>
          <button
            type="button"
            className={`${buttonClass} text-[var(--danger)]`}
            onClick={() => setRemove(item)}
          >
            删除
          </button>
        </div>
      ))}

      {loading && !items.length && <p className="text-[var(--fg-3)]">正在加载工作台备份…</p>}
      {!loading && !items.length && <p className="text-[var(--fg-3)]">暂无工作台备份</p>}

      {remove && (
        <ActionDialog
          title="删除工作台备份"
          danger
          message="将永久删除选中的备份文件。"
          onClose={() => setRemove(null)}
          onSubmit={async () => {
            await request(
              `/api/harbordesk/backups/${encodeURIComponent(remove.id)}`,
              {
                method: 'DELETE',
                body: JSON.stringify({ confirm: 'DELETE' }),
              },
            );
            setItems((current) =>
              current.filter((item) => item.id !== remove.id),
            );
          }}
        />
      )}

      {restore && (
        <Modal title="恢复工作台配置" onClose={() => setRestore(false)}>
          <div className="space-y-3 text-sm">
            <p>
              完整恢复请使用包含宿主机配置的可信备份。仅恢复工作台时请移除 --restore-companion。下载备份并放到 Linux 主机，停止工作台服务后执行恢复。使用空数据目录与空栈目录，恢复程序会校验文件和数据库，避免覆盖已有 NAS 数据。
            </p>
            <pre className="rounded-lg bg-[var(--surface-2)] p-3 text-xs whitespace-pre-wrap break-all">
              {
                'sudo systemctl stop harbordesk\nsudo env HARBORDESK_DATA_DIR=/var/lib/harbordesk-restored HARBORDESK_STACKS_DIR=/opt/stacks-restored /usr/local/bin/harbordesk --restore-companion --restore /path/harbordesk-backup.zip'
              }
            </pre>
            <p className="text-xs text-[var(--fg-2)]">
              将服务环境文件中的数据目录和栈目录切换到恢复目标，授予 harbordesk 用户访问权限后再启动服务。恢复到其他机器时，还需检查挂载目录、网络地址和外部服务凭据。
            </p>
          </div>
        </Modal>
      )}
    </section>
  );
}
