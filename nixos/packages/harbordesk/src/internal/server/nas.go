package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

func (s *Server) handleNAS(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Demo {
		http.Error(w, "演示环境不操作主机", 403)
		return
	}
	action := strings.TrimPrefix(r.URL.Path, "/api/host/nas/")
	var out any
	var err error
	switch r.Method + " " + action {
	case "GET recycle", "POST recycle":
		out, err = s.recycle(r)
	case "GET insights", "POST verify":
		out, err = s.storageInsights(r)
	case "GET disks":
		out, err = s.diskTrends(r)
	case "POST sleep":
		var p struct {
			Device, Serial string
			Minutes        int
		}
		if err = nasBody(r, &p); err == nil {
			var ok bool
			err = s.hostMgr().helper.Call(r.Context(), "disks.sleep", s.hostActor(r), p, &ok)
			out = ok
		}
	case "GET resources", "POST stop":
		out, err = resourceSnapshot(r)
	case "GET containers", "GET docker-network", "POST probe", "GET docker-space":
		out, err = s.dockerOverview(r, action)
	case "POST qr":
		var req struct{ URL string }
		if err = nasBody(r, &req); err == nil && len(req.URL) <= 2048 && (strings.HasPrefix(req.URL, "https://") || strings.HasPrefix(req.URL, "http://")) {
			ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "qrencode", "-t", "PNG", "-s", "6", "-o", "-")
			cmd.Stdin = strings.NewReader(req.URL)
			var png bytes.Buffer
			cmd.Stdout = &png
			if err = cmd.Run(); err == nil {
				out = png.Bytes()
			}
		} else {
			err = errors.New("分享地址无效")
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, out)
}
func nasBody(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v)
}
