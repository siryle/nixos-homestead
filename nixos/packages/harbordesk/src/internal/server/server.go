package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	fsapi "harbordesk/internal/fileshelf/api"
	fsauth "harbordesk/internal/fileshelf/auth"
	fsconfig "harbordesk/internal/fileshelf/config"
	fsstore "harbordesk/internal/fileshelf/store"
	"harbordesk/internal/httpx"
	"harbordesk/internal/stackpier"
	"harbordesk/internal/syshelper"
	"harbordesk/internal/workspace"
)

const Version = "1.6.6"

type Config struct {
	Host             string
	Port             string
	HTTPPortOverride bool // explicit recovery override from --http-port
	DataDir          string
	StacksDir        string
	HostIP           string
	CookieSecure     bool
	Demo             bool
	AdminUser        string
	AdminPass        string
	MountsEnv        string
	AutoScanMnt      string
	StaticDir        string
	DisableEngines   bool // used by lightweight unit tests
	StartBackground  bool // start index/scheduler loops
}

func LoadConfig() Config {
	dataDir := envOr("HARBORDESK_DATA_DIR", "./data")
	stacksDir := strings.TrimSpace(os.Getenv("HARBORDESK_STACKS_DIR"))
	if stacksDir == "" {
		stacksDir = filepath.Join(dataDir, "stacks")
	}
	return Config{
		Host:            envOr("HOST", "127.0.0.1"),
		Port:            envOr("PORT", "80"),
		DataDir:         dataDir,
		StacksDir:       stacksDir,
		HostIP:          strings.TrimSpace(os.Getenv("HARBORDESK_HOST_IP")),
		CookieSecure:    envBool("HARBORDESK_COOKIE_SECURE", false),
		Demo:            envBool("HARBORDESK_DEMO", false),
		AdminUser:       strings.TrimSpace(os.Getenv("HARBORDESK_ADMIN_USER")),
		AdminPass:       os.Getenv("HARBORDESK_ADMIN_PASS"),
		MountsEnv:       strings.TrimSpace(os.Getenv("HARBORDESK_MOUNTS")),
		AutoScanMnt:     envOr("HARBORDESK_AUTO_MNT_DIR", "/mnt"),
		StaticDir:       strings.TrimSpace(os.Getenv("HARBORDESK_STATIC_DIR")),
		StartBackground: true,
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

type EngineStatus struct {
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
	Healthy    bool   `json:"healthy"`
	Demo       bool   `json:"demo"`
	Mode       string `json:"mode"` // integrated | demo | disabled
	Detail     string `json:"detail,omitempty"`
}

type SystemStatus struct {
	App       string                  `json:"app"`
	Version   string                  `json:"version"`
	Mode      string                  `json:"mode"` // integrated | demo
	Demo      bool                    `json:"demo"`
	Hostname  string                  `json:"hostname,omitempty"`
	OS        string                  `json:"os,omitempty"`
	Arch      string                  `json:"arch,omitempty"`
	GoVer     string                  `json:"goVersion,omitempty"`
	DataDir   string                  `json:"dataDir,omitempty"`
	StacksDir string                  `json:"stacksDir,omitempty"`
	WebHost   string                  `json:"webHost,omitempty"`
	WebPort   string                  `json:"webPort,omitempty"`
	Database  string                  `json:"database,omitempty"`
	AuthMode  string                  `json:"authMode,omitempty"`
	FFmpeg    bool                    `json:"ffmpeg,omitempty"`
	Time      string                  `json:"time,omitempty"`
	Services  map[string]EngineStatus `json:"services,omitempty"`
}

type Server struct {
	cfg      Config
	staticFS fs.FS
	demo     *DemoStore

	// Embedded FileShelf engine (also owns unified SQLite multi-user auth)
	fsDB      *fsstore.DB
	fsServer  *fsapi.Server
	fsHandler http.Handler

	// Embedded StackPier engine
	spApp *stackpier.App

	bgCancel               context.CancelFunc
	closeOnce              sync.Once
	dataLock               *os.File
	layout                 *workspace.Layout
	scripts                *scriptManager
	avatars                *avatarStore
	logs                   *workspaceLogs
	backgroundWG           sync.WaitGroup
	managementDoc          *workspace.Document
	sharingDoc             *workspace.Document
	notifications          *notificationManager
	dataBackups            *dataBackupManager
	usbCopy                *usbCopyManager
	ups                    *upsManager
	indexBusy              sync.Mutex
	unmountQueue           chan syshelper.MediaVolume
	patrolBusy             sync.Mutex
	fileChange             sync.Mutex
	managementMu           sync.Mutex
	terminalsMu            sync.Mutex
	terminals              map[*websocket.Conn]struct{}
	managementPort         int
	previousManagementPort int
	restarting             bool
	restartRequests        chan net.Listener
	instanceID             string
	mediaMu                sync.Mutex
	mediaLast              map[string]syshelper.MediaVolume
	hostMu                 sync.Mutex
	host                   *hostRuntime
	metricsCPU             cpuSampleState
	metricsIO              ioSampleState
	metricsBufMu           sync.Mutex
	metricsBuf             []MetricsHistoryPoint
	metricsLastTrim        int64
	collectorHealthMu      sync.Mutex
	metricsLastOKAt        time.Time
	metricsFailCount       int
	disksLastOKAt          time.Time
	disksFailCount         int
}

func New(cfg Config, embeddedFS fs.FS) (*Server, error) {
	if cfg.Host == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.Port == "" {
		cfg.Port = "80"
	}
	staticFS := embeddedFS
	if cfg.StaticDir != "" {
		staticFS = os.DirFS(cfg.StaticDir)
	}
	s := &Server{
		cfg:             cfg,
		staticFS:        staticFS,
		demo:            NewDemoStore(),
		restartRequests: make(chan net.Listener, 1),
		instanceID:      strconv.FormatInt(time.Now().UnixNano(), 36),
	}
	if cfg.DisableEngines {
		return s, nil
	}

	absData, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	absStacks, err := filepath.Abs(cfg.StacksDir)
	if err != nil {
		return nil, fmt.Errorf("resolve stacks dir: %w", err)
	}
	s.cfg.DataDir = absData
	s.cfg.StacksDir = absStacks
	s.dataLock, err = workspace.AcquireLock(absData)
	if err != nil {
		return nil, err
	}
	s.layout, err = workspace.PrepareLayout(absData)
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("迁移工作台目录：%w", err)
	}

	if err := s.initFileShelf(absData); err != nil {
		s.Close()
		return nil, fmt.Errorf("init fileshelf engine: %w", err)
	}
	if err := s.initManagement(); err != nil {
		s.Close()
		return nil, fmt.Errorf("初始化管理端口：%w", err)
	}
	if err := s.initSharing(); err != nil {
		s.Close()
		return nil, fmt.Errorf("初始化分享地址：%w", err)
	}
	if err := s.initNotifications(); err != nil {
		s.Close()
		return nil, fmt.Errorf("初始化通知系统：%w", err)
	}
	if err := s.initDataBackups(); err != nil {
		s.Close()
		return nil, fmt.Errorf("初始化用户数据备份：%w", err)
	}
	if err := s.initUSBCopy(); err != nil {
		s.Close()
		return nil, fmt.Errorf("初始化 USB 拷贝：%w", err)
	}
	if err := s.initUPS(); err != nil {
		s.Close()
		return nil, fmt.Errorf("初始化 UPS 断电保护：%w", err)
	}
	if err := s.initMetricsHistory(); err != nil {
		s.Close()
		return nil, fmt.Errorf("初始化监控历史：%w", err)
	}
	if err := s.initPersonal(); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.initStackPier(absData, absStacks); err != nil {
		s.Close()
		return nil, fmt.Errorf("init stackpier engine: %w", err)
	}

	scriptDoc, err := workspace.NewDocument(s.fsDB.SQL, "scripts", "")
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("init scripts store: %w", err)
	}
	s.scripts, err = newScriptManagerSQL(s.fsDB.SQL, scriptDoc, absData, cfg.Demo)
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("init scripts manager: %w", err)
	}
	avatarDoc, err := workspace.NewDocument(s.fsDB.SQL, "avatars", "")
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("init avatars store: %w", err)
	}
	s.avatars, err = newAvatarStoreSQL(s.fsDB.SQL, avatarDoc)
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("init avatars manager: %w", err)
	}
	if err := s.layout.Archive(); err != nil {
		s.Close()
		return nil, fmt.Errorf("归档旧工作台目录：%w", err)
	}
	s.logs = newWorkspaceLogsSQL(s.fsDB.SQL, absData, cfg.Demo)
	s.logs.recordLog("system", "INFO", "startup", fmt.Sprintf("HarborDesk v%s 已启动", Version), fmt.Sprintf("mode=%s os=%s/%s", s.mode(), runtime.GOOS, runtime.GOARCH))

	if cfg.StartBackground {
		ctx, cancel := context.WithCancel(context.Background())
		s.bgCancel = cancel
		s.startBackgroundLoops(ctx)
	}
	return s, nil
}

