package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"harbordesk/internal/syshelper"
)

func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Demo {
		writeJSON(w, 403, map[string]string{"error": "演示环境不操作主机磁盘"})
		return
	}
	req := syshelper.MediaRequest{Action: "list"}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if err := decodeBody(w, r, &req); err != nil || req.ID == "" {
			writeJSON(w, 400, map[string]string{"error": "请选择分区"})
			return
		}
		switch req.Action {
		case "mount", "unmount", "eject", "forget":
		default:
			writeJSON(w, 400, map[string]string{"error": "无效操作"})
			return
		}
	default:
		w.WriteHeader(405)
		return
	}
	vols, err := s.refreshMedia(r.Context(), s.hostActor(r), req)
	if err != nil {
		formatHostErr(w, err)
		return
	}
	writeJSON(w, 200, vols)
}

// Observe kernel disk generations and udev links, without waking sleeping
// drives for a SMART probe. Reconcile on startup and on device changes.
func mediaSignature() string {
	var key strings.Builder
	for _, pattern := range []string{"/sys/class/block/*/diskseq", "/dev/disk/by-uuid/*", "/sys/class/block/*/partition"} {
		paths, _ := filepath.Glob(pattern)
		for _, p := range paths {
			key.WriteString(p)
			if filepath.Base(p) == "diskseq" {
				b, _ := os.ReadFile(p)
				key.Write(b)
			}
		}
	}
	return key.String()
}
func (s *Server) watchMedia(ctx context.Context) {
	if _, e := os.Stat("/sys/class/block"); e != nil {
		return
	}
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	prev := ""
	var last time.Time
	for {
		helper := s.hostMgr().helper
		if helper.SocketExists() {
			sig := mediaSignature()
			if sig != prev || time.Since(last) > time.Minute {
				if _, e := s.refreshMedia(ctx, "system", syshelper.MediaRequest{Action: "scan"}); e == nil {
					prev = sig
					last = time.Now()
				}
			}
		} else {
			prev = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) mediaNotice(v syshelper.MediaVolume, title, detail string, warning bool) {
	severity := "info"
	if warning {
		severity = "warning"
	}
	s.recordHostAudit("system", strings.ToUpper(severity), title, detail)
	nm := s.notifications
	if nm == nil {
		return
	}
	st := nm.snapshotSettings()
	if !st.Events.Media {
		return
	}
	key := v.ID + ":" + title
	if st.Enabled && len(enabledChannels(st)) > 0 {
		s.handleEngineAlert("media", severity, key, title, detail)
		return
	}
	nm.appendHistory(NotificationHistoryEntry{ID: newNotificationID(), At: time.Now().UTC().Format(time.RFC3339), Event: "media", Severity: severity, Title: title, Body: detail, DedupKey: key})
}

func (s *Server) refreshMedia(ctx context.Context, actor string, req syshelper.MediaRequest) ([]syshelper.MediaVolume, error) {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	if req.Action == "unmount" || req.Action == "eject" {
		if _, ok := s.mediaLast[req.ID]; !ok {
			var listed []syshelper.MediaVolume
			if err := s.hostMgr().helper.CallWithTimeout(ctx, 10*time.Second, "disks.media", actor, syshelper.MediaRequest{Action: "list"}, &listed); err == nil {
				for _, v := range listed {
					s.mediaLast[v.ID] = v
				}
			}
		}
		selected := s.mediaLast[req.ID]
		for _, v := range s.mediaLast {
			fsBusy := s.fsServer != nil && s.fsServer.Tasks != nil && s.fsServer.Tasks.UsesMount(v.MountPoint)
			backupBusy := s.dataBackups != nil && s.dataBackups.usesMount(v.MountPoint)
			usbCopyBusy := s.usbCopy != nil && s.usbCopy.usesMount(v.MountPoint)
			if (v.ID == req.ID || (req.Action == "eject" && selected.Disk != "" && v.Disk == selected.Disk)) && (fsBusy || backupBusy || usbCopyBusy) {
				return nil, fmt.Errorf("%s 仍有文件操作，请等待任务完成或取消后重试", v.Name)
			}
		}
	}
	var vols []syshelper.MediaVolume
	err := s.hostMgr().helper.CallWithTimeout(ctx, 90*time.Second, "disks.media", actor, req, &vols)
	if err != nil {
		if req.Action == "mount" {
			s.mediaNotice(syshelper.MediaVolume{ID: req.ID}, "分区挂载失败", req.Name+" · "+err.Error(), true)
		}
		return nil, err
	}
	if req.Action == "list" {
		return vols, nil
	}
	next := map[string]syshelper.MediaVolume{}
	for _, v := range vols {
		if !v.Offline && !next[v.ID].Mounted {
			next[v.ID] = v
		}
	}
	// Several partitions can disappear together. Prefer a single warning
	// over a mix of success and failure notices for the same physical disk.
	removed := map[string]syshelper.MediaVolume{}
	for id, v := range s.mediaLast {
		if next[id].Instance != v.Instance && !removed[v.Disk].Mounted {
			removed[v.Disk] = v
		}
	}
	for _, v := range removed {
		if v.Mounted {
			s.mediaNotice(v, "磁盘异常断开", v.Model+" · "+v.Disk+" 未安全卸载，请检查数据完整性", true)
		} else if v.External {
			s.mediaNotice(v, "外接设备已移除", v.Model+" · "+v.Disk, false)
		}
	}
	inserted := map[string]bool{}
	var linkErr error
	for _, v := range vols {
		if v.Offline {
			continue
		}
		old := s.mediaLast[v.ID]
		if v.External && s.mediaLast != nil && old.Instance != v.Instance && !inserted[v.Disk] {
			s.mediaNotice(v, "外接设备已接入", v.Model+" · "+v.Disk, false)
			inserted[v.Disk] = true
		}
		if v.Warning != "" && !v.Mounted {
			s.mediaNotice(v, "自动挂载失败", v.Name+" · "+v.Warning, true)
		}
		if v.Mounted && v.Reason == "" {
			if err := s.linkVolume(v); err != nil {
				linkErr = fmt.Errorf("卷已挂载，加入文件管理失败: %w", err)
				continue
			}
			if !old.Mounted && (req.Action == "mount" || (req.Action == "scan" && v.External)) {
				s.mediaNotice(v, "分区已自动挂载", v.Name+" · "+v.MountPoint, false)
			}
		}
	}
	s.mediaLast = next
	if req.Action != "scan" {
		s.recordHostAudit("system", "INFO", map[string]string{"mount": "挂载已有分区", "eject": "安全弹出设备", "unmount": "卸载分区", "forget": "移除挂载策略"}[req.Action], actor+" · "+req.ID)
	}
	return vols, linkErr
}

// Retain the row while offline so bookmarks, permissions and share IDs stay
// tied to this disk. The store hides disconnected paths from consumers.
func (s *Server) linkVolume(v syshelper.MediaVolume) error {
	if s.fsDB == nil {
		return errors.New("文件管理尚未就绪")
	}
	slug := "media-" + v.ID
	m, err := s.fsDB.GetMountBySlug(slug)
	if err != nil {
		return err
	}
	if m == nil {
		_, err = s.fsDB.CreateMount(v.Name, slug, v.MountPoint, !v.Writable)
		return err
	}
	if m.Path != v.MountPoint || m.Kind != "local" {
		return errors.New("挂载别名冲突")
	}
	if m.ReadOnly == v.Writable || m.Name != v.Name {
		_, err = s.fsDB.UpdateMountWithKind(m.ID, v.Name, slug, m.Kind, m.Path, "{}", !v.Writable)
	}
	return err
}
