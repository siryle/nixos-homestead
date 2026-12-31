package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"harbordesk/internal/syshelper"
	"harbordesk/internal/workspace"
)

var (
	reUPSName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	reUPSHost = regexp.MustCompile(`^[A-Za-z0-9.:_-]{1,253}$`)
)

type UPSSettings struct {
	Enabled            bool   `json:"enabled"`
	UPSName            string `json:"upsName"`
	Host               string `json:"host"`
	Port               int    `json:"port"`
	PollSeconds        int    `json:"pollSeconds"`
	LowBatteryPct      int    `json:"lowBatteryPct"`
	CriticalBatteryPct int    `json:"criticalBatteryPct"`
	AutoShutdown       bool   `json:"autoShutdown"`
	ShutdownDelaySec   int    `json:"shutdownDelaySec"`
}

type UPSReading struct {
	State          string   `json:"state"` // online | on_battery | low_battery | unreachable | disabled
	StatusRaw      string   `json:"statusRaw,omitempty"`
	Statuses       []string `json:"statuses,omitempty"`
	BatteryCharge  *float64 `json:"batteryCharge,omitempty"`
	BatteryRuntime *int     `json:"batteryRuntimeSec,omitempty"`
	LoadPct        *float64 `json:"loadPct,omitempty"`
	InputVoltage   *float64 `json:"inputVoltage,omitempty"`
	OutputVoltage  *float64 `json:"outputVoltage,omitempty"`
	BatteryVoltage *float64 `json:"batteryVoltage,omitempty"`
	TemperatureC   *float64 `json:"temperatureC,omitempty"`
	Manufacturer   string   `json:"manufacturer,omitempty"`
	Model          string   `json:"model,omitempty"`
	Target         string   `json:"target,omitempty"`
	CheckedAt      string   `json:"checkedAt,omitempty"`
	Error          string   `json:"error,omitempty"`
}

type UPSStatusView struct {
	Settings             UPSSettings `json:"settings"`
	Reading              UPSReading  `json:"reading"`
	UpscReady            bool        `json:"upscReady"`
	AutoShutdownArmed    bool        `json:"autoShutdownArmed"`
	ShutdownCountdownSec int         `json:"shutdownCountdownSec,omitempty"`
	LastShutdownError    string      `json:"lastShutdownError,omitempty"`
}

type upsExecFunc func(ctx context.Context, target string) (string, error)

type upsManager struct {
	mu                sync.Mutex
	settingsDoc       *workspace.Document
	settings          UPSSettings
	settingsGen       uint64
	lastReading       UPSReading
	failStreak        int
	probing           bool
	probeWG           sync.WaitGroup
	monitorRunning    bool
	wakeCh            chan struct{}
	closed            bool
	shutdownSince     time.Time
	shutdownTriggered bool
	lastShutdownError string
	poweroffRetryAt   time.Time
	nowFn             func() time.Time
	execUpsc          upsExecFunc
	lookPath          func(string) (string, error)
	notifyFn          func(event, severity, dedupKey, title, body string)
	notifySyncFn      func(ctx context.Context, event, severity, dedupKey, title, body string)
	resolveFn         func(event, dedupKey, summary string)
	poweroffFn        func(ctx context.Context) error
}

func defaultUPSSettings() UPSSettings {
	return UPSSettings{
		Enabled:            false,
		UPSName:            "ups",
		Host:               "127.0.0.1",
		Port:               3493,
		PollSeconds:        15,
		LowBatteryPct:      25,
		CriticalBatteryPct: 15,
		AutoShutdown:       false,
		ShutdownDelaySec:   60,
	}
}

func defaultExecUpsc(ctx context.Context, target string) (string, error) {
	cmd := exec.CommandContext(ctx, "upsc", target)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return "", fmt.Errorf("%s", msg)
		}
		return "", err
	}
	return stdout.String(), nil
}

func isValidUPSHost(host string) bool {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		inner := host[1 : len(host)-1]
		ip := net.ParseIP(inner)
		return ip != nil && ip.To4() == nil && strings.Contains(inner, ":")
	}
	return !strings.HasPrefix(host, "-") && reUPSHost.MatchString(host)
}

