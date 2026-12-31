import { useEffect, useMemo, useRef, useState } from 'react';
import {
  AppWindow,
  Box,
  FileSearch,
  Layers,
  Search,
  Settings2,
  TerminalSquare,
  Zap,
} from 'lucide-react';
import { request } from '../api';
import { mapLiveFile } from '../liveAdapter';
import type { DemoFile, DemoMount, DemoStack, LiveContainer, PageId } from '../types';
import { DesktopAppIcon, visibleAppsFor } from './desktop/desktopApps';
import type { DesktopWinState } from './desktop/DesktopWindow';
import { Modal } from './Modal';
import { QuickLookModal } from './QuickLookModal';
import { buttonClass, fieldClass } from './ManagementUI';

export interface CommandItem {
  id: string;
  group: 'action' | 'window' | 'app' | 'stack' | 'container' | 'script' | 'settings' | 'file';
  title: string;
  subtitle: string;
  keywords?: string;
  pageId?: PageId;
  filesSection?: 'storage' | 'mounts';
  stacksTab?: 'containers' | 'stacks';
  file?: DemoFile;
  stackName?: string;
  settingsTab?: string;
  actionId?: string;
}

const SETTINGS_SECTIONS: Array<{ tab: string; title: string; subtitle: string; keywords: string }> = [
  { tab: 'general', title: '常规与状态', subtitle: '控制面板 · 运行状态与硬件', keywords: 'status hardware cpu memory fan disk' },
  { tab: 'appearance', title: '外观与桌面', subtitle: '控制面板 · 主题、壁纸与桌面布局', keywords: 'theme wallpaper dark light silk aurora reset layout 主题 壁纸 外观 布局' },
  { tab: 'system', title: '账户与安全', subtitle: '控制面板 · 账号密码与两步验证', keywords: 'account password 2fa totp webdav 账户 密码 两步验证 安全' },
];

export function filterCommandItems(items: CommandItem[], rawQuery: string): CommandItem[] {
  const q = rawQuery.trim().toLowerCase();
  if (!q) return items;
  return items.filter(
    (item) =>
      item.title.toLowerCase().includes(q) ||
      item.subtitle.toLowerCase().includes(q) ||
      (item.keywords && item.keywords.toLowerCase().includes(q)),
  );
}

const GROUP_LABEL: Record<CommandItem['group'], string> = {
  action: '快捷操作',
  window: '已打开窗口',
  app: '应用',
  stack: '应用栈',
  container: '容器',
  script: '脚本',
  settings: '控制面板',
  file: '文件',
};

