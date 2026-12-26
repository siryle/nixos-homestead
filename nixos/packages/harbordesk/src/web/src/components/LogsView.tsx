import { useEffect, useState } from 'react';
import { Download, RefreshCw, ScrollText, ShieldCheck, Trash2 } from 'lucide-react';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { request } from '../api';
import { formatTime } from '../lib/format';
import { useVisibilityPoll } from '../lib/useVisibilityPoll';
import { useWindowVisible } from './desktop/WindowVisibilityContext';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';

type LogEntry = {
  id: string;
  timestamp: string;
  component: string;
  component_label: string;
  level: string;
  tag: string;
  message: string;
  detail?: string;
};

type AuditEvent = {
  id: string;
  time: string;
  client: string;
  user?: string;
  component: string;
  component_label: string;
  resource: string;
  resource_label: string;
  action: string;
  action_label: string;
  target?: string;
  method: string;
  path: string;
  status: number;
  ok: boolean;
  duration_ms: number;
};

const COMPONENT_FILTERS = [
  ['', '全部'],
  ['files', '文件'],
  ['containers', '容器'],
  ['scripts', '脚本'],
  ['auth', '账号与权限'],
  ['system', '工作台'],
] as const;

const LEVEL_STYLES: Record<string, string> = {
  INFO: 'bg-[var(--accent-soft)] text-[var(--accent)]',
  SUCCESS: 'bg-[var(--success-soft)] text-[var(--success)]',
  WARN: 'bg-[var(--warning-soft)] text-[var(--warning)]',
  ERROR: 'bg-[var(--danger-soft)] text-[var(--danger)]',
};

const DETAIL_FIELD_LABELS: Record<string, string> = {
  id: '编号',
  timestamp: '时间',
  time: '时间',
  client: '来源 IP',
  user: '用户',
  component: '组件标识',
  component_label: '组件',
  resource: '资源标识',
  resource_label: '资源',
  action: '操作标识',
  action_label: '操作',
  target: '目标路径',
  method: '请求方法',
  path: '请求路径',
  status: '状态码',
  ok: '结果',
  duration_ms: '耗时',
  level: '级别',
  tag: '标签',
  message: '内容',
  detail: '详情',
};

function formatDetailValue(key: string, value: unknown): string {
  if (key === 'ok') return value ? '成功' : '失败';
  if (key === 'duration_ms') return `${String(value ?? '')} ms`;
  if (key === 'timestamp' || key === 'time') return formatTime(String(value ?? ''));
  return String(value ?? '');
}

