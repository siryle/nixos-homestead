import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import {
  Archive,
  ArrowDownToLine,
  Ban,
  Box,
  Check,
  Code2,
  Database,
  FileText,
  Grid2x2,
  KeyRound,
  Layers,
  List,
  LogOut,
  MoreHorizontal,
  Network,
  Pause,
  Play,
  Plus,
  PowerOff,
  RefreshCw,
  Save,
  ShieldCheck,
  Square,
  Terminal,
  Trash2,
  X,
} from 'lucide-react';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { request } from '../api';
import { HotBundleExportModal } from './EvolutionPanels';
import { LiveContainersPanel } from './LiveContainersPanel';
import { buttonClass, fieldClass } from './ManagementUI';
import { ScheduleField } from './ScheduleField';
import type {
  DemoAutomation,
  DemoImage,
  DemoNetwork,
  DemoRegistryAccount,
  DemoStack,
  DemoVolume,
  LiveContainer,
  LiveWorkspace,
} from '../types';
import {
  BackupsPanel,
  DockerCliPanel,
  UpdatesPanel,
} from './MaintenancePanels';
import { ImagesPanel } from './ImagesPanel';
import { Modal } from './Modal';
import { NetworksPanel, VolumesPanel } from './ResourcesPanels';
import { StackCard } from './stacks/StackCard';
import { StackStatusBadge } from './stacks/StackStatusBadge';
import {
  filterStacks,
  getStackImageLine,
  loadStackViewMode,
  saveStackViewMode,
  type StackFilter,
  type StackViewMode,
} from './stacks/stacksHelpers';

const StackEditorModal = lazy(() =>
  import('./StackEditorModal').then((m) => ({
    default: m.StackEditorModal,
  })),
);

const ComposeConverterPanel = lazy(() =>
  import('./ComposeConverterPanel').then((m) => ({
    default: m.ComposeConverterPanel,
  })),
);

const DEFAULT_AUTOMATION: DemoAutomation = {
  hostLabel: '',
  backupSchedule: 'off',
  updateCheckSchedule: 'off',
  autoUpdateSchedule: 'off',
  blacklist: [],
};

const SCHEDULE_OPTIONS = [
  { value: 'off', label: '关闭' },
  { value: 'daily', label: '每天一次（24 小时间隔）' },
  { value: 'weekly', label: '每周一次（7 天间隔）' },
  { value: '0 3 * * *', label: '自定义：每天 03:00 (Cron)' },
];

function serializeAutomation(a: DemoAutomation): string {
  return JSON.stringify({
    hostLabel: a.hostLabel ?? '',
    backupSchedule: a.backupSchedule ?? 'off',
    updateCheckSchedule: a.updateCheckSchedule ?? 'off',
    autoUpdateSchedule: a.autoUpdateSchedule ?? 'off',
    blacklist: a.blacklist ?? [],
  });
}

interface StacksViewProps {
  live?: boolean;
  workspace?: LiveWorkspace;
  containers?: LiveContainer[];
  stacks: DemoStack[];
  images: DemoImage[];
  volumes: DemoVolume[];
  networks: DemoNetwork[];
  unusedVols: string[];
  registries?: DemoRegistryAccount[];
  automation?: DemoAutomation;
  initialCompose?: string | null;
  initialEditorStack?: string | null;
  initialTab?:
    | 'cli'
    | 'stacks'
    | 'containers'
    | 'images'
    | 'volumes'
    | 'networks'
    | 'updates'
    | 'registries'
    | 'maintenance'
    | 'backups'
    | 'converter'
    | null;
  initialTabSeq?: number;
  onClearInitialEditor: () => void;
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
  onToast: (msg: string) => void;
  onDirtyChange?: (dirty: boolean) => void;
}

