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
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	fsstore "harbordesk/internal/fileshelf/store"
	"harbordesk/internal/httpx"
	"harbordesk/internal/workspace"
)

const (
	ddnsMaxHistory       = 30
	ddnsDefaultInterval  = 5
	ddnsMinInterval      = 1
	ddnsMaxInterval      = 1440
	ddnsHTTPTimeout      = 15 * time.Second
	ddnsDefaultProbeIPv4 = "https://api.ipify.org"
	ddnsDefaultProbeIPv6 = "https://api6.ipify.org"
)

// Overridable in unit tests.
var (
	ddnsCloudflareAPIBase = "https://api.cloudflare.com/client/v4"
	ddnsDuckDNSUpdateURL  = "https://www.duckdns.org/update"
)

var reDDNSDomain = regexp.MustCompile(`^(\*\.)?[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)+$`)

type ddnsSettingsStored struct {
	Enabled         bool   `json:"enabled"`
	Provider        string `json:"provider"` // cloudflare | duckdns | custom
	Domain          string `json:"domain"`
	Zone            string `json:"zone,omitempty"`
	Username        string `json:"username,omitempty"`
	Secret          string `json:"secret,omitempty"` // encrypted at rest
	Proxied         bool   `json:"proxied,omitempty"`
	CustomURL       string `json:"customUrl,omitempty"`
	IntervalMinutes int    `json:"intervalMinutes"`
	EnableIPv4      bool   `json:"enableIpv4"`
	EnableIPv6      bool   `json:"enableIpv6"`
	IPv4ProbeURL    string `json:"ipv4ProbeUrl,omitempty"`
	IPv6ProbeURL    string `json:"ipv6ProbeUrl,omitempty"`
}

type ddnsHistoryEntry struct {
	At      string `json:"at"`
	Status  string `json:"status"` // ok | unchanged | error
	IPv4    string `json:"ipv4,omitempty"`
	IPv6    string `json:"ipv6,omitempty"`
	Message string `json:"message"`
}

type ddnsStatusState struct {
	LastCheckAt  string             `json:"lastCheckAt,omitempty"`
	LastUpdateAt string             `json:"lastUpdateAt,omitempty"`
	LastIPv4     string             `json:"lastIpv4,omitempty"`
	LastIPv6     string             `json:"lastIpv6,omitempty"`
	LastStatus   string             `json:"lastStatus"` // disabled | idle | ok | unchanged | error
	LastError    string             `json:"lastError,omitempty"`
	History      []ddnsHistoryEntry `json:"history"`
}

type ddnsSettingsView struct {
	Enabled         bool   `json:"enabled"`
	Provider        string `json:"provider"`
	Domain          string `json:"domain"`
	Zone            string `json:"zone"`
	Username        string `json:"username"`
	HasSecret       bool   `json:"hasSecret"`
	Proxied         bool   `json:"proxied"`
	CustomURL       string `json:"customUrl"`
	IntervalMinutes int    `json:"intervalMinutes"`
	EnableIPv4      bool   `json:"enableIpv4"`
	EnableIPv6      bool   `json:"enableIpv6"`
	IPv4ProbeURL    string `json:"ipv4ProbeUrl"`
	IPv6ProbeURL    string `json:"ipv6ProbeUrl"`
}

type ddnsResponseView struct {
	Settings          ddnsSettingsView `json:"settings"`
	Status            ddnsStatusState  `json:"status"`
	Running           bool             `json:"running"`
	DDClientInstalled bool             `json:"ddclientInstalled"`
}

