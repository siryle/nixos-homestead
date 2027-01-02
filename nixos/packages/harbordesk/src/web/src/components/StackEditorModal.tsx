import {
  lazy,
  Suspense,
  useCallback,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import {
  Box,
  Check,
  Code2,
  FileCode2,
  FileText,
  History,
  Layers3,
  Play,
  Save,
  ShieldCheck,
  Terminal,
  Upload,
  X,
} from 'lucide-react';
import { parseDocument } from 'yaml';
import type { DemoStack } from '../types';
import { StackRevisionsPanel } from './EvolutionPanels';
import { ActionDialog, fieldClass } from './ManagementUI';
import { useDialogFocus } from './Modal';

const CodeEditor = lazy(() =>
  import('./CodeEditor').then((m) => ({ default: m.CodeEditor })),
);

const TEMPLATES: Record<string, { compose: string; env: string }> = {
  nginx: {
    compose:
      'services:\n  nginx:\n    image: nginx:alpine\n    restart: unless-stopped\n    ports:\n      - "8088:80"\n',
    env: '',
  },
  postgres: {
    compose:
      'services:\n  postgres:\n    image: postgres:17-alpine\n    restart: unless-stopped\n    environment:\n      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?请在 .env 中设置密码}\n      POSTGRES_DB: app\n    volumes:\n      - db-data:/var/lib/postgresql/data\n\nvolumes:\n  db-data:\n',
    env: 'POSTGRES_PASSWORD=请替换为强密码\n',
  },
  redis: {
    compose:
      'services:\n  redis:\n    image: redis:7-alpine\n    restart: unless-stopped\n    command: redis-server --appendonly yes\n    volumes:\n      - redis-data:/data\n\nvolumes:\n  redis-data:\n',
    env: '',
  },
  blank: {
    compose:
      'services:\n  app:\n    image: your-image:tag\n    restart: unless-stopped\n',
    env: '',
  },
};

interface StackEditorModalProps {
  stack?: DemoStack;
  containerPanel?: ReactNode;
  initialTab?: 'overview' | 'compose' | 'env';
  initialCompose?: string;
  onClose: () => void;
  onSave: (payload: {
    name: string;
    description: string;
    yaml: string;
    env: string;
    deploy: boolean;
  }) => Promise<void>;
  onRedeploy: (name: string) => Promise<void>;
  onOpenConsole: (name: string) => void;
  onToast: (msg: string) => void;
}

export function StackEditorModal({
  stack,
  containerPanel,
  initialTab,
  initialCompose,
  onClose,
  onSave,
  onRedeploy,
  onOpenConsole,
  onToast,
}: StackEditorModalProps) {
  const [tab, setTab] = useState<'overview' | 'compose' | 'env' | 'revisions'>(
    initialTab ?? (stack ? 'overview' : 'compose'),
  );
  const [name, setName] = useState(stack?.name ?? '');
  const [description, setDescription] = useState(stack?.desc ?? '');
  const [compose, setCompose] = useState(
    stack?.composeYaml ?? initialCompose ?? TEMPLATES.nginx.compose,
  );
  const [env, setEnv] = useState(stack?.envText ?? '');
  const [dirty, setDirty] = useState(Boolean(initialCompose));
  const [valid, setValid] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [confirmDiscardOpen, setConfirmDiscardOpen] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  const dialogRef = useRef<HTMLDivElement>(null);

  const requestClose = useCallback(() => {
    if (busy) return;
    if (dirty) {
      setConfirmDiscardOpen(true);
      return;
    }
    onClose();
  }, [busy, dirty, onClose]);

  useDialogFocus(dialogRef, requestClose);

  function validateLocal() {
    const document = parseDocument(compose);
    if (document.errors.length) throw new Error(document.errors[0].message);
    const data = document.toJS({ maxAliasCount: 100 });
    if (
      !data ||
      !data.services ||
      typeof data.services !== 'object' ||
      Array.isArray(data.services) ||
      Object.keys(data.services).length === 0
    ) {
      throw new Error('Compose 文件必须至少包含一个 services: 节点。');
    }
    setValid(true);
  }

  async function handleSave(deploy: boolean) {
    setError('');
    try {
      validateLocal();
      if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(name)) {
        throw new Error('项目名称需为小写字母、数字、- 或 _，最多 63 位。');
      }
      setBusy(true);
      await onSave({ name, description, yaml: compose, env, deploy });
      setDirty(false);
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  const activeText = tab === 'compose' ? compose : env;

  const modalNode = (
    <>
      <div
        className="fixed inset-0 z-[900] flex items-center justify-center p-3 sm:p-6 bg-black/45 backdrop-blur-[2px]"
        onMouseDown={(e) => {
          if (e.target === e.currentTarget) requestClose();
        }}
      >
        <div
          ref={dialogRef}
          tabIndex={-1}
          role="dialog"
          aria-modal="true"
          aria-label={stack ? `应用栈 ${stack.name}` : '新建应用栈'}
          className="w-full max-w-[850px] max-h-[calc(100dvh-24px)] sm:max-h-[calc(100dvh-48px)] flex flex-col rounded-2xl border border-[var(--border)] bg-[var(--surface)] shadow-2xl overflow-hidden"
        >
        {/* Modal Header */}
        <div className="flex items-start justify-between gap-3 px-6 pt-5 pb-3.5 border-b border-[var(--border)] shrink-0">
          <div className="min-w-0">
            <h2 className="text-lg font-semibold tracking-tight m-0 truncate">
              {stack ? stack.name : '新建应用栈'}
            </h2>
            {stack && (
              <p className="text-xs text-[var(--fg-2)] font-mono-num m-0 mt-0.5 truncate">
                {`/opt/stacks/${stack.name}/compose.yaml`}
              </p>
            )}
          </div>
          <button
            type="button"
            onClick={requestClose}
            aria-label="关闭窗口"
            className="w-8 h-8 rounded-lg hover:bg-[var(--hover)] text-[var(--fg-2)] grid place-items-center shrink-0 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Tabs: 概览 / compose.yaml / .env / 版本历史 */}
        <div className="flex items-center gap-1 px-6 py-2 border-b border-[var(--border)] bg-[var(--surface-2)] shrink-0">
          {(
            [
              ...(stack ? [['overview', '概览', Layers3]] : []),
              ['compose', 'compose.yaml', FileCode2],
              ['env', '.env', FileCode2],
              ...(stack ? [['revisions', '版本历史', History]] : []),
            ] as const
          ).map(([id, label, Icon]) => {
            const I = Icon as typeof Layers3;
            return (
              <button
                key={String(id)}
                type="button"
                role="tab"
                aria-selected={tab === id}
                onClick={() => setTab(id as 'overview' | 'compose' | 'env' | 'revisions')}
                className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium cursor-pointer ${
                  tab === id
                    ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs font-semibold border border-[var(--border)]'
                    : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
                }`}
              >
                <I className="w-3.5 h-3.5" /> {String(label)}
              </button>
            );
          })}
        </div>

        {/* Body */}
        <div className="flex-1 min-h-0 overflow-auto p-6 space-y-4">
          {tab === 'revisions' && stack ? (
            <StackRevisionsPanel
              stackName={stack.name}
              onRolledBack={(next) => {
                setCompose(next.compose);
                setEnv(next.env);
                setDescription(next.description);
                setDirty(false);
                setTab('compose');
              }}
              onToast={onToast}
            />
          ) : tab === 'overview' && stack ? (
            <div className="space-y-5">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex items-center gap-3.5 min-w-0">
                  <span
                    className="w-12 h-12 rounded-2xl grid place-items-center text-base font-bold shrink-0"
                    style={{
                      background: `color-mix(in srgb, ${stack.tint} 14%, transparent)`,
                      color: stack.tint,
                    }}
                  >
                    {stack.name.slice(0, 2).toUpperCase()}
                  </span>
                  <div className="min-w-0">
                    <div className="text-base font-semibold truncate">
                      {stack.desc || stack.name}
                    </div>
                    <div className="text-xs text-[var(--fg-2)] font-mono-num">
                      {stack.services} 服务 · 端口 :{stack.port}
                    </div>
                  </div>
                </div>
                <span
                  className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs font-medium ${
                    stack.status === 'running'
                      ? 'bg-[var(--success-soft)] text-[var(--success)]'
                      : stack.status === 'partial'
                        ? 'bg-[var(--warning-soft)] text-[var(--warning)]'
                        : 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]'
                  }`}
                >
                  <span
                    className={`w-1.5 h-1.5 rounded-full ${
                      stack.status === 'running'
                        ? 'bg-[var(--success)]'
                        : stack.status === 'partial'
                          ? 'bg-[var(--warning)]'
                          : 'bg-[var(--fg-3)]'
                    }`}
                  />
                  {stack.status === 'running'
                    ? '运行中'
                    : stack.status === 'partial'
                      ? '部分运行'
                      : stack.status === 'stopped'
                        ? '已停止'
                        : '非活动'}
                </span>
              </div>

              <div className="grid grid-cols-3 gap-3">
                {[
                  ['CPU 使用', stack.cpu],
                  ['内存使用', stack.mem],
                  ['发布端口', `:${stack.port}`],
                ].map(([k, v]) => (
                  <div
                    key={k}
                    className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)] p-3.5"
                  >
                    <div className="text-xs text-[var(--fg-2)]">{k}</div>
                    <div className="text-lg font-semibold font-mono-num mt-1">
                      {v}
                    </div>
                  </div>
                ))}
              </div>

              <div className="space-y-2">
                <h3 className="text-xs font-semibold text-[var(--fg-2)] m-0">
                  项目容器
                </h3>
                {containerPanel ? (
                  containerPanel
                ) : stack.status === 'inactive' ? (
                  <div className="rounded-xl border border-[var(--border)] py-8 text-center text-xs text-[var(--fg-2)]">
                    还没有容器。保存并部署配置后，容器会出现在这里。
                  </div>
                ) : (
                  <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--border)] px-4 py-3 bg-[var(--surface)]">
                    <div className="flex items-center gap-2.5 min-w-0">
                      <Box className="w-4 h-4 text-[var(--accent)] shrink-0" />
                      <div className="min-w-0">
                        <div className="text-sm font-semibold font-mono-num">
                          {stack.name}_app
                        </div>
                        <div className="text-[11px] text-[var(--fg-2)] font-mono-num">
                          {stack.port} → {stack.port} / TCP
                        </div>
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        onClick={() =>
                          onToast(
                            `查看 ${stack.name}_app 最近 300 行日志（演示模式）`,
                          )
                        }
                        className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg border border-[var(--border)] text-xs hover:bg-[var(--hover)] cursor-pointer"
                      >
                        <FileText className="w-3.5 h-3.5" /> 日志
                      </button>
                      <button
                        type="button"
                        disabled={stack.status !== 'running'}
                        onClick={() => {
                          onClose();
                          onOpenConsole(stack.name);
                        }}
                        className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg border border-[var(--border)] text-xs hover:bg-[var(--hover)] disabled:opacity-40 cursor-pointer"
                      >
                        <Terminal className="w-3.5 h-3.5" /> 控制台
                      </button>
                    </div>
                  </div>
                )}
              </div>
            </div>
          ) : (
            <div className="space-y-3">
              {/* Metadata fields */}
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 text-xs">
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">
                    应用栈名称
                  </span>
                  <input
                    value={name}
                    disabled={Boolean(stack) || busy}
                    onChange={(e) => {
                      setName(e.target.value);
                      setDirty(true);
                    }}
                    placeholder="例如 my-website"
                    maxLength={63}
                    className={`${fieldClass} h-9 font-mono-num disabled:opacity-65`}
                  />
                </label>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">
                    描述 <span className="opacity-60">可选</span>
                  </span>
                  <input
                    value={description}
                    disabled={busy}
                    onChange={(e) => {
                      setDescription(e.target.value);
                      setDirty(true);
                    }}
                    placeholder="这个应用栈用来做什么？"
                    maxLength={300}
                    className={`${fieldClass} h-9`}
                  />
                </label>
              </div>

              {/* Code Editor Chrome */}
              <div className="rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--code-bg)] text-[var(--code-fg)]">
                <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 border-b border-white/10 bg-white/5 text-xs">
                  <span className="inline-flex items-center gap-2 font-mono-num">
                    <FileCode2 className="w-3.5 h-3.5 text-blue-300" />
                    {tab === 'compose' ? 'compose.yaml' : '.env'}
                    <span className="px-1.5 py-0.5 rounded bg-white/10 text-[10px] text-slate-300">
                      {tab === 'compose' ? 'YAML' : 'ENV'}
                    </span>
                  </span>
                  <div className="flex items-center gap-2">
                    {!stack && tab === 'compose' && (
                      <select
                        defaultValue=""
                        onChange={(e) => {
                          const tpl = TEMPLATES[e.target.value];
                          if (!tpl) return;
                          setCompose(tpl.compose);
                          if (tpl.env) setEnv(tpl.env);
                          setDirty(true);
                          setValid(false);
                        }}
                        className="h-7 px-2 rounded-lg bg-slate-800 border border-white/15 text-xs"
                      >
                        <option value="" disabled>
                          使用模板
                        </option>
                        <option value="nginx">Nginx</option>
                        <option value="postgres">PostgreSQL</option>
                        <option value="redis">Redis</option>
                        <option value="blank">空白应用</option>
                      </select>
                    )}
                    <button
                      type="button"
                      onClick={() => fileRef.current?.click()}
                      className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg bg-white/10 hover:bg-white/15 cursor-pointer"
                    >
                      <Upload className="w-3 h-3" /> 导入文件
                    </button>
                    <input
                      ref={fileRef}
                      type="file"
                      accept=".yaml,.yml,.env,.txt"
                      hidden
                      onChange={async (e) => {
                        const file = e.target.files?.[0];
                        if (!file) return;
                        const text = await file.text();
                        if (tab === 'compose') setCompose(text);
                        else setEnv(text);
                        setDirty(true);
                        setValid(false);
                      }}
                    />
                  </div>
                </div>

                <div className="h-[300px] min-h-0">
                  <Suspense
                    fallback={<p className="p-4 text-xs">正在加载编辑器…</p>}
                  >
                    <CodeEditor
                      key={tab}
                      name={tab === 'compose' ? 'compose.yaml' : '.env'}
                      value={activeText}
                      readOnly={busy}
                      onChange={(value) => {
                        if (tab === 'compose') setCompose(value);
                        else setEnv(value);
                        setDirty(true);
                        setValid(false);
                      }}
                      fontSize={12}
                    />
                  </Suspense>
                </div>

                <div className="flex items-center justify-between px-4 py-1.5 border-t border-white/10 bg-white/5 text-[10.5px] font-mono-num text-slate-400">
                  <span className="inline-flex items-center gap-1.5">
                    <span
                      className={`w-1.5 h-1.5 rounded-full ${
                        valid ? 'bg-emerald-400' : 'bg-slate-400'
                      }`}
                    />
                    {valid
                      ? 'YAML 本地校验通过'
                      : tab === 'compose'
                        ? 'Docker Compose v2'
                        : '.env 不会显示在项目列表中'}
                  </span>
                  <span>UTF-8 · Tab 切换控件</span>
                </div>
              </div>
            </div>
          )}

          {error && (
            <p
              role="alert"
              className="m-0 rounded-lg border border-[var(--danger)]/35 bg-[var(--danger-soft)] px-3 py-2 text-xs text-[var(--danger)]"
            >
              {error}
            </p>
          )}
        </div>

        {/* Footer Actions */}
        <div className="flex flex-wrap items-center justify-between gap-3 px-6 py-3.5 border-t border-[var(--border)] bg-[var(--surface-2)] shrink-0">
          <span className="inline-flex items-center gap-1.5 text-xs text-[var(--fg-2)]">
            <ShieldCheck className="w-3.5 h-3.5 text-[var(--accent)]" />
            {stack ? '保存前自动备份配置' : '文件直接保存到项目目录'}
          </span>

          <div className="flex flex-wrap items-center gap-2">
            {tab === 'revisions' && stack ? (
            <StackRevisionsPanel
              stackName={stack.name}
              onRolledBack={(next) => {
                setCompose(next.compose);
                setEnv(next.env);
                setDescription(next.description);
                setDirty(false);
                setTab('compose');
              }}
              onToast={onToast}
            />
          ) : tab === 'overview' && stack ? (
              <>
                <button
                  type="button"
                  onClick={() => setTab('compose')}
                  className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium hover:bg-[var(--hover)] cursor-pointer"
                >
                  <Code2 className="w-3.5 h-3.5" /> 编辑配置
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    setBusy(true);
                    setError('');
                    void onRedeploy(stack.name)
                      .then(onClose)
                      .catch((e) =>
                        setError(e instanceof Error ? e.message : String(e)),
                      )
                      .finally(() => setBusy(false));
                  }}
                  className="inline-flex items-center gap-1.5 h-8 px-3.5 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold cursor-pointer"
                >
                  <Play className="w-3.5 h-3.5" /> 重新部署
                </button>
              </>
            ) : (
              <>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    try {
                      validateLocal();
                      setError('');
                      onToast('YAML 本地校验通过；部署时会由 Docker 再次校验');
                    } catch (e) {
                      setError(e instanceof Error ? e.message : String(e));
                    }
                  }}
                  className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium hover:bg-[var(--hover)] cursor-pointer"
                >
                  <Check className="w-3.5 h-3.5" /> 校验
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleSave(false)}
                  className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium hover:bg-[var(--hover)] cursor-pointer"
                >
                  <Save className="w-3.5 h-3.5" /> 仅保存
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleSave(true)}
                  className="inline-flex items-center gap-1.5 h-8 px-3.5 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold cursor-pointer"
                >
                  <Play className="w-3.5 h-3.5" />{' '}
                  {busy ? '正在保存…' : '保存并部署'}
                </button>
              </>
            )}
          </div>
        </div>
        </div>
      </div>
      {confirmDiscardOpen && (
        <ActionDialog
          title="放弃未保存的配置？"
          message="应用栈配置尚未保存，确定离开编辑器？"
          label="放弃并离开"
          danger
          onClose={() => setConfirmDiscardOpen(false)}
          onSubmit={async () => {
            onClose();
          }}
        />
      )}
    </>
  );

  return typeof document !== 'undefined' ? createPortal(modalNode, document.body) : modalNode;
}