func (s *Server) initFileShelf(absData string) error {
	fsDir := s.layout.Legacy("fileshelf")
	fcfg, err := fsconfig.LoadWorkspace(absData, s.cfg.MountsEnv, s.cfg.AutoScanMnt)
	if err != nil {
		return err
	}
	if s.cfg.AdminUser != "" && s.cfg.AdminPass != "" {
		fcfg.AdminUser = s.cfg.AdminUser
		fcfg.AdminPass = s.cfg.AdminPass
	}
	fsstore.SetConfigKey(fcfg.Secret)
	if err := workspace.MigrateDatabase(fcfg.DBPath, filepath.Join(fsDir, "fileshelf.db")); err != nil {
		return err
	}
	db, err := fsstore.Open(fcfg.DBPath)
	if err != nil {
		return err
	}
	s.fsDB = db

	// Bootstrap optional admin user from env
	if fcfg.AdminUser != "" && len(fcfg.AdminPass) < 6 {
		log.Printf("[fileshelf] warning: HARBORDESK_ADMIN_USER %q is set but password is shorter than 6 characters; skipping bootstrap", fcfg.AdminUser)
	} else if cnt, _ := db.CountUsers(); cnt == 0 && fcfg.AdminUser != "" && len(fcfg.AdminPass) >= 6 {
		if hash, err := fsauth.HashPassword(fcfg.AdminPass); err == nil {
			if _, err := db.CreateUser(fcfg.AdminUser, hash, "admin"); err == nil {
				log.Printf("[fileshelf] bootstrapped admin user %q", fcfg.AdminUser)
			}
		}
	}
	// Bootstrap mounts from HARBORDESK_MOUNTS
	existing := map[string]bool{}
	if list, err := db.ListMounts(); err == nil {
		for _, m := range list {
			existing[m.Path] = true
		}
	}
	for _, im := range fcfg.Mounts {
		if existing[im.Path] {
			continue
		}
		if fi, err := os.Stat(im.Path); err == nil && fi.IsDir() {
			if _, err := db.CreateAutoMount(im.Name, im.Slug, fsstore.MountKindLocal, im.Path, "{}", im.ReadOnly); err == nil {
				existing[im.Path] = true
				log.Printf("[fileshelf] registered mount %q -> %s (ro=%v)", im.Name, im.Path, im.ReadOnly)
			}
		}
	}

	s.fsServer = fsapi.NewServer(fcfg, db, nil)
	s.fsServer.Indexer.SetSkipPaths(absData, fcfg.ConfigDir, fcfg.CacheDir, fcfg.UploadTmpDir)
	taskDocument, err := workspace.NewDocument(db.SQL, "tasks", "")
	if err != nil {
		return err
	}
	if err := s.fsServer.Tasks.UsePersistence(taskDocument); err != nil {
		return err
	}
	s.fsServer.Auth.CookieSecure = s.cfg.CookieSecure
	_ = s.fsDB.PruneExpiredRevokedSessions()
	s.fsHandler = s.fsServer.Router()
	return nil
}