type ddnsSettingsPayload struct {
	Enabled         *bool   `json:"enabled"`
	Provider        string  `json:"provider"`
	Domain          string  `json:"domain"`
	Zone            string  `json:"zone"`
	Username        string  `json:"username"`
	Secret          *string `json:"secret"`
	ClearSecret     bool    `json:"clearSecret"`
	Proxied         *bool   `json:"proxied"`
	CustomURL       string  `json:"customUrl"`
	IntervalMinutes *int    `json:"intervalMinutes"`
	EnableIPv4      *bool   `json:"enableIpv4"`
	EnableIPv6      *bool   `json:"enableIpv6"`
	IPv4ProbeURL    string  `json:"ipv4ProbeUrl"`
	IPv6ProbeURL    string  `json:"ipv6ProbeUrl"`
}

type proxyDraftConfig struct {
	Domain         string `json:"domain"`
	AcmeEmail      string `json:"acmeEmail"`
	InternalTLS    bool   `json:"internalTls"`
	OpenFirewall   bool   `json:"openFirewall"`
	HarbordeskPort int    `json:"harbordeskPort"`
	ExtraConfig    string `json:"extraConfig"`
}

type proxyConfigView struct {
	Draft             proxyDraftConfig `json:"draft"`
	CaddyInstalled    bool             `json:"caddyInstalled"`
	DDClientInstalled bool             `json:"ddclientInstalled"`
	CookieSecure      bool             `json:"cookieSecure"`
	TrustedProxies    string           `json:"trustedProxies"`
	ListenPort        int              `json:"listenPort"`
	PublicShareURL    string           `json:"publicShareUrl"`
}

func defaultDDNSSettings() ddnsSettingsStored {
	return ddnsSettingsStored{
		Enabled:         false,
		Provider:        "cloudflare",
		IntervalMinutes: ddnsDefaultInterval,
		EnableIPv4:      true,
		EnableIPv6:      false,
	}
}

func defaultProxyDraft() proxyDraftConfig {
	return proxyDraftConfig{
		Domain:         "",
		AcmeEmail:      "",
		InternalTLS:    false,
		OpenFirewall:   false,
		HarbordeskPort: 8080,
		ExtraConfig:    "",
	}
}

type ddnsManager struct {
	mu          sync.Mutex
	settingsDoc *workspace.Document
	statusDoc   *workspace.Document
	settings    ddnsSettingsStored
	status      ddnsStatusState
	running     bool
	wakeCh      chan struct{}
	closed      bool
	demo        bool
	client      *http.Client
	nowFn       func() time.Time
}

func newDDNSHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       ddnsHTTPTimeout,
		Transport:     httpx.NewSafeTransport(ddnsHTTPTimeout),
		CheckRedirect: httpx.SafeRedirectCheck(5, nil),
	}
}

func newDDNSManager(settingsDoc, statusDoc *workspace.Document, demo bool) *ddnsManager {
	m := &ddnsManager{
		settingsDoc: settingsDoc,
		statusDoc:   statusDoc,
		settings:    defaultDDNSSettings(),
		status: ddnsStatusState{
			LastStatus: "disabled",
			History:    []ddnsHistoryEntry{},
		},
		wakeCh: make(chan struct{}, 1),
		demo:   demo,
		client: newDDNSHTTPClient(),
		nowFn:  time.Now,
	}
	if settingsDoc != nil {
		if raw, err := settingsDoc.Load(); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			loaded := defaultDDNSSettings()
			if json.Unmarshal(raw, &loaded) == nil {
				if loaded.Secret != "" {
					if plain, derr := fsstore.UnprotectConfigJSON(loaded.Secret); derr == nil {
						loaded.Secret = plain
					} else {
						log.Printf("[ddns] warning: failed to decrypt secret: %v", derr)
						loaded.Secret = ""
					}
				}
				loaded = normalizeDDNSSettings(loaded)
				m.settings = loaded
			}
		}
	}
	if statusDoc != nil {
		if raw, err := statusDoc.Load(); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			var st ddnsStatusState
			if json.Unmarshal(raw, &st) == nil {
				if st.History == nil {
					st.History = []ddnsHistoryEntry{}
				}
				if len(st.History) > ddnsMaxHistory {
					st.History = st.History[:ddnsMaxHistory]
				}
				m.status = st
			}
		}
	}
	if !m.settings.Enabled {
		m.status.LastStatus = "disabled"
	} else if m.status.LastStatus == "" || m.status.LastStatus == "disabled" {
		m.status.LastStatus = "idle"
	}
	return m
}

