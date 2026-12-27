package server

import (
	"context"
	"database/sql"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	metricsHistoryIntervalSec  = 60
	metricsHistoryRetentionSec = 30 * 24 * 3600
	metricsHistoryMaxRows      = 45000
	metricsHistoryStartDelay   = 2 * time.Second
)

type MetricsHistoryPoint struct {
	At        int64    `json:"at"`
	CPUPct    float64  `json:"cpuPct"`
	MemPct    float64  `json:"memPct"`
	Load1     float64  `json:"load1"`
	CPUTempC  *float64 `json:"cpuTempC"`
	DiskTempC *float64 `json:"diskTempC"`
	Fan1RPM   *int     `json:"fan1Rpm"`
	Fan2RPM   *int     `json:"fan2Rpm"`
}

type MetricsHistoryResponse struct {
	Hours       int                   `json:"hours"`
	IntervalSec int                   `json:"intervalSec"`
	Points      []MetricsHistoryPoint `json:"points"`
}

type cpuSampleState struct {
	mu      sync.Mutex
	hasPrev bool
	idle    uint64
	total   uint64
}

func (c *cpuSampleState) sampleFromProcStat(content string) float64 {
	idle, total, ok := parseProcStatCPU(content)
	if !ok {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasPrev || total <= c.total || idle < c.idle {
		c.idle = idle
		c.total = total
		c.hasPrev = true
		return 0
	}
	dTotal := total - c.total
	dIdle := idle - c.idle
	c.idle = idle
	c.total = total
	if dTotal == 0 {
		return 0
	}
	busy := float64(dTotal-dIdle) * 100.0 / float64(dTotal)
	if busy < 0 {
		busy = 0
	} else if busy > 100 {
		busy = 100
	}
	return round1(busy)
}

func parseProcStatCPU(content string) (idle, total uint64, ok bool) {
	for _, line := range strings.Split(content, "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return 0, 0, false
		}
		var nums []uint64
		for _, f := range fields[1:] {
			v, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				return 0, 0, false
			}
			nums = append(nums, v)
			total += v
		}
		idle = nums[3]
		if len(nums) >= 5 {
			idle += nums[4] // iowait
		}
		return idle, total, total > 0
	}
	return 0, 0, false
}

func parseProcMemPct(content string) float64 {
	var total, available, memFree, buffers, cached uint64
	var hasTotal, hasAvailable bool
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSuffix(fields[0], ":") {
		case "MemTotal":
			total, hasTotal = val, true
		case "MemAvailable":
			available, hasAvailable = val, true
		case "MemFree":
			memFree = val
		case "Buffers":
			buffers = val
		case "Cached":
			cached = val
		}
	}
	if !hasTotal || total == 0 {
		return 0
	}
	if !hasAvailable {
		available = memFree + buffers + cached
	}
	if available >= total {
		return 0
	}
	return round1(float64(total-available) * 100.0 / float64(total))
}

