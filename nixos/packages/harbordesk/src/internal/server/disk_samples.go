package server

import (
	"context"
	"encoding/json"
	"harbordesk/internal/syshelper"
	"net/http"
	"path"
	"strings"
	"time"
)

func (s *Server) sleepingMounts(ctx context.Context) []string {
	if s.cfg.Demo || !s.hostMgr().helper.SocketExists() {
		return nil
	}
	var ov syshelper.DiskOverview
	if s.hostMgr().helper.Call(ctx, "disks.overview", "index", nil, &ov) != nil {
		return nil
	}
	seen := map[string]bool{}
	var paths []string
	addPath := func(mp string) {
		mp = path.Clean(strings.TrimSpace(mp))
		if mp == "" || mp == "." || mp == "/" || seen[mp] {
			return
		}
		seen[mp] = true
		paths = append(paths, mp)
	}
	for _, d := range ov.Disks {
		// Give a configured drive an idle window longer than the 10-minute index interval.
		// Never trigger a scan of a drive already in standby.
		if d.Standby || (d.SleepMinutes != nil && *d.SleepMinutes > 0 && (time.Now().Hour()%4 != 0 || time.Now().Minute() >= 10)) {
			for _, p := range d.Partitions {
				if p.MountPoint != "" {
					addPath(p.MountPoint)
				}
			}
		}
	}
	// Also skip MergerFS pools whose branches overlap any sleeping/standby disk mount,
	// so scanning the union mount does not wake underlying HDDs.
	for _, pool := range ov.MergerFSPools {
		if pool.MountPoint == "" {
			continue
		}
		for _, br := range pool.Branches {
			cleanBr := path.Clean(strings.TrimSpace(br))
			for _, sp := range paths {
				if cleanBr == sp || strings.HasPrefix(cleanBr, sp+"/") || strings.HasPrefix(sp, cleanBr+"/") {
					addPath(pool.MountPoint)
					break
				}
			}
		}
	}
	return paths
}
func (s *Server) recordDisks(ctx context.Context) {
	if s.cfg.Demo || !s.hostMgr().helper.SocketExists() {
		return
	}
	var ov syshelper.DiskOverview
	if s.hostMgr().helper.Call(ctx, "disks.overview", "metrics", nil, &ov) != nil {
		return
	}
	now := time.Now().Unix()
	db := s.fsDB.SQL
	for _, d := range ov.Disks {
		if d.Smart == nil {
			continue
		}
		detail := *d.Smart
		detail.Attributes = nil
		detail.Tests = nil
		b, e := json.Marshal(detail)
		if e != nil {
			continue
		}
		_, _ = db.ExecContext(ctx, "INSERT OR REPLACE INTO disk_samples VALUES(?,?,?)", now, d.Model+"/"+d.Serial+"/"+d.Path, string(b))
	}
	_, _ = db.ExecContext(ctx, "DELETE FROM disk_samples WHERE ts<?", now-metricsHistoryRetentionSec)
}
func (s *Server) diskTrends(r *http.Request) (any, error) {
	var ov syshelper.DiskOverview
	if e := s.hostMgr().helper.Call(r.Context(), "disks.overview", s.hostActor(r), nil, &ov); e != nil {
		return nil, e
	}
	type point struct {
		At     int64           `json:"at"`
		Sample json.RawMessage `json:"sample"`
	}
	series := map[string][]point{}
	for _, d := range ov.Disks {
		rows, e := s.fsDB.Reader().QueryContext(r.Context(), "SELECT ts,sample FROM disk_samples WHERE identity=? ORDER BY ts", d.Model+"/"+d.Serial+"/"+d.Path)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var p point
			var b string
			if e = rows.Scan(&p.At, &b); e != nil {
				rows.Close()
				return nil, e
			}
			p.Sample = json.RawMessage(b)
			series[d.Path] = append(series[d.Path], p)
		}
		rows.Close()
		if rows.Err() != nil {
			return nil, rows.Err()
		}
	}
	return map[string]any{"disks": ov.Disks, "series": series}, nil
}
