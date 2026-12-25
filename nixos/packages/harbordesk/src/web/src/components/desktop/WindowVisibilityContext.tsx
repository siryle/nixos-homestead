import { createContext, useContext } from 'react';

/**
 * Tracks whether the enclosing DesktopWindow is currently visible (not minimized).
 * Views rendered outside a DesktopWindow default to true.
 */
export const WindowVisibilityContext = createContext<boolean>(true);

export function useWindowVisible(): boolean {
  return useContext(WindowVisibilityContext);
}
