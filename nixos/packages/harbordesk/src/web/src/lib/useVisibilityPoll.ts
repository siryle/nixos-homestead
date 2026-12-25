import { useEffect, useRef } from 'react';

/**
 * Polls `callback` every `intervalMs` while `enabled` is true and the page is
 * visible. Triggers immediately when the page returns to the foreground.
 */
export function useVisibilityPoll(
  callback: () => void,
  intervalMs: number,
  enabled = true,
) {
  const cbRef = useRef(callback);
  cbRef.current = callback;

  useEffect(() => {
    if (!enabled || intervalMs <= 0) return;
    const run = () => {
      if (typeof document !== 'undefined' && document.hidden) return;
      cbRef.current();
    };
    const timer = window.setInterval(run, intervalMs);
    const onVisible = () => {
      if (typeof document !== 'undefined' && !document.hidden) {
        cbRef.current();
      }
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [enabled, intervalMs]);
}
