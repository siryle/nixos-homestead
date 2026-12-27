import { lazy, StrictMode, Suspense } from 'react';
import { createRoot } from 'react-dom/client';
import './index.css';
import { AppErrorBoundary } from './components/AppErrorBoundary';

const App = lazy(() => import('./App'));
const PublicShareView = lazy(() =>
  import('./components/PublicShareView').then((m) => ({
    default: m.PublicShareView,
  })),
);
let shareToken = /^\/s\/([^/]+)\/?$/.exec(location.pathname)?.[1];
if (shareToken) {
  try {
    shareToken = decodeURIComponent(shareToken);
  } catch {
    // Keep malformed input encoded; the share API returns an invalid-link error.
  }
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <AppErrorBoundary>
    {shareToken ? (
      <Suspense fallback={<p className="p-6 text-sm text-[var(--fg-2)]">正在打开分享…</p>}>
        <PublicShareView token={shareToken} />
      </Suspense>
    ) : (
      <Suspense fallback={<p className="p-6 text-sm text-[var(--fg-2)]">正在加载工作台…</p>}>
        <App />
      </Suspense>
    )}
    </AppErrorBoundary>
  </StrictMode>,
);