func validateUPSSettings(in UPSSettings) (UPSSettings, error) {
	st := in
	st.UPSName = strings.TrimSpace(st.UPSName)
	if st.UPSName == "" {
		st.UPSName = "ups"
	}
	if !reUPSName.MatchString(st.UPSName) {
		return in, errors.New("UPS 名称仅支持字母、数字、点、下划线和连字符")
	}
	st.Host = strings.TrimSpace(st.Host)
	if st.Host == "" {
		st.Host = "127.0.0.1"
	}
	if !isValidUPSHost(st.Host) {
		return in, errors.New("NUT 服务器地址格式无效")
	}
	if st.Port == 0 {
		st.Port = 3493
	}
	if st.Port < 1 || st.Port > 65535 {
		return in, errors.New("NUT 端口必须在 1–65535 之间")
	}
	if st.PollSeconds == 0 {
		st.PollSeconds = 15
	}
	if st.PollSeconds < 5 || st.PollSeconds > 300 {
		return in, errors.New("轮询间隔必须在 5–300 秒之间")
	}
	if st.LowBatteryPct == 0 {
		st.LowBatteryPct = 25
	}
	if st.LowBatteryPct < 5 || st.LowBatteryPct > 90 {
		return in, errors.New("低电量告警阈值必须在 5%–90% 之间")
	}
	if st.CriticalBatteryPct == 0 {
		st.CriticalBatteryPct = 15
	}
	if st.CriticalBatteryPct < 3 || st.CriticalBatteryPct > 80 {
		return in, errors.New("自动关机电量阈值必须在 3%–80% 之间")
	}
	if st.CriticalBatteryPct >= st.LowBatteryPct {
		return in, errors.New("自动关机电量阈值必须低于低电量告警阈值")
	}
	if st.ShutdownDelaySec == 0 {
		st.ShutdownDelaySec = 60
	}
	if st.ShutdownDelaySec < 10 || st.ShutdownDelaySec > 600 {
		return in, errors.New("关机缓冲时间必须在 10–600 秒之间")
	}
	return st, nil
}

func formatUPSTarget(name, host string, port int) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("%s@%s:%d", name, host, port)
}

func parseUpscOutput(raw, target string, lowBatteryPct int, now time.Time) UPSReading {
	r := UPSReading{
		Target:    target,
		CheckedAt: now.UTC().Format(time.RFC3339),
	}
	kv := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	parseFloat := func(key string) *float64 {
		v, ok := kv[key]
		if !ok || v == "" {
			return nil
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil
		}
		val := round1(f)
		return &val
	}
	parseInt := func(key string) *int {
		v, ok := kv[key]
		if !ok || v == "" {
			return nil
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil
		}
		n := int(f)
		return &n
	}

	r.StatusRaw = kv["ups.status"]
	if r.StatusRaw != "" {
		r.Statuses = strings.Fields(r.StatusRaw)
	}
	r.BatteryCharge = parseFloat("battery.charge")
	r.BatteryRuntime = parseInt("battery.runtime")
	r.LoadPct = parseFloat("ups.load")
	r.InputVoltage = parseFloat("input.voltage")
	r.OutputVoltage = parseFloat("output.voltage")
	r.BatteryVoltage = parseFloat("battery.voltage")
	r.TemperatureC = parseFloat("ups.temperature")
	if mfr := kv["device.mfr"]; mfr != "" {
		r.Manufacturer = mfr
	} else {
		r.Manufacturer = kv["ups.mfr"]
	}
	if model := kv["device.model"]; model != "" {
		r.Model = model
	} else {
		r.Model = kv["ups.model"]
	}

	hasToken := func(tok string) bool {
		for _, t := range r.Statuses {
			if strings.EqualFold(t, tok) {
				return true
			}
		}
		return false
	}

	onBattery := hasToken("OB")
	lowBatt := hasToken("LB") || hasToken("FSD")
	if onBattery && r.BatteryCharge != nil && *r.BatteryCharge <= float64(lowBatteryPct) {
		lowBatt = true
	}
	switch {
	case onBattery && lowBatt:
		r.State = "low_battery"
	case onBattery:
		r.State = "on_battery"
	case hasToken("OL"):
		r.State = "online"
	case lowBatt:
		r.State = "low_battery"
	default:
		r.State = "unknown"
	}
	return r
}