func (s *Server) initStackPier(absData, absStacks string) error {
	spDir := s.layout.Legacy("stackpier")
	if err := os.MkdirAll(absStacks, 0o755); err != nil {
		return err
	}
	stateName, key := "state.json", "containers"
	if s.cfg.Demo {
		stateName, key = "demo-state.json", "demo.containers"
	}
	document, err := workspace.NewDocument(s.fsDB.SQL, key, filepath.Join(spDir, stateName))
	if err != nil {
		return err
	}
	if err := s.importDockerConfig(absData); err != nil {
		return err
	}
	backupDir, tasksDir := filepath.Join(absData, "backups", "containers"), filepath.Join(absData, "tasks")
	if s.cfg.Demo {
		backupDir = filepath.Join(absData, "backups", "demo-containers")
		tasksDir = filepath.Join(tasksDir, "demo")
	}
	app, err := stackpier.NewApp(stackpier.Options{
		PreUpgradeBundle: func(name string) (bool, bool, bool, stackpier.BundleRetention) {
			p := s.plan()
			for _, n := range p.Archives {
				if n == name {
					return p.BeforeUpdate, p.ArchiveSQL, p.ArchiveImages, p.retention()
				}
			}
			return false, false, false, stackpier.BundleRetention{}
		},
		Demo:                   s.cfg.Demo,
		DataDir:                absData,
		BackupDir:              backupDir,
		TasksDir:               tasksDir,
		DockerConfigDir:        filepath.Join(absData, "docker"),
		LockPath:               filepath.Join(absData, "runtime", "containers.lock"),
		PausedPath:             filepath.Join(absData, "runtime", "paused-containers.json"),
		StacksDir:              absStacks,
		HostIP:                 s.cfg.HostIP,
		CookieSecure:           s.cfg.CookieSecure,
		TrustedAuth:            true, // unified auth enforced by HarborDesk
		ValidateTrustedRequest: s.validUnifiedAdmin,
		OnAlert:                s.handleEngineAlert,
		MacvlanParents:         s.macvlanParents,
		MacvlanStatus:          s.macvlanStatusMap,
		MacvlanSync:            s.macvlanSync,
		MacvlanRemove:          s.macvlanRemove,
		StateStore:             document,
	})
	if err != nil {
		return err
	}
	s.spApp = app
	return nil
}