func parseProcLoad1(content string) float64 {
	fields := strings.Fields(strings.TrimSpace(content))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return round2(v)
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

func initMetricsHistorySchema(db *sql.DB) error {
	if db == nil {
		return nil
	}
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS volume_samples(mount INTEGER,day INTEGER,used INTEGER,dirs TEXT,PRIMARY KEY(mount,day));
CREATE TABLE IF NOT EXISTS disk_samples (ts INTEGER, identity TEXT, sample TEXT, PRIMARY KEY(ts,identity));
CREATE TABLE IF NOT EXISTS system_metrics_history (
  ts INTEGER PRIMARY KEY,
  cpu_pct REAL NOT NULL,
  mem_pct REAL NOT NULL,
  load1 REAL NOT NULL DEFAULT 0,
  cpu_temp_c REAL,
  disk_temp_c REAL,
  fan1_rpm INTEGER,
  fan2_rpm INTEGER
);`)
	return err
}

func extractMetricsSensors(hw HardwareInfo) (cpuTempC, diskTempC *float64, fan1RPM, fan2RPM *int) {
	if hw.CPUTempC != nil {
		v := round1(*hw.CPUTempC)
		cpuTempC = &v
	}
	for _, d := range hw.Disks {
		if d.TempC == nil {
			continue
		}
		v := round1(*d.TempC)
		if diskTempC == nil || v > *diskTempC {
			diskTempC = &v
		}
	}
	if len(hw.Fans) > 0 {
		v := hw.Fans[0].RPM
		fan1RPM = &v
	}
	if len(hw.Fans) > 1 {
		v := hw.Fans[1].RPM
		fan2RPM = &v
	}
	return cpuTempC, diskTempC, fan1RPM, fan2RPM
}

func recordMetricsPoint(ctx context.Context, db *sql.DB, p MetricsHistoryPoint) error {
	if db == nil {
		return nil
	}
	var cpuTemp, diskTemp sql.NullFloat64
	var fan1, fan2 sql.NullInt64
	if p.CPUTempC != nil {
		cpuTemp = sql.NullFloat64{Float64: *p.CPUTempC, Valid: true}
	}
	if p.DiskTempC != nil {
		diskTemp = sql.NullFloat64{Float64: *p.DiskTempC, Valid: true}
	}
	if p.Fan1RPM != nil {
		fan1 = sql.NullInt64{Int64: int64(*p.Fan1RPM), Valid: true}
	}
	if p.Fan2RPM != nil {
		fan2 = sql.NullInt64{Int64: int64(*p.Fan2RPM), Valid: true}
	}

	if _, err := db.ExecContext(ctx, `
INSERT OR REPLACE INTO system_metrics_history (ts, cpu_pct, mem_pct, load1, cpu_temp_c, disk_temp_c, fan1_rpm, fan2_rpm)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		p.At, p.CPUPct, p.MemPct, p.Load1, cpuTemp, diskTemp, fan1, fan2,
	); err != nil {
		return err
	}

	cutoff := p.At - metricsHistoryRetentionSec
	if _, err := db.ExecContext(ctx, `DELETE FROM system_metrics_history WHERE ts < ?`, cutoff); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `
DELETE FROM system_metrics_history
WHERE ts <= (SELECT ts FROM system_metrics_history ORDER BY ts DESC LIMIT 1 OFFSET ?)`,
		metricsHistoryMaxRows,
	); err != nil {
		return err
	}
	return nil
}

func queryMetricsHistory(ctx context.Context, db *sql.DB, hours int, now time.Time) ([]MetricsHistoryPoint, error) {
	points := []MetricsHistoryPoint{}
	if db == nil {
		return points, nil
	}
	hours = clampMetricsHours(hours)
	cutoff := now.Unix() - int64(hours)*3600
	interval := historyInterval(hours)
	rows, err := db.QueryContext(ctx, `
SELECT ts, cpu_pct, mem_pct, load1, cpu_temp_c, disk_temp_c, fan1_rpm, fan2_rpm
FROM system_metrics_history
WHERE ts IN (SELECT max(ts) FROM system_metrics_history WHERE ts >= ? GROUP BY ts / ?)
ORDER BY ts ASC`, cutoff, interval)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var p MetricsHistoryPoint
		var cpuTemp, diskTemp sql.NullFloat64
		var fan1, fan2 sql.NullInt64
		if err := rows.Scan(&p.At, &p.CPUPct, &p.MemPct, &p.Load1, &cpuTemp, &diskTemp, &fan1, &fan2); err != nil {
			return nil, err
		}
		if cpuTemp.Valid {
			v := cpuTemp.Float64
			p.CPUTempC = &v
		}
		if diskTemp.Valid {
			v := diskTemp.Float64
			p.DiskTempC = &v
		}
		if fan1.Valid {
			v := int(fan1.Int64)
			p.Fan1RPM = &v
		}
		if fan2.Valid {
			v := int(fan2.Int64)
			p.Fan2RPM = &v
		}
		points = append(points, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return points, nil
}

func historyInterval(hours int) int {
	if hours == 720 {
		return 3600
	}
	if hours == 168 {
		return 900
	}
	return 60
}
func clampMetricsHours(hours int) int {
	if hours < 1 {
		return 1
	}
	if hours == 168 || hours == 720 {
		return hours
	}
	if hours > 24 {
		return 24
	}
	return hours
}

func parseMetricsHoursParam(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 24
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 24
	}
	return clampMetricsHours(n)
}