func normalizeDDNSSettings(st ddnsSettingsStored) ddnsSettingsStored {
	st.Provider = strings.ToLower(strings.TrimSpace(st.Provider))
	if st.Provider != "cloudflare" && st.Provider != "duckdns" && st.Provider != "custom" {
		st.Provider = "cloudflare"
	}
	st.Domain = strings.TrimSpace(st.Domain)
	st.Zone = strings.TrimSpace(st.Zone)
	st.Username = strings.TrimSpace(st.Username)
	st.CustomURL = strings.TrimSpace(st.CustomURL)
	st.IPv4ProbeURL = strings.TrimSpace(st.IPv4ProbeURL)
	st.IPv6ProbeURL = strings.TrimSpace(st.IPv6ProbeURL)
	if st.IntervalMinutes < ddnsMinInterval {
		st.IntervalMinutes = ddnsDefaultInterval
	}
	if st.IntervalMinutes > ddnsMaxInterval {
		st.IntervalMinutes = ddnsMaxInterval
	}
	return st
}

func validateDDNSHTTPURL(raw string, label string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("%s 必须是有效的 http:// 或 https:// 地址", label)
	}
	return nil
}

func validateDDNSSettings(st ddnsSettingsStored) error {
	if err := validateDDNSHTTPURL(st.IPv4ProbeURL, "IPv4 探测地址"); err != nil {
		return err
	}
	if err := validateDDNSHTTPURL(st.IPv6ProbeURL, "IPv6 探测地址"); err != nil {
		return err
	}
	if !st.Enabled {
		if st.CustomURL != "" {
			probe := strings.NewReplacer("{ip}", "1.2.3.4", "{ipv6}", "2001:db8::1", "{domain}", "example.com", "{username}", "user", "{password}", "pass").Replace(st.CustomURL)
			if err := validateDDNSHTTPURL(probe, "自定义更新 URL"); err != nil {
				return err
			}
		}
		return nil
	}
	if !st.EnableIPv4 && !st.EnableIPv6 {
		return errors.New("启用 DDNS 时至少需要开启 IPv4 或 IPv6")
	}
	switch st.Provider {
	case "cloudflare":
		if st.Domain == "" || !reDDNSDomain.MatchString(st.Domain) {
			return errors.New("请填写有效的 Cloudflare 域名（例如 nas.example.com）")
		}
		if strings.TrimSpace(st.Secret) == "" {
			return errors.New("请填写 Cloudflare API Token（需具备 DNS:Edit 权限）")
		}
	case "duckdns":
		if st.Domain == "" {
			return errors.New("请填写 DuckDNS 子域名（例如 mynas 或 mynas.duckdns.org）")
		}
		if strings.TrimSpace(st.Secret) == "" {
			return errors.New("请填写 DuckDNS Token")
		}
	case "custom":
		if st.CustomURL == "" {
			return errors.New("请填写自定义 DDNS 更新 URL")
		}
		probe := strings.NewReplacer("{ip}", "1.2.3.4", "{ipv6}", "2001:db8::1", "{domain}", "example.com", "{username}", "user", "{password}", "pass").Replace(st.CustomURL)
		if err := validateDDNSHTTPURL(probe, "自定义更新 URL"); err != nil {
			return err
		}
	default:
		return errors.New("不支持的 DDNS 服务商")
	}
	return nil
}