func (s *Server) startBackgroundLoops(ctx context.Context) {
	if s.fsServer != nil {
		s.backgroundWG.Add(2)
		go func() {
			defer s.backgroundWG.Done()
			if err := s.fsServer.Indexer.ReindexAll(ctx, nil); err != nil {
				log.Printf("[fileshelf] initial index warning: %v", err)
			}
			t := time.NewTicker(10 * time.Minute)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if err := s.fsServer.Indexer.ReindexActive(ctx, nil, s.sleepingMounts(ctx)); err != nil {
						log.Printf("[fileshelf] periodic index error: %v", err)
					}
				}
			}
		}()
		go func() {
			defer s.backgroundWG.Done()
			_ = s.fsServer.Uploads.CleanupExpired(time.Now().Add(-24 * time.Hour))
			s.fsServer.Preview.ClearCache(30 * 24 * time.Hour)
			_ = s.fsDB.PruneExpiredRevokedSessions()
			t := time.NewTicker(time.Hour)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					_ = s.fsServer.Uploads.CleanupExpired(time.Now().Add(-24 * time.Hour))
					s.fsServer.Preview.ClearCache(30 * 24 * time.Hour)
					_ = s.fsDB.PruneExpiredRevokedSessions()
				}
			}
		}()
	}
	if s.scripts != nil && !s.cfg.Demo {
		s.backgroundWG.Add(1)
		go func() {
			defer s.backgroundWG.Done()
			s.runScriptScheduler(ctx)
		}()
	}
	if !s.cfg.Demo {
		s.backgroundWG.Add(13)
		go func() { defer s.backgroundWG.Done(); s.linkLoop(ctx) }()
		go func() { defer s.backgroundWG.Done(); s.monitorLoop(ctx) }()
		go func() { defer s.backgroundWG.Done(); s.operationsLoop(ctx) }()
		go func() { defer s.backgroundWG.Done(); s.personalMonitor(ctx) }()
		go func() { defer s.backgroundWG.Done(); s.watchActivity(ctx) }()
		go func() { defer s.backgroundWG.Done(); s.watchMedia(ctx) }()
		go func() {
			defer s.backgroundWG.Done()
			s.runSmartPatrol(ctx)
		}()
		go func() {
			defer s.backgroundWG.Done()
			s.runAlertQueueWatcher(ctx)
		}()
		go func() {
			defer s.backgroundWG.Done()
			s.runResourceAlertPatrol(ctx)
		}()
		go func() {
			defer s.backgroundWG.Done()
			s.runMetricsRecorder(ctx)
		}()
		go func() {
			defer s.backgroundWG.Done()
			s.runDiskRecorder(ctx)
		}()
		go func() {
			defer s.backgroundWG.Done()
			s.runDataBackupScheduler(ctx)
		}()
		go func() {
			defer s.backgroundWG.Done()
			s.runUPSMonitor(ctx)
		}()
	}
}

