package server

import (
	"context"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"harbordesk/internal/syshelper"
)

func (s *Server) handleHostNetwork(w http.ResponseWriter, r *http.Request) {
	sub := strings.TrimPrefix(r.URL.Path, "/api/host/network")
	sub = strings.TrimPrefix(sub, "/")
	hm := s.hostMgr()
	actor := s.hostActor(r)

	switch sub {
	case "", "overview":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			now := time.Now()
			if len(hm.traffic) == 0 {
				for i := 19; i >= 0; i-- {
					t := now.Add(-time.Duration(i*3) * time.Second)
					phase := float64(20 - i)
					hm.traffic = append(hm.traffic, syshelper.NetTrafficPoint{
						Timestamp: t.Format("15:04:05"),
						Interface: "eno1",
						RxBytesPS: (48 + 34*math.Sin(phase*0.45) + 18*math.Cos(phase*0.2)) * 1024 * 1024,
						TxBytesPS: (18 + 12*math.Sin(phase*0.4+0.6)) * 1024 * 1024,
					})
				}
			} else {
				phase := float64(now.Unix() % 60)
				hm.traffic = append(hm.traffic, syshelper.NetTrafficPoint{
					Timestamp: now.Format("15:04:05"),
					Interface: "eno1",
					RxBytesPS: (56 + 32*math.Sin(phase*0.35)) * 1024 * 1024,
					TxBytesPS: (20 + 11*math.Cos(phase*0.25)) * 1024 * 1024,
				})
				if len(hm.traffic) > 30 {
					hm.traffic = hm.traffic[len(hm.traffic)-30:]
				}
			}
			out := hm.demoNet
			out.TrafficHistory = append([]syshelper.NetTrafficPoint(nil), hm.traffic...)
			if out.Rollback.Pending {
				rem := int(time.Until(time.Unix(out.Rollback.DeadlineUnix, 0)).Seconds())
				if rem <= 0 {
					out.Rollback = syshelper.NetRollbackState{}
					hm.demoNet.Rollback = syshelper.NetRollbackState{}
				} else {
					out.Rollback.RemainingSec = rem
				}
			}
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}

		var ov syshelper.NetOverview
		if hm.helper.SocketExists() {
			if err := hm.helper.Call(r.Context(), "net.overview", actor, nil, &ov); err != nil {
				log.Printf("[host/network] net.overview call failed: %v", err)
				ov = readOnlyNetOverview()
				ov.Notice = fmt.Sprintf("harbordesk-syshelper 调用失败：%v（当前仅展示只读网络视图）", err)
			}
		} else {
			ov = readOnlyNetOverview()
			ov.Notice = "未连接 harbordesk-syshelper，当前仅展示只读网络视图。"
		}
		gw, dns, v4Map, v6Map := localIPStrings(r.Context())
		if ov.DefaultGateway == "" {
			ov.DefaultGateway = gw
		}
		if len(ov.DNSServers) == 0 {
			ov.DNSServers = dns
		}
		for i := range ov.Interfaces {
			name := ov.Interfaces[i].Name
			if len(ov.Interfaces[i].IPv4) == 0 {
				ov.Interfaces[i].IPv4 = v4Map[name]
			}
			if len(ov.Interfaces[i].IPv6) == 0 {
				ov.Interfaces[i].IPv6 = v6Map[name]
			}
			if ov.Interfaces[i].IPv4 == nil {
				ov.Interfaces[i].IPv4 = []string{}
			}
			if ov.Interfaces[i].IPv6 == nil {
				ov.Interfaces[i].IPv6 = []string{}
			}
		}
		ov.Routes = readHostRoutes(r.Context())
		if len(ov.ListeningPorts) == 0 {
			ov.ListeningPorts = readListeningPorts(r.Context())
		}
		ov.TrafficHistory = hm.sampleTraffic(ov.Interfaces)
		writeJSON(w, http.StatusOK, ov)

	case "apply":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.NetApplyRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateInterfaceName(req.Interface); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if strings.TrimSpace(req.Connection) != "" {
			if err := syshelper.ValidateConnName(req.Connection); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
		}
		if req.IPv4Method == "manual" {
			if err := syshelper.ValidateIPv4CIDR(req.Address); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
		}
		if s.cfg.Demo {
			deadline := time.Now().Add(syshelper.NetworkRollbackSec * time.Second)
			hm.mu.Lock()
			hm.demoNet.Rollback = syshelper.NetRollbackState{
				Pending:      true,
				Connection:   req.Connection,
				Interface:    req.Interface,
				DeadlineUnix: deadline.Unix(),
				RemainingSec: syshelper.NetworkRollbackSec,
			}
			st := hm.demoNet.Rollback
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, st)
			return
		}
		var st syshelper.NetRollbackState
		if err := hm.helper.Call(r.Context(), "net.apply", actor, req, &st); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "应用网络配置（待 60s 确认）", fmt.Sprintf("actor=%s con=%s method=%s addr=%s", actor, req.Connection, req.IPv4Method, req.Address))
		writeJSON(w, http.StatusOK, st)

	case "confirm":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			hm.demoNet.Rollback = syshelper.NetRollbackState{}
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, syshelper.NetRollbackState{})
			return
		}
		var st syshelper.NetRollbackState
		if err := hm.helper.Call(r.Context(), "net.confirm", actor, nil, &st); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "确认保留网络配置", fmt.Sprintf("actor=%s", actor))
		writeJSON(w, http.StatusOK, st)

	case "rollback":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			hm.demoNet.Rollback = syshelper.NetRollbackState{}
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, syshelper.NetRollbackState{})
			return
		}
		var st syshelper.NetRollbackState
		if err := hm.helper.Call(r.Context(), "net.rollback", actor, nil, &st); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "WARN", "回滚网络配置", fmt.Sprintf("actor=%s", actor))
		writeJSON(w, http.StatusOK, st)

	case "diag":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		if hm.diagRL != nil && !hm.diagRL.allow(actor+":"+requestClientIP(r)) {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "网络诊断请求过于频繁，请稍后重试"})
			return
		}
		var req syshelper.NetDiagRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		switch req.Kind {
		case "ping", "dns", "tcp":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "不支持的诊断类型（仅支持 ping / dns / tcp）"})
			return
		}
		if err := syshelper.ValidateDiagTarget(req.Target); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, syshelper.NetDiagResult{
				Kind:    req.Kind,
				Target:  req.Target,
				OK:      true,
				Latency: "1.4 ms",
				Output:  fmt.Sprintf("演示模式：对 %s 的 %s 探测可达（模拟结果）", req.Target, req.Kind),
			})
			return
		}
		writeJSON(w, http.StatusOK, runNetworkDiag(r.Context(), req))

	case "device":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.NetDeviceActionRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateInterfaceName(req.Interface); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if req.Action != "up" && req.Action != "down" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "操作仅支持 up 或 down"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			for i := range hm.demoNet.Interfaces {
				if hm.demoNet.Interfaces[i].Name == req.Interface {
					if req.Action == "down" && hm.demoNet.Interfaces[i].DefaultRoute {
						hm.mu.Unlock()
						writeJSON(w, http.StatusForbidden, map[string]string{"error": "硬保护拦截：禁止停用当前唯一承载默认路由的网卡 " + req.Interface})
						return
					}
					hm.demoNet.Interfaces[i].Active = req.Action == "up"
					if req.Action == "up" {
						hm.demoNet.Interfaces[i].State = "UP"
						hm.demoNet.Interfaces[i].NMState = "connected"
						hm.demoNet.Interfaces[i].Connection = "hd-" + req.Interface
					} else {
						hm.demoNet.Interfaces[i].State = "DOWN"
						hm.demoNet.Interfaces[i].NMState = "disconnected"
						hm.demoNet.Interfaces[i].Connection = ""
					}
				}
			}
			out := hm.demoNet
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var ov syshelper.NetOverview
		if err := hm.helper.Call(r.Context(), "net.device.action", actor, req, &ov); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "切换网卡状态", fmt.Sprintf("actor=%s iface=%s action=%s", actor, req.Interface, req.Action))
		writeJSON(w, http.StatusOK, ov)

	case "wifi/radio":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.WifiRadioRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if s.cfg.Demo {
			v := req.Enabled
			hm.mu.Lock()
			hm.demoNet.WifiEnabled = &v
			out := hm.demoNet
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var ov syshelper.NetOverview
		if err := hm.helper.Call(r.Context(), "net.wifi.radio", actor, req, &ov); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "切换 Wi-Fi 开关", fmt.Sprintf("actor=%s enabled=%v", actor, req.Enabled))
		writeJSON(w, http.StatusOK, ov)

	case "wifi/scan":
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET / POST"})
			return
		}
		iface := strings.TrimSpace(r.URL.Query().Get("interface"))
		if r.Method == http.MethodPost && iface == "" {
			var body struct {
				Interface string `json:"interface"`
			}
			if err := decodeBody(w, r, &body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
				return
			}
			iface = strings.TrimSpace(body.Interface)
		}
		if err := syshelper.ValidateInterfaceName(iface); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, syshelper.WifiScanResult{
				Interface: iface,
				Networks: []syshelper.WifiNetwork{
					{SSID: "Home-5G", Signal: 88, Security: "WPA2", InUse: false},
					{SSID: "Home-2.4G", Signal: 76, Security: "WPA2", InUse: false},
					{SSID: "Guest-WiFi", Signal: 52, Security: "", InUse: false},
				},
			})
			return
		}
		var res syshelper.WifiScanResult
		if err := hm.helper.Call(r.Context(), "net.wifi.scan", actor, map[string]string{"interface": iface}, &res); err != nil {
			formatHostErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)

	case "wifi/connect":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.WifiConnectRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateInterfaceName(req.Interface); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := syshelper.ValidateSSID(req.SSID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := syshelper.ValidateWifiPassword(req.Password); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			v := true
			hm.mu.Lock()
			hm.demoNet.WifiEnabled = &v
			for i := range hm.demoNet.Interfaces {
				if hm.demoNet.Interfaces[i].Name == req.Interface {
					hm.demoNet.Interfaces[i].State = "UP"
					hm.demoNet.Interfaces[i].Active = true
					hm.demoNet.Interfaces[i].NMState = "connected"
					hm.demoNet.Interfaces[i].Connection = req.SSID
					hm.demoNet.Interfaces[i].IPv4 = []string{"10.10.10.123/24"}
				}
			}
			out := hm.demoNet
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var ov syshelper.NetOverview
		if err := hm.helper.Call(r.Context(), "net.wifi.connect", actor, req, &ov); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "连接 Wi-Fi", fmt.Sprintf("actor=%s iface=%s ssid=%q", actor, req.Interface, req.SSID))
		writeJSON(w, http.StatusOK, ov)

	case "wifi/disconnect":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req struct {
			Interface string `json:"interface"`
		}
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateInterfaceName(req.Interface); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			for i := range hm.demoNet.Interfaces {
				if hm.demoNet.Interfaces[i].Name == req.Interface {
					hm.demoNet.Interfaces[i].State = "DOWN"
					hm.demoNet.Interfaces[i].Active = false
					hm.demoNet.Interfaces[i].NMState = "disconnected"
					hm.demoNet.Interfaces[i].Connection = ""
					hm.demoNet.Interfaces[i].IPv4 = []string{}
				}
			}
			out := hm.demoNet
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var ov syshelper.NetOverview
		if err := hm.helper.Call(r.Context(), "net.wifi.disconnect", actor, req, &ov); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "断开 Wi-Fi", fmt.Sprintf("actor=%s iface=%s", actor, req.Interface))
		writeJSON(w, http.StatusOK, ov)

	case "connection/delete":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req struct {
			Connection string `json:"connection"`
		}
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateConnName(req.Connection); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			for i := range hm.demoNet.Interfaces {
				if hm.demoNet.Interfaces[i].Connection == req.Connection || hm.demoNet.Interfaces[i].SavedConnection == req.Connection {
					if hm.demoNet.Interfaces[i].DefaultRoute {
						hm.mu.Unlock()
						writeJSON(w, http.StatusForbidden, map[string]string{"error": "硬保护拦截：禁止删除当前唯一默认路由连接 " + req.Connection})
						return
					}
					hm.demoNet.Interfaces[i].Connection = ""
					hm.demoNet.Interfaces[i].SavedConnection = ""
					hm.demoNet.Interfaces[i].Active = false
					hm.demoNet.Interfaces[i].State = "DOWN"
					hm.demoNet.Interfaces[i].IPv4 = []string{}
				}
			}
			out := hm.demoNet
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var ov syshelper.NetOverview
		if err := hm.helper.Call(r.Context(), "net.connection.delete", actor, req, &ov); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "删除网络连接配置", fmt.Sprintf("actor=%s con=%s", actor, req.Connection))
		writeJSON(w, http.StatusOK, ov)

	default:
		http.NotFound(w, r)
	}
}

