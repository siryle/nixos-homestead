package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"harbordesk/internal/server"
	"harbordesk/internal/syshelper"
	"harbordesk/internal/webui"
	"harbordesk/internal/workspace"
)

func main() {
	release := flag.Bool("check-release", false, "verify all endpoints and running HarborDesk version")
	healthcheck := flag.Bool("healthcheck", false, "probe local server health and exit")
	staticDir := flag.String("static-dir", "", "serve frontend from directory instead of embedded dist")
	rollback := flag.Bool("prepare-rollback", false, "restore pre-migration paths before rolling back a stopped service")
	backup := flag.String("backup", "", "export complete workbench configuration while the service is stopped")
	companion := flag.Bool("restore-companion", false, "restore trusted syshelper settings with a workspace backup into a new directory")
	restore := flag.String("restore", "", "restore a workbench ZIP into empty data and stacks directories")
	httpPort := flag.Int("http-port", 0, "override the saved HTTP management port (recovery)")
	flag.Parse()

	cfg := server.LoadConfig()
	if *httpPort != 0 {
		if err := workspace.ValidateHTTPPort(*httpPort); err != nil {
			log.Fatal(err)
		}
		cfg.Port, cfg.HTTPPortOverride = strconv.Itoa(*httpPort), true
	}
	if *restore != "" {
		root, err := filepath.Abs(cfg.DataDir)
		if err != nil {
			log.Fatal(err)
		}
		stacks, err := filepath.Abs(cfg.StacksDir)
		if err != nil {
			log.Fatal(err)
		}
		if err := workspace.RestoreBackupWithCompanion(root, stacks, *restore, *companion); err != nil {
			log.Fatal(err)
		}
		fmt.Println("工作台配置已恢复，可使用相同的数据与栈目录启动 HarborDesk")
		return
	}
	if *backup != "" {
		root, err := filepath.Abs(cfg.DataDir)
		if err != nil {
			log.Fatal(err)
		}
		stacks, err := filepath.Abs(cfg.StacksDir)
		if err != nil {
			log.Fatal(err)
		}
		lock, err := workspace.AcquireLock(root)
		if err != nil {
			log.Fatal(err)
		}
		defer lock.Close()
		db, err := sql.Open("sqlite", filepath.Join(root, "harbordesk.db"))
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		var opts workspace.BackupOptions
		state := filepath.Join(root, "syshelper")
		if _, err := os.Stat(state); err == nil {
			_, raw, err := syshelper.ExportBackupBundle(state)
			if err != nil {
				log.Fatal(err)
			}
			opts.SyshelperBundle = raw
		} else if !os.IsNotExist(err) || os.Getenv("HD_RECOVERY") != "" {
			log.Fatal(err)
		} else {
			log.Print("仅备份工作台，未包含宿主机配置")
		}
		if err := workspace.CreateBackupWithOptions(context.Background(), db, root, stacks, *backup, opts); err != nil {
			log.Fatal(err)
		}
		fmt.Println("工作台配置备份已完成")
		return
	}
	if *rollback {
		root, err := filepath.Abs(cfg.DataDir)
		if err != nil {
			log.Fatal(err)
		}
		lock, err := workspace.AcquireLock(root)
		if err != nil {
			log.Fatal(err)
		}
		defer lock.Close()
		if err := workspace.RollbackLayout(root); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *staticDir != "" {
		cfg.StaticDir = *staticDir
	}
	if *healthcheck || *release {
		os.Exit(runHealthcheck(cfg, *release))
	}

	embedded, err := webui.FS()
	if err != nil {
		log.Fatalf("load embedded webui: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.Run(ctx, cfg, embedded); err != nil {
		log.Fatal(err)
	}
}

func runHealthcheck(cfg server.Config, release bool) int {
	port, err := strconv.Atoi(cfg.Port)
	if err == nil && !cfg.HTTPPortOverride {
		port, err = workspace.ReadManagementPort(cfg.DataDir, port)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck configuration: %v\n", err)
		return 1
	}
	if raw := os.Getenv("HD_FIREWALL_PID"); release && raw != "" {
		pid, _ := strconv.Atoi(raw)
		if !server.ManagementPortReady(port, pid, time.Now().Add(-20*time.Second)) {
			fmt.Fprintf(os.Stderr, "管理端口 %d 尚未通过防火墙检查\n", port)
			return 1
		}
	}
	host := cfg.Host
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	} else if host == "::" {
		host = "::1"
	}
	base := "http://" + net.JoinHostPort(host, strconv.Itoa(port))
	paths := []string{"/healthz"}
	if release {
		paths = append(paths, "/", "/readyz", "/api/harbordesk/status")
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	for _, path := range paths {
		resp, err := client.Get(base + path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			fmt.Fprintln(os.Stderr, path, resp.Status)
			return 1
		}
		if path == "/api/harbordesk/status" {
			var status struct{ App, Version string }
			err = json.NewDecoder(resp.Body).Decode(&status)
			if err != nil || status.App != "HarborDesk" || status.Version != server.Version {
				resp.Body.Close()
				fmt.Fprintf(os.Stderr, "expected HarborDesk %s, received %q %q\n", server.Version, status.App, status.Version)
				return 1
			}
		}
		resp.Body.Close()
		if release {
			fmt.Println("OK:", base+path)
		}
	}
	return 0
}
