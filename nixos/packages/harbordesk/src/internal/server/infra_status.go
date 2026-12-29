package server

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	snapraidStatusFile  = "/var/lib/harbordesk-status/snapraid.json"
	maxSnapraidJSONSize = 64 * 1024
	infraToolCacheTTL   = 5 * time.Minute
)

var infraToolCache struct {
	mu       sync.Mutex
	checked  time.Time
	snapraid bool
	caddy    bool
	ddclient bool
}

func cachedInfraTools() (snapraid, caddy, ddclient bool) {
	infraToolCache.mu.Lock()
	defer infraToolCache.mu.Unlock()
	if !infraToolCache.checked.IsZero() && time.Since(infraToolCache.checked) < infraToolCacheTTL {
		return infraToolCache.snapraid, infraToolCache.caddy, infraToolCache.ddclient
	}
	_, errS := exec.LookPath("snapraid")
	_, errC := exec.LookPath("caddy")
	_, errD := exec.LookPath("ddclient")
	infraToolCache.snapraid = errS == nil
	infraToolCache.caddy = errC == nil
	infraToolCache.ddclient = errD == nil
	infraToolCache.checked = time.Now()
	return infraToolCache.snapraid, infraToolCache.caddy, infraToolCache.ddclient
}

type snapraidStatusView struct {
	Installed bool   `json:"installed"`
	Operation string `json:"operation,omitempty"`
	OK        *bool  `json:"ok,omitempty"`
	ExitCode  *int   `json:"exitCode,omitempty"`
	Summary   string `json:"summary,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type infraOverview struct {
	SnapRAID snapraidStatusView `json:"snapraid"`
	HTTPS    struct {
		CookieSecure   bool   `json:"cookieSecure"`
		TrustedProxies string `json:"trustedProxies"`
		CaddyInstalled bool   `json:"caddyInstalled"`
		DDNSInstalled  bool   `json:"ddnsInstalled"`
		DDNSEnabled    bool   `json:"ddnsEnabled"`
		DDNSStatus     string `json:"ddnsStatus,omitempty"`
	} `json:"https"`
	Backup struct {
		JobCount   int    `json:"jobCount"`
		LastOKAt   string `json:"lastOkAt,omitempty"`
		LastStatus string `json:"lastStatus,omitempty"`
	} `json:"backup"`
	UPS struct {
		Enabled    bool     `json:"enabled"`
		State      string   `json:"state"`
		ChargePct  *float64 `json:"chargePct,omitempty"`
		RuntimeSec *int     `json:"runtimeSec,omitempty"`
	} `json:"ups"`
}

func (s *Server) handleInfraStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
		return
	}
	var out infraOverview
	if s.cfg.Demo {
		okVal := true
		rcVal := 0
		out.SnapRAID = snapraidStatusView{
			Installed: true,
			Operation: "sync",
			OK:        &okVal,
			ExitCode:  &rcVal,
			Summary:   "演示模式：SnapRAID 校验同步已完成",
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		out.HTTPS.CookieSecure = false
		out.HTTPS.CaddyInstalled = false
		out.HTTPS.DDNSInstalled = false
		out.Backup.JobCount = 1
		out.Backup.LastStatus = "ok"
		out.Backup.LastOKAt = time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339)
		charge := 100.0
		rt := 2400
		out.UPS.Enabled = true
		out.UPS.State = "online"
		out.UPS.ChargePct = &charge
		out.UPS.RuntimeSec = &rt
		writeJSON(w, http.StatusOK, out)
		return
	}

	snapInst, caddyInst, ddnsInst := cachedInfraTools()
	out.SnapRAID.Installed = snapInst
	if info, err := os.Lstat(snapraidStatusFile); err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 && info.Size() <= maxSnapraidJSONSize {
		if raw, rerr := os.ReadFile(snapraidStatusFile); rerr == nil {
			var st struct {
				Operation string `json:"operation"`
				OK        bool   `json:"ok"`
				ExitCode  int    `json:"exitCode"`
				Summary   string `json:"summary"`
				UpdatedAt string `json:"updatedAt"`
			}
			if json.Unmarshal(raw, &st) == nil {
				out.SnapRAID.Operation = st.Operation
				okVal := st.OK
				rcVal := st.ExitCode
				out.SnapRAID.OK = &okVal
				out.SnapRAID.ExitCode = &rcVal
				out.SnapRAID.Summary = st.Summary
				out.SnapRAID.UpdatedAt = st.UpdatedAt
			}
		}
	}

	out.HTTPS.CookieSecure = s.cfg.CookieSecure
	out.HTTPS.TrustedProxies = strings.TrimSpace(os.Getenv("HARBORDESK_TRUSTED_PROXIES"))
	out.HTTPS.CaddyInstalled = caddyInst
	out.HTTPS.DDNSInstalled = ddnsInst
	if s.ddns != nil {
		s.ddns.mu.Lock()
		out.HTTPS.DDNSEnabled = s.ddns.settings.Enabled
		out.HTTPS.DDNSStatus = s.ddns.status.LastStatus
		s.ddns.mu.Unlock()
	}

	if s.dataBackups != nil {
		s.dataBackups.mu.Lock()
		out.Backup.JobCount = len(s.dataBackups.jobs)
		for _, rec := range s.dataBackups.history {
			if rec.DryRun || rec.Kind == "restore" {
				continue
			}
			if out.Backup.LastStatus == "" {
				out.Backup.LastStatus = rec.Status
			}
			if rec.Status == "ok" && rec.FinishedAt != "" {
				out.Backup.LastOKAt = rec.FinishedAt
				break
			}
		}
		s.dataBackups.mu.Unlock()
	}

	if s.ups != nil {
		s.ups.mu.Lock()
		out.UPS.Enabled = s.ups.settings.Enabled
		out.UPS.State = s.ups.lastReading.State
		out.UPS.ChargePct = s.ups.lastReading.BatteryCharge
		out.UPS.RuntimeSec = s.ups.lastReading.BatteryRuntime
		s.ups.mu.Unlock()
	}

	writeJSON(w, http.StatusOK, out)
}
