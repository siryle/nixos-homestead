import { Archive } from 'lucide-react';
import { DataBackupPanel } from './DataBackupPanel';
import { TabErrorBoundary } from './TabErrorBoundary';
import { WindowSidebarLayout } from './WindowSidebarLayout';

export function BackupView({ onToast }: { onToast: (msg: string) => void }) {
  const sidebarItems = [
    { id: 'data' as const, label: '用户数据备份', icon: Archive },
  ];

  return (
    <WindowSidebarLayout
      items={sidebarItems}
      activeId="data"
      onSelect={() => {}}
      ariaLabel="数据备份导航"
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">用户数据备份</h1>
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto [scrollbar-gutter:stable] p-6">
        <TabErrorBoundary label="用户数据备份">
          <DataBackupPanel onToast={onToast} />
        </TabErrorBoundary>
      </div>
    </WindowSidebarLayout>
  );
}
