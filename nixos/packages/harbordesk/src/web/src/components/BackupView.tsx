import { DataBackupPanel } from './DataBackupPanel';
import { TabErrorBoundary } from './TabErrorBoundary';

export function BackupView({ onToast }: { onToast: (msg: string) => void }) {
  return (
    <div className="flex flex-col flex-1 min-w-0 min-h-0 h-full overflow-hidden">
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
    </div>
  );
}
