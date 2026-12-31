package server

import (
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type procRow struct {
	PID         int
	Name, Start string
	CPU         float64
	Memory      int64
	Owned       bool
	ticks       int64
}
type ioRow struct {
	Name                            string
	RX, TX, Read, Write, IOPS, Wait int64
	Latency                         float64
}

func num(s string) int64 { v, _ := strconv.ParseInt(s, 10, 64); return v }
func process(pid int) (procRow, bool) {
	path := fmt.Sprintf("/proc/%d/stat", pid)
	b, e := os.ReadFile(path)
	if e != nil {
		return procRow{}, false
	}
	raw := string(b)
	i := strings.Index(raw, "(")
	j := strings.LastIndex(raw, ")")
	if i < 0 || j <= i {
		return procRow{}, false
	}
	f := strings.Fields(raw[j+1:])
	if len(f) < 22 {
		return procRow{}, false
	}
	fi, e := os.Stat(path)
	owned := e == nil && pid > 1 && pid != os.Getpid() && fi.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid())
	return procRow{PID: pid, Name: raw[i+1 : j], Start: f[19], Memory: num(f[21]) * int64(os.Getpagesize()), Owned: owned, ticks: num(f[11]) + num(f[12])}, true
}
func snapshot() (map[int]procRow, map[string]ioRow, uint64) {
	ps := map[int]procRow{}
	rows := map[string]ioRow{}
	entries, _ := os.ReadDir("/proc")
	for _, d := range entries {
		pid, e := strconv.Atoi(d.Name())
		if e == nil {
			if p, ok := process(pid); ok {
				ps[pid] = p
			}
		}
	}
	net, _ := os.ReadFile("/proc/net/dev")
	for _, line := range strings.Split(string(net), "\n") {
		rawName, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name := strings.TrimSpace(rawName)
		f := strings.Fields(rest)
		if name == "" || name == "lo" || len(f) < 16 {
			continue
		}
		rows["net:"+name] = ioRow{Name: name, RX: num(f[0]), TX: num(f[8])}
	}
	disk, _ := os.ReadFile("/proc/diskstats")
	for _, line := range strings.Split(string(disk), "\n") {
		f := strings.Fields(line)
		if len(f) < 14 || !isPhysicalDiskName(f[2]) {
			continue
		}
		if _, e := os.Stat("/sys/block/" + f[2]); e != nil {
			continue
		}
		rows["io:"+f[2]] = ioRow{Name: f[2], Read: num(f[5]) * 512, Write: num(f[9]) * 512, IOPS: num(f[3]) + num(f[7]), Wait: num(f[6]) + num(f[10])}
	}
	b, _ := os.ReadFile("/proc/stat")
	_, total, _ := parseProcStatCPU(string(b))
	return ps, rows, total
}
func resourceSnapshot(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.Method == "POST" {
		var req procRow
		if nasBody(w, r, &req) != nil || req.PID < 2 {
			return nil, errors.New("进程参数无效")
		}
		fd, e := unix.PidfdOpen(req.PID, 0)
		if e != nil {
			return nil, e
		}
		defer unix.Close(fd)
		p, ok := process(req.PID)
		if !ok || p.Start != req.Start || !p.Owned || p.Name != req.Name {
			return nil, errors.New("进程已变化或不属于当前服务用户")
		}
		return true, unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0)
	}
	a, io, t := snapshot()
	start := time.Now()
	select {
	case <-r.Context().Done():
		return nil, r.Context().Err()
	case <-time.After(450 * time.Millisecond):
	}
	b, last, t2 := snapshot()
	duration := time.Since(start).Seconds()
	ps := []procRow{}
	for id, p := range b {
		if old, ok := a[id]; ok && old.Start == p.Start && t2 > t {
			p.CPU = round1(100 * float64(runtime.NumCPU()) * float64(p.ticks-old.ticks) / float64(t2-t))
		}
		ps = append(ps, p)
	}
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].CPU == ps[j].CPU {
			return ps[i].Memory > ps[j].Memory
		}
		return ps[i].CPU > ps[j].CPU
	})
	rates := map[string]ioRow{}
	rate := func(delta int64) int64 { return max(0, int64(float64(delta)/duration)) }
	for k, p := range last {
		if old, ok := io[k]; ok {
			d := ioRow{Name: p.Name, RX: rate(p.RX - old.RX), TX: rate(p.TX - old.TX), Read: rate(p.Read - old.Read), Write: rate(p.Write - old.Write), IOPS: rate(p.IOPS - old.IOPS)}
			if p.IOPS > old.IOPS {
				d.Latency = round2(float64(p.Wait-old.Wait) / float64(p.IOPS-old.IOPS))
			}
			rates[k] = d
		}
	}
	return map[string]any{"processes": ps, "rates": rates, "total": last}, nil
}
