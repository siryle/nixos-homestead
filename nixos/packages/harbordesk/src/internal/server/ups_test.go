package server

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseUpscOutputAndStateTransitions(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	sampleOL := `
device.mfr: APC
device.model: Back-UPS BK650M2-CH
ups.status: OL
battery.charge: 100
battery.runtime: 2400
ups.load: 18
input.voltage: 230.2
output.voltage: 230.2
`
	r := parseUpscOutput(sampleOL, "ups@127.0.0.1:3493", 25, now)
	if r.State != "online" || r.Manufacturer != "APC" || r.BatteryCharge == nil || *r.BatteryCharge != 100 || r.BatteryRuntime == nil || *r.BatteryRuntime != 2400 {
		t.Fatalf("unexpected OL reading: %+v", r)
	}

	sampleOB := `
ups.status: OB DISCHRG
battery.charge: 40
battery.runtime: 900
`
	rOB := parseUpscOutput(sampleOB, "ups@127.0.0.1:3493", 25, now)
	if rOB.State != "on_battery" {
		t.Fatalf("expected on_battery, got %s", rOB.State)
	}

	sampleLB := `
ups.status: OB DISCHRG
battery.charge: 20
battery.runtime: 300
`
	rLB := parseUpscOutput(sampleLB, "ups@127.0.0.1:3493", 25, now)
	if rLB.State != "low_battery" {
		t.Fatalf("expected low_battery when charge <= lowBatteryPct, got %s", rLB.State)
	}

	rEmpty := parseUpscOutput("battery.charge: 99\n", "ups@127.0.0.1:3493", 25, now)
	if rEmpty.State != "unknown" {
		t.Fatalf("expected unknown state when ups.status missing, got %s", rEmpty.State)
	}
}

