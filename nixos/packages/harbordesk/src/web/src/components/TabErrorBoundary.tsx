import { Component, type ErrorInfo, type ReactNode } from 'react';
import { RefreshCw } from 'lucide-react';
import { buttonClass } from './ManagementUI';

interface Props {
  label?: string;
  children: ReactNode;
}

interface State {
  error: Error | null;
}

function isChunkLoadError(err: Error): boolean {
  const msg = `${err.name} ${err.message}`;
  return /ChunkLoadError|Failed to fetch dynamically imported module|Importing a module script failed|error loading dynamically imported module/i.test(msg);
}

export class TabErrorBoundary extends Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('[TabErrorBoundary]', this.props.label, error, info);
  }

  render() {
    if (!this.state.error) return this.props.children;
    const chunkErr = isChunkLoadError(this.state.error);
    const message = chunkErr
      ? '前端资源可能已更新，请刷新页面加载最新版本。'
      : this.state.error.message || '模块加载失败';
    return (
      <div
        role="alert"
        className="rounded-[14px] border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-5 text-xs text-[var(--danger)] space-y-3"
      >
        <div className="font-semibold">
          {this.props.label ? `${this.props.label} 加载失败` : '面板加载失败'}
        </div>
        <div className="break-words opacity-90">{message}</div>
        <div className="flex items-center gap-2">
          {!chunkErr && (
            <button
              type="button"
              className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
              onClick={() => this.setState({ error: null })}
            >
              <RefreshCw className="w-3.5 h-3.5" /> 重试
            </button>
          )}
          <button
            type="button"
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            onClick={() => window.location.reload()}
          >
            {chunkErr && <RefreshCw className="w-3.5 h-3.5" />} 刷新页面
          </button>
        </div>
      </div>
    );
  }
}