export function LogsView({ onToast }: { onToast: (msg: string) => void }) {
  const windowVisible = useWindowVisible();
  const [tab, setTab] = useState<'logs' | 'audit'>('logs');
  const [component, setComponent] = useState('');
  const [level, setLevel] = useState('');
  const [result, setResult] = useState('');
  const [query, setQuery] = useState('');
  const [offset, setOffset] = useState(0);
  const [auto, setAuto] = useState(false);
  const [revision, setRevision] = useState(0);

  const [logEntries, setLogEntries] = useState<LogEntry[]>([]);
  const [auditEvents, setAuditEvents] = useState<AuditEvent[]>([]);
  const [auditTotal, setAuditTotal] = useState(0);
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const [clearOpen, setClearOpen] = useState(false);
  const [detail, setDetail] = useState<Record<string, unknown> | null>(null);

  const limit = 50;

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    const timer = window.setTimeout(() => {
      if (tab === 'logs') {
        const params = new URLSearchParams({ limit: '200' });
        if (component) params.set('component', component);
        if (level) params.set('level', level);
        if (query.trim()) params.set('q', query.trim());
        void request<{ entries: LogEntry[] }>(
          `/api/harbordesk/logs?${params}`,
          { signal: controller.signal },
        )
          .then((res) => {
            if (!controller.signal.aborted) {
              setLogEntries(Array.isArray(res.entries) ? res.entries : []);
            }
          })
          .catch((e) => {
            if (!controller.signal.aborted) setError((e as Error).message);
          })
          .finally(() => {
            if (!controller.signal.aborted) setLoading(false);
          });
      } else {
        const params = new URLSearchParams({
          limit: String(limit),
          offset: String(offset),
        });
        if (component) params.set('component', component);
        if (result) params.set('result', result);
        if (query.trim()) params.set('q', query.trim());
        void request<{
          events: AuditEvent[];
          total: number;
          has_more: boolean;
        }>(`/api/harbordesk/audit?${params}`, { signal: controller.signal })
          .then((res) => {
            if (!controller.signal.aborted) {
              setAuditEvents(Array.isArray(res.events) ? res.events : []);
              setAuditTotal(res.total ?? 0);
              setHasMore(Boolean(res.has_more));
            }
          })
          .catch((e) => {
            if (!controller.signal.aborted) setError((e as Error).message);
          })
          .finally(() => {
            if (!controller.signal.aborted) setLoading(false);
          });
      }
    }, 180);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [tab, component, level, result, query, offset, revision]);

  useVisibilityPoll(() => setRevision((n) => n + 1), 5000, auto && windowVisible);

  const exportParams = new URLSearchParams();
  if (component) exportParams.set('component', component);
  if (result) exportParams.set('result', result);
  if (query.trim()) exportParams.set('q', query.trim());

  const activeCount = tab === 'logs' ? logEntries.length : auditTotal;

  const sidebarItems = [
    { id: 'logs' as const, label: '运行日志', icon: ScrollText },
    { id: 'audit' as const, label: '管理操作', icon: ShieldCheck },
  ];

  return (
    <WindowSidebarLayout
      items={sidebarItems}
      activeId={tab}
      onSelect={(id) => {
        setTab(id);
        setOffset(0);
      }}
      ariaLabel="运行日志导航"
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">
            {sidebarItems.find((i) => i.id === tab)?.label ?? '运行日志'}
          </h1>
          <span className="px-2 py-0.5 rounded-full text-[11px] font-medium font-mono-num bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
            {activeCount} 条
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="inline-flex h-[30px] items-center p-0.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] text-xs overflow-x-auto max-w-full">
            {COMPONENT_FILTERS.map(([id, label]) => (
              <button
                key={id || 'all'}
                type="button"
                onClick={() => {
                  setComponent(id);
                  setOffset(0);
                }}
                className={`h-full px-2.5 rounded-md cursor-pointer leading-none whitespace-nowrap ${
                  component === id
                    ? 'bg-[var(--surface)] text-[var(--accent)] font-semibold shadow-xs'
                    : 'text-[var(--fg-2)]'
                }`}
              >
                {label}
              </button>
            ))}
          </div>
          <label className="inline-flex items-center gap-1.5 text-xs text-[var(--fg-2)] cursor-pointer select-none pr-1">
            <input
              type="checkbox"
              checked={auto}
              onChange={(e) => setAuto(e.target.checked)}
            />
            自动刷新
          </label>
          <button
            type="button"
            onClick={() => setRevision((n) => n + 1)}
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
          >
            <RefreshCw className="w-3.5 h-3.5" /> 刷新
          </button>
          {tab === 'audit' && (
            <a
              href={`/api/harbordesk/audit/export?${exportParams}`}
              download
              className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            >
              <Download className="w-3.5 h-3.5" /> 导出 CSV
            </a>
          )}
          <button
            type="button"
            onClick={() => setClearOpen(true)}
            className={`inline-flex items-center gap-1.5 h-8 text-[var(--danger)] ${buttonClass}`}
          >
            <Trash2 className="w-3.5 h-3.5" />
            {tab === 'logs' ? '清空日志' : '清空记录'}
          </button>
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto [scrollbar-gutter:stable] p-6 space-y-4">
        <div className="grid grid-cols-1 sm:grid-cols-[1fr_200px] gap-2.5">
          <input
            type="text"
            value={query}
            maxLength={128}
            onChange={(e) => {
              setQuery(e.target.value);
              setOffset(0);
            }}
            placeholder={
              tab === 'logs'
                ? '搜索消息、标签或详情关键词'
                : '搜索来源 IP、用户、路径或操作关键词'
            }
            className={fieldClass}
          />
          {tab === 'logs' ? (
            <select
              aria-label="日志级别"
              value={level}
              onChange={(e) => setLevel(e.target.value)}
              className={fieldClass}
            >
              <option value="">所有级别</option>
              <option value="INFO">INFO</option>
              <option value="SUCCESS">SUCCESS</option>
              <option value="WARN">WARN</option>
              <option value="ERROR">ERROR</option>
            </select>
          ) : (
            <select
              aria-label="操作结果"
              value={result}
              onChange={(e) => {
                setResult(e.target.value);
                setOffset(0);
              }}
              className={fieldClass}
            >
              <option value="">所有结果</option>
              <option value="ok">成功</option>
              <option value="fail">失败</option>
            </select>
          )}
        </div>

        {error && (
          <p
            role="alert"
            className="rounded-xl border border-[var(--danger)]/30 bg-[var(--danger-soft)] px-4 py-2.5 text-xs text-[var(--danger)] m-0"
          >
            {error}
          </p>
        )}

        <div className="rounded-2xl border border-[var(--border)] bg-[var(--surface)] overflow-hidden">
          <div className="overflow-x-auto">
            {tab === 'logs' ? (
              <table className="w-full text-left border-collapse text-xs">
                <thead>
                  <tr className="border-b border-[var(--border)] bg-[var(--surface-2)]/65 text-[11px] font-semibold text-[var(--fg-2)]">
                    <th className="py-2.5 px-4 w-[170px]">时间</th>
                    <th className="py-2.5 px-3 w-[108px]">组件</th>
                    <th className="py-2.5 px-3 w-[90px]">级别</th>
                    <th className="py-2.5 px-4">内容</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border)]">
                  {logEntries.map((entry) => (
                    <tr
                      key={entry.id}
                      onClick={() => setDetail(entry as unknown as Record<string, unknown>)}
                      className="hover:bg-[var(--hover)]/45 cursor-pointer transition-colors"
                    >
                      <td className="py-2.5 px-4 font-mono-num text-[11.5px] text-[var(--fg-2)] whitespace-nowrap">
                        {formatTime(entry.timestamp)}
                      </td>
                      <td className="py-2.5 px-3 whitespace-nowrap">
                        <span className="px-2 py-0.5 rounded-full text-[11px] bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
                          {entry.component_label}
                        </span>
                      </td>
                      <td className="py-2.5 px-3 whitespace-nowrap">
                        <span
                          className={`px-2 py-0.5 rounded-full text-[10.5px] font-semibold font-mono-num ${
                            LEVEL_STYLES[entry.level] ??
                            'bg-[var(--surface-2)] text-[var(--fg-2)]'
                          }`}
                        >
                          {entry.level}
                        </span>
                      </td>
                      <td className="py-2.5 px-4">
                        <div className="font-medium text-[var(--fg)] leading-snug break-words">
                          {entry.message}
                        </div>
                        {(entry.tag || entry.detail) && (
                          <div className="text-[11px] text-[var(--fg-3)] mt-0.5 truncate max-w-[720px] font-mono-num">
                            {entry.tag}
                            {entry.tag && entry.detail ? ' · ' : ''}
                            {entry.detail?.replace(/\s*\n+\s*/g, ' · ')}
                          </div>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            ) : (
              <table className="w-full text-left border-collapse text-xs">
                <thead>
                  <tr className="border-b border-[var(--border)] bg-[var(--surface-2)]/65 text-[11px] font-semibold text-[var(--fg-2)]">
                    <th className="py-2.5 px-4 w-[170px]">时间</th>
                    <th className="py-2.5 px-3 w-[108px]">组件</th>
                    <th className="py-2.5 px-3 w-[150px]">来源 / 用户</th>
                    <th className="py-2.5 px-3 w-[140px]">操作</th>
                    <th className="py-2.5 px-3 w-[110px]">状态 / 耗时</th>
                    <th className="py-2.5 px-4">路径 / 目标</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border)]">
                  {auditEvents.map((ev) => (
                    <tr
                      key={ev.id}
                      onClick={() => setDetail(ev as unknown as Record<string, unknown>)}
                      className="hover:bg-[var(--hover)]/45 cursor-pointer transition-colors"
                    >
                      <td className="py-2.5 px-4 font-mono-num text-[11.5px] text-[var(--fg-2)] whitespace-nowrap">
                        {formatTime(ev.time)}
                      </td>
                      <td className="py-2.5 px-3 whitespace-nowrap">
                        <span className="px-2 py-0.5 rounded-full text-[11px] bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]">
                          {ev.component_label}
                        </span>
                      </td>
                      <td className="py-2.5 px-3 whitespace-nowrap font-mono-num">
                        <div>{ev.client || '—'}</div>
                        {ev.user && (
                          <div className="text-[11px] text-[var(--fg-3)]">
                            {ev.user}
                          </div>
                        )}
                      </td>
                      <td className="py-2.5 px-3 whitespace-nowrap">
                        <div className="font-medium">{ev.resource_label}</div>
                        <div className="text-[11px] text-[var(--fg-3)]">
                          {ev.action_label}
                        </div>
                      </td>
                      <td className="py-2.5 px-3 whitespace-nowrap font-mono-num">
                        <span
                          className={`px-2 py-0.5 rounded-full text-[10.5px] font-semibold ${
                            ev.ok
                              ? 'bg-[var(--success-soft)] text-[var(--success)]'
                              : 'bg-[var(--danger-soft)] text-[var(--danger)]'
                          }`}
                        >
                          {ev.status}
                        </span>
                        <span className="text-[11px] text-[var(--fg-3)] ml-1.5">
                          {ev.duration_ms} ms
                        </span>
                      </td>
                      <td className="py-2.5 px-4 font-mono-num text-[11.5px] break-all">
                        <div>{ev.method} {ev.path}</div>
                        {ev.target && (
                          <div className="text-[11px] text-[var(--fg-3)]">
                            {ev.target}
                          </div>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>

          {!loading &&
            (tab === 'logs'
              ? logEntries.length === 0
              : auditEvents.length === 0) && (
              <div className="py-16 text-center text-xs text-[var(--fg-3)]">
                暂无匹配记录
              </div>
            )}
          {loading && (
            <div className="py-8 text-center text-xs text-[var(--fg-3)]">
              正在读取记录…
            </div>
          )}
        </div>

        {tab === 'audit' && auditTotal > limit && (
          <div className="flex items-center justify-between text-xs text-[var(--fg-2)]">
            <span className="font-mono-num">
              第 {Math.floor(offset / limit) + 1} /{' '}
              {Math.max(1, Math.ceil(auditTotal / limit))} 页（共 {auditTotal} 条）
            </span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                disabled={offset === 0 || loading}
                onClick={() => setOffset((o) => Math.max(0, o - limit))}
                className={buttonClass}
              >
                上一页
              </button>
              <button
                type="button"
                disabled={!hasMore || loading}
                onClick={() => setOffset((o) => o + limit)}
                className={buttonClass}
              >
                下一页
              </button>
            </div>
          </div>
        )}
      </div>

      {clearOpen && (
        <ActionDialog
          title={tab === 'logs' ? '清空运行日志' : '清空管理操作记录'}
          danger
          message={
            tab === 'logs'
              ? '将清空当前全部运行日志（包括工作台日志、容器事件、已完成任务与脚本历史状态，不影响管理操作审计记录与脚本自身日志文件）。'
              : component
                ? '将永久清空当前所选组件的管理操作记录。'
                : '将永久清空全部组件的管理操作记录。'
          }
          onClose={() => setClearOpen(false)}
          onSubmit={async () => {
            if (tab === 'logs') {
              await request('/api/harbordesk/logs', { method: 'DELETE' });
              setLogEntries([]);
              onToast('已清空全部运行日志');
            } else {
              const qs = component
                ? `?component=${encodeURIComponent(component)}`
                : '';
              await request(`/api/harbordesk/audit${qs}`, {
                method: 'DELETE',
              });
              onToast('已清空管理操作记录');
              setOffset(0);
            }
            setRevision((n) => n + 1);
          }}
        />
      )}

      {detail && (
        <Modal
          title={tab === 'logs' ? '日志详情' : '操作详情'}
          onClose={() => setDetail(null)}
        >
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-xs">
            {Object.entries(detail).map(([key, value]) => (
              <div className="contents" key={key}>
                <dt className="text-[var(--fg-2)] whitespace-nowrap font-medium">
                  {DETAIL_FIELD_LABELS[key] ?? key}
                </dt>
                <dd className="break-all whitespace-pre-wrap font-mono-num m-0">
                  {formatDetailValue(key, value)}
                </dd>
              </div>
            ))}
          </dl>
        </Modal>
      )}
    </WindowSidebarLayout>
  );
}
