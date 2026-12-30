package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"harbordesk/internal/syshelper"
	"net/http"
	"path"
	"strconv"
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
func diskSampleIdentity(d syshelper.DiskDevice) string {
	if d.Serial != "" {
		return d.Model + "/" + d.Serial
	}
	return d.Model + "/" + d.Serial + "/" + d.Path
}

func (s *Server) recordDisks(ctx context.Context) {
	if s.cfg.Demo || !s.hostMgr().helper.SocketExists() {
		return
	}
	var ov syshelper.DiskOverview
	if s.hostMgr().helper.Call(ctx, "disks.overview", "metrics", nil, &ov) != nil {
		s.recordDisksFail()
		return
	}
	now := time.Now()
	nowUnix := now.Unix()
	db := s.fsDB.SQL
	writeOK := true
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
		if _, err := db.ExecContext(ctx, "INSERT OR REPLACE INTO disk_samples VALUES(?,?,?)", nowUnix, diskSampleIdentity(d), string(b)); err != nil {
			writeOK = false
		}
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM disk_samples WHERE ts<?", nowUnix-metricsHistoryRetentionSec); err != nil {
		writeOK = false
	}
	if writeOK {
		s.recordDisksOK(now)
	} else {
		s.recordDisksFail()
	}
}
func parseDiskTrendsCutoff(r *http.Request, now time.Time) int64 {
	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("hours")); raw != "" {
		if h, err := strconv.Atoi(raw); err == nil {
			maxHours := metricsHistoryRetentionSec / 3600
			if h < 1 {
				h = 1
			} else if h > maxHours {
				h = maxHours
			}
			return now.Unix() - int64(h)*3600
		}
	}
	if raw := strings.TrimSpace(q.Get("days")); raw != "" {
		if d, err := strconv.Atoi(raw); err == nil {
			maxDays := metricsHistoryRetentionSec / 86400
			if d < 1 {
				d = 1
			} else if d > maxDays {
				d = maxDays
			}
			return now.Unix() - int64(d)*86400
		}
	}
	return 0
}

func (s *Server) diskTrends(r *http.Request) (any, error) {
	var ov syshelper.DiskOverview
	if e := s.hostMgr().helper.Call(r.Context(), "disks.overview", s.hostActor(r), nil, &ov); e != nil {
		return nil, e
	}
	cutoff := parseDiskTrendsCutoff(r, time.Now())
	type point struct {
		At     int64           `json:"at"`
		Sample json.RawMessage `json:"sample"`
	}
	queryIdentity := func(identity string) ([]point, error) {
		var rows *sql.Rows
		var e error
		if cutoff > 0 {
			rows, e = s.fsDB.Reader().QueryContext(r.Context(), "SELECT ts,sample FROM disk_samples WHERE identity=? AND ts >= ? ORDER BY ts", identity, cutoff)
		} else {
			rows, e = s.fsDB.Reader().QueryContext(r.Context(), "SELECT ts,sample FROM disk_samples WHERE identity=? ORDER BY ts", identity)
		}
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		var pts []point
		for rows.Next() {
			var p point
			var b string
			if e = rows.Scan(&p.At, &b); e != nil {
				return nil, e
			}
			p.Sample = json.RawMessage(b)
			pts = append(pts, p)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return pts, nil
	}
	series := map[string][]point{}
	for _, d := range ov.Disks {
		id := diskSampleIdentity(d)
		pts, err := queryIdentity(id)
		if err != nil {
			return nil, err
		}
		if len(pts) == 0 && d.Serial != "" {
			legacyID := d.Model + "/" + d.Serial + "/" + d.Path
			if pts, err = queryIdentity(legacyID); err != nil {
				return nil, err
			}
		}
		if len(pts) > 0 {
			series[d.Path] = pts
		}
	}
	return map[string]any{"disks": ov.Disks, "series": series}, nil
}
