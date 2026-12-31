package server

import (
	"context"
	"database/sql"
	"log"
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
	metricsFlushBatchSize      = 5
	metricsMaxBufferPoints     = 1440
	metricsPruneIntervalSec    = 3600
)

type MetricsHistoryPoint struct {
	At           int64    `json:"at"`
	CPUPct       float64  `json:"cpuPct"`
	MemPct       float64  `json:"memPct"`
	Load1        float64  `json:"load1"`
	CPUTempC     *float64 `json:"cpuTempC"`
	DiskTempC    *float64 `json:"diskTempC"`
	Fan1RPM      *int     `json:"fan1Rpm"`
	Fan2RPM      *int     `json:"fan2Rpm"`
	NetRxBps     *int64   `json:"netRxBps"`
	NetTxBps     *int64   `json:"netTxBps"`
	DiskReadBps  *int64   `json:"diskReadBps"`
	DiskWriteBps *int64   `json:"diskWriteBps"`
	DiskIOPS     *int64   `json:"diskIops"`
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

func isVirtualNetName(name string) bool {
	if name == "" || name == "lo" || strings.Contains(name, ".") {
		return true
	}
	for _, prefix := range []string{
		"veth", "docker", "br-", "shim-", "cni", "flannel", "virbr",
		"bond", "tun", "tap", "wg", "tailscale", "zt", "vxlan",
		"podman", "kube", "cali", "dummy", "sit", "ip6tnl",
	} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

type netDevCounter struct {
	rx int64
	tx int64
}

type diskDevCounter struct {
	read  int64
	write int64
	iops  int64
}

func parseProcNetDevMap(content string, isPhysicalNet func(string) bool) map[string]netDevCounter {
	out := make(map[string]netDevCounter)
	for _, line := range strings.Split(content, "\n") {
		rawName, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name := strings.TrimSpace(rawName)
		if name == "" || isVirtualNetName(name) {
			continue
		}
		if isPhysicalNet != nil && !isPhysicalNet(name) {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 16 {
			continue
		}
		r, errR := strconv.ParseInt(f[0], 10, 64)
		t, errT := strconv.ParseInt(f[8], 10, 64)
		if errR != nil || errT != nil || r < 0 || t < 0 {
			continue
		}
		out[name] = netDevCounter{rx: r, tx: t}
	}
	return out
}

func parseProcDiskstatsMap(content string, isBlockDevice func(string) bool) map[string]diskDevCounter {
	out := make(map[string]diskDevCounter)
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 14 || !isPhysicalDiskName(f[2]) {
			continue
		}
		if isBlockDevice != nil && !isBlockDevice(f[2]) {
			continue
		}
		reads, err1 := strconv.ParseInt(f[3], 10, 64)
		readSectors, err2 := strconv.ParseInt(f[5], 10, 64)
		writes, err3 := strconv.ParseInt(f[7], 10, 64)
		writeSectors, err4 := strconv.ParseInt(f[9], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || reads < 0 || readSectors < 0 || writes < 0 || writeSectors < 0 {
			continue
		}
		out[f[2]] = diskDevCounter{
			read:  readSectors * 512,
			write: writeSectors * 512,
			iops:  reads + writes,
		}
	}
	return out
}

type ioCounterSnapshot struct {
	at   time.Time
	net  map[string]netDevCounter
	disk map[string]diskDevCounter
}

type ioSampleState struct {
	mu      sync.Mutex
	hasPrev bool
	prev    ioCounterSnapshot
}

func (st *ioSampleState) sample(now time.Time, netContent, diskContent string, isBlockDevice, isPhysicalNet func(string) bool) (netRxBps, netTxBps, diskReadBps, diskWriteBps, diskIOPS *int64) {
	cur := ioCounterSnapshot{
		at:   now,
		net:  parseProcNetDevMap(netContent, isPhysicalNet),
		disk: parseProcDiskstatsMap(diskContent, isBlockDevice),
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.hasPrev {
		st.prev = cur
		st.hasPrev = true
		return nil, nil, nil, nil, nil
	}
	elapsed := now.Sub(st.prev.at).Seconds()
	prev := st.prev
	st.prev = cur
	if elapsed <= 0 {
		return nil, nil, nil, nil, nil
	}

	var rxDelta, txDelta int64
	var hasNetDelta bool
	for name, c := range cur.net {
		p, ok := prev.net[name]
		if !ok || c.rx < p.rx || c.tx < p.tx {
			continue
		}
		rxDelta += c.rx - p.rx
		txDelta += c.tx - p.tx
		hasNetDelta = true
	}
	if hasNetDelta {
		vRx := max(int64(float64(rxDelta)/elapsed), 0)
		vTx := max(int64(float64(txDelta)/elapsed), 0)
		netRxBps, netTxBps = &vRx, &vTx
	}

	var rdDelta, wrDelta, iopsDelta int64
	var hasDiskDelta bool
	for name, c := range cur.disk {
		p, ok := prev.disk[name]
		if !ok || c.read < p.read || c.write < p.write || c.iops < p.iops {
			continue
		}
		rdDelta += c.read - p.read
		wrDelta += c.write - p.write
		iopsDelta += c.iops - p.iops
		hasDiskDelta = true
	}
	if hasDiskDelta {
		vRd := max(int64(float64(rdDelta)/elapsed), 0)
		vWr := max(int64(float64(wrDelta)/elapsed), 0)
		vIops := max(int64(float64(iopsDelta)/elapsed), 0)
		diskReadBps, diskWriteBps, diskIOPS = &vRd, &vWr, &vIops
	}
	return netRxBps, netTxBps, diskReadBps, diskWriteBps, diskIOPS
}

func initMetricsHistorySchema(db *sql.DB) error {
	if db == nil {
		return nil
	}
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS volume_samples(mount INTEGER,day INTEGER,used INTEGER,dirs TEXT,PRIMARY KEY(mount,day));
CREATE TABLE IF NOT EXISTS disk_samples (ts INTEGER, identity TEXT, sample TEXT, PRIMARY KEY(ts,identity));
CREATE INDEX IF NOT EXISTS idx_disk_samples_identity_ts ON disk_samples(identity, ts);
CREATE TABLE IF NOT EXISTS system_metrics_history (
  ts INTEGER PRIMARY KEY,
  cpu_pct REAL NOT NULL,
  mem_pct REAL NOT NULL,
  load1 REAL NOT NULL DEFAULT 0,
  cpu_temp_c REAL,
  disk_temp_c REAL,
  fan1_rpm INTEGER,
  fan2_rpm INTEGER,
  net_rx_bps INTEGER,
  net_tx_bps INTEGER,
  disk_read_bps INTEGER,
  disk_write_bps INTEGER,
  disk_iops INTEGER
);`); err != nil {
		return err
	}
	// Migrate pre-existing tables without dropping stored history.
	rows, err := db.Query(`PRAGMA table_info(system_metrics_history)`)
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, col := range []struct {
		name string
		typ  string
	}{
		{"net_rx_bps", "INTEGER"},
		{"net_tx_bps", "INTEGER"},
		{"disk_read_bps", "INTEGER"},
		{"disk_write_bps", "INTEGER"},
		{"disk_iops", "INTEGER"},
	} {
		if existing[col.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE system_metrics_history ADD COLUMN ` + col.name + ` ` + col.typ); err != nil {
			return err
		}
	}
	return nil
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

func recordMetricsBatch(ctx context.Context, db *sql.DB, points []MetricsHistoryPoint, prune bool) error {
	if db == nil || len(points) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
INSERT OR REPLACE INTO system_metrics_history (
  ts, cpu_pct, mem_pct, load1, cpu_temp_c, disk_temp_c, fan1_rpm, fan2_rpm,
  net_rx_bps, net_tx_bps, disk_read_bps, disk_write_bps, disk_iops
)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	nullInt64 := func(p *int64) sql.NullInt64 {
		if p == nil {
			return sql.NullInt64{}
		}
		return sql.NullInt64{Int64: *p, Valid: true}
	}

	var latestAt int64
	for _, p := range points {
		if p.At > latestAt {
			latestAt = p.At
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
		if _, err := stmt.ExecContext(
			ctx,
			p.At, p.CPUPct, p.MemPct, p.Load1, cpuTemp, diskTemp, fan1, fan2,
			nullInt64(p.NetRxBps), nullInt64(p.NetTxBps),
			nullInt64(p.DiskReadBps), nullInt64(p.DiskWriteBps), nullInt64(p.DiskIOPS),
		); err != nil {
			return err
		}
	}

	if prune && latestAt > 0 {
		cutoff := latestAt - metricsHistoryRetentionSec
		if _, err := tx.ExecContext(ctx, `DELETE FROM system_metrics_history WHERE ts < ?`, cutoff); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
DELETE FROM system_metrics_history
WHERE ts <= (SELECT ts FROM system_metrics_history ORDER BY ts DESC LIMIT 1 OFFSET ?)`,
			metricsHistoryMaxRows,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func recordMetricsPoint(ctx context.Context, db *sql.DB, p MetricsHistoryPoint) error {
	return recordMetricsBatch(ctx, db, []MetricsHistoryPoint{p}, true)
}

func queryMetricsHistory(ctx context.Context, db *sql.DB, hours int, now time.Time) ([]MetricsHistoryPoint, error) {
	points := []MetricsHistoryPoint{}
	if db == nil {
		return points, nil
	}
	hours = clampMetricsHours(hours)
	cutoff := now.Unix() - int64(hours)*3600
	interval := historyInterval(hours)
	var rows *sql.Rows
	var err error
	if interval > 60 {
		rows, err = db.QueryContext(ctx, `
SELECT MAX(ts),
       ROUND(AVG(cpu_pct), 1),
       ROUND(AVG(mem_pct), 1),
       ROUND(AVG(load1), 2),
       ROUND(AVG(cpu_temp_c), 1),
       ROUND(AVG(disk_temp_c), 1),
       CAST(ROUND(AVG(fan1_rpm)) AS INTEGER),
       CAST(ROUND(AVG(fan2_rpm)) AS INTEGER),
       CAST(ROUND(AVG(net_rx_bps)) AS INTEGER),
       CAST(ROUND(AVG(net_tx_bps)) AS INTEGER),
       CAST(ROUND(AVG(disk_read_bps)) AS INTEGER),
       CAST(ROUND(AVG(disk_write_bps)) AS INTEGER),
       CAST(ROUND(AVG(disk_iops)) AS INTEGER)
FROM system_metrics_history
WHERE ts >= ?
GROUP BY ts / ?
ORDER BY MAX(ts) ASC`, cutoff, interval)
	} else {
		rows, err = db.QueryContext(ctx, `
SELECT ts, cpu_pct, mem_pct, load1, cpu_temp_c, disk_temp_c, fan1_rpm, fan2_rpm,
       net_rx_bps, net_tx_bps, disk_read_bps, disk_write_bps, disk_iops
FROM system_metrics_history
WHERE ts IN (SELECT max(ts) FROM system_metrics_history WHERE ts >= ? GROUP BY ts / ?)
ORDER BY ts ASC`, cutoff, interval)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	toInt64Ptr := func(v sql.NullInt64) *int64 {
		if !v.Valid {
			return nil
		}
		x := v.Int64
		return &x
	}

	for rows.Next() {
		var p MetricsHistoryPoint
		var cpuTemp, diskTemp sql.NullFloat64
		var fan1, fan2, netRx, netTx, diskR, diskW, diskIops sql.NullInt64
		if err := rows.Scan(
			&p.At, &p.CPUPct, &p.MemPct, &p.Load1, &cpuTemp, &diskTemp, &fan1, &fan2,
			&netRx, &netTx, &diskR, &diskW, &diskIops,
		); err != nil {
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
		p.NetRxBps = toInt64Ptr(netRx)
		p.NetTxBps = toInt64Ptr(netTx)
		p.DiskReadBps = toInt64Ptr(diskR)
		p.DiskWriteBps = toInt64Ptr(diskW)
		p.DiskIOPS = toInt64Ptr(diskIops)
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

func sysBlockExists(name string) bool {
	_, err := os.Stat("/sys/block/" + name)
	return err == nil
}

func sysPhysicalNetExists(name string) bool {
	if _, err := os.Stat("/sys/class/net/" + name + "/device"); err != nil {
		return false
	}
	if _, err := os.Stat("/sys/class/net/" + name + "/master"); err == nil {
		return false
	}
	return true
}

func (s *Server) recordMetricsOK(at time.Time) {
	s.collectorHealthMu.Lock()
	s.metricsLastOKAt = at.UTC()
	s.metricsFailCount = 0
	s.collectorHealthMu.Unlock()
}

func (s *Server) recordMetricsFail() {
	s.collectorHealthMu.Lock()
	s.metricsFailCount++
	s.collectorHealthMu.Unlock()
}

func (s *Server) recordDisksOK(at time.Time) {
	s.collectorHealthMu.Lock()
	s.disksLastOKAt = at.UTC()
	s.disksFailCount = 0
	s.collectorHealthMu.Unlock()
}

func (s *Server) recordDisksFail() {
	s.collectorHealthMu.Lock()
	s.disksFailCount++
	s.collectorHealthMu.Unlock()
}

func (s *Server) collectorHealthSnapshot() *collectorHealthView {
	s.collectorHealthMu.Lock()
	defer s.collectorHealthMu.Unlock()
	out := &collectorHealthView{
		Metrics: collectorStatusView{FailCount: s.metricsFailCount},
		Disks:   collectorStatusView{FailCount: s.disksFailCount},
	}
	if !s.metricsLastOKAt.IsZero() {
		out.Metrics.LastOKAt = s.metricsLastOKAt.Format(time.RFC3339)
	}
	if !s.disksLastOKAt.IsZero() {
		out.Disks.LastOKAt = s.disksLastOKAt.Format(time.RFC3339)
	}
	return out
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
	var netRaw, diskRaw string
	if raw, err := os.ReadFile("/proc/net/dev"); err == nil {
		netRaw = string(raw)
	}
	if raw, err := os.ReadFile("/proc/diskstats"); err == nil {
		diskRaw = string(raw)
	}
	netRx, netTx, diskR, diskW, diskIops := s.metricsIO.sample(now, netRaw, diskRaw, sysBlockExists, sysPhysicalNetExists)
	cpuTemp, diskTemp, fan1, fan2 := extractMetricsSensors(collectHardware(ctx))
	return MetricsHistoryPoint{
		At:           now.Unix(),
		CPUPct:       cpuPct,
		MemPct:       memPct,
		Load1:        load1,
		CPUTempC:     cpuTemp,
		DiskTempC:    diskTemp,
		Fan1RPM:      fan1,
		Fan2RPM:      fan2,
		NetRxBps:     netRx,
		NetTxBps:     netTx,
		DiskReadBps:  diskR,
		DiskWriteBps: diskW,
		DiskIOPS:     diskIops,
	}
}

func (s *Server) initMetricsHistory() error {
	if s.fsDB == nil || s.fsDB.SQL == nil {
		return nil
	}
	return initMetricsHistorySchema(s.fsDB.SQL)
}

func (s *Server) flushMetricsBuffer(ctx context.Context, forcePrune bool) {
	if s.fsDB == nil || s.fsDB.SQL == nil {
		return
	}
	s.metricsBufMu.Lock()
	if len(s.metricsBuf) == 0 {
		s.metricsBufMu.Unlock()
		return
	}
	batch := make([]MetricsHistoryPoint, len(s.metricsBuf))
	copy(batch, s.metricsBuf)
	nowSec := time.Now().Unix()
	prune := forcePrune || s.metricsLastTrim == 0 || nowSec-s.metricsLastTrim >= metricsPruneIntervalSec
	s.metricsBufMu.Unlock()

	if err := recordMetricsBatch(ctx, s.fsDB.SQL, batch, prune); err != nil {
		log.Printf("[metrics] failed to flush %d points (prune=%v): %v", len(batch), prune, err)
		s.recordMetricsFail()
		return
	}
	s.recordMetricsOK(time.Now())
	s.metricsBufMu.Lock()
	// Remove flushed prefix (preserving any newer samples appended concurrently).
	if len(s.metricsBuf) >= len(batch) {
		s.metricsBuf = append([]MetricsHistoryPoint(nil), s.metricsBuf[len(batch):]...)
	} else {
		s.metricsBuf = nil
	}
	if prune {
		s.metricsLastTrim = nowSec
	}
	s.metricsBufMu.Unlock()
}

func (s *Server) runDiskRecorder(ctx context.Context) {
	if s.fsDB == nil || s.fsDB.SQL == nil {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(metricsHistoryStartDelay):
	}
	s.recordDisks(ctx)

	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.recordDisks(ctx)
		}
	}
}

func (s *Server) runMetricsRecorder(ctx context.Context) {
	if s.fsDB == nil || s.fsDB.SQL == nil {
		return
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		s.flushMetricsBuffer(flushCtx, false)
		cancel()
	}()
	select {
	case <-ctx.Done():
		return
	case <-time.After(metricsHistoryStartDelay):
	}
	// Seed initial /proc/stat CPU baseline and take a short sample so the first recorded
	// point reflects live CPU usage. Leave I/O baseline unseeded until first collection so
	// I/O rates are nil on startup and computed only across the first full 60s interval.
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		s.metricsCPU.sampleFromProcStat(string(raw))
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(200 * time.Millisecond):
	}
	first := s.collectMetricsPoint(ctx, time.Now())
	first.NetRxBps, first.NetTxBps, first.DiskReadBps, first.DiskWriteBps, first.DiskIOPS = nil, nil, nil, nil, nil
	if err := recordMetricsBatch(ctx, s.fsDB.SQL, []MetricsHistoryPoint{first}, true); err != nil {
		log.Printf("[metrics] failed to record initial metrics point: %v", err)
		s.recordMetricsFail()
	} else {
		now := time.Now()
		s.metricsBufMu.Lock()
		s.metricsLastTrim = now.Unix()
		s.metricsBufMu.Unlock()
		s.recordMetricsOK(now)
	}

	ticker := time.NewTicker(metricsHistoryIntervalSec * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			pt := s.collectMetricsPoint(ctx, now)
			s.metricsBufMu.Lock()
			s.metricsBuf = append(s.metricsBuf, pt)
			if len(s.metricsBuf) > metricsMaxBufferPoints {
				dropped := len(s.metricsBuf) - metricsMaxBufferPoints
				s.metricsBuf = append([]MetricsHistoryPoint(nil), s.metricsBuf[dropped:]...)
				log.Printf("[metrics] buffer full (%d), dropped %d oldest points", metricsMaxBufferPoints, dropped)
			}
			shouldFlush := len(s.metricsBuf) >= metricsFlushBatchSize
			s.metricsBufMu.Unlock()
			if shouldFlush {
				s.flushMetricsBuffer(ctx, false)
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
		netRx := int64((8 + 6*math.Abs(wave)) * 1024 * 1024)
		netTx := int64((2.5 + 2.2*math.Abs(math.Cos(float64(i)/14.0))) * 1024 * 1024)
		diskR := int64((18 + 20*math.Abs(math.Sin(float64(i)/12.0))) * 1024 * 1024)
		diskW := int64((7 + 8*math.Abs(math.Cos(float64(i)/16.0))) * 1024 * 1024)
		iops := int64(180 + 160*math.Abs(wave))
		points = append(points, MetricsHistoryPoint{
			At:           t,
			CPUPct:       cpu,
			MemPct:       mem,
			Load1:        load,
			CPUTempC:     &cpuTemp,
			DiskTempC:    &diskTemp,
			Fan1RPM:      &f1,
			Fan2RPM:      &f2,
			NetRxBps:     &netRx,
			NetTxBps:     &netTx,
			DiskReadBps:  &diskR,
			DiskWriteBps: &diskW,
			DiskIOPS:     &iops,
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
	points, err := queryMetricsHistory(r.Context(), s.fsDB.Reader(), hours, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// Merge any unflushed in-memory samples so charts always reflect the latest minute.
	s.metricsBufMu.Lock()
	pending := append([]MetricsHistoryPoint(nil), s.metricsBuf...)
	s.metricsBufMu.Unlock()
	if len(pending) > 0 {
		cutoff := now.Unix() - int64(hours)*3600
		interval := int64(historyInterval(hours))
		for _, pt := range pending {
			if pt.At < cutoff {
				continue
			}
			if len(points) == 0 {
				points = append(points, pt)
				continue
			}
			last := points[len(points)-1]
			if pt.At <= last.At {
				continue
			}
			if pt.At/interval == last.At/interval {
				// For 7d/30d aggregated buckets (interval > 60), never overwrite a DB
				// AVG(...) bucket with a single raw in-memory sample.
				if interval == 60 {
					points[len(points)-1] = pt
				}
			} else {
				points = append(points, pt)
			}
		}
	}
	writeJSON(w, http.StatusOK, MetricsHistoryResponse{
		Hours:       hours,
		IntervalSec: historyInterval(hours),
		Points:      points,
	})
}
