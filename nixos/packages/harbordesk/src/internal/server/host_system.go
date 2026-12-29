package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"harbordesk/internal/syshelper"
)

func decodeStrictSystemJSON(w http.ResponseWriter, r *http.Request, out any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON data")
	}
	return nil
}

func demoSystemOverview() syshelper.SystemOverview {
	return syshelper.SystemOverview{
		Hostname:       "homeserver-demo",
		NixOSVersion:   "NixOS 26.11 (Yarara)",
		KernelVersion:  "6.18.70",
		UptimeSec:      3*86400 + 12*3600 + 410,
		ActiveGen:      42,
		RootTotalBytes: 94 * 1024 * 1024 * 1024,
		RootUsedBytes:  18 * 1024 * 1024 * 1024,
		RootFreeBytes:  76 * 1024 * 1024 * 1024,
		FlakeRoot:      syshelper.DefaultFlakeRoot,
		FlakeAttr:      syshelper.DefaultFlakeAttr,
		Flake: syshelper.SystemFlakeInfo{
			NixpkgsURL:   "github:NixOS/nixpkgs/nixos-26.11",
			Mode:         "channel",
			Channel:      "nixos-26.11",
			LockedRev:    "1fbe61b",
			LockedDate:   "2026-12-20T00:40:16Z",
			StateVersion: "26.11",
		},
		Git: syshelper.SystemGitInfo{
			IsRepo:      true,
			Branch:      "main",
			Commit:      "712c72b",
			CommitDate:  time.Now().Add(-2 * time.Hour).Format(time.RFC3339),
			LastMessage: "Address full-repo audit findings and verify on NixOS VM",
			RemoteURL:   "https://gitea.331213.xyz:7999/sean/nixos-homestead.git",
			Dirty:       false,
		},
		Generations: []syshelper.SystemGeneration{
			{Number: 42, Date: "2026-12-26 02:39:28", NixOSVersion: "26.11.20261220.1fbe61b", KernelVersion: "6.18.70", Current: true, StorePath: "/nix/store/demo-nixos-system-42"},
			{Number: 41, Date: "2026-12-26 00:45:12", NixOSVersion: "26.11.20261220.1fbe61b", KernelVersion: "6.18.70", Current: false, StorePath: "/nix/store/demo-nixos-system-41"},
			{Number: 40, Date: "2026-12-25 13:05:44", NixOSVersion: "26.11.20261215.abcdef0", KernelVersion: "6.18.69", Current: false, StorePath: "/nix/store/demo-nixos-system-40"},
		},
		Job:             syshelper.SystemJobState{Status: "idle"},
		Power:           syshelper.SystemPowerState{Pending: false},
		Tools:           map[string]bool{"nix": true, "nixos-rebuild": true, "nvd": true, "git": true, "systemctl": true, "systemd-run": true, "nix-collect-garbage": true},
		HelperConnected: true,
		ActionReady:     true,
		Notice:          "演示模式：操作仅在模拟状态中预览，不会实际修改宿主机。",
	}
}

