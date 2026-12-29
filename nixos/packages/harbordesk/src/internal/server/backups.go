package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"harbordesk/internal/syshelper"
	"harbordesk/internal/workspace"
)

type backupMetaCacheEntry struct {
	size    int64
	modTime int64
	label   string
}

var backupMetaCache struct {
	sync.Mutex
	entries map[string]backupMetaCacheEntry
}

func cachedBackupLabel(fullPath string, size, modTime int64) string {
	backupMetaCache.Lock()
	if backupMetaCache.entries == nil {
		backupMetaCache.entries = map[string]backupMetaCacheEntry{}
	}
	if e, ok := backupMetaCache.entries[fullPath]; ok && e.size == size && e.modTime == modTime {
		backupMetaCache.Unlock()
		return e.label
	}
	backupMetaCache.Unlock()

	label := "工作台配置（不含宿主机配置）"
	if raw, err := workspace.ReadSyshelperBundle(fullPath); err != nil {
		label = "备份异常（无法读取宿主机配置）"
	} else if len(raw) > 0 {
		var bundle syshelper.BackupBundle
		if json.Unmarshal(raw, &bundle) == nil && bundle.Format == syshelper.SyshelperBackupFormat {
			label = "工作台与宿主机配置"
		} else {
			label = "备份异常（宿主机配置无效）"
		}
	}
	backupMetaCache.Lock()
	if len(backupMetaCache.entries) > 512 {
		backupMetaCache.entries = map[string]backupMetaCacheEntry{}
	}
	backupMetaCache.entries[fullPath] = backupMetaCacheEntry{size: size, modTime: modTime, label: label}
	backupMetaCache.Unlock()
	return label
}

func (s *Server) workspaceBackups(w http.ResponseWriter, r *http.Request) {
	root := filepath.Join(s.cfg.DataDir, "backups", "workspace")
	id := r.PathValue("id")
	if id != "" {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed.String() != id {
			writeJSON(w, 400, map[string]string{"error": "备份 ID 无效"})
			return
		}
		filename := filepath.Join(root, id+".zip")
		if r.Method == "DELETE" {
			var payload struct {
				Confirm string `json:"confirm"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&payload); err != nil || payload.Confirm != "DELETE" {
				writeJSON(w, 400, map[string]string{"error": "请确认删除备份"})
				return
			}
			if err := os.Remove(filename); err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			backupMetaCache.Lock()
			delete(backupMetaCache.entries, filename)
			backupMetaCache.Unlock()
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		if r.Method != "GET" {
			w.Header().Set("Allow", "GET, DELETE")
			w.WriteHeader(405)
			return
		}
		linfo, lerr := os.Lstat(filename)
		if lerr != nil {
			writeJSON(w, 404, map[string]string{"error": "备份不存在"})
			return
		}
		if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
			writeJSON(w, 400, map[string]string{"error": "备份文件无效"})
			return
		}
		file, err := os.Open(filename)
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "备份不存在"})
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			writeJSON(w, 400, map[string]string{"error": "备份文件无效"})
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="harbordesk-%s.zip"`, id))
		http.ServeContent(w, r, info.Name(), info.ModTime(), file)
		return
	}
	if r.Method == "GET" {
		entries, err := os.ReadDir(root)
		if err != nil {
			if os.IsNotExist(err) {
				writeJSON(w, 200, []any{})
				return
			}
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		type backup struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Size      int64  `json:"size"`
			CreatedAt string `json:"createdAt"`
		}
		items := []backup{}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".zip") {
				continue
			}
			id := strings.TrimSuffix(entry.Name(), ".zip")
			if _, err := uuid.Parse(id); err != nil {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			label := cachedBackupLabel(filepath.Join(root, entry.Name()), info.Size(), info.ModTime().UnixNano())
			items = append(items, backup{id, label, info.Size(), info.ModTime().UTC().Format(time.RFC3339Nano)})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt > items[j].CreatedAt })
		writeJSON(w, 200, items)
		return
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
		return
	}
	user, ok := s.workspaceUser(w, r)
	if !ok {
		return
	}
	if s.spApp == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "容器引擎未就绪"})
		return
	}
	id = uuid.NewString()
	task := s.fsServer.Tasks.Start(user.ID, "workspace-backup", "备份工作台配置", "账号、挂载、容器与托管栈配置", func(ctx context.Context, update func(int64, int64)) error {
		var syshelperBundle []byte
		if hm := s.hostMgr(); hm != nil && hm.helper != nil && hm.helper.SocketExists() {
			var raw json.RawMessage
			if err := hm.helper.Call(ctx, "backup.export", user.Username, nil, &raw); err != nil {
				return fmt.Errorf("导出宿主机配置失败：%w", err)
			}
			var bundle syshelper.BackupBundle
			if json.Unmarshal(raw, &bundle) != nil || bundle.Format != syshelper.SyshelperBackupFormat {
				return fmt.Errorf("宿主机配置无效")
			}
			syshelperBundle = raw
		}
		recovery := s.recoveryManifest(ctx)
		if os.Getenv("HD_RECOVERY") != "" {
			if len(recovery) == 0 {
				return fmt.Errorf("NAS 恢复清单无效")
			}
			if len(syshelperBundle) == 0 {
				return fmt.Errorf("宿主机助手不可用，无法创建完整备份")
			}
		}
		return s.spApp.WithWorkspaceSnapshot(func() error {
			return workspace.CreateBackupWithOptions(ctx, s.fsDB.SQL, s.cfg.DataDir, s.cfg.StacksDir, filepath.Join(root, id+".zip"), workspace.BackupOptions{
				SyshelperBundle: syshelperBundle, Recovery: recovery,
			})
		})
	})
	writeJSON(w, 202, map[string]any{"id": id, "task": map[string]any{"id": "task:" + task.ID, "status": task.Status}})
}
