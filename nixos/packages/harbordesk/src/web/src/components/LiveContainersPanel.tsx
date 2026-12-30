import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { Box, FileText, Terminal, MoreHorizontal } from 'lucide-react';
import { request } from '../api';
import { formatMemory } from '../liveAdapter';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import type { LiveContainer } from '../types';
import { Modal } from './Modal';
import { ContainerPortMappings } from './ContainerPortMappings';
const ContainerConsole = lazy(() =>
  import('./ContainerConsole').then((m) => ({ default: m.ContainerConsole })),
);

export function LiveContainersPanel({
  containers,
  hostIp,
  onAction,
}: {
  containers: LiveContainer[];
  hostIp?: string;
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
}) {
  const windowVisible = useWindowVisible();
  const [selected, setSelected] = useState<LiveContainer | null>(null);
  const [view, setView] = useState<'logs' | 'inspect' | 'exec'>('logs');
  const [output, setOutput] = useState('');
  const [error, setError] = useState('');
  const [menu, setMenu] = useState<string | null>(null);
  const [confirmation, setConfirmation] = useState<{
    container: LiveContainer;
    action: string;
  } | null>(null);
  const [busy, setBusy] = useState(false);
  const logsAbortRef = useRef<AbortController | null>(null);
  const pollAbortRef = useRef<AbortController | null>(null);
  const pollSeqRef = useRef(0);
  useEffect(() => {
    if (!selected || view === 'exec') return;
    const controller = new AbortController();
    logsAbortRef.current = controller;
    setOutput('正在加载…');
    setError('');
    void request<{ output: string }>(
      `/api/docker/containers/${encodeURIComponent(selected.id)}/${view}`,
      { signal: controller.signal },
    )
      .then((data) => {
        if (!controller.signal.aborted) {
          setOutput(data.output);
          setError('');
        }
      })
      .catch((e) => {
        if (!controller.signal.aborted) setError(String(e.message));
      });
    return () => {
      controller.abort();
      logsAbortRef.current = null;
      pollAbortRef.current?.abort();
      pollAbortRef.current = null;
    };
  }, [selected, view]);

  useVisibilityPoll(
    () => {
      if (!selected || view !== 'logs') return;
      pollAbortRef.current?.abort();
      const controller = new AbortController();
      pollAbortRef.current = controller;
      const seq = ++pollSeqRef.current;
      void request<{ output: string }>(
        `/api/docker/containers/${encodeURIComponent(selected.id)}/logs`,
        { signal: controller.signal },
      )
        .then((data) => {
          if (!controller.signal.aborted && pollSeqRef.current === seq) {
            setOutput(data.output);
            setError('');
          }
        })
        .catch((e) => {
          if (!controller.signal.aborted && pollSeqRef.current === seq) {
            setError(String(e.message));
          }
        });
    },
    3000,
    Boolean(selected && view === 'logs' && windowVisible),
  );
  function open(container: LiveContainer, tab: typeof view) {
    setSelected(container);
    setView(tab);
    setMenu(null);
    setError('');
  }
  const button =
    'h-[29px] w-[29px] inline-grid place-items-center rounded-lg border border-[var(--border)] hover:bg-[var(--hover)] disabled:opacity-40';
  return (
    <>
      <div className="rounded-[14px] overflow-x-auto hd-card">
        <table
          className="w-full min-w-[880px] border-collapse text-sm"
          aria-label="容器列表"
        >
          <thead>
            <tr className="bg-[var(--surface-2)] text-left text-xs text-[var(--fg-2)] border-b border-[var(--border)]">
              {[
                '容器名称 / 镜像',
                '状态',
                '所属应用栈',
                '端口',
                '资源使用',
                '操作',
              ].map((t) => (
                <th
                  key={t}
                  className={`py-2.5 font-medium whitespace-nowrap ${
                    t === '容器名称 / 镜像'
                      ? 'px-4 w-full'
                      : t === '操作'
                        ? 'px-4 w-px text-left'
                        : 'px-3 w-px'
                  }`}
                >
                  {t}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {containers.map((c) => (
              <tr
                key={c.id}
                className="border-b last:border-b-0 border-[var(--border)] hover:bg-[var(--hover)]/55"
              >
                <td className="py-3 px-4 w-full max-w-0">
                  <div className="flex items-center gap-2.5 min-w-0">
                    <Box className="w-4 h-4 text-[var(--accent)] shrink-0" />
                    <div className="min-w-0 flex-1">
                      <button
                        title={c.name}
                        className="block max-w-full text-[13px] font-semibold text-[var(--accent)] cursor-pointer text-left truncate"
                        onClick={() => open(c, 'inspect')}
                      >
                        {c.name}
                      </button>
                      <div
                        title={c.image}
                        className="mt-0.5 text-xs text-[var(--fg-2)] truncate"
                      >
                        {c.image}
                      </div>
                    </div>
                  </div>
                </td>
                <td className="py-3 px-3 w-px whitespace-nowrap text-xs">
                  {c.state}
                  <div className="text-[var(--fg-2)]">{c.status}</div>
                </td>
                <td className="py-3 px-3 w-px whitespace-nowrap text-xs">
                  {c.stack || '独立容器'}
                </td>
                <td className="py-3 px-3 w-px font-mono-num whitespace-nowrap text-xs">
                  <ContainerPortMappings container={c} hostIp={hostIp} />
                </td>
                <td className="py-3 px-3 w-px whitespace-nowrap text-xs font-mono-num">
                  {c.cpu == null ? '—' : `${c.cpu.toFixed(1)}%`}
                  <div className="text-[var(--fg-2)]">
                    {formatMemory(c.memory, 1)}
                  </div>
                </td>
                <td className="py-3 px-4 w-px whitespace-nowrap text-left">
                  <div className="flex items-center justify-start gap-1.5">
                    <button
                      title="日志"
                      className={button}
                      onClick={() => open(c, 'logs')}
                    >
                      <FileText size={15} />
                    </button>
                    <button
                      title="控制台"
                      className={button}
                      disabled={c.state !== 'running'}
                      onClick={() => open(c, 'exec')}
                    >
                      <Terminal size={15} />
                    </button>
                    <button
                      title="更多操作"
                      className={button}
                      onClick={() => setMenu(c.id === menu ? null : c.id)}
                    >
                      <MoreHorizontal size={15} />
                    </button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {!containers.length && (
          <div className="p-12 text-center text-sm text-[var(--fg-2)]">
            暂无容器，请检查 Docker 连接或部署应用栈。
          </div>
        )}
      </div>
      {menu && (
        <Modal title="容器操作" onClose={() => setMenu(null)}>
          <div className="flex flex-wrap gap-2">
            {(() => {
              const c = containers.find((c) => c.id === menu);
              if (!c) return null;
              return [
                ['inspect', '查看详情'],
                ['update', '更新容器镜像'],
                ['start', '启动'],
                ['stop', '停止'],
                ['restart', '重启'],
                ['pause', '暂停'],
                ['unpause', '恢复运行'],
                ['remove', '移除'],
              ].map(([action, label]) => (
                <button
                  key={action}
                  disabled={
                    (action === 'remove' &&
                      ['running', 'paused', 'restarting'].includes(c.state)) ||
                    (['stop', 'pause'].includes(action) &&
                      c.state !== 'running') ||
                    (action === 'unpause' && c.state !== 'paused') ||
                    (action === 'update' && !c.service)
                  }
                  className="rounded-lg border border-[var(--border)] px-3 py-2 text-xs disabled:opacity-35"
                  onClick={() => {
                    if (action === 'inspect') open(c, 'inspect');
                    else {
                      setMenu(null);
                      setConfirmation({ container: c, action });
                    }
                  }}
                >
                  {label}
                </button>
              ));
            })()}
          </div>
        </Modal>
      )}
      {confirmation && (
        <Modal
          title={`确认 ${confirmation.action} · ${confirmation.container.name}`}
          onClose={() => !busy && setConfirmation(null)}
          footer={
            <button
              disabled={busy}
              className="px-4 py-2 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs"
              onClick={async () => {
                setBusy(true);
                setError('');
                try {
                  await onAction('container.action', {
                    id: confirmation.container.id,
                    action: confirmation.action,
                  });
                  setConfirmation(null);
                } catch (e) {
                  setError((e as Error).message);
                } finally {
                  setBusy(false);
                }
              }}
            >
              确认执行
            </button>
          }
        >
          <p className="text-sm">
            操作将直接作用于此容器。更新镜像会重新部署所属应用栈，请提前备份业务数据。
          </p>
          {error && (
            <p role="alert" className="text-[var(--danger)]">
              {error}
            </p>
          )}
        </Modal>
      )}
      {selected && (
        <Modal
          wide
          title={selected.name}
          subtitle={selected.image}
          onClose={() => setSelected(null)}
        >
          <div className="flex gap-3 mb-4 text-xs">
            {(['logs', 'inspect', 'exec'] as const).map((v, i) => (
              <button
                key={v}
                disabled={v === 'exec' && selected.state !== 'running'}
                className={`px-3 py-2 rounded-lg disabled:opacity-40 ${v === view ? 'bg-[var(--accent-soft)] text-[var(--accent)]' : ''}`}
                onClick={() => setView(v)}
              >
                {['日志', '详情', '控制台'][i]}
              </button>
            ))}
          </div>
          {view === 'exec' ? (
            <Suspense fallback={<p>正在加载终端…</p>}>
              <ContainerConsole id={selected.id} />
            </Suspense>
          ) : (
            <pre className="bg-[var(--code-bg)] text-slate-200 p-4 rounded-[14px] max-h-[60vh] overflow-auto text-xs whitespace-pre-wrap">
              {error || output}
            </pre>
          )}
        </Modal>
      )}
    </>
  );
}