func (hm *hostRuntime) sampleTraffic(ifaces []syshelper.NetInterface) []syshelper.NetTrafficPoint {
	hm.mu.Lock()
	defer hm.mu.Unlock()
	now := time.Now()
	if !hm.lastSampleAt.IsZero() {
		elapsed := now.Sub(hm.lastSampleAt).Seconds()
		if elapsed >= 0.5 {
			var primary string
			for _, iface := range ifaces {
				if iface.State == "UP" && iface.DefaultRoute && iface.Kind != "loopback" && iface.Kind != "bridge" && iface.Kind != "virtual" {
					primary = iface.Name
					break
				}
			}
			if primary == "" {
				for _, iface := range ifaces {
					if iface.State == "UP" && (iface.Kind == "ethernet" || iface.Kind == "wireless") {
						primary = iface.Name
						break
					}
				}
			}
			if primary != "" {
				for _, iface := range ifaces {
					if iface.Name != primary {
						continue
					}
					if prev, ok := hm.lastCounters[primary]; ok {
						if iface.Counters.RxBytes < prev.RxBytes || iface.Counters.TxBytes < prev.TxBytes {
							// Counter reset or wrap; skip point instead of recording 0.
							break
						}
						rxDiff := float64(iface.Counters.RxBytes - prev.RxBytes)
						txDiff := float64(iface.Counters.TxBytes - prev.TxBytes)
						hm.traffic = append(hm.traffic, syshelper.NetTrafficPoint{
							Timestamp: now.Format("15:04:05"),
							Interface: primary,
							RxBytesPS: rxDiff / elapsed,
							TxBytesPS: txDiff / elapsed,
						})
						if len(hm.traffic) > 30 {
							hm.traffic = hm.traffic[len(hm.traffic)-30:]
						}
					}
				}
			}
		}
	}
	next := map[string]syshelper.NetCounter{}
	for _, iface := range ifaces {
		next[iface.Name] = iface.Counters
	}
	hm.lastCounters = next
	hm.lastSampleAt = now
	return append([]syshelper.NetTrafficPoint(nil), hm.traffic...)
}