func newUPSManager(settingsDoc *workspace.Document, notifyFn func(event, severity, dedupKey, title, body string), resolveFn func(event, dedupKey, summary string), poweroffFn func(ctx context.Context) error) (*upsManager, error) {
	um := &upsManager{
		settingsDoc: settingsDoc,
		settings:    defaultUPSSettings(),
		lastReading: UPSReading{State: "disabled"},
		wakeCh:      make(chan struct{}, 1),
		nowFn:       time.Now,
		execUpsc:    defaultExecUpsc,
		lookPath:    exec.LookPath,
		notifyFn:    notifyFn,
		resolveFn:   resolveFn,
		poweroffFn:  poweroffFn,
	}
	if settingsDoc != nil {
		if raw, err := settingsDoc.Load(); err == nil && len(raw) > 0 {
			loaded := defaultUPSSettings()
			if err := json.Unmarshal(raw, &loaded); err != nil {
				return nil, fmt.Errorf("解析 UPS 设置失败：%w", err)
			}
			if valid, err := validateUPSSettings(loaded); err == nil {
				um.settings = valid
			}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return um, nil
}

func (um *upsManager) Close() {
	if um == nil {
		return
	}
	um.mu.Lock()
	um.closed = true
	um.mu.Unlock()
	um.probeWG.Wait()
}

func (um *upsManager) wakeMonitor() {
	if um.wakeCh == nil {
		return
	}
	select {
	case um.wakeCh <- struct{}{}:
	default:
	}
}

func (s *Server) initUPS() error {
	doc, err := workspace.NewDocument(s.fsDB.SQL, "ups_settings", "")
	if err != nil {
		return err
	}
	notifyFn := func(event, severity, dedupKey, title, body string) {
		if s.notifications != nil {
			s.handleEngineAlert(event, severity, dedupKey, title, body)
		}
	}
	resolveFn := func(event, dedupKey, summary string) {
		if s.notifications != nil {
			s.handleEngineAlert(event, "resolved", dedupKey, "", summary)
		}
	}
	poweroffFn := func(ctx context.Context) error {
		hm := s.hostMgr()
		if !hm.helper.SocketExists() {
			return errors.New("宿主机助手未连接，无法执行安全关机")
		}
		var st syshelper.SystemPowerState
		return hm.helper.Call(ctx, "system.power", "ups-monitor", syshelper.SystemPowerRequest{
			Action:  "poweroff",
			Confirm: "POWEROFF",
			Force:   true,
		}, &st)
	}
	um, err := newUPSManager(doc, notifyFn, resolveFn, poweroffFn)
	if err != nil {
		return err
	}
	um.notifySyncFn = func(ctx context.Context, event, severity, dedupKey, title, body string) {
		if s.notifications != nil {
			s.notifications.dispatchAlert(ctx, event, severity, dedupKey, title, body, "")
		}
	}
	s.ups = um
	return nil
}

func (um *upsManager) probe(ctx context.Context, st UPSSettings) UPSReading {
	target := formatUPSTarget(st.UPSName, st.Host, st.Port)
	now := um.nowFn()
	if _, err := um.lookPath("upsc"); err != nil {
		return UPSReading{
			State:     "unreachable",
			Target:    target,
			CheckedAt: now.UTC().Format(time.RFC3339),
			Error:     "宿主机未安装 NUT 客户端（upsc）",
		}
	}
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := um.execUpsc(pCtx, target)
	if err != nil {
		return UPSReading{
			State:     "unreachable",
			Target:    target,
			CheckedAt: now.UTC().Format(time.RFC3339),
			Error:     err.Error(),
		}
	}
	return parseUpscOutput(out, target, st.LowBatteryPct, now)
}

func (um *upsManager) pollOnce(ctx context.Context) UPSReading {
	um.mu.Lock()
	st := um.settings
	gen := um.settingsGen
	um.mu.Unlock()
	if !st.Enabled {
		r := UPSReading{State: "disabled", CheckedAt: um.nowFn().UTC().Format(time.RFC3339)}
		um.mu.Lock()
		if um.settingsGen == gen {
			um.lastReading = r
			um.failStreak = 0
			um.shutdownSince = time.Time{}
			um.shutdownTriggered = false
			um.lastShutdownError = ""
			um.poweroffRetryAt = time.Time{}
		}
		um.mu.Unlock()
		return r
	}

	reading := um.probe(ctx, st)
	now := um.nowFn()

	var shouldPoweroff bool
	var poweroffReason string

	um.mu.Lock()
	if um.settingsGen != gen {
		// Settings changed mid-probe; ignore stale reading for state transitions.
		cur := um.lastReading
		um.mu.Unlock()
		return cur
	}
	um.lastReading = reading
	if reading.State == "unreachable" {
		um.failStreak++
		streak := um.failStreak
		um.mu.Unlock()
		if streak == 3 && um.notifyFn != nil {
			um.notifyFn("ups", "warning", "ups:comm",
				"UPS 通信中断",
				fmt.Sprintf("连续 3 次无法连接 NUT 服务 %s：%s", reading.Target, reading.Error))
		}
		return reading
	}
	if reading.State == "unknown" {
		um.mu.Unlock()
		return reading
	}

	hadCommFail := um.failStreak >= 3
	um.failStreak = 0

	onBattery := reading.State == "on_battery" || reading.State == "low_battery"
	isCritical := false
	if onBattery {
		for _, tok := range reading.Statuses {
			if strings.EqualFold(tok, "LB") || strings.EqualFold(tok, "FSD") {
				isCritical = true
				break
			}
		}
		if reading.BatteryCharge != nil && *reading.BatteryCharge <= float64(st.CriticalBatteryPct) {
			isCritical = true
		}
	}

	if st.AutoShutdown && isCritical {
		if um.shutdownSince.IsZero() {
			um.shutdownSince = now
		}
		retryReady := um.poweroffRetryAt.IsZero() || !now.Before(um.poweroffRetryAt)
		if !um.shutdownTriggered && retryReady && now.Sub(um.shutdownSince) >= time.Duration(st.ShutdownDelaySec)*time.Second {
			um.shutdownTriggered = true
			shouldPoweroff = true
			chargeText := "未知"
			if reading.BatteryCharge != nil {
				chargeText = fmt.Sprintf("%.0f%%", *reading.BatteryCharge)
			}
			poweroffReason = fmt.Sprintf("市电中断且电池电量达到临界值（电量 %s，状态 %s），已持续 %d 秒，正在触发安全关机。", chargeText, reading.StatusRaw, st.ShutdownDelaySec)
		}
	} else {
		um.shutdownSince = time.Time{}
		if !onBattery {
			um.shutdownTriggered = false
			um.lastShutdownError = ""
			um.poweroffRetryAt = time.Time{}
		}
	}
	um.mu.Unlock()

	if hadCommFail && um.resolveFn != nil {
		um.resolveFn("ups", "ups:comm", fmt.Sprintf("NUT 服务 %s 通信已恢复。", reading.Target))
	}

	chargeStr := "未知"
	if reading.BatteryCharge != nil {
		chargeStr = fmt.Sprintf("%.0f%%", *reading.BatteryCharge)
	}
	runtimeStr := "未知"
	if reading.BatteryRuntime != nil {
		runtimeStr = fmt.Sprintf("%d 分钟", *reading.BatteryRuntime/60)
	}

	if onBattery {
		if um.notifyFn != nil {
			um.notifyFn("ups", "warning", "ups:power",
				"市电中断：UPS 已切换电池供电",
				fmt.Sprintf("当前电量：%s，预计续航：%s，状态：%s", chargeStr, runtimeStr, reading.StatusRaw))
			if reading.State == "low_battery" || isCritical {
				um.notifyFn("ups", "critical", "ups:battery",
					"UPS 电池电量低",
					fmt.Sprintf("当前电量 %s（低电量阈值 %d%%），预计续航 %s", chargeStr, st.LowBatteryPct, runtimeStr))
			}
		}
	} else if reading.State == "online" {
		if um.resolveFn != nil {
			um.resolveFn("ups", "ups:power", fmt.Sprintf("市电已恢复正常（当前电量 %s）。", chargeStr))
			um.resolveFn("ups", "ups:battery", fmt.Sprintf("UPS 已恢复市电充电（当前电量 %s）。", chargeStr))
		}
	}

	if shouldPoweroff {
		if um.notifySyncFn != nil {
			nCtx, nCancel := context.WithTimeout(context.Background(), 4*time.Second)
			um.notifySyncFn(nCtx, "ups", "critical", "ups:shutdown:"+um.nowFn().UTC().Format("20060102T150405"), "UPS 电量告急：正在执行自动安全关机", poweroffReason)
			nCancel()
		} else if um.notifyFn != nil {
			um.notifyFn("ups", "critical", "ups:shutdown:"+um.nowFn().UTC().Format("20060102T150405"), "UPS 电量告急：正在执行自动安全关机", poweroffReason)
		}
		if um.poweroffFn != nil {
			pCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			if err := um.poweroffFn(pCtx); err != nil {
				log.Printf("[ups] auto-shutdown failed: %v", err)
				// Reset trigger with short backoff only if settings have not changed mid-probe.
				um.mu.Lock()
				if um.settingsGen == gen {
					um.shutdownTriggered = false
					um.lastShutdownError = err.Error()
					um.poweroffRetryAt = um.nowFn().Add(30 * time.Second)
				}
				um.mu.Unlock()
			} else {
				um.mu.Lock()
				if um.settingsGen == gen {
					um.lastShutdownError = ""
				}
				um.mu.Unlock()
			}
			cancel()
		}
	}

	return reading
}

func (um *upsManager) statusView(ctx context.Context) UPSStatusView {
	_, err := um.lookPath("upsc")
	upscReady := err == nil

	um.mu.Lock()
	st := um.settings
	reading := um.lastReading
	since := um.shutdownSince
	lastErr := um.lastShutdownError
	monitorRunning := um.monitorRunning
	closed := um.closed
	um.mu.Unlock()

	if st.Enabled && !closed && (reading.CheckedAt == "" || reading.State == "disabled") {
		if monitorRunning {
			// Wake the supervised monitor loop instead of spawning an ad-hoc goroutine.
			um.wakeMonitor()
		} else {
			// Coalesce standalone probes (e.g. unit tests) and track them via probeWG.
			um.mu.Lock()
			shouldProbe := !um.probing && !um.closed
			if shouldProbe {
				um.probing = true
				um.probeWG.Add(1)
			}
			um.mu.Unlock()
			if shouldProbe {
				go func() {
					defer um.probeWG.Done()
					defer func() {
						um.mu.Lock()
						um.probing = false
						um.mu.Unlock()
					}()
					pCtx, pCancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer pCancel()
					um.pollOnce(pCtx)
				}()
			}
		}
	}

	countdown := 0
	armed := false
	if st.Enabled && st.AutoShutdown && !since.IsZero() {
		armed = true
		rem := time.Duration(st.ShutdownDelaySec)*time.Second - um.nowFn().Sub(since)
		if rem > 0 {
			countdown = int(rem.Seconds())
		}
	}

	return UPSStatusView{
		Settings:             st,
		Reading:              reading,
		UpscReady:            upscReady,
		AutoShutdownArmed:    armed,
		ShutdownCountdownSec: countdown,
		LastShutdownError:    lastErr,
	}
}

func (s *Server) runUPSMonitor(ctx context.Context) {
	if s.ups == nil || s.cfg.Demo {
		return
	}
	s.ups.mu.Lock()
	s.ups.monitorRunning = true
	s.ups.mu.Unlock()
	defer func() {
		s.ups.mu.Lock()
		s.ups.monitorRunning = false
		s.ups.mu.Unlock()
	}()
	for {
		s.ups.mu.Lock()
		pollSec := s.ups.settings.PollSeconds
		enabled := s.ups.settings.Enabled
		s.ups.mu.Unlock()
		if pollSec < 5 {
			pollSec = 15
		}
		if enabled {
			s.ups.pollOnce(ctx)
		}
		wait := time.Duration(pollSec) * time.Second
		if !enabled {
			wait = 30 * time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.ups.wakeCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *Server) handleUPS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.Demo {
		s.handleUPSDemo(w, r)
		return
	}
	if s.ups == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "UPS 服务尚未就绪"})
		return
	}
	um := s.ups
	sub := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/harbordesk/ups"), "/")

	switch sub {
	case "", "status":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		writeJSON(w, http.StatusOK, um.statusView(r.Context()))
	case "settings":
		switch r.Method {
		case http.MethodGet:
			um.mu.Lock()
			st := um.settings
			um.mu.Unlock()
			writeJSON(w, http.StatusOK, st)
		case http.MethodPut:
			if !managementOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源修改 UPS 设置"})
				return
			}
			var in UPSSettings
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "UPS 参数格式无效"})
				return
			}
			valid, err := validateUPSSettings(in)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			data, err := json.Marshal(valid)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			um.mu.Lock()
			if um.settingsDoc != nil {
				if err := um.settingsDoc.Save(data); err != nil {
					um.mu.Unlock()
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存 UPS 设置失败：" + err.Error()})
					return
				}
			}
			um.settings = valid
			um.settingsGen++
			um.failStreak = 0
			um.shutdownSince = time.Time{}
			um.shutdownTriggered = false
			um.lastShutdownError = ""
			um.poweroffRetryAt = time.Time{}
			if !valid.Enabled {
				um.lastReading = UPSReading{
					State:     "disabled",
					CheckedAt: um.nowFn().UTC().Format(time.RFC3339),
				}
			}
			um.mu.Unlock()

			um.wakeMonitor()
			if valid.Enabled {
				um.pollOnce(r.Context())
			}
			writeJSON(w, http.StatusOK, um.statusView(r.Context()))
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET 和 PUT"})
		}
	case "test":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		if !managementOriginOK(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源测试 UPS"})
			return
		}
		um.mu.Lock()
		probeCfg := um.settings
		um.mu.Unlock()
		if r.Body != nil {
			var override UPSSettings
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
			if err := dec.Decode(&override); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "UPS 测试参数 JSON 格式无效"})
				return
			}
			if strings.TrimSpace(override.UPSName) != "" {
				probeCfg.UPSName = override.UPSName
			}
			if strings.TrimSpace(override.Host) != "" {
				probeCfg.Host = override.Host
			}
			if override.Port > 0 {
				probeCfg.Port = override.Port
			}
			if override.LowBatteryPct > 0 {
				probeCfg.LowBatteryPct = override.LowBatteryPct
			}
		}
		valid, err := validateUPSSettings(probeCfg)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		reading := um.probe(r.Context(), valid)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      reading.State != "unreachable",
			"reading": reading,
		})
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "未知的 UPS 接口"})
	}
}

func (s *Server) handleUPSDemo(w http.ResponseWriter, r *http.Request) {
	charge := 100.0
	runtimeSec := 2340
	load := 22.0
	inV := 229.4
	outV := 229.4
	st := defaultUPSSettings()
	st.Enabled = true
	reading := UPSReading{
		State:          "online",
		StatusRaw:      "OL",
		Statuses:       []string{"OL"},
		BatteryCharge:  &charge,
		BatteryRuntime: &runtimeSec,
		LoadPct:        &load,
		InputVoltage:   &inV,
		OutputVoltage:  &outV,
		Manufacturer:   "APC",
		Model:          "Back-UPS BK650M2-CH (Demo)",
		Target:         "ups@127.0.0.1:3493",
		CheckedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	sub := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/harbordesk/ups"), "/")
	if sub == "test" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reading": reading})
		return
	}
	if sub == "settings" {
		writeJSON(w, http.StatusOK, st)
		return
	}
	writeJSON(w, http.StatusOK, UPSStatusView{
		Settings:  st,
		Reading:   reading,
		UpscReady: true,
	})
}
