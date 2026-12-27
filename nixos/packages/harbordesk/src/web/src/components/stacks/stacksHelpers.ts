import type { DemoStack } from '../../types';

export const STACK_VIEW_MODE_KEY = 'harbordesk-stack-view-mode';

export type StackFilter = 'all' | 'running' | 'stopped' | 'inactive';
export type StackViewMode = 'list' | 'grid';

export function loadStackViewMode(): StackViewMode {
  try {
    return window.localStorage.getItem(STACK_VIEW_MODE_KEY) === 'grid'
      ? 'grid'
      : 'list';
  } catch {
    return 'list';
  }
}

export function saveStackViewMode(mode: StackViewMode): void {
  try {
    window.localStorage.setItem(STACK_VIEW_MODE_KEY, mode);
  } catch {
    // A storage restriction must not prevent switching views.
  }
}

export function filterStacks(
  stacks: readonly DemoStack[],
  filter: StackFilter,
): DemoStack[] {
  if (filter === 'all') return [...stacks];
  return stacks.filter(
    (s) =>
      s.status === filter || (filter === 'running' && s.status === 'partial'),
  );
}

export function getStackImageLine(stack: DemoStack): string {
  return (
    stack.composeYaml.match(/image:\s*(\S+)/)?.[1] ?? `${stack.name}:latest`
  );
}