func readOnlyNetOverview() syshelper.NetOverview {
	ov := syshelper.NetOverview{
		Manager:        "readonly",
		Interfaces:     []syshelper.NetInterface{},
		DNSServers:     []string{},
		Routes:         []syshelper.NetRoute{},
		ListeningPorts: []syshelper.NetPort{},
	}
	raw, _ := os.ReadFile("/proc/net/dev")
	counters := syshelper.ParseProcNetDev(string(raw))
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagLoopback != 0 || strings.HasPrefix(iface.Name, "veth") {
				continue
			}
			if iface.Name == "docker0" || strings.HasPrefix(iface.Name, "br-") {
				ov.BridgeCount++
				continue
			}
			state := "DOWN"
			if iface.Flags&net.FlagUp != 0 {
				state = "UP"
			}
			ov.Interfaces = append(ov.Interfaces, syshelper.NetInterface{
				Name:     iface.Name,
				Kind:     "ethernet",
				State:    state,
				MAC:      iface.HardwareAddr.String(),
				MTU:      iface.MTU,
				IPv4:     []string{},
				IPv6:     []string{},
				Counters: counters[iface.Name],
			})
		}
	}
	return ov
}

func readHostRoutes(ctx context.Context) []syshelper.NetRoute {
	subCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(subCtx, "ip", "route").Output()
	if err != nil {
		return []syshelper.NetRoute{}
	}
	var routes []syshelper.NetRoute
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		rt := syshelper.NetRoute{Destination: fields[0]}
		for i := 1; i < len(fields)-1; i++ {
			switch fields[i] {
			case "via":
				rt.Gateway = fields[i+1]
			case "dev":
				rt.Interface = fields[i+1]
			case "metric":
				rt.Metric = fields[i+1]
			case "proto":
				rt.Proto = fields[i+1]
			}
		}
		routes = append(routes, rt)
	}
	return routes
}

