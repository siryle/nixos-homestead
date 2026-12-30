package server

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"path"
	"strings"
	"time"

	"harbordesk/internal/syshelper"
)

func (s *Server) handleHostDisks(w http.ResponseWriter, r *http.Request) {
	sub := strings.TrimPrefix(r.URL.Path, "/api/host/disks")
	sub = strings.TrimPrefix(sub, "/")
	hm := s.hostMgr()
	actor := s.hostActor(r)

	switch sub {
	case "media":
		s.handleMedia(w, r)
	case "", "overview":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			out := hm.demoDisks
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var ov syshelper.DiskOverview
		notice := "未连接 harbordesk-syshelper，当前仅展示只读磁盘摘要。"
		if hm.helper.SocketExists() {
			if err := hm.helper.Call(r.Context(), "disks.overview", actor, nil, &ov); err == nil {
				writeJSON(w, http.StatusOK, ov)
				return
			} else {
				log.Printf("[host/disks] disks.overview call failed: %v", err)
				notice = fmt.Sprintf("harbordesk-syshelper 调用失败：%v（当前仅展示只读磁盘摘要）", err)
			}
		}
		// Read-only fallback from existing hardware collector
		hw := collectHardware(r.Context())
		ov = syshelper.DiskOverview{
			Disks:         []syshelper.DiskDevice{},
			ManagedMounts: []syshelper.ManagedMount{},
			MergerFSPools: []syshelper.MergerFSPool{},
			SupportedFS:   []string{"ext4", "xfs"},
			Notice:        notice,
		}
		for _, d := range hw.Disks {
			name := strings.TrimPrefix(d.Device, "/dev/")
			ov.Disks = append(ov.Disks, syshelper.DiskDevice{
				Name:          name,
				Path:          d.Device,
				Model:         d.Model,
				Kind:          d.Kind,
				SizeBytes:     d.SizeBytes,
				TempC:         d.TempC,
				Health:        "UNKNOWN",
				Protected:     true,
				ProtectReason: "只读模式（需启用 harbordesk-syshelper）",
				Partitions:    []syshelper.DiskPartition{},
			})
		}
		writeJSON(w, http.StatusOK, ov)

	case "smart":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		dev := strings.TrimSpace(r.URL.Query().Get("device"))
		if err := syshelper.ValidateBlockDevicePath(dev); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			temp := 39.0
			poh := uint64(1820)
			used := 4
			errs := uint64(0)
			writeJSON(w, http.StatusOK, syshelper.SMARTDetail{
				Device:       dev,
				Available:    true,
				Health:       "PASSED",
				Protocol:     "NVMe",
				TempC:        &temp,
				PowerOnHours: &poh,
				PercentUsed:  &used,
				MediaErrors:  &errs,
			})
			return
		}
		var detail syshelper.SMARTDetail
		if err := hm.helper.Call(r.Context(), "disks.smart", actor, map[string]string{"device": dev}, &detail); err != nil {
			formatHostErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, detail)

	case "selftest":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.DiskSelfTestRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateBlockDevicePath(req.Device); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, map[string]any{"device": req.Device, "mode": req.Mode, "output": "演示模式：已模拟启动 SMART 自检"})
			return
		}
		var out map[string]any
		if err := hm.helper.Call(r.Context(), "disks.selftest", actor, req, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "启动 SMART 自检", fmt.Sprintf("actor=%s dev=%s mode=%s", actor, req.Device, req.Mode))
		writeJSON(w, http.StatusOK, out)

	case "init":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.DiskInitRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateBlockDevicePath(req.Device); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := syshelper.ValidateFSType(req.FSType); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := syshelper.ValidateFSLabel(req.Label); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := syshelper.ValidateMountPoint(req.MountPoint); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			mp := path.Clean(strings.TrimSpace(req.MountPoint))
			if req.DryRun {
				writeJSON(w, http.StatusOK, syshelper.DiskInitPlan{
					Instance:   "demo-" + req.Device,
					Device:     req.Device,
					Model:      "模拟新接入硬盘 (示例)",
					Serial:     "DEMO-4TB-001",
					SizeBytes:  4000787030016,
					FSType:     strings.ToLower(req.FSType),
					Label:      req.Label,
					MountPoint: mp,
					Steps: []string{
						"清除分区表并创建单一 GPT 分区",
						"格式化为 " + strings.ToLower(req.FSType),
						"按 UUID 写入持久化清单 storage.json",
						"挂载到 " + mp + "（noatime,nofail）",
					},
				})
				return
			}
			if strings.TrimSpace(req.ConfirmName) != req.Device {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请输入完整设备路径确认：" + req.Device})
				return
			}
			name := path.Base(mp)
			mm := syshelper.ManagedMount{
				ID:         "demo-" + name,
				Name:       name,
				DeviceUUID: "demo-uuid-0001-2026",
				PartPath:   req.Device + "1",
				DiskName:   strings.TrimPrefix(req.Device, "/dev/"),
				FSType:     strings.ToLower(req.FSType),
				Label:      req.Label,
				MountPoint: mp,
				Options:    "noatime,nofail",
				Mounted:    true,
				TotalBytes: 3930000000000,
				UsedBytes:  0,
				CreatedAt:  time.Now().UTC().Format(time.RFC3339),
			}
			hm.mu.Lock()
			hm.demoDisks.ManagedMounts = append(hm.demoDisks.ManagedMounts, mm)
			for i := range hm.demoDisks.Disks {
				if hm.demoDisks.Disks[i].Path == req.Device {
					hm.demoDisks.Disks[i].Idle = false
					hm.demoDisks.Disks[i].ManagedMountIDs = []string{mm.ID}
					hm.demoDisks.Disks[i].Partitions = []syshelper.DiskPartition{
						{Name: mm.DiskName + "1", Path: mm.PartPath, SizeBytes: 4000785000000, FSType: mm.FSType, Label: mm.Label, UUID: mm.DeviceUUID, MountPoint: mm.MountPoint, Managed: true},
					}
				}
			}
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, syshelper.DiskInitResult{Mount: mm, Output: "演示模式：已完成模拟 GPT 分区、格式化与挂载。"})
			return
		}
		if req.DryRun {
			var plan syshelper.DiskInitPlan
			if err := hm.helper.Call(r.Context(), "disks.init", actor, req, &plan); err != nil {
				formatHostErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, plan)
			return
		}
		var res syshelper.DiskInitResult
		if err := hm.helper.CallWithTimeout(r.Context(), 6*time.Minute, "disks.init", actor, req, &res); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "WARN", "初始化并挂载磁盘", fmt.Sprintf("actor=%s dev=%s fs=%s mp=%s uuid=%s", actor, req.Device, res.Mount.FSType, res.Mount.MountPoint, res.Mount.DeviceUUID))
		writeJSON(w, http.StatusOK, res)

	case "mount":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少挂载 ID"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			var out syshelper.ManagedMount
			for i := range hm.demoDisks.ManagedMounts {
				if hm.demoDisks.ManagedMounts[i].ID == req.ID {
					hm.demoDisks.ManagedMounts[i].Mounted = true
					out = hm.demoDisks.ManagedMounts[i]
				}
			}
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var out syshelper.ManagedMount
		if err := hm.helper.Call(r.Context(), "disks.mount", actor, req, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)

	case "unmount":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.DiskUnmountRequest
		if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少挂载 ID"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			next := make([]syshelper.ManagedMount, 0, len(hm.demoDisks.ManagedMounts))
			for _, m := range hm.demoDisks.ManagedMounts {
				if m.ID == req.ID {
					if !req.Remove {
						m.Mounted = false
						next = append(next, m)
					}
					continue
				}
				next = append(next, m)
			}
			hm.demoDisks.ManagedMounts = next
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"id": req.ID, "unmounted": true, "removed": req.Remove})
			return
		}
		var out map[string]any
		if err := hm.helper.Call(r.Context(), "disks.unmount", actor, req, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "卸载托管磁盘", fmt.Sprintf("actor=%s id=%s remove=%v", actor, req.ID, req.Remove))
		writeJSON(w, http.StatusOK, out)

	case "mergerfs/save":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.MergerFSSaveRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateMountPoint(req.MountPoint); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := syshelper.ValidateMergerFSPolicy(req.CreatePolicy); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := syshelper.ValidateMergerFSMinFree(req.MinFreeSpace); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		branches, err := syshelper.ValidateMergerFSBranches(req.Branches, req.MountPoint)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		req.Branches = branches
		if s.cfg.Demo {
			mp := path.Clean(strings.TrimSpace(req.MountPoint))
			name := path.Base(mp)
			policy := syshelper.NormalizeMergerFSPolicy(req.CreatePolicy)
			minFree := syshelper.NormalizeMergerFSMinFree(req.MinFreeSpace)
			pool := syshelper.MergerFSPool{
				ID:           req.ID,
				Name:         name,
				Branches:     branches,
				MountPoint:   mp,
				CreatePolicy: policy,
				MinFreeSpace: minFree,
				Options:      syshelper.BuildMergerFSOptions(name, policy, minFree),
				Mounted:      req.MountNow,
				TotalBytes:   6000000000000,
				UsedBytes:    1200000000000,
				CreatedAt:    time.Now().UTC().Format(time.RFC3339),
			}
			hm.mu.Lock()
			updated := false
			for i := range hm.demoDisks.MergerFSPools {
				if req.ID != "" && hm.demoDisks.MergerFSPools[i].ID == req.ID {
					pool.CreatedAt = hm.demoDisks.MergerFSPools[i].CreatedAt
					hm.demoDisks.MergerFSPools[i] = pool
					updated = true
					break
				}
			}
			if !updated {
				pool.ID = fmt.Sprintf("demo-mergerfs-%s", name)
				hm.demoDisks.MergerFSPools = append(hm.demoDisks.MergerFSPools, pool)
			}
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, pool)
			return
		}
		var out syshelper.MergerFSPool
		if err := hm.helper.Call(r.Context(), "disks.mergerfs.save", actor, req, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "保存 mergerfs 联合存储池", fmt.Sprintf("actor=%s mp=%s branches=%v policy=%s", actor, out.MountPoint, out.Branches, out.CreatePolicy))
		writeJSON(w, http.StatusOK, out)

	case "mergerfs/mount":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少联合池 ID"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			var out syshelper.MergerFSPool
			for i := range hm.demoDisks.MergerFSPools {
				if hm.demoDisks.MergerFSPools[i].ID == req.ID {
					hm.demoDisks.MergerFSPools[i].Mounted = true
					out = hm.demoDisks.MergerFSPools[i]
				}
			}
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var out syshelper.MergerFSPool
		if err := hm.helper.Call(r.Context(), "disks.mergerfs.mount", actor, req, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)

	case "mergerfs/unmount":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.MergerFSUnmountRequest
		if err := decodeBody(w, r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少联合池 ID"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			next := make([]syshelper.MergerFSPool, 0, len(hm.demoDisks.MergerFSPools))
			for _, p := range hm.demoDisks.MergerFSPools {
				if p.ID == req.ID {
					if !req.Remove {
						p.Mounted = false
						next = append(next, p)
					}
					continue
				}
				next = append(next, p)
			}
			hm.demoDisks.MergerFSPools = next
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"id": req.ID, "unmounted": true, "removed": req.Remove})
			return
		}
		var out map[string]any
		if err := hm.helper.Call(r.Context(), "disks.mergerfs.unmount", actor, req, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "卸载 mergerfs 联合存储池", fmt.Sprintf("actor=%s id=%s remove=%v", actor, req.ID, req.Remove))
		writeJSON(w, http.StatusOK, out)

	default:
		http.NotFound(w, r)
	}
}

