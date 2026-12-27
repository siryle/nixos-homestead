package main

import (
	"context"
	"database/sql"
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
		if err := workspace.RestoreBackup(root, stacks, *restore); err != nil {
			log.Fatal(err)
		}
		if *companion {
			data, e := workspace.ReadSyshelperBundle(*restore)
			if e != nil {
				log.Fatal(e)
			}
			if len(data) > 0 {
				if e = syshelper.ImportBackupBundle(filepath.Join(root, "syshelper"), data); e != nil {
					log.Fatal(e)
				}
			}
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
		if err := workspace.CreateBackup(context.Background(), db, root, stacks, *backup); err != nil {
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
	if *healthcheck {
		os.Exit(runHealthcheck(cfg))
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

func runHealthcheck(cfg server.Config) int {
	port, err := strconv.Atoi(cfg.Port)
	if err == nil && !cfg.HTTPPortOverride {
		port, err = workspace.ReadManagementPort(cfg.DataDir, port)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck configuration: %v\n", err)
		return 1
	}
	host := cfg.Host
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	} else if host == "::" {
		host = "::1"
	}
	u := fmt.Sprintf("http://%s/healthz", net.JoinHostPort(host, strconv.Itoa(port)))
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	resp, err := client.Get(u)
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck status: %s\n", resp.Status)
		return 1
	}
	return 0
}
