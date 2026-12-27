package server

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"harbordesk/internal/workspace"
)

const maxAvatarBytes = 2 * 1024 * 1024 // 2 MiB

type avatarEntry struct {
	MIME      string `json:"mime"`
	Data      string `json:"data"`
	UpdatedAt string `json:"updatedAt"`
}

type avatarStore struct {
	mu    sync.Mutex
	db    *sql.DB
	doc   *workspace.Document
	items map[string]avatarEntry
}

func newAvatarStore(doc *workspace.Document) (*avatarStore, error) {
	return newAvatarStoreSQL(nil, doc)
}

func newAvatarStoreSQL(db *sql.DB, doc *workspace.Document) (*avatarStore, error) {
	as := &avatarStore{
		db:    db,
		doc:   doc,
		items: map[string]avatarEntry{},
	}
	if db != nil {
		if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS user_avatars (
			user_id TEXT PRIMARY KEY,
			mime TEXT NOT NULL,
			data TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`); err != nil {
			return nil, err
		}
		rows, err := db.Query(`SELECT user_id, mime, data, updated_at FROM user_avatars`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var uid string
			var e avatarEntry
			if err := rows.Scan(&uid, &e.MIME, &e.Data, &e.UpdatedAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			as.items[uid] = e
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if len(as.items) == 0 && doc != nil {
			raw, err := doc.Load()
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			if len(raw) > 0 {
				var legacy map[string]avatarEntry
				if err := json.Unmarshal(raw, &legacy); err != nil {
					return nil, err
				}
				if len(legacy) > 0 {
					tx, err := db.Begin()
					if err != nil {
						return nil, err
					}
					for uid, e := range legacy {
						if uid == "" || e.Data == "" {
							continue
						}
						if _, err := tx.Exec(`INSERT OR REPLACE INTO user_avatars(user_id, mime, data, updated_at) VALUES (?, ?, ?, ?)`, uid, e.MIME, e.Data, e.UpdatedAt); err != nil {
							_ = tx.Rollback()
							return nil, err
						}
						as.items[uid] = e
					}
					if err := tx.Commit(); err != nil {
						return nil, err
					}
				}
			}
		}
		return as, nil
	}
	if doc != nil {
		raw, err := doc.Load()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &as.items); err != nil {
				return nil, err
			}
			if as.items == nil {
				as.items = map[string]avatarEntry{}
			}
		}
	}
	return as, nil
}

func (as *avatarStore) saveLocked() error {
	if as.doc == nil {
		return nil
	}
	data, err := json.Marshal(as.items)
	if err != nil {
		return err
	}
	return as.doc.Save(data)
}

func (as *avatarStore) upsertLocked(userID string, entry avatarEntry) error {
	if as.db != nil {
		_, err := as.db.Exec(`INSERT INTO user_avatars(user_id, mime, data, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(user_id) DO UPDATE SET mime=excluded.mime, data=excluded.data, updated_at=excluded.updated_at`,
			userID, entry.MIME, entry.Data, entry.UpdatedAt)
		return err
	}
	return as.saveLocked()
}

func (as *avatarStore) deleteLocked(userID string) error {
	if as.db != nil {
		_, err := as.db.Exec(`DELETE FROM user_avatars WHERE user_id = ?`, userID)
		return err
	}
	return as.saveLocked()
}

func allowedAvatarMIME(data []byte) (string, bool) {
	ct := http.DetectContentType(data)
	switch ct {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return ct, true
	default:
		return "", false
	}
}

func (s *Server) workspaceAvatar(w http.ResponseWriter, r *http.Request) {
	if s.avatars == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "头像服务未就绪"})
		return
	}
	user, ok := s.workspaceUser(w, r)
	if !ok {
		return
	}
	targetID := r.PathValue("id")
	if targetID != "" && r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
		return
	}
	if targetID == "" {
		targetID = strconv.FormatInt(user.ID, 10)
	}

	switch r.Method {
	case http.MethodGet:
		selfID := strconv.FormatInt(user.ID, 10)
		if targetID != selfID && user.Role != "admin" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "无权查看其他用户头像"})
			return
		}
		s.avatars.mu.Lock()
		entry, exists := s.avatars.items[targetID]
		s.avatars.mu.Unlock()
		if !exists || entry.Data == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, err := base64.StdEncoding.DecodeString(entry.Data)
		if err != nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", entry.MIME)
		w.Header().Set("Cache-Control", "private, max-age=300")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)

	case http.MethodPost:
		var raw []byte
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		if strings.HasPrefix(ct, "multipart/form-data") {
			r.Body = http.MaxBytesReader(w, r.Body, maxAvatarBytes+128*1024)
			if err := r.ParseMultipartForm(maxAvatarBytes + 64*1024); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "上传内容过大或格式无效"})
				return
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择头像图片"})
				return
			}
			defer f.Close()
			var readErr error
			raw, readErr = io.ReadAll(io.LimitReader(f, maxAvatarBytes+1))
			if readErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取图片失败"})
				return
			}
		} else {
			var req struct {
				DataURL string `json:"dataUrl"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAvatarBytes*2)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式无效"})
				return
			}
			idx := strings.Index(req.DataURL, ",")
			if idx < 0 || !strings.HasPrefix(req.DataURL, "data:image/") {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅支持 PNG / JPEG / WebP / GIF 图片"})
				return
			}
			var decErr error
			raw, decErr = base64.StdEncoding.DecodeString(req.DataURL[idx+1:])
			if decErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "图片编码无效"})
				return
			}
		}

		if len(raw) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "图片内容为空"})
			return
		}
		if len(raw) > maxAvatarBytes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "头像图片不能超过 2 MB"})
			return
		}
		mime, valid := allowedAvatarMIME(raw)
		if !valid {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅支持 PNG / JPEG / WebP / GIF 图片"})
			return
		}

		updatedAt := time.Now().UTC().Format(time.RFC3339Nano)
		entry := avatarEntry{
			MIME:      mime,
			Data:      base64.StdEncoding.EncodeToString(raw),
			UpdatedAt: updatedAt,
		}
		s.avatars.mu.Lock()
		prev, hadPrev := s.avatars.items[targetID]
		s.avatars.items[targetID] = entry
		err := s.avatars.upsertLocked(targetID, entry)
		if err != nil {
			if hadPrev {
				s.avatars.items[targetID] = prev
			} else {
				delete(s.avatars.items, targetID)
			}
		}
		s.avatars.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"updatedAt": updatedAt,
			"mime":      mime,
		})

	case http.MethodDelete:
		s.avatars.mu.Lock()
		prev, hadPrev := s.avatars.items[targetID]
		delete(s.avatars.items, targetID)
		err := s.avatars.deleteLocked(targetID)
		if err != nil && hadPrev {
			s.avatars.items[targetID] = prev
		}
		s.avatars.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
	}
}
