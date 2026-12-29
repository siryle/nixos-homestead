import { useEffect, useRef, useState } from 'react';
import { BatteryCharging, Zap } from 'lucide-react';
import { TabErrorBoundary } from './TabErrorBoundary';
import { UpsPanel } from './UpsPanel';
import { WindowSidebarLayout } from './WindowSidebarLayout';

type UpsTab = 'status' | 'policy';

export function UpsView({
  onToast,
  onDirtyChange,
}: {
  onToast: (msg: string) => void;
  onDirtyChange?: (dirty: boolean) => void;
}) {
  const [tab, setTab] = useState<UpsTab>('status');
  const [dirty, setDirty] = useState(false);
  const onDirtyChangeRef = useRef(onDirtyChange);
  onDirtyChangeRef.current = onDirtyChange;

  useEffect(() => {
    onDirtyChangeRef.current?.(dirty);
  }, [dirty]);

  useEffect(() => {
    return () => {
      onDirtyChangeRef.current?.(false);
    };
  }, []);

  const sidebarItems = [
    { id: 'status' as const, label: '实时状态', icon: Zap },
    { id: 'policy' as const, label: '保护策略', icon: BatteryCharging },
  ];

  return (
    <WindowSidebarLayout
      items={sidebarItems}
      activeId={tab}
      onSelect={setTab}
      ariaLabel="UPS 保护导航"
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">
            {sidebarItems.find((i) => i.id === tab)?.label ?? 'UPS 保护'}
          </h1>
          {dirty && (
            <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--warning-soft)] text-[var(--warning)]">
              策略有未保存修改
            </span>
          )}
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto [scrollbar-gutter:stable] p-6">
        <TabErrorBoundary label="UPS 保护">
          <UpsPanel section={tab} onToast={onToast} onDirtyChange={setDirty} />
        </TabErrorBoundary>
      </div>
    </WindowSidebarLayout>
  );
}
