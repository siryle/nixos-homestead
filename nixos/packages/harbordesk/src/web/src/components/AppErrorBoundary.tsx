import { Component, type ReactNode } from 'react';

// A missing lazy chunk after an upgrade must leave a usable recovery action.
export class AppErrorBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  render() {
    if (!this.state.failed) return this.props.children;
    return (
      <main className="min-h-screen flex flex-col items-center justify-center gap-4 bg-[var(--bg)] text-[var(--fg)] p-6">
        <p role="alert">页面加载失败，可能是工作台刚刚更新或连接中断。请刷新后重试。</p>
        <button type="button" onClick={() => window.location.reload()} className="rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white px-4 py-2 cursor-pointer transition-colors">
          刷新页面
        </button>
      </main>
    );
  }
}