// runSmartPatrol performs periodic non-intrusive (-n standby) SMART health checks
// and writes warnings into HarborDesk's unified log stream.
func (s *Server) runSmartPatrol(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Minute):
	}
	s.checkSmartOnce(ctx)
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.checkSmartOnce(ctx)
		}
	}
}

func (s *Server) checkSmartOnce(ctx context.Context) {
	hm := s.hostMgr()
	if !hm.helper.SocketExists() {
		return
	}
	var ov syshelper.DiskOverview
	if err := hm.helper.Call(ctx, "disks.overview", "smart-patrol", nil, &ov); err != nil {
		return
	}
	if !ov.SmartctlReady {
		return
	}
	tempThreshold := float64(defaultTempThresholdC)
	if s.notifications != nil {
		st := s.notifications.snapshotSettings()
		if st.TempThresholdC > 0 {
			tempThreshold = float64(st.TempThresholdC)
		}
	}
	alerts := 0
	for _, d := range ov.Disks {
		if d.Health == "FAILED" {
			alerts++
			s.recordHostAudit("system", "ERROR", "SMART 健康异常", fmt.Sprintf("disk=%s model=%s health=FAILED", d.Path, d.Model))
		}
		if d.TempC != nil && *d.TempC >= tempThreshold {
			alerts++
			s.recordHostAudit("system", "WARN", "磁盘温度偏高", fmt.Sprintf("disk=%s temp=%.0fC", d.Path, *d.TempC))
		}
		if d.PercentUsed != nil && *d.PercentUsed >= 90 {
			alerts++
			s.recordHostAudit("system", "WARN", "NVMe 磨损偏高", fmt.Sprintf("disk=%s used=%d%%", d.Path, *d.PercentUsed))
		}
	}
	if alerts == 0 {
		s.recordHostAudit("system", "INFO", "SMART 定期巡检正常", fmt.Sprintf("disks=%d", len(ov.Disks)))
	}
	if s.notifications != nil {
		s.checkDiskOverviewAlerts(ctx, s.notifications.snapshotSettings(), ov)
	}
}