func (s *Server) collectMetricsPoint(ctx context.Context, now time.Time) MetricsHistoryPoint {
	var cpuPct, memPct, load1 float64
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		cpuPct = s.metricsCPU.sampleFromProcStat(string(raw))
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		memPct = parseProcMemPct(string(raw))
	}
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		load1 = parseProcLoad1(string(raw))
	}
	cpuTemp, diskTemp, fan1, fan2 := extractMetricsSensors(collectHardware(ctx))
	return MetricsHistoryPoint{
		At:        now.Unix(),
		CPUPct:    cpuPct,
		MemPct:    memPct,
		Load1:     load1,
		CPUTempC:  cpuTemp,
		DiskTempC: diskTemp,
		Fan1RPM:   fan1,
		Fan2RPM:   fan2,
	}
}

func (s *Server) initMetricsHistory() error {
	if s.fsDB == nil || s.fsDB.SQL == nil {
		return nil
	}
	return initMetricsHistorySchema(s.fsDB.SQL)
}

func (s *Server) runMetricsRecorder(ctx context.Context) {
	if s.fsDB == nil || s.fsDB.SQL == nil {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(metricsHistoryStartDelay):
	}
	// Seed initial /proc/stat baseline and take a short sample so the very first
	// recorded point reflects live CPU usage instead of always being 0.
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		s.metricsCPU.sampleFromProcStat(string(raw))
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	_ = recordMetricsPoint(ctx, s.fsDB.SQL, s.collectMetricsPoint(ctx, time.Now()))
	s.recordDisks(ctx)

	ticker := time.NewTicker(metricsHistoryIntervalSec * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			_ = recordMetricsPoint(ctx, s.fsDB.SQL, s.collectMetricsPoint(ctx, now))
			if now.Minute()%15 == 0 {
				s.recordDisks(ctx)
			}
		}
	}
}

func demoMetricsHistory(hours int, now time.Time) []MetricsHistoryPoint {
	count := hours * 3600 / historyInterval(hours)
	points := make([]MetricsHistoryPoint, 0, count)
	start := now.Unix() - int64(hours)*3600
	for i := 0; i < count; i++ {
		t := start + int64(i)*int64(historyInterval(hours))
		wave := math.Sin(float64(i) / 18.0)
		cpu := round1(14 + 8*wave)
		mem := round1(42 + 4*math.Cos(float64(i)/30.0))
		load := round2(0.45 + 0.25*math.Abs(wave))
		cpuTemp := round1(43 + 5*wave)
		diskTemp := round1(33 + 2*wave)
		f1 := int(1250 + 250*wave)
		f2 := int(940 + 140*wave)
		points = append(points, MetricsHistoryPoint{
			At:        t,
			CPUPct:    cpu,
			MemPct:    mem,
			Load1:     load,
			CPUTempC:  &cpuTemp,
			DiskTempC: &diskTemp,
			Fan1RPM:   &f1,
			Fan2RPM:   &f2,
		})
	}
	return points
}

func (s *Server) handleMetricsHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
		return
	}
	hours := parseMetricsHoursParam(r.URL.Query().Get("hours"))
	now := time.Now()
	if s.cfg.Demo {
		writeJSON(w, http.StatusOK, MetricsHistoryResponse{
			Hours:       hours,
			IntervalSec: historyInterval(hours),
			Points:      demoMetricsHistory(hours, now),
		})
		return
	}
	if s.fsDB == nil || s.fsDB.SQL == nil {
		writeJSON(w, http.StatusOK, MetricsHistoryResponse{
			Hours:       hours,
			IntervalSec: historyInterval(hours),
			Points:      []MetricsHistoryPoint{},
		})
		return
	}
	points, err := queryMetricsHistory(r.Context(), s.fsDB.SQL, hours, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, MetricsHistoryResponse{
		Hours:       hours,
		IntervalSec: historyInterval(hours),
		Points:      points,
	})
}
