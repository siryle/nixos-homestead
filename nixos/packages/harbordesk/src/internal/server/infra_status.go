package server

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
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
}

func cachedSnapraidInstalled() bool {
	infraToolCache.mu.Lock()
	defer infraToolCache.mu.Unlock()
	if !infraToolCache.checked.IsZero() && time.Since(infraToolCache.checked) < infraToolCacheTTL {
		return infraToolCache.snapraid
	}
	_, errS := exec.LookPath("snapraid")
	infraToolCache.snapraid = errS == nil
	infraToolCache.checked = time.Now()
	return infraToolCache.snapraid
}

type snapraidStatusView struct {
	Installed bool   `json:"installed"`
	Operation string `json:"operation,omitempty"`
	OK        *bool  `json:"ok,omitempty"`
	ExitCode  *int   `json:"exitCode,omitempty"`
	Summary   string `json:"summary,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type collectorStatusView struct {
	LastOKAt  string `json:"lastOkAt,omitempty"`
	FailCount int    `json:"failCount"`
}

type collectorHealthView struct {
	Metrics collectorStatusView `json:"metrics"`
	Disks   collectorStatusView `json:"disks"`
}

type infraOverview struct {
	SnapRAID snapraidStatusView `json:"snapraid"`
	Backup   struct {
		JobCount       int    `json:"jobCount"`
		NeedsAttention int    `json:"needsAttention"`
		LastOKAt       string `json:"lastOkAt,omitempty"`
		LastStatus     string `json:"lastStatus,omitempty"`
	} `json:"backup"`
	UPS struct {
		Enabled    bool     `json:"enabled"`
		State      string   `json:"state"`
		ChargePct  *float64 `json:"chargePct,omitempty"`
		RuntimeSec *int     `json:"runtimeSec,omitempty"`
	} `json:"ups"`
	Collectors *collectorHealthView `json:"collectors,omitempty"`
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
		out.Backup.JobCount = 1
		out.Backup.LastStatus = "ok"
		out.Backup.LastOKAt = time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339)
		charge := 100.0
		rt := 2400
		out.UPS.Enabled = true
		out.UPS.State = "online"
		out.UPS.ChargePct = &charge
		out.UPS.RuntimeSec = &rt
		demoNow := time.Now().UTC().Format(time.RFC3339)
		out.Collectors = &collectorHealthView{
			Metrics: collectorStatusView{LastOKAt: demoNow},
			Disks:   collectorStatusView{LastOKAt: demoNow},
		}
		writeJSON(w, http.StatusOK, out)
		return
	}

	out.SnapRAID.Installed = cachedSnapraidInstalled()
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

	if s.dataBackups != nil {
		s.dataBackups.mu.Lock()
		out.Backup.JobCount = len(s.dataBackups.jobs)
		for _, rec := range s.dataBackups.history {
			if rec.DryRun || rec.Kind == "restore" || rec.Kind == "verify" {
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
		for _, job := range s.dataBackups.jobs {
			if job.Enabled && (backupOverdue(job, time.Now()) || job.LastStatus == "error" || job.VerifyFailed || job.credentialError() != "") {
				out.Backup.NeedsAttention++
			}
		}
		if out.Backup.NeedsAttention > 0 {
			out.Backup.LastStatus = "error"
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

	out.Collectors = s.collectorHealthSnapshot()

	writeJSON(w, http.StatusOK, out)
}
