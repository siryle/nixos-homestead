import { useState } from 'react';
import { Archive, DatabaseBackup } from 'lucide-react';
import { DataBackupPanel } from './DataBackupPanel';
import { TabErrorBoundary } from './TabErrorBoundary';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { WorkspaceBackupsPanel } from './WorkspaceBackupsPanel';

type BackupTab = 'data' | 'workspace';

export function BackupView({ onToast }: { onToast: (msg: string) => void }) {
  const [tab, setTab] = useState<BackupTab>('data');

  const sidebarItems = [
    { id: 'data' as const, label: '用户数据备份', icon: Archive },
    { id: 'workspace' as const, label: '工作台备份', icon: DatabaseBackup },
  ];

  return (
    <WindowSidebarLayout
      items={sidebarItems}
      activeId={tab}
      onSelect={setTab}
      ariaLabel="数据备份导航"
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">
            {sidebarItems.find((i) => i.id === tab)?.label ?? '数据备份'}
          </h1>
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto [scrollbar-gutter:stable] p-6">
        {tab === 'data' && (
          <TabErrorBoundary label="用户数据备份">
            <DataBackupPanel onToast={onToast} />
          </TabErrorBoundary>
        )}
        {tab === 'workspace' && (
          <TabErrorBoundary label="工作台备份">
            <WorkspaceBackupsPanel />
          </TabErrorBoundary>
        )}
      </div>
    </WindowSidebarLayout>
  );
}