func (m *ddnsManager) saveSettingsLocked() error {
	if m.settingsDoc == nil {
		return nil
	}
	stored := m.settings
	if stored.Secret != "" {
		enc, err := fsstore.ProtectConfigJSON(stored.Secret)
		if err != nil {
			return err
		}
		stored.Secret = enc
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return m.settingsDoc.Save(raw)
}

func (m *ddnsManager) saveStatusLocked() {
	if m.statusDoc == nil {
		return
	}
	if len(m.status.History) > ddnsMaxHistory {
		m.status.History = m.status.History[:ddnsMaxHistory]
	}
	raw, err := json.Marshal(m.status)
	if err != nil {
		return
	}
	_ = m.statusDoc.Save(raw)
}

func (m *ddnsManager) wake() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

func (m *ddnsManager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.wake()
}

func (m *ddnsManager) view(ddclientInstalled bool) ddnsResponseView {
	m.mu.Lock()
	defer m.mu.Unlock()
	hist := make([]ddnsHistoryEntry, len(m.status.History))
	copy(hist, m.status.History)
	st := m.status
	st.History = hist
	return ddnsResponseView{
		Settings: ddnsSettingsView{
			Enabled:         m.settings.Enabled,
			Provider:        m.settings.Provider,
			Domain:          m.settings.Domain,
			Zone:            m.settings.Zone,
			Username:        m.settings.Username,
			HasSecret:       m.settings.Secret != "",
			Proxied:         m.settings.Proxied,
			CustomURL:       m.settings.CustomURL,
			IntervalMinutes: m.settings.IntervalMinutes,
			EnableIPv4:      m.settings.EnableIPv4,
			EnableIPv6:      m.settings.EnableIPv6,
			IPv4ProbeURL:    m.settings.IPv4ProbeURL,
			IPv6ProbeURL:    m.settings.IPv6ProbeURL,
		},
		Status:            st,
		Running:           m.running,
		DDClientInstalled: ddclientInstalled,
	}
}

func (m *ddnsManager) updateSettings(p ddnsSettingsPayload) (ddnsResponseView, error) {
	m.mu.Lock()
	next := m.settings
	if p.Enabled != nil {
		next.Enabled = *p.Enabled
	}
	if p.Provider != "" {
		next.Provider = p.Provider
	}
	next.Domain = p.Domain
	next.Zone = p.Zone
	next.Username = p.Username
	if p.ClearSecret {
		next.Secret = ""
	} else if p.Secret != nil && strings.TrimSpace(*p.Secret) != "" {
		next.Secret = strings.TrimSpace(*p.Secret)
	}
	if p.Proxied != nil {
		next.Proxied = *p.Proxied
	}
	next.CustomURL = p.CustomURL
	if p.IntervalMinutes != nil {
		next.IntervalMinutes = *p.IntervalMinutes
	}
	if p.EnableIPv4 != nil {
		next.EnableIPv4 = *p.EnableIPv4
	}
	if p.EnableIPv6 != nil {
		next.EnableIPv6 = *p.EnableIPv6
	}
	next.IPv4ProbeURL = p.IPv4ProbeURL
	next.IPv6ProbeURL = p.IPv6ProbeURL

	next = normalizeDDNSSettings(next)
	if err := validateDDNSSettings(next); err != nil {
		m.mu.Unlock()
		return ddnsResponseView{}, err
	}

	prevEnabled := m.settings.Enabled
	m.settings = next
	if err := m.saveSettingsLocked(); err != nil {
		m.mu.Unlock()
		return ddnsResponseView{}, err
	}
	if !next.Enabled {
		m.status.LastStatus = "disabled"
		m.status.LastError = ""
		m.saveStatusLocked()
	} else if !prevEnabled || m.status.LastStatus == "disabled" {
		m.status.LastStatus = "idle"
		m.status.LastError = ""
		m.saveStatusLocked()
	}
	m.mu.Unlock()

	if next.Enabled {
		m.wake()
	}
	_, _, ddnsInst := cachedInfraTools()
	return m.view(ddnsInst), nil
}

func (m *ddnsManager) probeIP(ctx context.Context, probeURL string, wantV6 bool) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "HarborDesk-DDNS/1.0")
	resp, err := m.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("探测接口返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return "", err
	}
	txt := strings.TrimSpace(string(raw))
	ip := net.ParseIP(txt)
	if ip == nil {
		return "", fmt.Errorf("探测接口返回无效 IP：%q", txt)
	}
	isV4 := ip.To4() != nil
	if wantV6 && isV4 {
		return "", errors.New("IPv6 探测返回了 IPv4 地址")
	}
	if !wantV6 && !isV4 {
		return "", errors.New("IPv4 探测返回了 IPv6 地址")
	}
	return ip.String(), nil
}

