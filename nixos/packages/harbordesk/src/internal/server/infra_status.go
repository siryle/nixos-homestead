package server

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
)

const snapraidStatusFile = "/var/lib/harbordesk-status/snapraid.json"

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
	} `json:"https"`
	Backup struct {
		JobCount   int    `json:"jobCount"`
		LastOKAt   string `json:"lastOkAt,omitempty"`
		LastStatus string `json:"lastStatus,omitempty"`
	} `json:"backup"`
	UPS struct {
		Enabled    bool   `json:"enabled"`
		State      string `json:"state"`
		ChargePct  *float64 `json:"chargePct,omitempty"`
		RuntimeSec *int   `json:"runtimeSec,omitempty"`
	} `json:"ups"`
}

func (s *Server) handleInfraStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
		return
	}
	var out infraOverview
	if _, err := exec.LookPath("snapraid"); err == nil {
		out.SnapRAID.Installed = true
	}
	if raw, err := os.ReadFile(snapraidStatusFile); err == nil {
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

	out.HTTPS.CookieSecure = s.cfg.CookieSecure
	out.HTTPS.TrustedProxies = strings.TrimSpace(os.Getenv("HARBORDESK_TRUSTED_PROXIES"))
	if _, err := exec.LookPath("caddy"); err == nil {
		out.HTTPS.CaddyInstalled = true
	}
	if _, err := exec.LookPath("ddclient"); err == nil {
		out.HTTPS.DDNSInstalled = true
	}

	if s.dataBackups != nil {
		s.dataBackups.mu.Lock()
		out.Backup.JobCount = len(s.dataBackups.jobs)
		for _, rec := range s.dataBackups.history {
			if out.Backup.LastStatus == "" && !rec.DryRun {
				out.Backup.LastStatus = rec.Status
			}
			if rec.Status == "ok" && !rec.DryRun && rec.FinishedAt != "" {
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