func TestUPSMonitorAlertsAndAutoShutdown(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	var alerts []string
	var resolves []string
	poweroffs := 0

	um, err := newUPSManager(nil,
		func(event, severity, dedupKey, title, _ string) {
			alerts = append(alerts, event+":"+severity+":"+dedupKey+":"+title)
		},
		func(event, dedupKey, _ string) {
			resolves = append(resolves, event+":"+dedupKey)
		},
		func(_ context.Context) error {
			poweroffs++
			return nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	um.nowFn = func() time.Time { return now }
	um.lookPath = func(string) (string, error) { return "/usr/bin/upsc", nil }
	um.settings = UPSSettings{
		Enabled:            true,
		UPSName:            "ups",
		Host:               "127.0.0.1",
		Port:               3493,
		PollSeconds:        15,
		LowBatteryPct:      25,
		CriticalBatteryPct: 15,
		AutoShutdown:       true,
		ShutdownDelaySec:   30,
	}

	currentOut := "ups.status: OB DISCHRG\nbattery.charge: 12\nbattery.runtime: 180\n"
	var currentErr error
	um.execUpsc = func(_ context.Context, _ string) (string, error) {
		return currentOut, currentErr
	}

	// First critical poll arms shutdown timer but does NOT poweroff yet.
	r1 := um.pollOnce(context.Background())
	if r1.State != "low_battery" {
		t.Fatalf("expected low_battery, got %s", r1.State)
	}
	if poweroffs != 0 {
		t.Fatalf("expected 0 poweroffs before delay elapses, got %d", poweroffs)
	}

	// Advance past 30s delay -> triggers safe poweroff once.
	now = now.Add(35 * time.Second)
	um.pollOnce(context.Background())
	if poweroffs != 1 {
		t.Fatalf("expected 1 poweroff after delay, got %d", poweroffs)
	}

	// Subsequent critical poll must not re-trigger poweroff.
	now = now.Add(15 * time.Second)
	um.pollOnce(context.Background())
	if poweroffs != 1 {
		t.Fatalf("expected poweroff to fire once, got %d", poweroffs)
	}

	// Power returns -> resolves ups:power and ups:battery.
	currentOut = "ups.status: OL CHRG\nbattery.charge: 80\nbattery.runtime: 1800\n"
	now = now.Add(15 * time.Second)
	um.pollOnce(context.Background())
	if len(resolves) < 2 {
		t.Fatalf("expected power/battery recovery resolves, got %v", resolves)
	}

	// 3 consecutive comm failures -> fires ups:comm alert.
	currentOut = ""
	currentErr = errors.New("connection refused")
	alertsBefore := len(alerts)
	um.pollOnce(context.Background())
	um.pollOnce(context.Background())
	if len(alerts) != alertsBefore {
		t.Fatalf("expected no comm alert before 3 failures, got %v", alerts[alertsBefore:])
	}
	um.pollOnce(context.Background())
	if len(alerts) != alertsBefore+1 {
		t.Fatalf("expected 1 comm alert on 3rd failure, got %v", alerts[alertsBefore:])
	}

	// Verify failed poweroff resets shutdownTriggered so it retries after backoff.
	um.mu.Lock()
	um.failStreak = 0
	um.shutdownSince = now.Add(-60 * time.Second)
	um.shutdownTriggered = false
	um.poweroffRetryAt = time.Time{}
	um.mu.Unlock()
	powerCalls := 0
	um.poweroffFn = func(_ context.Context) error {
		powerCalls++
		if powerCalls == 1 {
			return errors.New("syshelper transient error")
		}
		return nil
	}
	currentErr = nil
	currentOut = "ups.status: OB DISCHRG\nbattery.charge: 10\nbattery.runtime: 120\n"
	um.pollOnce(context.Background())
	if powerCalls != 1 {
		t.Fatalf("expected first poweroff attempt, got %d", powerCalls)
	}
	// Before 30s backoff expires, should not retry.
	now = now.Add(15 * time.Second)
	um.pollOnce(context.Background())
	if powerCalls != 1 {
		t.Fatalf("expected backoff to suppress immediate retry, got %d", powerCalls)
	}
	// After 30s backoff, should retry and succeed.
	now = now.Add(20 * time.Second)
	um.pollOnce(context.Background())
	if powerCalls != 2 {
		t.Fatalf("expected retry after backoff, got %d", powerCalls)
	}
}

func TestUPSStatusViewCoalescesConcurrentProbes(t *testing.T) {
	um, err := newUPSManager(nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	um.lookPath = func(string) (string, error) { return "/usr/bin/upsc", nil }
	um.mu.Lock()
	um.settings.Enabled = true
	um.settings.UPSName = "ups"
	um.settings.Host = "127.0.0.1"
	um.settings.Port = 3493
	um.lastReading = UPSReading{}
	um.mu.Unlock()

	started := make(chan struct{}, 10)
	release := make(chan struct{})
	um.execUpsc = func(_ context.Context, _ string) (string, error) {
		started <- struct{}{}
		<-release
		return "ups.status: OL\nbattery.charge: 100\n", nil
	}

	_ = um.statusView(context.Background())
	_ = um.statusView(context.Background())
	_ = um.statusView(context.Background())

	<-started
	time.Sleep(80 * time.Millisecond)
	close(release)
	time.Sleep(50 * time.Millisecond)
	if len(started) != 0 {
		t.Fatalf("expected concurrent statusView calls to coalesce into 1 probe, saw %d extra", len(started))
	}
}

func TestUPSPoweroffSendsConfirmToken(t *testing.T) {
	// Guard against regression where ups.go omits Confirm: "POWEROFF" required by syshelper.
	srcBytes, err := os.ReadFile("ups.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(srcBytes)
	if !strings.Contains(src, `Action:  "poweroff"`) || !strings.Contains(src, `Confirm: "POWEROFF"`) {
		t.Fatal("ups.go system.power poweroff call must include Confirm: \"POWEROFF\"")
	}
}
