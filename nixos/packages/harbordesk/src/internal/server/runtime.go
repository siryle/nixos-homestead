package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func shareOnly(handler http.Handler) http.Handler {
	read := regexp.MustCompile("^/(s/[a-f0-9]{32}/?|assets/[a-zA-Z0-9_-]+[.][a-zA-Z0-9]+|api/public/shares/[a-f0-9]{32}(/(list|raw|thumb|zip)?)?)$")
	unlock := regexp.MustCompile("^/api/public/shares/[a-f0-9]{32}/unlock$")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawPath != "" || !((r.Method == "GET" || r.Method == "HEAD") && read.MatchString(r.URL.Path) || r.Method == "POST" && unlock.MatchString(r.URL.Path)) {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	})
}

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
			started := time.Now()
			listener, err = net.Listen("tcp", app.HTTPAddress())
			// A system/service restart can apply a pending change without the UI handoff.
			if old := app.previousManagementPort; old != 0 {
				if err == nil {
					waitCtx, stop := context.WithTimeout(ctx, 15*time.Second)
					err = waitManagementPort(waitCtx, app.managementPort, started)
					stop()
					if err != nil {
						listener.Close()
					}
				}
				if err != nil {
					slog.Warn("management port unavailable, restoring previous listener", "port", old, "error", err)
					app.cfg.Port = strconv.Itoa(old)
					listener, err = net.Listen("tcp", app.HTTPAddress())
					if err == nil {
						if err = app.restoreRunningPort(old); err != nil {
							listener.Close()
						}
					}
				}
			}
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
		var share *http.Server
		if addr := os.Getenv("HD_SHARE_LISTEN"); addr != "" && !cfg.Demo {
			ln, e := net.Listen("tcp", addr)
			if e != nil {
				listener.Close()
				cancelRequests()
				app.Close()
				return e
			}
			share = &http.Server{Handler: shareOnly(app.Handler()), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, BaseContext: httpServer.BaseContext}
			go func() {
				if e := share.Serve(ln); e != nil && !errors.Is(e, http.ErrServerClosed) {
					slog.Error("分享监听停止", "error", e)
				}
			}()
		}
		var drop *http.Server
		if addr := os.Getenv("HD_DROP_LISTEN"); addr != "" && !cfg.Demo {
			ln, e := net.Listen("tcp", addr)
			if e != nil {
				if share != nil {
					_ = share.Close()
				}
				listener.Close()
				cancelRequests()
				app.Close()
				return e
			}
			h := app.Handler()
			static := shareOnly(h)
			route := regexp.MustCompile("^/api/public/shares/([a-f0-9]{32})(/unlock|/collect|/)?$")
			drop = &http.Server{ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, BaseContext: httpServer.BaseContext, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/assets/") || strings.HasPrefix(r.URL.Path, "/s/") {
					static.ServeHTTP(w, r)
					return
				}
				m := route.FindStringSubmatch(r.URL.Path)
				if len(m) != 3 || r.URL.RawPath != "" || !((r.Method == "POST" && (m[2] == "/unlock" || m[2] == "/collect")) || (r.Method == "GET" && (m[2] == "" || m[2] == "/"))) {
					http.NotFound(w, r)
					return
				}
				sh, e := app.fsDB.GetShareByToken(m[1])
				if e != nil || sh == nil || !sh.Collect {
					http.NotFound(w, r)
					return
				}
				h.ServeHTTP(w, r)
			})}
			go func() {
				if e := drop.Serve(ln); e != nil && !errors.Is(e, http.ErrServerClosed) {
					slog.Error("投递入口异常", "error", e)
				}
			}()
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
		if drop != nil {
			if drop.Shutdown(shutdownCtx) != nil {
				_ = drop.Close()
			}
		}
		if share != nil {
			if share.Shutdown(shutdownCtx) != nil {
				_ = share.Close()
			}
		}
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
