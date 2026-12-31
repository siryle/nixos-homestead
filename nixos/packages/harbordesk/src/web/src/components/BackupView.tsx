import { DataBackupPanel } from './DataBackupPanel';
import { TabErrorBoundary } from './TabErrorBoundary';

export function BackupView({ onToast }: { onToast: (msg: string) => void }) {
  return (
    <TabErrorBoundary label="用户数据备份">
      <DataBackupPanel onToast={onToast} layout="window" />
    </TabErrorBoundary>
  );
}