func (s *Server) Close() {
	s.closeOnce.Do(s.close)
}

func (s *Server) close() {
	s.managementMu.Lock()
	s.restarting = true
	select {
	case listener := <-s.restartRequests:
		if listener != nil {
			listener.Close()
		}
	default:
	}
	s.managementMu.Unlock()
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.backgroundWG.Wait()
	// Stop Task Center jobs (including async data-backup tasks) before closing managers and notifications.
	if s.fsServer != nil && s.fsServer.Tasks != nil {
		s.fsServer.Tasks.Close()
	}
	if s.dataBackups != nil {
		s.dataBackups.Close()
	}
	if s.usbCopy != nil {
		s.usbCopy.Close()
	}
	if s.ups != nil {
		s.ups.Close()
	}
	if s.scripts != nil {
		s.scripts.Close()
	}
	if s.logs != nil {
		s.logs.Close()
	}
	if s.notifications != nil {
		s.notifications.Close()
	}
	s.closeLocalTerminals()
	if s.spApp != nil {
		s.spApp.Close()
	}
	if s.fsDB != nil {
		if s.fsServer != nil {
			_ = s.fsServer.Close()
		}
		_ = s.fsDB.Close()
	}
	if s.dataLock != nil {
		_ = s.dataLock.Close()
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/readyz", s.handleReady)
	mux.HandleFunc("/api/harbordesk/status", s.handleStatus)
	mux.Handle("/api/harbordesk/hardware", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHardware)))
	mux.Handle("/api/harbordesk/metrics/history", s.requireUnifiedAdmin(http.HandlerFunc(s.handleMetricsHistory)))
	if s.cfg.Demo {
		mux.HandleFunc("/api/harbordesk/demo/state", s.handleDemoState)
		mux.HandleFunc("/api/harbordesk/demo/action", s.handleDemoAction)
	}
	mux.Handle("/api/harbordesk/settings", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceSettings)))
	mux.Handle("/api/harbordesk/settings/{section}", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceSettings)))
	mux.Handle("/api/harbordesk/notifications/settings", s.requireUnifiedAdmin(http.HandlerFunc(s.notificationSettingsHandler)))
	mux.Handle("/api/harbordesk/notifications/test", s.requireUnifiedAdmin(http.HandlerFunc(s.notificationTestHandler)))
	mux.Handle("/api/harbordesk/notifications/history", s.requireUnifiedAdmin(http.HandlerFunc(s.notificationHistoryHandler)))
	mux.Handle("/api/harbordesk/restart", s.requireUnifiedAdmin(http.HandlerFunc(s.restartWorkbench)))
	mux.HandleFunc("/api/harbordesk/tasks", s.workspaceTasks)
	mux.HandleFunc("/api/harbordesk/tasks/{id}", s.workspaceTasks)
	mux.HandleFunc("/api/harbordesk/tasks/{id}/{action}", s.workspaceTasks)
	mux.Handle("/api/harbordesk/backups", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceBackups)))
	mux.Handle("/api/harbordesk/backups/{id}", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceBackups)))
	mux.Handle("/api/harbordesk/data-backups", s.requireUnifiedAdmin(http.HandlerFunc(s.handleDataBackups)))
	mux.Handle("/api/harbordesk/data-backups/", s.requireUnifiedAdmin(http.HandlerFunc(s.handleDataBackups)))
	mux.Handle("/api/harbordesk/usb-copy", s.requireUnifiedAdmin(http.HandlerFunc(s.handleUSBCopy)))
	mux.Handle("/api/harbordesk/usb-copy/", s.requireUnifiedAdmin(http.HandlerFunc(s.handleUSBCopy)))
	mux.Handle("/api/harbordesk/ups", s.requireUnifiedAdmin(http.HandlerFunc(s.handleUPS)))
	mux.Handle("/api/harbordesk/ups/", s.requireUnifiedAdmin(http.HandlerFunc(s.handleUPS)))
	mux.Handle("/api/harbordesk/infra/status", s.requireUnifiedAdmin(http.HandlerFunc(s.handleInfraStatus)))
	mux.Handle("/api/harbordesk/scripts", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceScripts)))
	mux.Handle("/api/harbordesk/scripts/{id}", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceScripts)))
	mux.Handle("/api/harbordesk/scripts/{id}/{action}", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceScripts)))
	mux.Handle("/api/harbordesk/logs", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceLogsHandler)))
	mux.Handle("/api/harbordesk/audit", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceAuditHandler)))
	mux.Handle("/api/harbordesk/audit/{action}", s.requireUnifiedAdmin(http.HandlerFunc(s.workspaceAuditHandler)))
	mux.HandleFunc("/api/harbordesk/avatar", s.workspaceAvatar)
	mux.HandleFunc("/api/harbordesk/avatar/{id}", s.workspaceAvatar)
	mux.Handle("/api/harbordesk/terminal/ws", s.requireUnifiedAdmin(http.HandlerFunc(s.handleLocalTerminalWS)))
	mux.Handle("/api/host/capabilities", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHostCapabilities)))
	mux.Handle("/api/host/nas/", s.requireUnifiedAdmin(http.HandlerFunc(s.handleNAS)))
	mux.Handle("/api/host/smb", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHostSMB)))
	mux.Handle("/api/host/smb/", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHostSMB)))
	mux.Handle("/api/host/network", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHostNetwork)))
	mux.Handle("/api/host/network/", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHostNetwork)))
	mux.Handle("/api/host/disks", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHostDisks)))
	mux.Handle("/api/host/disks/", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHostDisks)))
	mux.Handle("/api/host/system", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHostSystem)))
	mux.Handle("/api/host/system/", s.requireUnifiedAdmin(http.HandlerFunc(s.handleHostSystem)))

	if s.fsHandler != nil {
		// In-process FileShelf API & WebDAV (supports /api/auth/*, /api/files/*, /dav/*, etc.)
		mux.Handle("/dav", s.fsHandler)
		mux.Handle("/dav/", s.fsHandler)
		mux.Handle("/api/system/", s.fsHandler)
		mux.Handle("/api/auth/", s.fsHandler)
		mux.Handle("/api/public/", s.fsHandler)
		mux.Handle("/api/mounts", s.fsHandler)
		mux.Handle("/api/files", s.fsHandler)
		mux.Handle("/api/files/", s.fsHandler)
		mux.Handle("/api/upload/", s.fsHandler)
		mux.Handle("/api/search", s.fsHandler)
		mux.Handle("/api/search/", s.fsHandler)
		mux.Handle("/api/favorites", s.fsHandler)
		mux.Handle("/api/favorites/", s.fsHandler)
		mux.Handle("/api/recent", s.fsHandler)
		mux.Handle("/api/trash", s.fsHandler)
		mux.Handle("/api/trash/", s.fsHandler)
		mux.Handle("/api/tasks", s.fsHandler)
		mux.Handle("/api/tasks/", s.fsHandler)
		mux.Handle("/api/shares", s.fsHandler)
		mux.Handle("/api/shares/", s.fsHandler)
		mux.Handle("/api/admin/", s.fsHandler)
	}

	// In-process StackPier API (admin-only under unified auth)
	var stackpierHandler http.Handler
	if s.spApp != nil {
		stackpierHandler = s.spApp
	}
	mux.Handle("/api/stackpier/", s.requireUnifiedAdmin(s.mountSubAPI("/api/stackpier", stackpierHandler)))
	mux.Handle("/api/docker/", s.requireUnifiedAdmin(s.mountSubAPI("/api/docker", stackpierHandler)))

	mux.HandleFunc("/", s.handleSPA)
	return withSecurityHeaders(withSameOriginProtection(s.auditMiddleware(mux)))
}