func readListeningPorts(ctx context.Context) []syshelper.NetPort {
	subCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(subCtx, "ss", "-tulnpH").Output()
	if err != nil {
		return []syshelper.NetPort{}
	}
	return syshelper.ParseSSListeningPorts(string(out))
}

func runNetworkDiag(ctx context.Context, req syshelper.NetDiagRequest) syshelper.NetDiagResult {
	res := syshelper.NetDiagResult{Kind: req.Kind, Target: req.Target}
	start := time.Now()
	switch req.Kind {
	case "dns":
		subCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ips, err := net.DefaultResolver.LookupHost(subCtx, req.Target)
		res.Latency = time.Since(start).Round(time.Millisecond).String()
		if err != nil {
			res.Output = err.Error()
			return res
		}
		res.OK = true
		res.Output = strings.Join(ips, "\n")
		return res
	case "tcp":
		port := req.Port
		if port <= 0 || port > 65535 {
			port = 445
		}
		addr := net.JoinHostPort(req.Target, fmt.Sprintf("%d", port))
		dialer := net.Dialer{Timeout: 3 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		res.Latency = time.Since(start).Round(time.Millisecond).String()
		if err != nil {
			res.Output = fmt.Sprintf("连接 %s 失败: %v", addr, err)
			return res
		}
		_ = conn.Close()
		res.OK = true
		res.Output = fmt.Sprintf("TCP %s 连接成功", addr)
		return res
	case "ping":
		pingBin, err := exec.LookPath("ping")
		if err != nil {
			res.Output = "当前环境未安装 ping 工具"
			return res
		}
		subCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		out, err := exec.CommandContext(subCtx, pingBin, "-c", "3", "-W", "2", req.Target).CombinedOutput()
		res.Latency = time.Since(start).Round(time.Millisecond).String()
		res.OK = err == nil
		res.Output = strings.TrimSpace(string(out))
		return res
	default:
		res.OK = false
		res.Output = fmt.Sprintf("不支持的诊断类型: %s", req.Kind)
		return res
	}
}