func (s *Server) handleHostSystem(w http.ResponseWriter, r *http.Request) {
	sub := strings.TrimPrefix(r.URL.Path, "/api/host/system")
	sub = strings.TrimPrefix(sub, "/")
	hm := s.hostMgr()
	actor := s.hostActor(r)

	switch sub {
	case "", "overview":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, demoSystemOverview())
			return
		}
		if !hm.helper.SocketExists() {
			writeJSON(w, http.StatusOK, syshelper.SystemOverview{
				FlakeRoot:       syshelper.DefaultFlakeRoot,
				FlakeAttr:       syshelper.DefaultFlakeAttr,
				Generations:     []syshelper.SystemGeneration{},
				Job:             syshelper.SystemJobState{Status: "idle"},
				Power:           syshelper.SystemPowerState{Pending: false},
				Tools:           map[string]bool{},
				HelperConnected: false,
				ActionReady:     false,
				Notice:          "未连接 harbordesk-syshelper，无法读取或管理 NixOS 系统。",
			})
			return
		}
		var ov syshelper.SystemOverview
		if err := hm.helper.Call(r.Context(), "system.overview", actor, nil, &ov); err != nil {
			formatHostErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, ov)

	case "job":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, syshelper.SystemJobState{Status: "idle"})
			return
		}
		var job syshelper.SystemJobState
		if err := hm.helper.Call(r.Context(), "system.job", actor, nil, &job); err != nil {
			formatHostErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, job)

	case "upgrade":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.SystemUpgradeRequest
		if err := decodeStrictSystemJSON(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数无效"})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, syshelper.SystemJobState{
				ID:        "demo-job",
				Mode:      req.Mode,
				Status:    "success",
				Stage:     "done",
				StartedAt: time.Now().Format(time.RFC3339),
				LogTail:   []string{"[demo] git pull --ff-only", "[demo] nixos-rebuild build OK", "[demo] completed"},
			})
			return
		}
		var job syshelper.SystemJobState
		if err := hm.helper.Call(r.Context(), "system.upgrade", actor, req, &job); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "启动 NixOS 更新任务", fmt.Sprintf("actor=%s mode=%s channel=%s job=%s", actor, req.Mode, req.Channel, job.ID))
		writeJSON(w, http.StatusOK, job)

	case "generations/diff":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.SystemDiffRequest
		if err := decodeStrictSystemJSON(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数无效"})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, syshelper.SystemDiffResult{
				From:   req.From,
				To:     42,
				Tool:   "nvd",
				Output: "[U.]  #1  harbordesk  1.1.9 -> 1.2.0\n[C.]  #2  nixos-system-homeserver  26.11",
			})
			return
		}
		var res syshelper.SystemDiffResult
		if err := hm.helper.CallWithTimeout(r.Context(), 45*time.Second, "system.diff", actor, req, &res); err != nil {
			formatHostErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)

	case "rollback":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.SystemRollbackRequest
		if err := decodeStrictSystemJSON(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数无效"})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, syshelper.SystemJobState{
				ID:        "demo-rollback",
				Mode:      "rollback",
				Status:    "success",
				Stage:     "done",
				StartedAt: time.Now().Format(time.RFC3339),
				LogTail:   []string{"[demo] switched to generation", "[demo] completed"},
			})
			return
		}
		var job syshelper.SystemJobState
		if err := hm.helper.Call(r.Context(), "system.rollback", actor, req, &job); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "WARN", "启动 NixOS 回滚任务", fmt.Sprintf("actor=%s gen=%d job=%s", actor, req.Generation, job.ID))
		writeJSON(w, http.StatusOK, job)

	case "gc":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.SystemGCRequest
		if err := decodeStrictSystemJSON(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数无效"})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, syshelper.SystemJobState{
				ID:        "demo-gc",
				Mode:      "gc",
				Status:    "success",
				Stage:     "done",
				StartedAt: time.Now().Format(time.RFC3339),
				LogTail:   []string{fmt.Sprintf("[demo] nix-collect-garbage --delete-older-than %dd", req.OlderThanDays)},
			})
			return
		}
		var job syshelper.SystemJobState
		if err := hm.helper.Call(r.Context(), "system.gc", actor, req, &job); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "启动 NixOS 旧世代清理", fmt.Sprintf("actor=%s days=%d job=%s", actor, req.OlderThanDays, job.ID))
		writeJSON(w, http.StatusOK, job)

	case "power":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.SystemPowerRequest
		if err := decodeStrictSystemJSON(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数无效"})
			return
		}
		// Force poweroff bypassing maintenance jobs is reserved exclusively for ups-monitor.
		req.Force = false
		if s.cfg.Demo {
			if req.Action == "cancel" {
				writeJSON(w, http.StatusOK, syshelper.SystemPowerState{Pending: false})
				return
			}
			writeJSON(w, http.StatusOK, syshelper.SystemPowerState{
				Pending:       true,
				Action:        req.Action,
				ExecuteAtUnix: time.Now().Add(5 * time.Second).Unix(),
				RemainingSec:  5,
			})
			return
		}
		var st syshelper.SystemPowerState
		if err := hm.helper.Call(r.Context(), "system.power", actor, req, &st); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "WARN", "执行主机电源操作", fmt.Sprintf("actor=%s action=%s", actor, req.Action))
		writeJSON(w, http.StatusOK, st)

	default:
		http.NotFound(w, r)
	}
}