func (s *Server) closeLocalTerminals() {
	s.terminalsMu.Lock()
	conns := make([]*websocket.Conn, 0, len(s.terminals))
	for conn := range s.terminals {
		conns = append(conns, conn)
	}
	s.terminals = nil
	s.terminalsMu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

// withSameOriginProtection rejects cross-origin browser mutations when an Origin
// header is present (or Sec-Fetch-Site explicitly reports cross-site), while
// keeping non-browser API/WebDAV clients working.
func withSameOriginProtection(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		cleanPath := path.Clean("/" + r.URL.Path)
		if cleanPath == "/dav" || strings.HasPrefix(cleanPath, "/dav/") || strings.HasPrefix(cleanPath, "/api/public/") {
			next.ServeHTTP(w, r)
			return
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if !terminalOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "拒绝跨来源请求"})
				return
			}
		} else if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "拒绝跨站请求"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

type authCtxKey int

const ctxAuthUserKey authCtxKey = 1

type cachedAuthResult struct {
	user *fsstore.User
}

func (s *Server) authenticatedUser(r *http.Request) (*fsstore.User, *cachedAuthResult) {
	if cached, ok := r.Context().Value(ctxAuthUserKey).(*cachedAuthResult); ok {
		return cached.user, cached
	}
	return nil, nil
}