export function StacksView({
  live = false,
  workspace,
  containers = [],
  stacks,
  images,
  volumes,
  networks,
  unusedVols,
  registries = [],
  automation = DEFAULT_AUTOMATION,
  initialCompose,
  initialEditorStack,
  initialTab = null,
  initialTabSeq = 0,
  onClearInitialEditor,
  onAction,
  onToast,
  onDirtyChange,
}: StacksViewProps) {
  const [sub, setSub] = useState<
    | 'cli'
    | 'stacks'
    | 'containers'
    | 'images'
    | 'volumes'
    | 'networks'
    | 'updates'
    | 'registries'
    | 'maintenance'
    | 'backups'
    | 'converter'
  >(() => (initialTab && (initialTab !== 'cli' || live) ? initialTab : 'stacks'));
  const lastTabSeqRef = useRef(initialTabSeq);
  useEffect(() => {
    if (!initialTabSeq || initialTabSeq === lastTabSeqRef.current) return;
    lastTabSeqRef.current = initialTabSeq;
    if (initialTab && (initialTab !== 'cli' || live)) {
      setSub(initialTab);
      setShowVolCleanup(false);
    }
  }, [initialTab, initialTabSeq, live]);
  const [autoDraft, setAutoDraft] = useState<DemoAutomation>(automation);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [loginOpen, setLoginOpen] = useState(false);
  const [volCleanBusy, setVolCleanBusy] = useState(false);
  const [loginBusy, setLoginBusy] = useState(false);
  const [regPlatform, setRegPlatform] = useState<'Docker Hub' | 'GitHub (GHCR)' | 'Gitea' | '自定义 OCI'>('Docker Hub');
  const [regServer, setRegServer] = useState('docker.io');
  const [regUser, setRegUser] = useState('');
  const [regPass, setRegPass] = useState('');
  const savedAutomation = useRef(automation);
  const [savingAutomation, setSavingAutomation] = useState(false);
  const automationDirty = serializeAutomation(autoDraft) !== serializeAutomation(automation);
  const maintenanceDirty =
    autoDraft.updateCheckSchedule !== automation.updateCheckSchedule ||
    autoDraft.autoUpdateSchedule !== automation.autoUpdateSchedule ||
    JSON.stringify(autoDraft.blacklist ?? []) !== JSON.stringify(automation.blacklist ?? []);
  const backupScheduleDirty = autoDraft.backupSchedule !== automation.backupSchedule;
  const onDirtyChangeRef = useRef(onDirtyChange);
  onDirtyChangeRef.current = onDirtyChange;

  useEffect(() => {
    onDirtyChangeRef.current?.(automationDirty);
  }, [automationDirty]);

  useEffect(() => {
    return () => {
      onDirtyChangeRef.current?.(false);
    };
  }, []);

  useEffect(() => {
    const prevSaved = savedAutomation.current;
    savedAutomation.current = automation;
    const prevKey = serializeAutomation(prevSaved);
    const nextKey = serializeAutomation(automation);
    if (prevKey === nextKey) return;
    setAutoDraft((draft) =>
      serializeAutomation(draft) === prevKey ? automation : draft,
    );
  }, [automation]);

  function selectRegPlatform(p: 'Docker Hub' | 'GitHub (GHCR)' | 'Gitea' | '自定义 OCI') {
    setRegPlatform(p);
    if (p === 'Docker Hub') setRegServer('docker.io');
    else if (p === 'GitHub (GHCR)') setRegServer('ghcr.io');
    else if (p === 'Gitea') setRegServer('git.home.example.com');
    else setRegServer('');
  }

  async function saveAutomation(scope: 'images' | 'backup' = 'images') {
    if (savingAutomation) return;
    const patch =
      scope === 'backup'
        ? { backupSchedule: autoDraft.backupSchedule }
        : {
            updateCheckSchedule: autoDraft.updateCheckSchedule,
            autoUpdateSchedule: autoDraft.autoUpdateSchedule,
            blacklist: autoDraft.blacklist,
          };
    const next = { ...savedAutomation.current, ...patch };
    setSavingAutomation(true);
    try {
      await onAction('settings.automation', next);
      savedAutomation.current = next;
    } catch {
      /* onAction surfaces the failure; do not mark the draft as saved. */
    } finally {
      setSavingAutomation(false);
    }
  }
  const [filter, setFilter] = useState<StackFilter>('all');
  const [viewMode, setViewMode] = useState<StackViewMode>(loadStackViewMode);

  useEffect(() => {
    saveStackViewMode(viewMode);
  }, [viewMode]);

  const [editorModal, setEditorModal] = useState<{
    stack?: DemoStack;
    initialTab?: 'overview' | 'compose' | 'env';
    initialCompose?: string;
  } | null>(() => {
    if (!initialEditorStack || live) return null;
    const found = stacks.find((s) => s.name === initialEditorStack);
    return found ? { stack: found, initialTab: 'compose' } : null;
  });

  const stacksRef = useRef(stacks);
  stacksRef.current = stacks;
  const onClearRef = useRef(onClearInitialEditor);
  onClearRef.current = onClearInitialEditor;
  const onToastRef = useRef(onToast);
  onToastRef.current = onToast;

  useEffect(() => {
    if (!live || !initialEditorStack) return;
    if (initialCompose != null) {
      setEditorModal({ initialTab: 'compose', initialCompose });
      onClearRef.current();
      return;
    }
    const found = stacksRef.current.find((s) => s.name === initialEditorStack);
    if (!found) {
      onToastRef.current('应用栈不存在');
      onClearRef.current();
      return;
    }
    const controller = new AbortController();
    void request<{ compose: string; env: string }>(
      `/api/docker/stacks/${encodeURIComponent(found.name)}`,
      { signal: controller.signal },
    )
      .then((data) => {
        if (!controller.signal.aborted) {
          setEditorModal({
            stack: { ...found, composeYaml: data.compose, envText: data.env },
            initialTab: 'compose',
          });
          onClearRef.current();
        }
      })
      .catch((e) => {
        if (!controller.signal.aborted) {
          onToastRef.current(e.message);
          onClearRef.current();
        }
      });
    return () => controller.abort();
  }, [initialEditorStack, initialCompose, live]);

  const [hotExportStack, setHotExportStack] = useState<string | null>(null);
  const [containerModal, setContainerModal] = useState<{
    stack: DemoStack;
    view: 'logs' | 'inspect' | 'exec';
  } | null>(null);
  const [openMenuName, setOpenMenuName] = useState<string | null>(null);
  const [pausedMap, setPausedMap] = useState<Record<string, boolean>>({});
  const [ttyShell, setTtyShell] = useState('/bin/sh');
  const [ttyConnected, setTtyConnected] = useState(true);
  const [ttyInput, setTtyInput] = useState('');
  const [ttyLines, setTtyLines] = useState<string[]>([
    'Connected (demo echo — no real Docker exec)',
    '# ls /data',
    'config  library  backups',
  ]);

  useEffect(() => {
    if (!openMenuName) return;
    const onDocClick = () => setOpenMenuName(null);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpenMenuName(null);
    };
    window.addEventListener('click', onDocClick);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('click', onDocClick);
      window.removeEventListener('keydown', onKey);
    };
  }, [openMenuName]);

  const [confirmState, setConfirmState] = useState<{
    title: string;
    message: string;
    confirmLabel: string;
    danger: boolean;
    onConfirm: () => Promise<void>;
  } | null>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);
  const [showVolCleanup, setShowVolCleanup] = useState(false);
  const editorAbortRef = useRef<AbortController | null>(null);
  useEffect(() => () => editorAbortRef.current?.abort(), []);

  function openEditor(
    s: DemoStack,
    initialTab: 'overview' | 'compose' | 'env' = 'overview',
  ) {
    editorAbortRef.current?.abort();
    if (live) {
      const controller = new AbortController();
      editorAbortRef.current = controller;
      void request<{ compose: string; env: string }>(
        `/api/docker/stacks/${encodeURIComponent(s.name)}`,
        { signal: controller.signal },
      )
        .then((data) => {
          if (controller.signal.aborted) return;
          setEditorModal({
            stack: { ...s, composeYaml: data.compose, envText: data.env },
            initialTab,
          });
        })
        .catch((e) => {
          if (!controller.signal.aborted) onToast(e.message);
        });
    } else setEditorModal({ stack: s, initialTab });
    setContainerModal(null);
    setConfirmState(null);
    setShowVolCleanup(false);
    onClearInitialEditor();
  }

  function openContainerModal(s: DemoStack, view: 'logs' | 'inspect' | 'exec') {
    setContainerModal({ stack: s, view });
    if (view === 'exec') setTtyConnected(true);
    setOpenMenuName(null);
  }

  function renderStackActions(s: DemoStack, align: 'start' | 'end' = 'end') {
    const notRunning = s.status === 'stopped' || s.status === 'inactive';
    const startLabel =
      s.status === 'inactive'
        ? '重新部署'
        : s.status === 'stopped'
          ? '启动应用栈'
          : '启动 / 重新部署';
    const btnCls =
      'w-[29px] h-[29px] rounded-[7px] border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] grid place-items-center disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer transition-colors';
    const dangerHoverCls =
      'w-[29px] h-[29px] rounded-[7px] border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)] hover:border-[var(--danger)]/35 grid place-items-center disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer transition-colors';
    const updateCls = s.hasUpdate
      ? 'w-[29px] h-[29px] rounded-[7px] border border-[var(--selected-border)] bg-[var(--accent-soft)] text-[var(--accent)] hover:opacity-90 grid place-items-center disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer transition-colors'
      : btnCls;

    return (
      <div
        className={`flex items-center ${align === 'start' ? 'justify-start' : 'justify-end'} gap-[5px] shrink-0`}
      >
        <button
          type="button"
          title="查看与编辑配置"
          aria-label={`查看与编辑配置 ${s.name}`}
          onClick={() => openEditor(s)}
          className={btnCls}
        >
          <Code2 className="w-[15px] h-[15px]" />
        </button>
        <button
          type="button"
          title={startLabel}
          aria-label={`${startLabel} ${s.name}`}
          onClick={() =>
            void onAction('stack.state', {
              name: s.name,
              status: 'running',
            }).catch(() => {})
          }
          className={btnCls}
        >
          <Play className="w-[15px] h-[15px]" />
        </button>
        <button
          type="button"
          title="重启应用栈"
          aria-label={`重启应用栈 ${s.name}`}
          disabled={notRunning}
          onClick={() =>
            void onAction('stack.restart', { name: s.name }).catch(() => {})
          }
          className={btnCls}
        >
          <RefreshCw className="w-[15px] h-[15px]" />
        </button>
        <button
          type="button"
          title="停止应用栈"
          aria-label={`停止应用栈 ${s.name}`}
          disabled={notRunning}
          onClick={() =>
            setConfirmState({
              title: `停止 ${s.name}？`,
              message: '项目中的所有容器将停止。配置和数据卷会保留。',
              confirmLabel: '确认停止',
              danger: true,
              onConfirm: () =>
                onAction('stack.state', {
                  name: s.name,
                  status: 'stopped',
                }),
            })
          }
          className={dangerHoverCls}
        >
          <Square className="w-[15px] h-[15px]" />
        </button>
        <button
          type="button"
          title="停止并置于非活动状态"
          aria-label={`停止并置于非活动状态 ${s.name}`}
          disabled={s.status === 'inactive'}
          onClick={() =>
            setConfirmState({
              title: `停止并停用 ${s.name}？`,
              message:
                '将停止并移除项目容器、网络及同项目的孤儿容器。保留 Compose 配置、镜像和数据卷，可再次启动部署；容器中未挂载的数据会随容器删除，匿名卷重建后不会自动挂载。',
              confirmLabel: '确认停用',
              danger: true,
              onConfirm: () =>
                onAction('stack.state', {
                  name: s.name,
                  status: 'inactive',
                }),
            })
          }
          className={dangerHoverCls}
        >
          <PowerOff className="w-[15px] h-[15px]" />
        </button>
        <button
          type="button"
          title="更新应用栈"
          aria-label={`更新应用栈 ${s.name}`}
          disabled={s.status === 'inactive'}
          onClick={() =>
            setConfirmState({
              title: `升级 ${s.name}？`,
              message:
                '拉取镜像并重新部署整个应用栈。升级前自动备份托管栈配置，请另行保护应用数据。',
              confirmLabel: '确认升级',
              danger: false,
              onConfirm: () => onAction('stack.update', { name: s.name }),
            })
          }
          className={updateCls}
        >
          <ArrowDownToLine className="w-[15px] h-[15px]" />
        </button>
        <span
          className="w-px h-4 bg-[var(--border)] mx-0.5"
          aria-hidden="true"
        />
        <button
          type="button"
          title="移除应用栈"
          aria-label={`移除应用栈 ${s.name}`}
          onClick={() =>
            setConfirmState({
              title: `移除 ${s.name}？`,
              message:
                '会先备份配置，再删除项目容器、默认网络和配置文件。命名数据卷与绑定目录中的应用数据会保留。',
              confirmLabel: '确认移除',
              danger: true,
              onConfirm: () => onAction('stack.delete', { name: s.name }),
            })
          }
          className="w-[29px] h-[29px] rounded-[7px] border border-[var(--danger)]/30 bg-[var(--surface)] text-[var(--danger)] hover:bg-[var(--danger-soft)] grid place-items-center disabled:opacity-40 cursor-pointer transition-colors"
        >
          <Trash2 className="w-[15px] h-[15px]" />
        </button>
      </div>
    );
  }

  function sendTty() {
    const cmd = ttyInput.trim();
    if (!cmd || !ttyConnected) return;
    const next = [...ttyLines, `# ${cmd}`];
    if (cmd === 'exit') {
      next.push('[process exited]');
      setTtyConnected(false);
    } else if (cmd === 'ls') {
      next.push('config  library  backups  compose.yaml');
    } else if (cmd === 'whoami') {
      next.push('root');
    } else if (cmd === 'ps') {
      next.push('PID 1  app-server --port 8080');
    } else {
      next.push(`demo echo: ${cmd}`);
    }
    setTtyLines(next);
    setTtyInput('');
  }

  const filtered = filterStacks(stacks, filter);
  const runningCount = stacks.filter((s) => s.status === 'running').length;

  function statusBadge(st: DemoStack['status']) {
    return <StackStatusBadge status={st} />;
  }

  const sidebarItems = [
    { id: 'stacks' as const, label: '应用栈', icon: Layers },
    { id: 'containers' as const, label: '容器', icon: Box },
    { id: 'images' as const, label: '镜像', icon: ArrowDownToLine },
    { id: 'volumes' as const, label: '数据卷', icon: Database },
    { id: 'networks' as const, label: '网络', icon: Network },
    { id: 'updates' as const, label: '更新', icon: RefreshCw },
    { id: 'registries' as const, label: '镜像仓库', icon: KeyRound },
    { id: 'maintenance' as const, label: '镜像维护', icon: ShieldCheck, dirty: maintenanceDirty },
    { id: 'backups' as const, label: '栈备份', icon: Archive, dirty: backupScheduleDirty },
    ...(live ? ([{ id: 'cli' as const, label: 'Docker CLI', icon: Terminal }] as const) : []),
    { id: 'converter' as const, label: '命令转 YAML', icon: Code2 },
  ];

  return (
    <WindowSidebarLayout
      items={sidebarItems}
      activeId={sub}
      onSelect={(k) => {
        setSub(k);
        setShowVolCleanup(false);
      }}
      ariaLabel="容器与栈导航"
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">
            {sidebarItems.find((i) => i.id === sub)?.label ?? '容器与栈'}
          </h1>
          {((sub === 'maintenance' && maintenanceDirty) || (sub === 'backups' && backupScheduleDirty)) && (
            <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--warning-soft)] text-[var(--warning)]">
              有未保存草稿
            </span>
          )}
          <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium bg-[var(--success-soft)] text-[var(--success)]">
            <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)]" />{' '}
            {runningCount} 运行中
          </span>
          {sub === 'stacks' && (
            <div className="inline-flex h-[30px] items-center p-0.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] text-xs">
              {(
                [
                  ['all', '全部'],
                  ['running', '运行中'],
                  ['stopped', '已停止'],
                  ['inactive', '非活动'],
                ] as const
              ).map(([k, l]) => (
                <button
                  key={k}
                  type="button"
                  onClick={() => setFilter(k)}
                  className={`h-full px-2.5 rounded-md cursor-pointer leading-none ${
                    filter === k
                      ? 'bg-[var(--surface)] text-[var(--accent)] font-semibold shadow-xs'
                      : 'text-[var(--fg-2)]'
                  }`}
                >
                  {l}
                </button>
              ))}
            </div>
          )}
        </div>
        <div className="flex items-center gap-2">
          <div
            className={`inline-flex p-0.5 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] transition-opacity ${
              sub === 'stacks' ? '' : 'opacity-0 pointer-events-none'
            }`}
            aria-hidden={sub !== 'stacks'}
          >
            <button
              type="button"
              tabIndex={sub === 'stacks' ? 0 : -1}
              onClick={() => setViewMode('list')}
              className={`h-7 w-7 rounded-md grid place-items-center cursor-pointer ${
                viewMode === 'list'
                  ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs'
                  : 'text-[var(--fg-2)]'
              }`}
              aria-label="列表"
              aria-pressed={viewMode === 'list'}
            >
              <List className="w-3.5 h-3.5" />
            </button>
            <button
              type="button"
              tabIndex={sub === 'stacks' ? 0 : -1}
              onClick={() => setViewMode('grid')}
              className={`h-7 w-7 rounded-md grid place-items-center cursor-pointer ${
                viewMode === 'grid'
                  ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs'
                  : 'text-[var(--fg-2)]'
              }`}
              aria-label="卡片"
              aria-pressed={viewMode === 'grid'}
            >
              <Grid2x2 className="w-3.5 h-3.5" />
            </button>
          </div>
          {sub !== 'registries' && sub !== 'maintenance' && sub !== 'backups' && (
            <>
              <button
                type="button"
                onClick={() => void onAction('stack.scan').catch(() => {})}
                className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] border border-[var(--border)] bg-[var(--surface)] shadow-[var(--shadow-sm)] text-xs font-medium hover:bg-[var(--hover)] cursor-pointer transition-colors"
              >
                <RefreshCw className="w-3.5 h-3.5" /> 扫描
              </button>
              <button
                type="button"
                onClick={() => setEditorModal({ initialTab: 'compose' })}
                className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold cursor-pointer transition-colors active:scale-[0.975]"
              >
                <Plus className="w-3.5 h-3.5" /> 新建应用栈
              </button>
            </>
          )}
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto [scrollbar-gutter:stable] p-6 space-y-4">
        {/* Tab body */}
        {sub === 'stacks' &&
          (viewMode === 'list' ? (
            <div className="rounded-[14px] overflow-x-auto hd-card">
              <table
                className="w-full min-w-[700px] border-collapse text-sm"
                aria-label="应用栈列表"
              >
                <thead>
                  <tr className="bg-[var(--surface-2)] text-left text-xs text-[var(--fg-2)] border-b border-[var(--border)]">
                    <th className="py-2.5 px-4 font-medium">应用栈</th>
                    <th className="py-2.5 px-3 font-medium">状态</th>
                    <th className="py-2.5 px-3 font-medium">服务</th>
                    <th className="py-2.5 px-3 font-medium">CPU / 内存</th>
                    <th className="py-2.5 px-4 font-medium w-px whitespace-nowrap text-left">
                      操作
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {filtered.length === 0 ? (
                    <tr>
                      <td
                        colSpan={5}
                        className="py-10 px-4 text-center text-xs text-[var(--fg-3)]"
                      >
                        暂无匹配的应用栈
                      </td>
                    </tr>
                  ) : (
                    filtered.map((s) => (
                      <tr
                        key={s.name}
                        className="border-b last:border-b-0 border-[var(--border)] hover:bg-[var(--hover)]/55"
                      >
                        <td className="py-3 px-4">
                          <div className="flex items-center gap-2.5 min-w-0">
                            <Layers className="w-4 h-4 text-[var(--accent)] shrink-0" />
                            <button
                              type="button"
                              onClick={() => openEditor(s)}
                              className="font-semibold text-[13px] hover:text-[var(--accent)] cursor-pointer text-left truncate"
                            >
                              {s.name}
                            </button>
                            {s.hasUpdate && (
                              <span className="px-1.5 py-0.5 rounded-full text-[10px] font-medium bg-[var(--warning-soft)] text-[var(--warning)] shrink-0">
                                有更新
                              </span>
                            )}
                            {s.blacklisted && (
                              <span className="px-1.5 py-0.5 rounded-full text-[10px] font-medium bg-[var(--accent-soft)] text-[var(--accent)] shrink-0">
                                已锁定
                              </span>
                            )}
                          </div>
                        </td>
                        <td className="py-3 px-3 whitespace-nowrap">
                          {statusBadge(s.status)}
                        </td>
                        <td className="py-3 px-3 font-mono-num text-xs whitespace-nowrap">
                          {s.services}
                        </td>
                        <td className="py-3 px-3 font-mono-num text-xs text-[var(--fg-2)] whitespace-nowrap">
                          {s.cpu} <span className="opacity-50">/</span> {s.mem}
                        </td>
                        <td className="py-3 px-4 w-px whitespace-nowrap text-left">
                          {renderStackActions(s, 'start')}
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          ) : filtered.length === 0 ? (
            <div className="rounded-[14px] hd-card py-12 px-4 text-center text-xs text-[var(--fg-3)]">
              暂无匹配的应用栈
            </div>
          ) : (
            <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
              {filtered.map((s) => (
                <StackCard
                  key={s.name}
                  stack={s}
                  onOpen={() => openEditor(s)}
                  actions={renderStackActions(s)}
                />
              ))}
            </div>
          ))}

        {sub === 'containers' && live && (
          <LiveContainersPanel
            containers={containers}
            hostIp={workspace?.hostIp}
            onAction={onAction}
          />
        )}
        {sub === 'containers' && !live && (
          <div className="rounded-[14px] overflow-x-auto hd-card">
            <table
              className="w-full min-w-[720px] border-collapse text-sm"
              aria-label="容器列表"
            >
              <thead>
                <tr className="bg-[var(--surface-2)] text-left text-xs text-[var(--fg-2)] border-b border-[var(--border)]">
                  <th className="py-2.5 px-4 font-medium w-full whitespace-nowrap">
                    容器名称 / 镜像
                  </th>
                  <th className="py-2.5 px-3 font-medium w-px whitespace-nowrap">
                    状态
                  </th>
                  <th className="py-2.5 px-3 font-medium w-px whitespace-nowrap">
                    所属应用栈
                  </th>
                  <th className="py-2.5 px-3 font-medium w-px whitespace-nowrap">
                    TCP 端口
                  </th>
                  <th className="py-2.5 px-3 font-medium w-px whitespace-nowrap">
                    资源使用
                  </th>
                  <th className="py-2.5 px-4 font-medium w-px whitespace-nowrap text-left">
                    操作
                  </th>
                </tr>
              </thead>
              <tbody>
                {stacks.map((s) => {
                  const paused =
                    Boolean(pausedMap[s.name]) && s.status === 'running';
                  const isRunning = s.status === 'running' && !paused;
                  const menuOpen = openMenuName === s.name;
                  const iconBtnCls =
                    'w-[29px] h-[29px] rounded-[7px] border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] grid place-items-center disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer transition-colors';
                  const imageLine = getStackImageLine(s);

                  return (
                    <tr
                      key={s.name}
                      className="border-b last:border-b-0 border-[var(--border)] hover:bg-[var(--hover)]/55"
                    >
                      <td className="py-3 px-4 w-full max-w-0">
                        <button
                          type="button"
                          onClick={() => openContainerModal(s, 'inspect')}
                          className="flex items-center gap-2.5 text-left cursor-pointer group min-w-0 max-w-full"
                        >
                          <Box className="w-4 h-4 text-[var(--accent)] shrink-0" />
                          <span className="min-w-0 flex-1">
                            <strong
                              title={`${s.name}_app`}
                              className="block text-[13px] font-semibold group-hover:text-[var(--accent)] truncate"
                            >
                              {s.name}_app
                            </strong>
                            <small
                              title={imageLine}
                              className="block text-[11px] font-mono-num text-[var(--fg-2)] truncate"
                            >
                              {imageLine}
                            </small>
                          </span>
                        </button>
                      </td>
                      <td className="py-3 px-3 whitespace-nowrap">
                        {paused ? (
                          <span className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium bg-[var(--warning-soft)] text-[var(--warning)]">
                            <span className="w-1.5 h-1.5 rounded-full bg-[var(--warning)]" />{' '}
                            已暂停
                          </span>
                        ) : (
                          statusBadge(s.status)
                        )}
                      </td>
                      <td className="py-3 px-3 text-xs text-[var(--fg-2)] whitespace-nowrap">
                        {s.name}
                      </td>
                      <td className="py-3 px-3 font-mono-num text-xs whitespace-nowrap">
                        {isRunning ? (
                          <span className="text-[var(--accent)]">
                            {s.port} → {s.port}
                          </span>
                        ) : (
                          <span className="text-[var(--fg-2)]">
                            {s.port} → {s.port}
                          </span>
                        )}
                      </td>
                      <td className="py-3 px-3 font-mono-num text-xs whitespace-nowrap">
                        <span>{s.cpu}</span>
                        <span className="block text-[11px] text-[var(--fg-2)]">
                          {s.mem}
                        </span>
                      </td>
                      <td className="py-3 px-4 w-px whitespace-nowrap text-left">
                        <div className="flex items-center justify-start gap-[5px] relative">
                          <button
                            type="button"
                            title={`查看 ${s.name}_app 日志`}
                            aria-label={`查看 ${s.name}_app 日志`}
                            onClick={() => openContainerModal(s, 'logs')}
                            className={iconBtnCls}
                          >
                            <FileText className="w-[15px] h-[15px]" />
                          </button>
                          <button
                            type="button"
                            title={`打开 ${s.name}_app 控制台`}
                            aria-label={`打开 ${s.name}_app 控制台`}
                            disabled={!isRunning}
                            onClick={() => openContainerModal(s, 'exec')}
                            className={iconBtnCls}
                          >
                            <Terminal className="w-[15px] h-[15px]" />
                          </button>
                          <button
                            type="button"
                            title={`更多操作 ${s.name}_app`}
                            aria-label={`更多操作 ${s.name}_app`}
                            aria-expanded={menuOpen}
                            onClick={(e) => {
                              e.stopPropagation();
                              setOpenMenuName(menuOpen ? null : s.name);
                            }}
                            className={iconBtnCls}
                          >
                            <MoreHorizontal className="w-[16px] h-[16px]" />
                          </button>

                          {menuOpen && (
                            <div
                              role="menu"
                              onClick={(e) => e.stopPropagation()}
                              className="absolute right-0 top-9 z-30 w-40 rounded-xl border border-[var(--border)] bg-[var(--surface)] shadow-xl p-1 text-xs"
                            >
                              <button
                                type="button"
                                role="menuitem"
                                onClick={() => openContainerModal(s, 'inspect')}
                                className="w-full flex items-center gap-2 px-2.5 py-2 rounded-lg hover:bg-[var(--hover)] text-left cursor-pointer"
                              >
                                <Code2 className="w-3.5 h-3.5 text-[var(--fg-2)]" />{' '}
                                查看详情
                              </button>
                              <button
                                type="button"
                                role="menuitem"
                                disabled={s.status === 'inactive'}
                                onClick={() => {
                                  setOpenMenuName(null);
                                  setConfirmState({
                                    title: `更新 ${s.name}_app 镜像？`,
                                    message:
                                      '仅拉取此容器所属服务的新镜像，其他服务保留当前镜像版本，随后重新部署整个应用栈。升级前自动备份托管栈配置，服务可能短暂中断。',
                                    confirmLabel: '确认更新',
                                    danger: false,
                                    onConfirm: () =>
                                      onAction('stack.update', {
                                        name: s.name,
                                      }),
                                  });
                                }}
                                className="w-full flex items-center gap-2 px-2.5 py-2 rounded-lg hover:bg-[var(--hover)] disabled:opacity-40 text-left cursor-pointer"
                              >
                                <ArrowDownToLine className="w-3.5 h-3.5 text-[var(--fg-2)]" />{' '}
                                更新容器镜像
                              </button>
                              <button
                                type="button"
                                role="menuitem"
                                onClick={() => {
                                  setOpenMenuName(null);
                                  if (isRunning) {
                                    setConfirmState({
                                      title: `停止 ${s.name}_app？`,
                                      message: '容器服务将中断，数据会保留。',
                                      confirmLabel: '确认停止',
                                      danger: true,
                                      onConfirm: () =>
                                        onAction('stack.state', {
                                          name: s.name,
                                          status: 'stopped',
                                        }),
                                    });
                                  } else if (paused) {
                                    setPausedMap((m) => ({
                                      ...m,
                                      [s.name]: false,
                                    }));
                                    onToast(`已恢复 ${s.name}_app 运行`);
                                  } else {
                                    void onAction('stack.state', {
                                      name: s.name,
                                      status: 'running',
                                    }).catch(() => {});
                                  }
                                }}
                                className="w-full flex items-center gap-2 px-2.5 py-2 rounded-lg hover:bg-[var(--hover)] text-left cursor-pointer"
                              >
                                {isRunning ? (
                                  <>
                                    <Square className="w-3.5 h-3.5 text-[var(--fg-2)]" />{' '}
                                    停止
                                  </>
                                ) : (
                                  <>
                                    <Play className="w-3.5 h-3.5 text-[var(--fg-2)]" />{' '}
                                    {paused ? '恢复运行' : '启动'}
                                  </>
                                )}
                              </button>
                              <button
                                type="button"
                                role="menuitem"
                                onClick={() => {
                                  setOpenMenuName(null);
                                  onToast(
                                    `已触发重启 ${s.name}_app（docker restart）`,
                                  );
                                }}
                                className="w-full flex items-center gap-2 px-2.5 py-2 rounded-lg hover:bg-[var(--hover)] text-left cursor-pointer"
                              >
                                <RefreshCw className="w-3.5 h-3.5 text-[var(--fg-2)]" />{' '}
                                重启
                              </button>
                              <button
                                type="button"
                                role="menuitem"
                                disabled={s.status !== 'running'}
                                onClick={() => {
                                  setOpenMenuName(null);
                                  setPausedMap((m) => ({
                                    ...m,
                                    [s.name]: !paused,
                                  }));
                                  onToast(
                                    paused
                                      ? `已恢复 ${s.name}_app 运行`
                                      : `已暂停 ${s.name}_app`,
                                  );
                                }}
                                className="w-full flex items-center gap-2 px-2.5 py-2 rounded-lg hover:bg-[var(--hover)] disabled:opacity-40 text-left cursor-pointer"
                              >
                                <Pause className="w-3.5 h-3.5 text-[var(--fg-2)]" />{' '}
                                {paused ? '恢复运行' : '暂停'}
                              </button>
                              <div className="my-1 border-t border-[var(--border)]" />
                              <button
                                type="button"
                                role="menuitem"
                                disabled={isRunning}
                                onClick={() => {
                                  setOpenMenuName(null);
                                  setConfirmState({
                                    title: `移除 ${s.name}_app？`,
                                    message:
                                      '容器将被移除，匿名数据卷和命名数据卷会保留。',
                                    confirmLabel: '确认移除',
                                    danger: true,
                                    onConfirm: () =>
                                      onAction('stack.delete', {
                                        name: s.name,
                                      }),
                                  });
                                }}
                                className="w-full flex items-center gap-2 px-2.5 py-2 rounded-lg text-[var(--danger)] hover:bg-[var(--danger-soft)] disabled:opacity-40 text-left cursor-pointer"
                              >
                                <Trash2 className="w-3.5 h-3.5" /> 移除容器
                              </button>
                            </div>
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}

        {sub === 'images' && (
          <ImagesPanel images={images} onAction={onAction} />
        )}

        {sub === 'volumes' && (
          <VolumesPanel
            volumes={volumes}
            unusedVols={unusedVols}
            onAction={onAction}
            onOpenCleanup={() => setShowVolCleanup(true)}
          />
        )}

        {sub === 'networks' && (
          <NetworksPanel live={live} networks={networks} onAction={onAction} onToast={onToast} />
        )}

        {sub === 'cli' && live && <DockerCliPanel />}
        {sub === 'updates' && live && (
          <UpdatesPanel
            workspace={workspace}
            stacks={stacks}
            onAction={onAction}
          />
        )}
        {sub === 'updates' && !live && (
          <div className="rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--surface)]">
            <button
              className="m-3 px-3 py-2 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs"
              onClick={() => void onAction('updates.check').catch(() => {})}
            >
              检查镜像更新
            </button>
            {stacks
              .filter((s) => s.hasUpdate)
              .map((s) => (
                <div
                  key={s.name}
                  className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 border-b border-[var(--border)]"
                >
                  <div>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold text-sm">{s.name}</span>
                      <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--warning-soft)] text-[var(--warning)]">
                        发现新摘要
                      </span>
                      {s.blacklisted && (
                        <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--accent-soft)] text-[var(--accent)]">
                          自动更新黑名单
                        </span>
                      )}
                    </div>
                    <div className="text-xs text-[var(--fg-2)] font-mono-num mt-0.5">
                      {s.blacklisted
                        ? '镜像版本已锁定'
                        : '允许定时自动更新'}{' '}
                      · 升级前备份托管栈配置
                    </div>
                  </div>
                  <div className="flex gap-1.5">
                    <button
                      type="button"
                      onClick={() =>
                        void onAction('stack.blacklist', {
                          name: s.name,
                        }).catch(() => {})
                      }
                      className="h-7 px-2.5 rounded-lg border border-[var(--border)] text-xs cursor-pointer"
                    >
                      {s.blacklisted ? '移出黑名单' : '加入黑名单'}
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        void onAction('stack.update', { name: s.name }).catch(
                          () => {},
                        )
                      }
                      className="h-7 px-2.5 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs cursor-pointer"
                    >
                      手动升级
                    </button>
                    <button className={buttonClass} onClick={()=>{if(confirm('将停止该栈容器，归档挂载数据、配置与凭据后重启。请确认剩余空间足够且没有外部写入。'))void onAction('stack.export',{name:s.name}).catch(()=>{})}}>导出迁移包</button>
                    <button className={buttonClass} onClick={()=>{if(confirm('将导出支持的数据库、镜像和配置，停栈复制数据后重启。迁移包包含凭据，请预留空间并妥善保管。'))void onAction('stack.portable',{name:s.name}).catch(()=>{})}}>含数据库与镜像</button>
                    <button className={buttonClass} onClick={() => setHotExportStack(s.name)}>分层 / 加密导出</button>
                  </div>
                </div>
              ))}
            <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
              <div>
                <div className="font-semibold text-sm">未使用数据卷清理</div>
                <div className="text-xs text-[var(--fg-2)]">
                  先预览具体名称列表再确认，保留已停止容器引用的卷
                </div>
              </div>
              <button
                type="button"
                onClick={() => setShowVolCleanup(true)}
                className="inline-flex items-center gap-1 h-7 px-3 rounded-lg border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs cursor-pointer"
              >
                <Trash2 className="w-3.5 h-3.5" /> 预览清理（{unusedVols.length}
                ）
              </button>
            </div>
          </div>
        )}

        {sub === 'registries' && (
          <section className="rounded-[14px] hd-card overflow-hidden flex flex-col">
            <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
              <h2 className="text-sm font-semibold m-0">镜像仓库账号</h2>
              <button
                type="button"
                onClick={() => {
                  selectRegPlatform('Docker Hub');
                  setRegUser('');
                  setRegPass('');
                  setLoginOpen(true);
                }}
                className={`inline-flex items-center gap-1 h-8 ${buttonClass}`}
              >
                <Plus className="w-3.5 h-3.5" /> 登录仓库
              </button>
            </div>
            <div className="p-4 flex flex-col gap-2.5 flex-1">
              {registries.length === 0 ? (
                <p className="text-xs text-[var(--fg-3)] m-0 py-6 text-center">
                  尚未登录任何镜像仓库
                </p>
              ) : (
                registries.map((acc) => (
                  <div
                    key={acc.server}
                    className="flex items-center justify-between gap-3 px-4 py-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="text-xs font-semibold font-mono-num truncate">
                        {acc.server}
                      </div>
                      <div className="text-[11px] text-[var(--fg-3)] mt-0.5 truncate">
                        {acc.platform} · {acc.username}
                      </div>
                    </div>
                    <div className="flex items-center gap-1.5 shrink-0">
                      <button
                        type="button"
                        onClick={() =>
                          live
                            ? void onAction('registry.test', {
                                server: acc.server,
                              }).catch(() => {})
                            : onToast('演示：连接测试通过')
                        }
                        className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
                      >
                        <Check className="w-3.5 h-3.5" /> 测试
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          void onAction('registry.logout', {
                            server: acc.server,
                          }).catch(() => {})
                        }
                        className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs font-medium shadow-[var(--shadow-sm)] cursor-pointer transition-all active:scale-[0.98]"
                      >
                        <LogOut className="w-3.5 h-3.5" /> 退出
                      </button>
                    </div>
                  </div>
                ))
              )}
            </div>
          </section>
        )}

        {sub === 'maintenance' && (
          <section className="rounded-[14px] hd-card overflow-hidden flex flex-col">
            <div className="px-5 py-3.5 border-b border-[var(--border)]">
              <h2 className="text-sm font-semibold m-0">容器镜像维护</h2>
            </div>
            <div className="grid grid-cols-1 lg:grid-cols-2 gap-4 p-5">
              {[
                { key: 'updateCheckSchedule' as const, title: '定时镜像检查' },
                { key: 'autoUpdateSchedule' as const, title: '自动更新镜像' },
              ].map((plan) => (
                <div
                  key={plan.key}
                  className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 p-4 flex flex-col gap-3"
                >
                  <div className="min-w-0">
                    <div className="text-xs font-semibold text-[var(--fg)]">
                      {plan.title}
                    </div>
                    {workspace?.settings && (
                      <p className="text-[11px] text-[var(--fg-3)] mt-0.5 m-0 font-mono-num">
                        上次执行：
                        {workspace.settings[
                          plan.key === 'updateCheckSchedule'
                            ? 'lastScheduledUpdateCheck'
                            : 'lastScheduledAutoUpdate'
                        ] || '尚未执行'}
                      </p>
                    )}
                  </div>
                  {live ? (
                    <ScheduleField
                      ariaLabel={`${plan.title}计划`}
                      value={autoDraft[plan.key]}
                      onChange={(value) =>
                        setAutoDraft({ ...autoDraft, [plan.key]: value })
                      }
                    />
                  ) : (
                    <select
                      value={autoDraft[plan.key]}
                      onChange={(e) =>
                        setAutoDraft({
                          ...autoDraft,
                          [plan.key]: e.target.value,
                        })
                      }
                      className={`${fieldClass} h-9`}
                    >
                      {SCHEDULE_OPTIONS.map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  )}
                </div>
              ))}
            </div>
            <div className="px-5 py-4 border-t border-[var(--border)] flex flex-col gap-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h2 className="text-sm font-semibold m-0">自动更新排除项</h2>
                  <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                    自动更新镜像时跳过以下容器
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => setPickerOpen(true)}
                  className={`inline-flex items-center gap-1 h-8 ${buttonClass}`}
                >
                  <Plus className="w-3.5 h-3.5" /> 添加
                </button>
              </div>
              {autoDraft.blacklist.length === 0 ? (
                <p className="text-xs text-[var(--fg-3)] m-0">暂无排除项</p>
              ) : (
                <div className="flex flex-wrap gap-2">
                  {autoDraft.blacklist.map((item) => (
                    <span
                      key={item}
                      className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-xs border border-[var(--border)] bg-[var(--surface-2)] font-mono-num"
                    >
                      <Ban className="w-3 h-3 text-[var(--warning)]" />
                      {item}
                      <button
                        type="button"
                        onClick={() =>
                          setAutoDraft({
                            ...autoDraft,
                            blacklist: autoDraft.blacklist.filter(
                              (x) => x !== item,
                            ),
                          })
                        }
                        aria-label={`移除 ${item}`}
                        className="hover:text-[var(--danger)] cursor-pointer"
                      >
                        <X className="w-3 h-3" />
                      </button>
                    </span>
                  ))}
                </div>
              )}
            </div>
            <div className="flex items-center justify-between gap-3 px-5 py-3 border-t border-[var(--border)] bg-[var(--surface-2)]/50">
              <span className="text-[11px] text-[var(--fg-3)]">
                保存后立即生效
              </span>
              <button
                type="button"
                disabled={savingAutomation}
                onClick={() => void saveAutomation('images')}
                className="inline-flex items-center gap-1 h-8 px-3 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors"
              >
                <Save className="w-3.5 h-3.5" /> {savingAutomation ? '保存中…' : '保存策略'}
              </button>
            </div>
          </section>
        )}

        {sub === 'backups' && (
          <div className="space-y-5">
            <section className="rounded-[14px] hd-card p-5 space-y-4">
              <h2 className="text-sm font-semibold m-0">应用栈配置定时备份</h2>
              <div className="flex flex-wrap items-end justify-between gap-4">
                <div className="flex flex-col gap-1.5 min-w-0">
                  <span className="text-xs text-[var(--fg-2)]">备份计划</span>
                  {live ? (
                    <ScheduleField
                      ariaLabel="应用栈配置备份计划"
                      value={autoDraft.backupSchedule}
                      onChange={(value) =>
                        setAutoDraft({ ...autoDraft, backupSchedule: value })
                      }
                    />
                  ) : (
                    <select
                      aria-label="应用栈配置备份计划"
                      value={autoDraft.backupSchedule}
                      onChange={(e) =>
                        setAutoDraft({
                          ...autoDraft,
                          backupSchedule: e.target.value,
                        })
                      }
                      className={`${fieldClass} h-9`}
                    >
                      {SCHEDULE_OPTIONS.map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  )}
                </div>
                <button
                  type="button"
                  disabled={savingAutomation}
                  className={buttonClass}
                  onClick={() => void saveAutomation('backup')}
                >
                  {savingAutomation ? '保存中…' : '保存计划'}
                </button>
              </div>
              <p className="text-[11px] text-[var(--fg-3)] m-0">
                上次执行：{workspace?.settings?.lastScheduledBackup || '尚未执行'}
              </p>
            </section>
            <BackupsPanel
              backups={workspace?.backups ?? []}
              onAction={onAction}
            />
          </div>
        )}

        {sub === 'converter' && (
          <Suspense fallback={<p>正在加载转换器…</p>}>
            <ComposeConverterPanel
              onCreate={(compose) =>
                setEditorModal({
                  initialTab: 'compose',
                  initialCompose: compose,
                })
              }
            />
          </Suspense>
        )}
      </div>

      {/* StackPier-style Stack Detail & Editor Modal */}
      {editorModal && (
        <Suspense fallback={null}>
          <StackEditorModal
            initialCompose={editorModal.initialCompose}
            containerPanel={
              live && editorModal.stack ? (
                <LiveContainersPanel
                  hostIp={workspace?.hostIp}
                  containers={containers.filter(
                    (c) => c.stack === editorModal.stack?.name,
                  )}
                  onAction={onAction}
                />
              ) : undefined
            }
            stack={editorModal.stack}
            initialTab={editorModal.initialTab}
            onClose={() => setEditorModal(null)}
            onSave={async (payload) => {
              await onAction('stack.save', {
                ...payload,
                create: !editorModal.stack,
              });
              if (payload.deploy)
                await onAction('stack.state', {
                  name: payload.name,
                  status: 'running',
                });
            }}
            onRedeploy={async (name) => {
              await onAction('stack.state', { name, status: 'running' });
            }}
            onOpenConsole={(name) => {
              const st = stacks.find((x) => x.name === name);
              if (st) openContainerModal(st, 'exec');
            }}
            onToast={onToast}
          />
        </Suspense>
      )}

      {/* StackPier-style Container Dialog (日志 / 详情 / 控制台) */}
      {containerModal && (
        <Modal
          wide
          title={`${containerModal.stack.name}_app`}
          subtitle={
            containerModal.stack.composeYaml.match(/image:\s*(\S+)/)?.[1] ??
            `${containerModal.stack.name}:latest`
          }
          onClose={() => setContainerModal(null)}
        >
          <div className="space-y-4">
            <div className="inline-flex p-1 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] gap-1">
              {(
                [
                  ['logs', '日志', FileText],
                  ['inspect', '详情', Code2],
                  ['exec', '控制台', Terminal],
                ] as const
              ).map(([key, label, Icon]) => {
                const I = Icon as typeof FileText;
                return (
                  <button
                    key={key}
                    type="button"
                    onClick={() =>
                      setContainerModal({ ...containerModal, view: key })
                    }
                    className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium cursor-pointer ${
                      containerModal.view === key
                        ? 'bg-[var(--surface)] text-[var(--accent)] shadow-xs font-semibold'
                        : 'text-[var(--fg-2)] hover:text-[var(--fg)]'
                    }`}
                  >
                    <I className="w-3.5 h-3.5" /> {label}
                  </button>
                );
              })}
            </div>

            {containerModal.view === 'exec' ? (
              <div className="rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--code-bg)] text-[var(--code-fg)]">
                <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 border-b border-white/10 bg-white/5 text-xs">
                  <div className="flex items-center gap-2">
                    <Terminal className="w-3.5 h-3.5" />
                    <span
                      className={`px-2 py-0.5 rounded-full text-[10px] ${
                        ttyConnected
                          ? 'bg-emerald-500/20 text-emerald-300'
                          : 'bg-white/10 text-slate-300'
                      }`}
                    >
                      {ttyConnected ? '已连接 · TTY' : '已断开'}
                    </span>
                    <span className="text-slate-400">仅模拟输入与回显</span>
                  </div>
                  <div className="flex items-center gap-1.5">
                    <select
                      value={ttyShell}
                      disabled={ttyConnected}
                      onChange={(e) => setTtyShell(e.target.value)}
                      className="h-7 px-2 rounded bg-slate-800 border border-white/15 text-xs disabled:opacity-50"
                    >
                      <option>/bin/sh</option>
                      <option>/bin/bash</option>
                      <option>/bin/ash</option>
                    </select>
                    <button
                      type="button"
                      onClick={() => {
                        setTtyConnected((v) => !v);
                        setTtyLines((l) => [
                          ...l,
                          ttyConnected
                            ? '[disconnected]'
                            : `[reconnected ${ttyShell}]`,
                        ]);
                      }}
                      className="h-7 px-2.5 rounded bg-white/10 hover:bg-white/15 cursor-pointer"
                    >
                      {ttyConnected ? '断开' : '重连'}
                    </button>
                    <button
                      type="button"
                      onClick={() => setTtyLines(['#'])}
                      className="h-7 px-2.5 rounded bg-white/10 hover:bg-white/15 cursor-pointer"
                    >
                      清屏
                    </button>
                  </div>
                </div>
                <pre className="m-0 p-4 font-mono-num text-xs leading-relaxed h-[240px] overflow-auto whitespace-pre-wrap">
                  {ttyLines.join('\n')}
                </pre>
                <div className="flex items-center gap-2 px-4 py-2.5 border-t border-white/10 font-mono-num text-xs">
                  <span className="text-emerald-400">#</span>
                  <input
                    autoFocus
                    value={ttyInput}
                    disabled={!ttyConnected}
                    onChange={(e) => setTtyInput(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') sendTty();
                    }}
                    placeholder={
                      ttyConnected
                        ? '试试 ls / ps / whoami / exit 回车…'
                        : '已断开，点击重连'
                    }
                    className="flex-1 bg-transparent outline-none"
                  />
                </div>
              </div>
            ) : containerModal.view === 'logs' ? (
              <div className="rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--code-bg)] text-[var(--code-fg)]">
                <div className="flex items-center justify-between px-4 py-2 border-b border-white/10 bg-white/5 text-xs">
                  <span>最近 300 行日志（演示输出）</span>
                </div>
                <pre className="m-0 p-4 font-mono-num text-xs leading-relaxed h-[260px] overflow-auto">
                  {`[INFO] starting ${containerModal.stack.name}_app ...\n[INFO] listening on :${containerModal.stack.port}\n[INFO] health check passed (200 OK)\n[INFO] ready to accept connections`}
                </pre>
              </div>
            ) : (
              <div className="rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--code-bg)] text-[var(--code-fg)]">
                <div className="px-4 py-2 border-b border-white/10 bg-white/5 text-xs font-mono-num">
                  Docker inspect（演示摘要）
                </div>
                <pre className="m-0 p-4 font-mono-num text-xs leading-relaxed h-[260px] overflow-auto">
                  {JSON.stringify(
                    {
                      Name: `/${containerModal.stack.name}_app`,
                      State: {
                        Status: pausedMap[containerModal.stack.name]
                          ? 'paused'
                          : containerModal.stack.status,
                      },
                      Stack: containerModal.stack.name,
                      Ports: `${containerModal.stack.port}/tcp -> 0.0.0.0:${containerModal.stack.port}`,
                      CPU: containerModal.stack.cpu,
                      Memory: containerModal.stack.mem,
                    },
                    null,
                    2,
                  )}
                </pre>
              </div>
            )}
          </div>
        </Modal>
      )}

      {/* Stack Action Confirmation Modal (stop / deactivate / update / delete) */}
      {confirmState && (
        <Modal
          title={confirmState.title}
          onClose={() => !confirmBusy && setConfirmState(null)}
          footer={
            <>
              <button
                type="button"
                disabled={confirmBusy}
                onClick={() => setConfirmState(null)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs disabled:opacity-40 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={confirmBusy}
                onClick={async () => {
                  setConfirmBusy(true);
                  try {
                    await confirmState.onConfirm();
                    setConfirmState(null);
                  } catch {
                    /* App displays the error; keep the confirmation open. */
                  } finally {
                    setConfirmBusy(false);
                  }
                }}
                className={`h-8 px-3.5 rounded-lg text-white text-xs font-semibold cursor-pointer ${
                  confirmState.danger
                    ? 'bg-[var(--danger-btn)] hover:bg-[var(--danger-btn-hover)]'
                    : 'bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)]'
                }`}
              >
                {confirmState.confirmLabel}
              </button>
            </>
          }
        >
          <p className="text-sm text-[var(--fg)] leading-relaxed m-0">
            {confirmState.message}
          </p>
        </Modal>
      )}

      {/* Unused Volume Cleanup Preview Modal */}
      {showVolCleanup && (
        <Modal
          title="清理未使用数据卷"
          subtitle="将永久删除以下未引用卷（单批上限 1000 个）"
          onClose={() => setShowVolCleanup(false)}
          footer={
            <>
              <button
                type="button"
                onClick={() => setShowVolCleanup(false)}
                className="h-8 px-3 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={unusedVols.length === 0 || volCleanBusy}
                onClick={() => {
                  if (volCleanBusy) return;
                  setVolCleanBusy(true);
                  void onAction('volumes.cleanup', { names: unusedVols })
                    .then(() => setShowVolCleanup(false))
                    .catch(() => {})
                    .finally(() => setVolCleanBusy(false));
                }}
                className="h-8 px-3.5 rounded-lg bg-[var(--danger-btn)] hover:bg-[var(--danger-btn-hover)] text-white text-xs font-semibold disabled:opacity-40 cursor-pointer transition-colors"
              >
                {volCleanBusy ? '提交中…' : `确认删除清单（${unusedVols.length}）`}
              </button>
            </>
          }
        >
          <div className="space-y-3">
            <div className="rounded-lg border border-[var(--border)] bg-[var(--surface-2)] p-3 font-mono-num text-xs space-y-1 max-h-[200px] overflow-auto">
              {unusedVols.length === 0 ? (
                <span className="text-[var(--fg-2)]">没有可以清理的数据卷</span>
              ) : (
                unusedVols.map((v) => <div key={v}>• {v}</div>)
              )}
            </div>
            <p className="text-xs text-[var(--fg-2)] leading-relaxed m-0">
              运行中及已停止容器引用的卷都会保留；执行前会重新检查引用。未使用卷也可能含重要数据，请先备份。
            </p>
          </div>
        </Modal>
      )}
      {hotExportStack && (
        <HotBundleExportModal
          stackName={hotExportStack}
          onClose={() => setHotExportStack(null)}
          onSubmit={async (opts) => {
            await onAction('stack.export', { name: hotExportStack, ...opts });
          }}
        />
      )}
      {/* Blacklist Container Picker Modal */}
      {pickerOpen && (
        <Modal
          title="选择要排除自动更新的容器"
          subtitle="勾选后需点击「保存策略」生效。"
          onClose={() => setPickerOpen(false)}
          footer={
            <button
              type="button"
              onClick={() => setPickerOpen(false)}
              className="h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer"
            >
              完成
            </button>
          }
        >
          <div className="space-y-2 text-xs">
            {(live
              ? containers
                  .filter((c) => c.stack)
                  .map((c) => ({
                    name: 'container:' + c.name,
                    label: c.name,
                    desc: c.image,
                    port: 0,
                  }))
              : stacks.map((s) => ({ ...s, label: s.name + '_app' }))
            ).map((s) => {
              const checked = autoDraft.blacklist.includes(s.name);
              return (
                <label
                  key={s.name}
                  className="flex items-center justify-between gap-3 rounded-xl border border-[var(--border)] px-3.5 py-2.5 hover:bg-[var(--hover)]/60 cursor-pointer"
                >
                  <span className="flex items-center gap-2.5">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={(e) =>
                        setAutoDraft({
                          ...autoDraft,
                          blacklist: e.target.checked
                            ? [...new Set([...autoDraft.blacklist, s.name])]
                            : autoDraft.blacklist.filter((x) => x !== s.name),
                        })
                      }
                    />
                    <span>
                      <strong className="block font-mono-num">{s.label}</strong>
                      <span className="text-[var(--fg-2)]">{s.desc}</span>
                    </span>
                  </span>
                  {s.port > 0 && (
                    <span className="text-[var(--fg-2)] font-mono-num">
                      :{s.port}
                    </span>
                  )}
                </label>
              );
            })}
          </div>
        </Modal>
      )}

      {/* Registry Login Modal */}
      {loginOpen && (
        <Modal
          title="登录镜像仓库"
          subtitle="支持 Docker Hub、GHCR、自建 Gitea 与自定义 OCI 仓库。"
          onClose={() => setLoginOpen(false)}
          footer={
            <>
              <button
                type="button"
                onClick={() => setLoginOpen(false)}
                className={`h-8 ${buttonClass}`}
              >
                取消
              </button>
              <button
                type="button"
                disabled={!regServer.trim() || !regUser.trim() || !regPass || loginBusy}
                onClick={() => {
                  if (loginBusy) return;
                  setLoginBusy(true);
                  void onAction('registry.login', {
                    platform: regPlatform,
                    server: regServer.trim(),
                    username: regUser.trim(),
                    password: regPass,
                  })
                    .then(() => {
                      setLoginOpen(false);
                      setRegPass('');
                    })
                    .catch(() => {})
                    .finally(() => setLoginBusy(false));
                }}
                className="h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
              >
                {loginBusy ? '登录中…' : '保存并登录'}
              </button>
            </>
          }
        >
          <div className="space-y-3 text-xs">
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">仓库平台</span>
                <select
                  value={regPlatform}
                  onChange={(e) =>
                    selectRegPlatform(
                      e.target.value as
                        | 'Docker Hub'
                        | 'GitHub (GHCR)'
                        | 'Gitea'
                        | '自定义 OCI',
                    )
                  }
                  className={`${fieldClass} h-9`}
                >
                  <option value="Docker Hub">Docker Hub</option>
                  <option value="GitHub (GHCR)">GitHub (GHCR)</option>
                  <option value="Gitea">Gitea</option>
                  <option value="自定义 OCI">自定义 OCI</option>
                </select>
              </label>
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">仓库地址</span>
                <input
                  value={regServer}
                  readOnly={
                    regPlatform === 'Docker Hub' ||
                    regPlatform === 'GitHub (GHCR)'
                  }
                  onChange={(e) => setRegServer(e.target.value)}
                  className={`${fieldClass} h-9 font-mono-num read-only:bg-[var(--surface-2)]`}
                />
              </label>
            </div>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">用户名</span>
              <input
                value={regUser}
                onChange={(e) => setRegUser(e.target.value)}
                className={`${fieldClass} h-9`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">
                访问令牌 / 密码
              </span>
              <input
                type="password"
                value={regPass}
                onChange={(e) => setRegPass(e.target.value)}
                className={`${fieldClass} h-9`}
              />
            </label>
          </div>
        </Modal>
      )}
    </WindowSidebarLayout>
  );
}
