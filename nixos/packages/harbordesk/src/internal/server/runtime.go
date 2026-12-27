package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// Run restarts the workbench in the existing process. It needs neither sudo
// nor a supervisor, and leaves the systemd service PID and running app containers intact.
func Run(ctx context.Context, cfg Config, embedded fs.FS) error {
	var reserved net.Listener
	defer func() {
		if reserved != nil {
			reserved.Close()
		}
	}()
	for ctx.Err() == nil {
		app, err := New(cfg, embedded)
		if err != nil {
			return err
		}
		cfg.HTTPPortOverride = false
		listener := reserved
		reserved = nil
		if listener == nil {
			listener, err = net.Listen("tcp", app.HTTPAddress())
		}
		if err != nil {
			app.Close()
			return err
		}
		requestCtx, cancelRequests := context.WithCancel(ctx)
		httpServer := &http.Server{
			Handler:           app.Handler(),
			ReadHeaderTimeout: 15 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    1 << 20,
			BaseContext:       func(net.Listener) context.Context { return requestCtx },
		}
		done := make(chan error, 1)
		go func() { done <- httpServer.Serve(listener) }()
		slog.Info("HarborDesk listening", "version", Version, "url", "http://"+app.HTTPAddress(), "mode", app.mode())
		restart := false
		select {
		case <-ctx.Done():
		case reserved = <-app.restartRequests:
			restart = true
			slog.Info("restarting HarborDesk workbench")
		case err = <-done:
		}
		cancelRequests()
		app.managementMu.Lock()
		app.restarting = true
		app.managementMu.Unlock()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if shutdownErr := httpServer.Shutdown(shutdownCtx); shutdownErr != nil {
			slog.Error("HTTP shutdown failed", "err", shutdownErr)
			_ = httpServer.Close()
		}
		cancel()
		app.Close()
		if !restart {
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			return err
		}
	}
	return nil
}
