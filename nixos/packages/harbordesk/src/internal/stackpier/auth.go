package stackpier

import (
	"context"
	"net/http"
	"time"
)

// Authentication is owned exclusively by the workspace. Long-lived terminal
// and task streams revalidate that same session, including password revocation.
func (a *App) taskStreamContext(r *http.Request) (context.Context, context.CancelFunc, error) {
	if !a.opts.Demo && (a.opts.ValidateTrustedRequest == nil || !a.opts.ValidateTrustedRequest(r)) {
		return nil, nil, fail("请先登录 HarborDesk 管理员账号", 401)
	}
	ctx, cancel := context.WithCancel(r.Context())
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-a.ctx.Done():
				cancel()
				return
			case <-ticker.C:
				if !a.opts.Demo && !a.opts.ValidateTrustedRequest(r) {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel, nil
}

func (a *App) authRoutes() {
	a.handle("GET /api/auth", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{"managedBy": "HarborDesk", "setupRequired": false, "authenticated": a.opts.Demo || a.opts.ValidateTrustedRequest != nil && a.opts.ValidateTrustedRequest(r)}, nil
	})
}
