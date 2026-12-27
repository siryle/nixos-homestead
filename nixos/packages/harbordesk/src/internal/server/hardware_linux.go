//go:build linux

package server

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"time"
)

type hwFlight struct {
	done chan struct{}
	info HardwareInfo
}

var (
	hwCacheMu    sync.Mutex
	hwCacheAt    time.Time
	hwCacheValue HardwareInfo
	hwInFlight   *hwFlight
)

const hwCacheTTL = 8 * time.Second

func findSmartctl() string {
	if p, err := exec.LookPath("smartctl"); err == nil {
		return p
	}
	for _, candidate := range []string{
		"/run/current-system/sw/bin/smartctl",
		"/usr/sbin/smartctl",
		"/sbin/smartctl",
	} {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate
		}
	}
	return ""
}

func cloneHardwareInfo(in HardwareInfo) HardwareInfo {
	out := in
	if in.Fans != nil {
		out.Fans = append([]FanInfo(nil), in.Fans...)
	}
	if in.Disks != nil {
		out.Disks = append([]DiskInfo(nil), in.Disks...)
	}
	return out
}

func collectHardware(ctx context.Context) HardwareInfo {
	hwCacheMu.Lock()
	if !hwCacheAt.IsZero() && time.Since(hwCacheAt) < hwCacheTTL {
		cached := cloneHardwareInfo(hwCacheValue)
		hwCacheMu.Unlock()
		return cached
	}
	if flight := hwInFlight; flight != nil {
		hwCacheMu.Unlock()
		select {
		case <-flight.done:
			return cloneHardwareInfo(flight.info)
		case <-ctx.Done():
			return collectHardwareFromRoot("/")
		}
	}
	flight := &hwFlight{done: make(chan struct{})}
	hwInFlight = flight
	hwCacheMu.Unlock()

	info := collectHardwareFromRoot("/")
	smartctl := findSmartctl()
	if smartctl != "" {
		// Overall budget + bounded parallelism so slow smartctl calls cannot stall callers.
		// Derive from context.Background() so the first caller disconnecting never poisons the shared cache.
		budgetCtx, cancelBudget := context.WithTimeout(context.Background(), 4*time.Second)
		const maxSmartWorkers = 4
		sem := make(chan struct{}, maxSmartWorkers)
		var wg sync.WaitGroup
		for i := range info.Disks {
			if info.Disks[i].TempC != nil {
				continue
			}
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-budgetCtx.Done():
					return
				}
				subCtx, cancel := context.WithTimeout(budgetCtx, 1500*time.Millisecond)
				// -n standby avoids spinning up sleeping NAS HDDs just to view settings.
				out, _ := exec.CommandContext(subCtx, smartctl, "-n", "standby", "-j", "-A", info.Disks[idx].Device).Output()
				cancel()
				if c, ok := parseSmartctlTemp(out); ok {
					v := c
					info.Disks[idx].TempC = &v
				}
			}(i)
		}
		wg.Wait()
		cancelBudget()
	}

	hwCacheMu.Lock()
	hwCacheValue = cloneHardwareInfo(info)
	hwCacheAt = time.Now()
	flight.info = cloneHardwareInfo(info)
	hwInFlight = nil
	close(flight.done)
	hwCacheMu.Unlock()
	return info
}