export function FileSearchModal({
  mounts,
  isAdmin = true,
  isDemo = false,
  openWindows = [],
  stacks = [],
  containers = [],
  commands = [],
  initialMode = 'all',
  onClose,
  onNavigate,
  onOpenApp,
  onOpenFilesSection,
  onOpenStacksTab,
  onOpenSettingsTab,
  onFocusWindow,
  onRunCommand,
  onOpenShortcuts,
  onAction,
  onToast,
  onOpenStackEditor,
  onShare,
}: {
  mounts: DemoMount[];
  isAdmin?: boolean;
  isDemo?: boolean;
  openWindows?: DesktopWinState[];
  stacks?: DemoStack[];
  containers?: LiveContainer[];
  commands?: CommandItem[];
  initialMode?: 'files' | 'all';
  onClose: () => void;
  onNavigate: (mount: string, path: string) => void;
  onOpenApp?: (page: PageId) => void;
  onOpenFilesSection?: (section: 'storage' | 'mounts') => void;
  onOpenStacksTab?: (tab: 'containers' | 'stacks') => void;
  onOpenSettingsTab?: (tab: string) => void;
  onFocusWindow?: (page: PageId) => void;
  onRunCommand?: (cmd: CommandItem) => void;
  onOpenShortcuts?: () => void;
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
  onToast: (message: string) => void;
  onOpenStackEditor: (name: string, compose?: string) => void;
  onShare: (item: DemoFile) => void;
}) {
  const [query, setQuery] = useState('');
  const [kind, setKind] = useState('all');
  const [mount, setMount] = useState('0');
  const [files, setFiles] = useState<DemoFile[]>([]);
  const [scripts, setScripts] = useState<Array<{ id: string; name: string; description?: string }>>([]);
  const [preview, setPreview] = useState<DemoFile | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);
  const [activeIdx, setActiveIdx] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);
  const scrollActiveIntoViewRef = useRef(false);

  // Lazy-fetch user scripts once for admin command palette
  useEffect(() => {
    if (!isAdmin || isDemo) return;
    const controller = new AbortController();
    void request<Array<{ id: string; name: string; description?: string }>>(
      '/api/harbordesk/scripts',
      { signal: controller.signal },
    )
      .then((list) => {
        if (!controller.signal.aborted && Array.isArray(list)) setScripts(list);
      })
      .catch(() => {
        /* best-effort in palette */
      });
    return () => controller.abort();
  }, [isAdmin, isDemo]);

  // Debounced server-side file search (live mode only)
  useEffect(() => {
    if (isDemo || (!query.trim() && kind === 'all')) {
      setFiles([]);
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setError('');
    const timer = window.setTimeout(() => {
      const params = new URLSearchParams({
        q: query.trim(),
        kind,
        mountId: mount,
      });
      void request<{ items: Record<string, unknown>[] }>(
        '/api/search?' + params,
        { signal: controller.signal },
      )
        .then((d) => {
          if (!controller.signal.aborted) {
            setFiles(
              (Array.isArray(d?.items) ? d.items : []).flatMap((item) => {
                const m = mounts.find((m) => m.id === String(item.mountId));
                return m ? [mapLiveFile(item, m)] : [];
              }),
            );
          }
        })
        .catch((e) => {
          if (!controller.signal.aborted) setError(e.message);
        })
        .finally(() => {
          if (!controller.signal.aborted) setLoading(false);
        });
    }, 200);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [query, kind, mount, mounts, isDemo]);

  const localItems = useMemo<CommandItem[]>(() => {
    const out: CommandItem[] = [];
    const seen = new Set<string>();
    const push = (item: CommandItem) => {
      if (seen.has(item.id)) return;
      seen.add(item.id);
      out.push(item);
    };
    for (const cmd of commands) {
      push(cmd);
    }
    push({
      id: 'action:shortcuts',
      group: 'action',
      actionId: 'shortcuts',
      title: '快捷键速查',
      subtitle: '查看键盘快捷键列表（?）',
      keywords: 'shortcuts keyboard help keymap ? 快捷键 帮助 速查',
    });
    for (const w of openWindows) {
      push({
        id: `win:${w.id}`,
        group: 'window',
        title: w.title,
        subtitle: w.minimized ? '已最小化 · 点击恢复' : '切换至此窗口',
        pageId: w.id,
      });
    }
    for (const app of visibleAppsFor(isAdmin, isDemo)) {
      push({
        id: `app:${app.id}`,
        group: 'app',
        title: app.name,
        subtitle: '打开应用',
        keywords: `${app.id} ${app.keywords}`,
        pageId: app.id,
      });
    }
    push({
      id: 'files:storage',
      group: 'app',
      title: '空间分析',
      subtitle: '文件空间 → 空间分析',
      keywords: 'storage analyzer space disk usage 空间分析 容量 占用',
      pageId: 'files',
      filesSection: 'storage',
    });
    if (isAdmin) {
      push({
        id: 'files:mounts',
        group: 'app',
        title: '存储挂载',
        subtitle: '文件空间 → 存储挂载',
        keywords: 'mounts storage smb 115 webdav 存储挂载 挂载卷 索引',
        pageId: 'files',
        filesSection: 'mounts',
      });
    }
    for (const sec of SETTINGS_SECTIONS) {
      push({
        id: `settings:${sec.tab}`,
        group: 'settings',
        title: sec.title,
        subtitle: sec.subtitle,
        keywords: sec.keywords,
        settingsTab: sec.tab,
      });
    }
    if (isAdmin) {
      push({
        id: 'settings:notifications',
        group: 'settings',
        title: '通知与告警',
        subtitle: '控制面板 · Webhook / 企业微信 / Telegram / SMTP',
        keywords: 'notifications alerts webhook wecom wechat telegram smtp 通知 告警 企业微信',
        settingsTab: 'notifications',
      });
      push({
        id: 'settings:updates',
        group: 'settings',
        title: '更新与备份',
        subtitle: '控制面板 · NixOS 构建、回滚与工作台备份',
        keywords: 'update upgrade rollback nixos workbench backup restore 系统更新 回滚 工作台备份 灾难恢复',
        settingsTab: 'updates',
      });
      for (const st of stacks) {
        push({
          id: `stack:${st.name}`,
          group: 'stack',
          title: st.name,
          subtitle: `应用栈 · ${st.status === 'running' ? '运行中' : st.status === 'partial' ? '部分运行' : st.status === 'stopped' ? '已停止' : '非活动'}`,
          keywords: st.desc,
          stackName: st.name,
        });
      }
      for (const c of containers) {
        push({
          id: `container:${c.id}`,
          group: 'container',
          title: c.name,
          subtitle: `容器 · ${c.image}`,
          keywords: `${c.stack} ${c.state}`,
          pageId: 'stacks',
          stacksTab: 'containers',
        });
      }
      for (const sc of scripts) {
        push({
          id: `script:${sc.id}`,
          group: 'script',
          title: sc.name,
          subtitle: sc.description || '用户脚本',
          keywords: 'script cron 脚本',
          pageId: 'scripts',
        });
      }
    }
    return out;
  }, [commands, openWindows, isAdmin, isDemo, stacks, containers, scripts]);

  const { commandItems, fileItems, combinedItems } = useMemo(() => {
    const q = query.trim();
    const showLocal =
      kind === 'all' &&
      mount === '0' &&
      (initialMode === 'all' || Boolean(q));
    const matchedLocal = showLocal ? filterCommandItems(localItems, query) : [];
    const nextFileItems: CommandItem[] = files.map((f) => ({
      id: `file:${f.id}`,
      group: 'file',
      title: f.name,
      subtitle: `${mounts.find((m) => m.id === f.mount)?.name ?? f.mount} · /${f.relPath}`,
      file: f,
    }));
    const limitedLocal = q ? matchedLocal.slice(0, 24) : matchedLocal.slice(0, 18);
    return {
      commandItems: limitedLocal,
      fileItems: nextFileItems,
      combinedItems: [...limitedLocal, ...nextFileItems],
    };
  }, [localItems, files, query, kind, mount, mounts, initialMode]);

  useEffect(() => {
    setActiveIdx(0);
  }, [query, kind, mount]);

  useEffect(() => {
    setActiveIdx((i) =>
      combinedItems.length === 0 ? 0 : Math.min(i, combinedItems.length - 1),
    );
  }, [combinedItems.length]);

  useEffect(() => {
    if (!scrollActiveIntoViewRef.current) return;
    scrollActiveIntoViewRef.current = false;
    const el = listRef.current?.querySelector(`[data-active-idx="${activeIdx}"]`);
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ block: 'nearest' });
    }
  }, [activeIdx]);

  const executeItem = (item: CommandItem) => {
    if (item.group === 'action') {
      if (item.actionId === 'shortcuts') {
        if (onOpenShortcuts) onOpenShortcuts();
        else if (onRunCommand) onRunCommand(item);
        else window.dispatchEvent(new Event('harbordesk:shortcuts'));
        onClose();
        return;
      }
      onRunCommand?.(item);
      onClose();
      return;
    }
    if (item.group === 'file' && item.file) {
      if (item.file.kind === 'dir') {
        onNavigate(item.file.mount, item.file.relPath ?? '');
        onClose();
      } else {
        setPreview(item.file);
      }
      return;
    }
    if (item.group === 'window' && item.pageId) {
      onFocusWindow?.(item.pageId);
      onClose();
      return;
    }
    if (item.group === 'settings' && item.settingsTab) {
      onOpenSettingsTab?.(item.settingsTab);
      onClose();
      return;
    }
    if (item.group === 'stack' && item.stackName) {
      onOpenStackEditor(item.stackName);
      onClose();
      return;
    }
    if (item.filesSection) {
      if (onOpenFilesSection) onOpenFilesSection(item.filesSection);
      else onOpenApp?.('files');
      onClose();
      return;
    }
    if (item.stacksTab) {
      if (onOpenStacksTab) onOpenStacksTab(item.stacksTab);
      else onOpenApp?.('stacks');
      onClose();
      return;
    }
    if (item.pageId) {
      onOpenApp?.(item.pageId);
      onClose();
    }
  };

  const renderIcon = (item: CommandItem) => {
    if (item.pageId && (item.group === 'app' || item.group === 'window')) {
      return (
        <span className="w-6 h-6 shrink-0">
          <DesktopAppIcon id={item.pageId} />
        </span>
      );
    }
    const cls = 'w-4 h-4 text-[var(--accent)] shrink-0';
    if (item.group === 'action') return <Zap className={cls} />;
    if (item.group === 'stack') return <Layers className={cls} />;
    if (item.group === 'container') return <Box className={cls} />;
    if (item.group === 'script') return <TerminalSquare className={cls} />;
    if (item.group === 'settings') return <Settings2 className={cls} />;
    if (item.group === 'file') return <FileSearch className={cls} />;
    return <AppWindow className={cls} />;
  };

  return (
    <>
      <Modal
        wide
        title="全局搜索与命令面板"
        subtitle="搜索应用、窗口、容器/栈、脚本、设置项与已索引文件（↑↓ 选择，Enter 执行）。"
        onClose={onClose}
      >
        <div className="space-y-3 text-xs">
          <div className="relative">
            <Search className="w-4 h-4 text-[var(--fg-3)] absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
            <input
              autoFocus
              role="combobox"
              aria-expanded={combinedItems.length > 0}
              aria-controls="hd-palette-listbox"
              aria-autocomplete="list"
              aria-activedescendant={combinedItems[activeIdx] ? `hd-palette-opt-${activeIdx}` : undefined}
              aria-label="全局搜索关键词"
              className={`${fieldClass} pl-9 h-10 text-sm`}
              value={query}
              placeholder="输入应用名、设置项、容器、脚本或文件名…"
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  scrollActiveIntoViewRef.current = true;
                  setActiveIdx((i) =>
                    combinedItems.length === 0
                      ? 0
                      : Math.min(combinedItems.length - 1, i + 1),
                  );
                } else if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  scrollActiveIntoViewRef.current = true;
                  setActiveIdx((i) => Math.max(0, i - 1));
                } else if (e.key === 'Enter' && combinedItems[activeIdx]) {
                  e.preventDefault();
                  executeItem(combinedItems[activeIdx]);
                }
              }}
            />
          </div>

          {!isDemo && (
            <div className="grid sm:grid-cols-2 gap-2">
              <select
                aria-label="搜索类型"
                className={fieldClass}
                value={kind}
                onChange={(e) => setKind(e.target.value)}
              >
                {[
                  ['all', '全部（命令 + 文件）'],
                  ['folder', '仅文件夹'],
                  ['image', '仅图片'],
                  ['video', '仅视频'],
                  ['audio', '仅音频'],
                  ['pdf', '仅 PDF'],
                  ['code', '仅文档/代码'],
                  ['archive', '仅压缩包'],
                ].map(([value, label]) => (
                  <option key={value} value={value}>
                    {label}
                  </option>
                ))}
              </select>
              <select
                aria-label="搜索挂载卷"
                className={fieldClass}
                value={mount}
                onChange={(e) => setMount(e.target.value)}
              >
                <option value="0">所有可访问的挂载卷</option>
                {mounts.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name}
                  </option>
                ))}
              </select>
            </div>
          )}

          {loading && <p role="status" className="text-[var(--fg-2)]">正在搜索文件…</p>}
          {error && (
            <p role="alert" className="text-[var(--danger)]">
              {error}
            </p>
          )}

          <div id="hd-palette-listbox" ref={listRef} role="listbox" aria-label="命令与搜索结果" className="max-h-[50vh] overflow-auto divide-y divide-[var(--border)] rounded-xl border border-[var(--border)]">
            {commandItems.length > 0 && (
              <div className="px-3 py-1.5 text-[11px] font-semibold text-[var(--fg-3)] bg-[var(--surface-2)]/65">
                快捷操作与导航
              </div>
            )}
            {combinedItems.map((item, idx) => {
              const selected = idx === activeIdx;
              const showFileHeader =
                fileItems.length > 0 &&
                commandItems.length > 0 &&
                idx === commandItems.length;
              return (
                <div key={item.id}>
                  {showFileHeader && (
                    <div className="px-3 py-1.5 text-[11px] font-semibold text-[var(--fg-3)] bg-[var(--surface-2)]/65 border-b border-[var(--border)]">
                      文件搜索结果
                    </div>
                  )}
                  <div
                    id={`hd-palette-opt-${idx}`}
                    role="option"
                    aria-selected={selected}
                    data-active-idx={idx}
                    onMouseEnter={() => setActiveIdx(idx)}
                    className={`p-2.5 flex items-center gap-2.5 transition-colors ${
                      selected ? 'bg-[var(--accent-soft)]' : 'hover:bg-[var(--hover)]/60'
                    }`}
                  >
                    <button
                      type="button"
                      className="flex items-center gap-2.5 text-left mr-auto min-w-0 flex-1 cursor-pointer"
                      onClick={() => executeItem(item)}
                    >
                      {renderIcon(item)}
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <strong className="truncate">{item.title}</strong>
                          <span className="px-1.5 py-0.5 rounded text-[10px] bg-[var(--surface-2)] border border-[var(--border)] text-[var(--fg-3)] shrink-0">
                            {GROUP_LABEL[item.group]}
                          </span>
                        </div>
                        <p className="text-[var(--fg-2)] truncate m-0 mt-0.5">{item.subtitle}</p>
                      </div>
                    </button>
                    {item.group === 'file' && item.file && (
                      <button
                        type="button"
                        className={buttonClass}
                        onClick={() => {
                          onNavigate(item.file!.mount, item.file!.folder);
                          onClose();
                        }}
                      >
                        所在目录
                      </button>
                    )}
                  </div>
                </div>
              );
            })}
            {!loading && combinedItems.length === 0 && (
              <p className="p-6 text-center text-[var(--fg-2)] m-0">
                {query.trim() || kind !== 'all' ? '没有匹配结果' : '输入关键词开始搜索'}
              </p>
            )}
          </div>
        </div>
      </Modal>
      {preview && (
        <QuickLookModal
          key={preview.id}
          item={preview}
          siblings={files}
          mounts={mounts}
          onClose={() => setPreview(null)}
          onSelect={setPreview}
          onSave={async (id, content, encoding) => {
            await onAction('file.save', { id, content, encoding });
            setPreview((p) => (p ? { ...p, content } : p));
          }}
          onOpenStackEditor={onOpenStackEditor}
          onToast={onToast}
          onShare={() => {
            onShare(preview);
            setPreview(null);
            onClose();
          }}
        />
      )}
    </>
  );
}