func (m *ddnsManager) syncCloudflare(ctx context.Context, cfg ddnsSettingsStored, ipv4, ipv6 string) error {
	base := strings.TrimRight(ddnsCloudflareAPIBase, "/")
	doCF := func(method, endpoint string, body any, out any) error {
		var rdr io.Reader
		if body != nil {
			buf, err := json.Marshal(body)
			if err != nil {
				return err
			}
			rdr = bytes.NewReader(buf)
		}
		req, err := http.NewRequestWithContext(ctx, method, base+endpoint, rdr)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+cfg.Secret)
		req.Header.Set("Content-Type", "application/json")
		resp, err := m.client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return err
		}
		var env struct {
			Success bool `json:"success"`
			Errors  []struct {
				Message string `json:"message"`
			} `json:"errors"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return fmt.Errorf("Cloudflare 返回格式无效 (HTTP %d)", resp.StatusCode)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || !env.Success {
			msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
			if len(env.Errors) > 0 && env.Errors[0].Message != "" {
				msg = env.Errors[0].Message
			}
			return fmt.Errorf("Cloudflare API 错误：%s", msg)
		}
		if out != nil && len(env.Result) > 0 {
			return json.Unmarshal(env.Result, out)
		}
		return nil
	}

	zoneID := cfg.Zone
	// Allow user to enter either zone ID (32-hex) or zone domain name (or leave blank to auto-detect).
	isZoneID := len(zoneID) == 32 && strings.IndexFunc(zoneID, func(r rune) bool {
		return !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'))
	}) == -1
	if !isZoneID {
		lookup := zoneID
		if lookup == "" {
			clean := strings.TrimPrefix(cfg.Domain, "*.")
			parts := strings.Split(clean, ".")
			if len(parts) >= 2 {
				lookup = strings.Join(parts[len(parts)-2:], ".")
			} else {
				lookup = clean
			}
		}
		var zones []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := doCF(http.MethodGet, "/zones?name="+url.QueryEscape(lookup), nil, &zones); err != nil {
			return err
		}
		if len(zones) == 0 {
			return fmt.Errorf("未在 Cloudflare 中找到域名区域 %s，请填写正确的 Zone ID 或域名", lookup)
		}
		zoneID = zones[0].ID
	}

	upsert := func(rtype, ipVal string) error {
		if ipVal == "" {
			return nil
		}
		var records []struct {
			ID      string `json:"id"`
			Content string `json:"content"`
			Proxied bool   `json:"proxied"`
		}
		q := fmt.Sprintf("/zones/%s/dns_records?type=%s&name=%s", url.PathEscape(zoneID), url.QueryEscape(rtype), url.QueryEscape(cfg.Domain))
		if err := doCF(http.MethodGet, q, nil, &records); err != nil {
			return err
		}
		payload := map[string]any{
			"type":    rtype,
			"name":    cfg.Domain,
			"content": ipVal,
			"ttl":     1,
			"proxied": cfg.Proxied,
		}
		if len(records) == 0 {
			return doCF(http.MethodPost, fmt.Sprintf("/zones/%s/dns_records", url.PathEscape(zoneID)), payload, nil)
		}
		if records[0].Content == ipVal && records[0].Proxied == cfg.Proxied {
			return nil
		}
		return doCF(http.MethodPut, fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(records[0].ID)), payload, nil)
	}

	if err := upsert("A", ipv4); err != nil {
		return err
	}
	if err := upsert("AAAA", ipv6); err != nil {
		return err
	}
	return nil
}

func (m *ddnsManager) syncDuckDNS(ctx context.Context, cfg ddnsSettingsStored, ipv4, ipv6 string) error {
	sub := strings.TrimSuffix(strings.ToLower(cfg.Domain), ".duckdns.org")
	sub = strings.TrimSpace(sub)
	if sub == "" {
		return errors.New("DuckDNS 子域名无效")
	}
	u, err := url.Parse(ddnsDuckDNSUpdateURL)
	if err != nil {
		return err
	}
	q := u.Query()
	q.Set("domains", sub)
	q.Set("token", cfg.Secret)
	if cfg.EnableIPv4 && ipv4 != "" {
		q.Set("ip", ipv4)
	}
	if cfg.EnableIPv6 && ipv6 != "" {
		q.Set("ipv6", ipv6)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	txt := strings.TrimSpace(string(body))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !strings.HasPrefix(strings.ToUpper(txt), "OK") {
		return fmt.Errorf("DuckDNS 更新失败（HTTP %d：%s）", resp.StatusCode, txt)
	}
	return nil
}

func (m *ddnsManager) syncCustom(ctx context.Context, cfg ddnsSettingsStored, ipv4, ipv6 string) error {
	replacer := strings.NewReplacer(
		"{ip}", url.QueryEscape(ipv4),
		"{ipv6}", url.QueryEscape(ipv6),
		"{domain}", url.QueryEscape(cfg.Domain),
		"{username}", url.QueryEscape(cfg.Username),
		"{password}", url.QueryEscape(cfg.Secret),
	)
	target := replacer.Replace(cfg.CustomURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "HarborDesk-DDNS/1.0")
	if cfg.Username != "" && cfg.Secret != "" && !strings.Contains(cfg.CustomURL, "{password}") {
		req.SetBasicAuth(cfg.Username, cfg.Secret)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("自定义 DDNS 返回 HTTP %d：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (m *ddnsManager) runOnce(ctx context.Context, force bool) (ddnsStatusState, error) {
	m.mu.Lock()
	if m.running {
		st := m.status
		m.mu.Unlock()
		return st, errors.New("DDNS 正在同步中，请稍候")
	}
	cfg := m.settings
	if !cfg.Enabled {
		m.status.LastStatus = "disabled"
		st := m.status
		m.mu.Unlock()
		if force {
			return st, errors.New("请先启用 DDNS 动态域名")
		}
		return st, nil
	}
	prevV4, prevV6 := m.status.LastIPv4, m.status.LastIPv6
	m.running = true
	m.mu.Unlock()

	now := m.nowFn().UTC().Format(time.RFC3339)
	var ipv4, ipv6 string
	var runErr error
	status := "ok"
	msg := ""

	if m.demo {
		if cfg.EnableIPv4 {
			ipv4 = "203.0.113.42"
		}
		if cfg.EnableIPv6 {
			ipv6 = "2001:db8::42"
		}
		msg = "演示模式：模拟同步成功"
	} else {
		var errs []string
		if cfg.EnableIPv4 {
			probe := cfg.IPv4ProbeURL
			if probe == "" {
				probe = ddnsDefaultProbeIPv4
			}
			v4, err := m.probeIP(ctx, probe, false)
			if err != nil {
				errs = append(errs, "IPv4 探测："+err.Error())
			} else {
				ipv4 = v4
			}
		}
		if cfg.EnableIPv6 {
			probe := cfg.IPv6ProbeURL
			if probe == "" {
				probe = ddnsDefaultProbeIPv6
			}
			v6, err := m.probeIP(ctx, probe, true)
			if err != nil {
				errs = append(errs, "IPv6 探测："+err.Error())
			} else {
				ipv6 = v6
			}
		}
		if ipv4 == "" && ipv6 == "" {
			if len(errs) == 0 {
				errs = append(errs, "未获取到任何公网 IP")
			}
			runErr = errors.New(strings.Join(errs, "；"))
		} else {
			unchanged := !force &&
				(!cfg.EnableIPv4 || ipv4 == prevV4) &&
				(!cfg.EnableIPv6 || ipv6 == prevV6)
			if unchanged {
				status = "unchanged"
				msg = "公网 IP 未变化，跳过提交"
			} else {
				switch cfg.Provider {
				case "cloudflare":
					runErr = m.syncCloudflare(ctx, cfg, ipv4, ipv6)
				case "duckdns":
					runErr = m.syncDuckDNS(ctx, cfg, ipv4, ipv6)
				case "custom":
					runErr = m.syncCustom(ctx, cfg, ipv4, ipv6)
				default:
					runErr = errors.New("不支持的 DDNS 服务商")
				}
				if runErr == nil {
					msg = fmt.Sprintf("已同步至 %s", cfg.Provider)
					if len(errs) > 0 {
						msg += "（部分探测失败：" + strings.Join(errs, "；") + "）"
					}
				}
			}
		}
	}

	if runErr != nil {
		status = "error"
		msg = runErr.Error()
	}

	m.mu.Lock()
	m.running = false
	m.status.LastCheckAt = now
	m.status.LastStatus = status
	if ipv4 != "" {
		m.status.LastIPv4 = ipv4
	}
	if ipv6 != "" {
		m.status.LastIPv6 = ipv6
	}
	if status == "ok" {
		m.status.LastUpdateAt = now
		m.status.LastError = ""
	} else if status == "unchanged" {
		m.status.LastError = ""
	} else if status == "error" {
		m.status.LastError = msg
	}
	// Only append unchanged entries when manually forced or on first status.
	if status != "unchanged" || force || len(m.status.History) == 0 {
		entry := ddnsHistoryEntry{
			At:      now,
			Status:  status,
			IPv4:    ipv4,
			IPv6:    ipv6,
			Message: msg,
		}
		m.status.History = append([]ddnsHistoryEntry{entry}, m.status.History...)
		if len(m.status.History) > ddnsMaxHistory {
			m.status.History = m.status.History[:ddnsMaxHistory]
		}
	}
	m.saveStatusLocked()
	out := m.status
	m.mu.Unlock()
	return out, runErr
}

func (s *Server) initDDNS() error {
	if s.fsDB == nil || s.fsDB.SQL == nil {
		return nil
	}
	settingsDoc, err := workspace.NewDocument(s.fsDB.SQL, "ddns_settings", "")
	if err != nil {
		return err
	}
	statusDoc, err := workspace.NewDocument(s.fsDB.SQL, "ddns_status", "")
	if err != nil {
		return err
	}
	proxyDoc, err := workspace.NewDocument(s.fsDB.SQL, "https_proxy_draft", "")
	if err != nil {
		return err
	}
	s.ddns = newDDNSManager(settingsDoc, statusDoc, s.cfg.Demo)
	s.proxyDraftDoc = proxyDoc
	return nil
}

func (s *Server) runDDNSUpdater(ctx context.Context) {
	if s.ddns == nil {
		return
	}
	for {
		s.ddns.mu.Lock()
		closed := s.ddns.closed
		enabled := s.ddns.settings.Enabled
		intervalMin := s.ddns.settings.IntervalMinutes
		s.ddns.mu.Unlock()
		if closed {
			return
		}
		if intervalMin < ddnsMinInterval {
			intervalMin = ddnsDefaultInterval
		}
		wait := time.Duration(intervalMin) * time.Minute
		if !enabled {
			wait = 10 * time.Minute
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.ddns.wakeCh:
			timer.Stop()
			s.ddns.mu.Lock()
			stillEnabled := s.ddns.settings.Enabled && !s.ddns.closed
			s.ddns.mu.Unlock()
			if stillEnabled {
				runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
				_, _ = s.ddns.runOnce(runCtx, false)
				cancel()
			}
		case <-timer.C:
			if enabled {
				runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
				_, _ = s.ddns.runOnce(runCtx, false)
				cancel()
			}
		}
	}
}

func (s *Server) handleDDNS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.ddns == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "DDNS 模块未初始化"})
		return
	}
	_, _, ddnsInst := cachedInfraTools()
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.ddns.view(ddnsInst))
	case http.MethodPut:
		var payload ddnsSettingsPayload
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&payload); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求 JSON 无效"})
			return
		}
		view, err := s.ddns.updateSettings(payload)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.logs != nil {
			s.logs.recordLog("system", "INFO", "ddns", "更新 DDNS 配置", fmt.Sprintf("enabled=%v provider=%s domain=%s", view.Settings.Enabled, view.Settings.Provider, view.Settings.Domain))
		}
		writeJSON(w, http.StatusOK, view)
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET / PUT"})
	}
}

func (s *Server) handleDDNSRun(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	if s.ddns == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "DDNS 模块未初始化"})
		return
	}
	runCtx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	_, runErr := s.ddns.runOnce(runCtx, true)
	_, _, ddnsInst := cachedInfraTools()
	view := s.ddns.view(ddnsInst)
	if runErr != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  runErr.Error(),
			"result": view,
		})
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) loadProxyDraft() proxyDraftConfig {
	draft := defaultProxyDraft()
	if s.proxyDraftDoc == nil {
		return draft
	}
	raw, err := s.proxyDraftDoc.Load()
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return draft
	}
	_ = json.Unmarshal(raw, &draft)
	if draft.HarbordeskPort <= 0 || draft.HarbordeskPort > 65535 {
		draft.HarbordeskPort = 8080
	}
	return draft
}

func (s *Server) handleProxyConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, caddyInst, ddnsInst := cachedInfraTools()
	publicShareURL := ""
	if s.sharingDoc != nil {
		if st, err := loadSharingSettings(s.sharingDoc); err == nil {
			publicShareURL = st.BaseURL
		}
	}
	makeView := func(draft proxyDraftConfig) proxyConfigView {
		return proxyConfigView{
			Draft:             draft,
			CaddyInstalled:    caddyInst,
			DDClientInstalled: ddnsInst,
			CookieSecure:      s.cfg.CookieSecure,
			TrustedProxies:    strings.TrimSpace(os.Getenv("HARBORDESK_TRUSTED_PROXIES")),
			ListenPort:        s.runningPort(),
			PublicShareURL:    publicShareURL,
		}
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, makeView(s.loadProxyDraft()))
	case http.MethodPut:
		var draft proxyDraftConfig
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&draft); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求 JSON 无效"})
			return
		}
		draft.Domain = strings.TrimSpace(draft.Domain)
		draft.AcmeEmail = strings.TrimSpace(draft.AcmeEmail)
		if draft.Domain != "" && strings.ContainsAny(draft.Domain, " \t\r\n") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "域名不能包含空白字符"})
			return
		}
		if draft.HarbordeskPort == 0 {
			draft.HarbordeskPort = 8080
		}
		if draft.HarbordeskPort < 1 || draft.HarbordeskPort > 65535 || draft.HarbordeskPort == 80 || draft.HarbordeskPort == 443 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Caddy 后端 HarborDesk 端口须为 1–65535，且不能与 80/443 冲突（推荐 8080）"})
			return
		}
		if len(draft.ExtraConfig) > 8192 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "附加 Caddyfile 指令过长（最多 8KB）"})
			return
		}
		if s.proxyDraftDoc != nil {
			raw, err := json.Marshal(draft)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			if err := s.proxyDraftDoc.Save(raw); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
		writeJSON(w, http.StatusOK, makeView(draft))
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET / PUT"})
	}
}
