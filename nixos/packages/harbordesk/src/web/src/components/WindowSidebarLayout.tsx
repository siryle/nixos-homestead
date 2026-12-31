import type { ComponentType, ReactNode } from 'react';

export interface WindowSidebarItem<T extends string = string> {
  id: T;
  label: string;
  icon: ComponentType<{ className?: string }>;
  count?: number;
  dirty?: boolean;
}

interface WindowSidebarLayoutProps<T extends string> {
  items: readonly WindowSidebarItem<T>[];
  activeId: T;
  onSelect: (id: T) => void;
  ariaLabel?: string;
  footer?: ReactNode;
  children: ReactNode;
}

export function WindowSidebarLayout<T extends string>({
  items,
  activeId,
  onSelect,
  ariaLabel = '功能导航',
  footer,
  children,
}: WindowSidebarLayoutProps<T>) {
  return (
    <div className="hd-win-body-layout">
      <nav aria-label={ariaLabel} className="hd-win-sidebar no-scrollbar">
        {items.map((item) => {
          const Icon = item.icon;
          const active = item.id === activeId;
          return (
            <button
              key={item.id}
              type="button"
              onClick={() => onSelect(item.id)}
              aria-current={active ? 'page' : undefined}
              className={`hd-win-nav-item ${active ? 'is-active' : ''}`}
            >
              <span className="flex items-center gap-2.5 min-w-0">
                <Icon className="w-4 h-4 shrink-0" />
                <span className="truncate">{item.label}</span>
              </span>
              {item.dirty ? (
                <span
                  aria-label="有未保存修改"
                  title="有未保存修改"
                  className="w-2 h-2 rounded-full bg-[var(--warning)] shrink-0"
                />
              ) : typeof item.count === 'number' && (
                <>
                  {' '}
                  <span className="hd-win-nav-count font-mono-num">{item.count}</span>
                </>
              )}
            </button>
          );
        })}
        {footer && <div className="mt-auto pt-3">{footer}</div>}
      </nav>
      <div className="flex-1 min-w-0 min-h-0 flex flex-col overflow-hidden">
        {children}
      </div>
    </div>
  );
}