func (s *Server) resolveUnifiedUser(r *http.Request) (*fsstore.User, *http.Request, error) {
	if u, cached := s.authenticatedUser(r); cached != nil {
		return u, r, nil
	}
	if s.fsServer == nil {
		return nil, r, nil
	}
	u, err := s.fsServer.Auth.AuthenticateRequest(r)
	if err != nil {
		return nil, r.WithContext(context.WithValue(r.Context(), ctxAuthUserKey, &cachedAuthResult{})), err
	}
	return u, r.WithContext(context.WithValue(r.Context(), ctxAuthUserKey, &cachedAuthResult{user: u})), nil
}

func (s *Server) validUnifiedAdmin(r *http.Request) bool {
	if s.fsServer == nil {
		return false
	}
	// Live re-validation callback for long-lived SSE/WebSocket streams; never read cached auth context.
	u, err := s.fsServer.Auth.AuthenticateRequest(r)
	return err == nil && u != nil && u.Role == "admin"
}

func (s *Server) requireUnifiedAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Demo {
			next.ServeHTTP(w, r)
			return
		}
		if s.fsServer == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "认证服务未就绪"})
			return
		}
		u, nextReq, err := s.resolveUnifiedUser(r)
		if err != nil || u == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先登录 HarborDesk"})
			return
		}
		if u.Role != "admin" {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "需要管理员权限"})
			return
		}
		next.ServeHTTP(w, nextReq)
	})
}

