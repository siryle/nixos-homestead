import type { ReactNode, RefObject } from 'react';
import { ChevronLeft, ChevronRight, RotateCw, Star } from 'lucide-react';
import type { DemoMount, MountId } from '../../types';

interface FilesPathBarProps {
  live: boolean;
  loading: boolean;
  mount: MountId;
  activeMountObj?: DemoMount;
  subFolder: string;
  canGoBack: boolean;
  canGoForward: boolean;
  editingPath: boolean;
  pathDraft: string;
  pathInputRef: RefObject<HTMLInputElement | null>;
  isCurrentFolderStarred: boolean;
  starBusy: boolean;
  onGoBack: () => void;
  onGoForward: () => void;
  onRefresh: () => void;
  onBeginEditPath: () => void;
  onPathDraftChange: (value: string) => void;
  onCommitEditPath: () => void;
  onCancelEditPath: () => void;
  onNavigate: (mount: MountId, folder: string) => void;
  onToggleStar: () => void;
  viewControls: ReactNode;
}

export function FilesPathBar({
  live,
  loading,
  mount,
  activeMountObj,
  subFolder,
  canGoBack,
  canGoForward,
  editingPath,
  pathDraft,
  pathInputRef,
  isCurrentFolderStarred,
  starBusy,
  onGoBack,
  onGoForward,
  onRefresh,
  onBeginEditPath,
  onPathDraftChange,
  onCommitEditPath,
  onCancelEditPath,
  onNavigate,
  onToggleStar,
  viewControls,
}: FilesPathBarProps) {
  return (
    <div
      aria-label="路径导航栏"
      className="flex flex-wrap items-center justify-between gap-2 px-6 py-2 border-b border-[var(--border)] bg-[var(--surface)]/60 shrink-0"
    >
      <div className="flex items-center gap-2 flex-1 min-w-[240px]">
        <div className="inline-flex items-center h-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)] overflow-hidden shrink-0">
          <button
            type="button"
            disabled={!canGoBack}
            onClick={onGoBack}
            aria-label="后退"
            title="后退"
            className="w-8 h-full grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] disabled:text-[var(--fg-3)] disabled:opacity-45 disabled:hover:bg-transparent disabled:cursor-not-allowed cursor-pointer transition-colors"
          >
            <ChevronLeft className="w-4 h-4" />
          </button>
          <span
            className="w-px h-4 bg-[var(--border-strong)] shrink-0"
            aria-hidden="true"
          />
          <button
            type="button"
            disabled={!canGoForward}
            onClick={onGoForward}
            aria-label="前进"
            title="前进"
            className="w-8 h-full grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] disabled:text-[var(--fg-3)] disabled:opacity-45 disabled:hover:bg-transparent disabled:cursor-not-allowed cursor-pointer transition-colors"
          >
            <ChevronRight className="w-4 h-4" />
          </button>
        </div>

        <button
          type="button"
          onClick={onRefresh}
          aria-label="刷新目录"
          title="刷新目录"
          className="h-8 w-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)] hover:bg-[var(--hover)] hover:text-[var(--fg)] grid place-items-center shrink-0 cursor-pointer transition-colors"
        >
          <RotateCw
            className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`}
          />
        </button>

        <div
          className={`flex-1 min-w-[160px] h-8 rounded-[10px] border bg-[var(--surface-solid)] px-2.5 flex items-center gap-1 transition-all ${
            editingPath
              ? 'border-[var(--accent)] ring-2 ring-[var(--accent-soft)]'
              : 'border-[var(--border-strong)] hover:border-[var(--fg-3)]/50 cursor-text'
          }`}
          onClick={(e) => {
            if (editingPath) return;
            if (e.target === e.currentTarget) onBeginEditPath();
          }}
        >
          {editingPath ? (
            <input
              ref={pathInputRef}
              type="text"
              aria-label="编辑路径"
              value={pathDraft}
              onChange={(e) => onPathDraftChange(e.target.value)}
              onBlur={onCancelEditPath}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  onCommitEditPath();
                } else if (e.key === 'Escape') {
                  e.preventDefault();
                  onCancelEditPath();
                }
              }}
              className="flex-1 min-w-0 h-full bg-transparent outline-none text-[13px] font-medium text-[var(--fg)] selection:bg-[var(--accent-soft)] selection:text-[var(--fg)]"
            />
          ) : (
            <>
              <nav
                aria-label="面包屑路径"
                className="flex items-center gap-0.5 min-w-0 overflow-x-auto no-scrollbar"
              >
                <button
                  type="button"
                  onClick={() => onNavigate(mount, '')}
                  className={`px-1.5 py-0.5 rounded-[6px] text-[13px] font-medium whitespace-nowrap hover:bg-[var(--hover)] cursor-pointer transition-colors shrink-0 ${
                    subFolder ? 'text-[var(--fg-2)]' : 'text-[var(--fg)]'
                  }`}
                >
                  {activeMountObj?.name ?? '根目录'}
                </button>
                {subFolder
                  .split('/')
                  .filter(Boolean)
                  .map((part, i, parts) => {
                    const targetPath = parts.slice(0, i + 1).join('/');
                    const isLast = i === parts.length - 1;
                    return (
                      <div
                        key={targetPath}
                        className="flex items-center gap-0.5 shrink-0"
                      >
                        <ChevronRight
                          className="w-3.5 h-3.5 text-[var(--fg-3)] shrink-0"
                          aria-hidden="true"
                        />
                        <button
                          type="button"
                          onClick={() => onNavigate(mount, targetPath)}
                          className={`px-1.5 py-0.5 rounded-[6px] text-[13px] font-medium whitespace-nowrap truncate max-w-[180px] hover:bg-[var(--hover)] cursor-pointer transition-colors ${
                            isLast ? 'text-[var(--fg)]' : 'text-[var(--fg-2)]'
                          }`}
                        >
                          {part}
                        </button>
                      </div>
                    );
                  })}
              </nav>
              <div
                className="flex-1 h-full min-w-[24px] cursor-text"
                title="点击编辑路径"
                onClick={onBeginEditPath}
              />
            </>
          )}

          <button
            type="button"
            disabled={!live || !subFolder || starBusy}
            onMouseDown={(e) => e.preventDefault()}
            onClick={(e) => {
              e.stopPropagation();
              onToggleStar();
            }}
            aria-label={isCurrentFolderStarred ? '取消收藏目录' : '收藏当前目录'}
            title={
              !live
                ? '演示模式暂不支持收藏目录'
                : !subFolder
                  ? '进入子目录后可收藏'
                  : isCurrentFolderStarred
                    ? '取消收藏当前目录'
                    : '收藏当前目录'
            }
            className={`h-6 w-6 rounded-[6px] grid place-items-center shrink-0 transition-colors ${
              isCurrentFolderStarred
                ? 'text-amber-400 hover:bg-amber-400/10 cursor-pointer'
                : !live || !subFolder
                  ? 'text-[var(--fg-3)] opacity-45 cursor-not-allowed'
                  : 'text-[var(--fg-3)] hover:text-amber-500 hover:bg-[var(--hover)] cursor-pointer'
            }`}
          >
            <Star
              className="w-4 h-4"
              fill="currentColor"
              strokeWidth={isCurrentFolderStarred ? 1.5 : 1}
            />
          </button>
        </div>
      </div>

      {viewControls}
    </div>
  );
}