func (s *Server) mountSubAPI(prefix string, target http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if target == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "内部引擎未启用"})
			return
		}
		r2 := r.Clone(r.Context())
		trimmed := strings.TrimPrefix(r.URL.Path, prefix)
		if !strings.HasPrefix(trimmed, "/") {
			trimmed = "/" + trimmed
		}
		// StackPier serves REST routes under /api/*
		if trimmed == "/" {
			r2.URL.Path = "/api"
		} else {
			r2.URL.Path = "/api" + trimmed
		}
		r2.URL.RawPath = ""
		// StackPier checks X-StackPier-Request on mutating methods; inject safely after HarborDesk auth.
		if prefix == "/api/stackpier" || prefix == "/api/docker" {
			if r2.Method != http.MethodGet && r2.Method != http.MethodHead && r2.Method != http.MethodOptions {
				r2.Header = r2.Header.Clone()
				r2.Header.Set("X-StackPier-Request", "1")
			}
			// Mark ordinary REST requests as already admin-authorized by requireUnifiedAdmin.
			// Live SSE (/stream) and WebSocket (/console) routes still re-validate inside StackPier.
			if !strings.HasSuffix(r2.URL.Path, "/stream") && !strings.HasSuffix(r2.URL.Path, "/console") {
				r2 = stackpier.WithTrustedAuth(r2)
			}
		}
		target.ServeHTTP(w, r2)
	})
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "app": "harbordesk", "mode": s.mode()})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	s.managementMu.Lock()
	shuttingDown := s.restarting
	s.managementMu.Unlock()
	if shuttingDown {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "draining", "app": "harbordesk"})
		return
	}
	if s.fsDB != nil && s.fsDB.SQL != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := s.fsDB.SQL.PingContext(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "app": "harbordesk", "error": "database unavailable"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "app": "harbordesk", "mode": s.mode()})
}

func (s *Server) mode() string {
	if s.cfg.Demo {
		return "demo"
	}
	return "integrated"
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	mode := s.mode()
	status := SystemStatus{
		App:     "HarborDesk",
		Version: Version,
		Mode:    mode,
		Demo:    s.cfg.Demo,
	}

	isAdmin := s.cfg.Demo
	isAuth := s.cfg.Demo
	if !s.cfg.Demo && s.fsServer != nil {
		if u, _, err := s.resolveUnifiedUser(r); err == nil && u != nil {
			isAuth = true
			isAdmin = u.Role == "admin"
		}
	}
	if !isAuth {
		writeJSON(w, http.StatusOK, status)
		return
	}

	ffmpeg := false
	if s.fsServer != nil {
		ffmpeg = s.fsServer.Preview.FFmpegAvailable()
	}
	status.OS = runtime.GOOS
	status.Arch = runtime.GOARCH
	status.WebHost = s.cfg.Host
	status.WebPort = s.cfg.Port
	status.FFmpeg = ffmpeg
	status.Time = time.Now().Format(time.RFC3339)
	status.Services = map[string]EngineStatus{
		"fileshelf": {
			Name:       "fileshelf",
			Configured: s.fsHandler != nil || s.cfg.Demo,
			Healthy:    s.fsHandler != nil || s.cfg.Demo,
			Demo:       s.cfg.Demo,
			Mode:       mode,
			Detail:     "文件、挂载、共享与 WebDAV",
		},
		"stackpier": {
			Name:       "stackpier",
			Configured: s.spApp != nil || s.cfg.Demo,
			Healthy:    s.spApp != nil || s.cfg.Demo,
			Demo:       s.cfg.Demo,
			Mode:       mode,
			Detail:     "容器、应用栈、镜像与定时任务",
		},
	}

	if isAdmin {
		hostname, _ := os.Hostname()
		if hostname == "" {
			hostname = "debian-nas"
		}
		status.Hostname = hostname
		status.GoVer = runtime.Version()
		status.DataDir = s.cfg.DataDir
		status.StacksDir = s.cfg.StacksDir
		status.Database = filepath.Join(s.cfg.DataDir, "harbordesk.db")
		status.AuthMode = "unified"
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleDemoState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.demo.Snapshot(s.cfg.Demo))
}

func (s *Server) handleDemoAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	var req DemoAction
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	msg, err := s.demo.Apply(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message": msg,
		"state":   s.demo.Snapshot(s.cfg.Demo),
	})
}

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "接口不存在"})
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if clean == "" {
		clean = "index.html"
	}
	if f, err := s.staticFS.Open(clean); err == nil {
		info, statErr := f.Stat()
		_ = f.Close()
		if statErr == nil && !info.IsDir() {
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if clean == "index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			}
			http.FileServer(http.FS(s.staticFS)).ServeHTTP(w, r)
			return
		}
	}
	data, err := fs.ReadFile(s.staticFS, "index.html")
	if err != nil {
		log.Printf("missing index.html: %v", err)
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	httpx.WriteJSON(w, status, payload)
}
