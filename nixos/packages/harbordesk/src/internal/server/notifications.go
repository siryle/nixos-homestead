package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	fsstore "harbordesk/internal/fileshelf/store"
	"harbordesk/internal/syshelper"
	"harbordesk/internal/workspace"
)

const (
	maxNotificationHistory = 200
	defaultTempThresholdC  = 55
	defaultDiskFreePct     = 10
	defaultCooldownMinutes = 360
	notificationTimeout    = 10 * time.Second
	maxAlertQueueFileBytes = 64 * 1024
	maxAlertQueueRetries   = 5
	engineAlertQueueCap    = 64
)

type notificationEvents struct {
	Smart        bool `json:"smart"`
	Temp         bool `json:"temp"`
	Media        bool `json:"media"`
	DiskSpace    bool `json:"diskSpace"`
	Container    bool `json:"container"`
	Backup       bool `json:"backup"`
	ImageUpdate  bool `json:"imageUpdate"`
	ShareExpiry  bool `json:"shareExpiry"`
	NixosUpgrade bool `json:"nixosUpgrade"`
	UPS          bool `json:"ups"`
}

func defaultNotificationEvents() notificationEvents {
	return notificationEvents{
		Smart:        true,
		Temp:         true,
		DiskSpace:    true,
		Media:        true,
		Container:    true,
		Backup:       true,
		ImageUpdate:  true,
		NixosUpgrade: true,
		UPS:          true,
	}
}

// Overridable in unit tests so Telegram calls can hit httptest.NewServer.
var telegramAPIBaseURL = "https://api.telegram.org"

type webhookStored struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	Secret  string `json:"secret,omitempty"`
}

const defaultWecomAPIBaseURL = "https://qyapi.weixin.qq.com"

type wecomStored struct {
	Enabled    bool   `json:"enabled"`
	CorpID     string `json:"corpId"`
	AgentID    int    `json:"agentId"`
	Secret     string `json:"secret,omitempty"`
	ToUser     string `json:"toUser"`
	MsgType    string `json:"msgType"` // text | markdown
	APIBaseURL string `json:"apiBaseUrl,omitempty"`
}

type telegramStored struct {
	Enabled  bool   `json:"enabled"`
	BotToken string `json:"botToken,omitempty"`
	ChatID   string `json:"chatId"`
}

type smtpStored struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	From     string `json:"from"`
	To       string `json:"to"`
	TLSMode  string `json:"tlsMode"` // starttls | tls | none
}

type notificationSettingsStored struct {
	Enabled              bool               `json:"enabled"`
	TempThresholdC       int                `json:"tempThresholdC"`
	DiskFreePctThreshold int                `json:"diskFreePctThreshold"`
	CooldownMinutes      int                `json:"cooldownMinutes"`
	Events               notificationEvents `json:"events"`
	Webhook              webhookStored      `json:"webhook"`
	Wecom                wecomStored        `json:"wecom"`
	Telegram             telegramStored     `json:"telegram"`
	SMTP                 smtpStored         `json:"smtp"`
}

type webhookView struct {
	Enabled   bool   `json:"enabled"`
	URL       string `json:"url"`
	HasSecret bool   `json:"hasSecret"`
}

type wecomView struct {
	Enabled    bool   `json:"enabled"`
	CorpID     string `json:"corpId"`
	AgentID    int    `json:"agentId"`
	HasSecret  bool   `json:"hasSecret"`
	ToUser     string `json:"toUser"`
	MsgType    string `json:"msgType"`
	APIBaseURL string `json:"apiBaseUrl"`
}

type telegramView struct {
	Enabled     bool   `json:"enabled"`
	HasBotToken bool   `json:"hasBotToken"`
	ChatID      string `json:"chatId"`
}

type smtpView struct {
	Enabled     bool   `json:"enabled"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
	From        string `json:"from"`
	To          string `json:"to"`
	TLSMode     string `json:"tlsMode"`
}

type notificationSettingsView struct {
	Enabled              bool               `json:"enabled"`
	TempThresholdC       int                `json:"tempThresholdC"`
	DiskFreePctThreshold int                `json:"diskFreePctThreshold"`
	CooldownMinutes      int                `json:"cooldownMinutes"`
	Events               notificationEvents `json:"events"`
	Webhook              webhookView        `json:"webhook"`
	Wecom                wecomView          `json:"wecom"`
	Telegram             telegramView       `json:"telegram"`
	SMTP                 smtpView           `json:"smtp"`
}

type webhookUpdate struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	Secret      string `json:"secret,omitempty"`
	ClearSecret bool   `json:"clearSecret,omitempty"`
}

type wecomUpdate struct {
	Enabled     bool   `json:"enabled"`
	CorpID      string `json:"corpId"`
	AgentID     int    `json:"agentId"`
	Secret      string `json:"secret,omitempty"`
	ClearSecret bool   `json:"clearSecret,omitempty"`
	ToUser      string `json:"toUser"`
	MsgType     string `json:"msgType"`
	APIBaseURL  string `json:"apiBaseUrl"`
}

type telegramUpdate struct {
	Enabled       bool   `json:"enabled"`
	BotToken      string `json:"botToken,omitempty"`
	ClearBotToken bool   `json:"clearBotToken,omitempty"`
	ChatID        string `json:"chatId"`
}

type smtpUpdate struct {
	Enabled       bool   `json:"enabled"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	Password      string `json:"password,omitempty"`
	ClearPassword bool   `json:"clearPassword,omitempty"`
	From          string `json:"from"`
	To            string `json:"to"`
	TLSMode       string `json:"tlsMode"`
}

type notificationSettingsUpdate struct {
	Enabled              *bool               `json:"enabled,omitempty"`
	TempThresholdC       *int                `json:"tempThresholdC,omitempty"`
	DiskFreePctThreshold *int                `json:"diskFreePctThreshold,omitempty"`
	CooldownMinutes      *int                `json:"cooldownMinutes,omitempty"`
	Events               *notificationEvents `json:"events,omitempty"`
	Webhook              *webhookUpdate      `json:"webhook,omitempty"`
	Wecom                *wecomUpdate        `json:"wecom,omitempty"`
	Telegram             *telegramUpdate     `json:"telegram,omitempty"`
	SMTP                 *smtpUpdate         `json:"smtp,omitempty"`
}

type NotificationChannelResult struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

type NotificationHistoryEntry struct {
	ID       string                      `json:"id"`
	At       string                      `json:"at"`
	Event    string                      `json:"event"`
	Severity string                      `json:"severity"`
	Title    string                      `json:"title"`
	Body     string                      `json:"body,omitempty"`
	DedupKey string                      `json:"dedupKey,omitempty"`
	Resolved bool                        `json:"resolved,omitempty"`
	Test     bool                        `json:"test,omitempty"`
	Results  []NotificationChannelResult `json:"results"`
}

type activeAlertState struct {
	Event     string    `json:"event"`
	Severity  string    `json:"severity"`
	Title     string    `json:"title"`
	DedupKey  string    `json:"dedupKey"`
	StartedAt time.Time `json:"startedAt"`
}

type alertPayload struct {
	Event    string `json:"event"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Host     string `json:"host"`
	At       string `json:"at"`
}

type queuedAlertFile struct {
	Event    string `json:"event"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	At       string `json:"at"`
	DedupKey string `json:"dedupKey"`
	Resolve  bool   `json:"resolve,omitempty"`
}

type queuedEngineAlert struct {
	event    string
	severity string
	dedupKey string
	title    string
	body     string
	resolve  bool
}

type wecomTokenCache struct {
	keyHash   string
	token     string
	expiresAt time.Time
}

type notificationManager struct {
	mu           sync.Mutex
	settingsDoc  *workspace.Document
	historyDoc   *workspace.Document
	cooldownsDoc *workspace.Document
	activeDoc    *workspace.Document
	settings     notificationSettingsStored
	history      []NotificationHistoryEntry
	cooldowns    map[string]time.Time
	activeAlerts map[string]activeAlertState
	wecomToken   wecomTokenCache
	wecomTokenMu sync.Mutex
	httpClient   *http.Client
	host         string
	dataDir      string
	nowFn        func() time.Time
	alertCh      chan queuedEngineAlert
	stopCh       chan struct{}
	workerWG     sync.WaitGroup
	startOnce    sync.Once
	closeOnce    sync.Once
}

func isBlockedNotificationIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		// Block unspecified / "this host" (0.0.0.0/8) and link-local / cloud metadata (169.254.0.0/16).
		// RFC1918 and loopback remain allowed for self-hosted homelab webhooks/proxies.
		return ip4[0] == 0 || (ip4[0] == 169 && ip4[1] == 254)
	}
	return ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
}

func notificationSafeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	var ips []net.IP
	if parsed := net.ParseIP(strings.Trim(host, "[]")); parsed != nil {
		ips = []net.IP{parsed}
	} else {
		resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, r := range resolved {
			ips = append(ips, r.IP)
		}
	}
	if len(ips) == 0 {
		return nil, errors.New("无法解析目标主机地址")
	}
	for _, ip := range ips {
		if isBlockedNotificationIP(ip) {
			return nil, fmt.Errorf("拒绝连接受限地址 %s", ip.String())
		}
	}
	dialer := &net.Dialer{Timeout: notificationTimeout}
	var lastErr error
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func newNotificationHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           notificationSafeDialContext,
		TLSHandshakeTimeout:   notificationTimeout,
		ResponseHeaderTimeout: notificationTimeout,
	}
	return &http.Client{
		Timeout:   notificationTimeout,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func encryptNotificationSecrets(st notificationSettingsStored) (notificationSettingsStored, error) {
	out := st
	var err error
	if out.Webhook.Secret != "" {
		if out.Webhook.Secret, err = fsstore.ProtectConfigJSON(out.Webhook.Secret); err != nil {
			return st, err
		}
	}
	if out.Wecom.Secret != "" {
		if out.Wecom.Secret, err = fsstore.ProtectConfigJSON(out.Wecom.Secret); err != nil {
			return st, err
		}
	}
	if out.Telegram.BotToken != "" {
		if out.Telegram.BotToken, err = fsstore.ProtectConfigJSON(out.Telegram.BotToken); err != nil {
			return st, err
		}
	}
	if out.SMTP.Password != "" {
		if out.SMTP.Password, err = fsstore.ProtectConfigJSON(out.SMTP.Password); err != nil {
			return st, err
		}
	}
	return out, nil
}

func decryptNotificationSecrets(st *notificationSettingsStored) {
	decrypt := func(field, val string) string {
		if val == "" {
			return ""
		}
		plain, err := fsstore.UnprotectConfigJSON(val)
		if err != nil {
			log.Printf("[notifications] warning: failed to decrypt %s: %v", field, err)
			return ""
		}
		return plain
	}
	st.Webhook.Secret = decrypt("webhook.secret", st.Webhook.Secret)
	st.Wecom.Secret = decrypt("wecom.secret", st.Wecom.Secret)
	st.Telegram.BotToken = decrypt("telegram.botToken", st.Telegram.BotToken)
	st.SMTP.Password = decrypt("smtp.password", st.SMTP.Password)
}

func defaultNotificationSettings() notificationSettingsStored {
	return notificationSettingsStored{
		Enabled:              false,
		TempThresholdC:       defaultTempThresholdC,
		DiskFreePctThreshold: defaultDiskFreePct,
		CooldownMinutes:      defaultCooldownMinutes,
		Events:               defaultNotificationEvents(),
		Wecom: wecomStored{
			ToUser:     "@all",
			MsgType:    "text",
			APIBaseURL: defaultWecomAPIBaseURL,
		},
		SMTP: smtpStored{
			Port:    587,
			TLSMode: "starttls",
		},
	}
}

func newNotificationManager(settingsDoc, historyDoc *workspace.Document, dataDir string) (*notificationManager, error) {
	return newNotificationManagerWithCooldowns(settingsDoc, historyDoc, nil, dataDir)
}

func newNotificationManagerWithCooldowns(settingsDoc, historyDoc, cooldownsDoc *workspace.Document, dataDir string) (*notificationManager, error) {
	return newNotificationManagerWithState(settingsDoc, historyDoc, cooldownsDoc, nil, dataDir)
}

func newNotificationManagerWithState(settingsDoc, historyDoc, cooldownsDoc, activeDoc *workspace.Document, dataDir string) (*notificationManager, error) {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "harbordesk"
	}
	nm := &notificationManager{
		settingsDoc:  settingsDoc,
		historyDoc:   historyDoc,
		cooldownsDoc: cooldownsDoc,
		activeDoc:    activeDoc,
		settings:     defaultNotificationSettings(),
		history:      []NotificationHistoryEntry{},
		cooldowns:    map[string]time.Time{},
		activeAlerts: map[string]activeAlertState{},
		httpClient:   newNotificationHTTPClient(),
		host:         hostname,
		dataDir:      dataDir,
		nowFn:        time.Now,
		alertCh:      make(chan queuedEngineAlert, engineAlertQueueCap),
		stopCh:       make(chan struct{}),
	}
	if settingsDoc != nil {
		if data, err := settingsDoc.Load(); err == nil && len(data) > 0 {
			loaded := defaultNotificationSettings()
			if err := json.Unmarshal(data, &loaded); err != nil {
				return nil, fmt.Errorf("解析通知设置失败：%w", err)
			}
			var rawKeys map[string]json.RawMessage
			if err := json.Unmarshal(data, &rawKeys); err == nil {
				if eventsRaw, ok := rawKeys["events"]; !ok {
					loaded.Events = defaultNotificationEvents()
				} else {
					var evKeys map[string]json.RawMessage
					if json.Unmarshal(eventsRaw, &evKeys) == nil {
						if _, hasUPS := evKeys["ups"]; !hasUPS {
							loaded.Events.UPS = true
						}
					}
				}
			}
			decryptNotificationSecrets(&loaded)
			if loaded.TempThresholdC < 30 || loaded.TempThresholdC > 95 {
				loaded.TempThresholdC = defaultTempThresholdC
			}
			if loaded.DiskFreePctThreshold < 1 || loaded.DiskFreePctThreshold > 50 {
				loaded.DiskFreePctThreshold = defaultDiskFreePct
			}
			if loaded.CooldownMinutes < 0 || loaded.CooldownMinutes > 10080 {
				loaded.CooldownMinutes = defaultCooldownMinutes
			}
			if loaded.SMTP.TLSMode == "" {
				loaded.SMTP.TLSMode = "starttls"
			}
			nm.settings = loaded
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if historyDoc != nil {
		if data, err := historyDoc.Load(); err == nil && len(data) > 0 {
			var items []NotificationHistoryEntry
			if err := json.Unmarshal(data, &items); err != nil {
				log.Printf("[notifications] warning: failed to parse notifications_history: %v", err)
			} else {
				if len(items) > maxNotificationHistory {
					items = items[:maxNotificationHistory]
				}
				nm.history = items
			}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if cooldownsDoc != nil {
		if data, err := cooldownsDoc.Load(); err == nil && len(data) > 0 {
			var stored map[string]time.Time
			if err := json.Unmarshal(data, &stored); err != nil {
				log.Printf("[notifications] warning: failed to parse notifications_cooldowns: %v", err)
			} else if stored != nil {
				nm.cooldowns = stored
			}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if activeDoc != nil {
		if data, err := activeDoc.Load(); err == nil && len(data) > 0 {
			var stored map[string]activeAlertState
			if err := json.Unmarshal(data, &stored); err != nil {
				log.Printf("[notifications] warning: failed to parse notifications_active: %v", err)
			} else if stored != nil {
				nm.activeAlerts = stored
			}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return nm, nil
}

func (nm *notificationManager) startWorker() {
	if nm == nil {
		return
	}
	nm.startOnce.Do(func() {
		nm.workerWG.Add(1)
		go func() {
			defer nm.workerWG.Done()
			for {
				select {
				case <-nm.stopCh:
					return
				case ev := <-nm.alertCh:
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					if ev.resolve {
						nm.resolveEngineAlert(ctx, ev.event, ev.dedupKey, ev.body)
					} else {
						nm.dispatchAlert(ctx, ev.event, ev.severity, ev.dedupKey, ev.title, ev.body, "")
					}
					cancel()
				}
			}
		}()
	})
}

func (nm *notificationManager) Close() {
	if nm == nil {
		return
	}
	nm.closeOnce.Do(func() {
		if nm.stopCh != nil {
			close(nm.stopCh)
		}
		nm.workerWG.Wait()
	})
}

func (s *Server) initNotifications() error {
	settingsDoc, err := workspace.NewDocument(s.fsDB.SQL, "notifications_settings", "")
	if err != nil {
		return err
	}
	historyDoc, err := workspace.NewDocument(s.fsDB.SQL, "notifications_history", "")
	if err != nil {
		return err
	}
	cooldownsDoc, err := workspace.NewDocument(s.fsDB.SQL, "notifications_cooldowns", "")
	if err != nil {
		return err
	}
	activeDoc, err := workspace.NewDocument(s.fsDB.SQL, "notifications_active", "")
	if err != nil {
		return err
	}
	nm, err := newNotificationManagerWithState(settingsDoc, historyDoc, cooldownsDoc, activeDoc, s.cfg.DataDir)
	if err != nil {
		return err
	}
	nm.startWorker()
	s.notifications = nm
	return nil
}

func (nm *notificationManager) viewLocked() notificationSettingsView {
	st := nm.settings
	return notificationSettingsView{
		Enabled:              st.Enabled,
		TempThresholdC:       st.TempThresholdC,
		DiskFreePctThreshold: st.DiskFreePctThreshold,
		CooldownMinutes:      st.CooldownMinutes,
		Events:               st.Events,
		Webhook: webhookView{
			Enabled:   st.Webhook.Enabled,
			URL:       st.Webhook.URL,
			HasSecret: st.Webhook.Secret != "",
		},
		Wecom: wecomView{
			Enabled:    st.Wecom.Enabled,
			CorpID:     st.Wecom.CorpID,
			AgentID:    st.Wecom.AgentID,
			HasSecret:  st.Wecom.Secret != "",
			ToUser:     normalizeWecomToUser(st.Wecom.ToUser),
			MsgType:    normalizeWecomMsgType(st.Wecom.MsgType),
			APIBaseURL: normalizeWecomAPIBaseURL(st.Wecom.APIBaseURL),
		},
		Telegram: telegramView{
			Enabled:     st.Telegram.Enabled,
			HasBotToken: st.Telegram.BotToken != "",
			ChatID:      st.Telegram.ChatID,
		},
		SMTP: smtpView{
			Enabled:     st.SMTP.Enabled,
			Host:        st.SMTP.Host,
			Port:        st.SMTP.Port,
			Username:    st.SMTP.Username,
			HasPassword: st.SMTP.Password != "",
			From:        st.SMTP.From,
			To:          st.SMTP.To,
			TLSMode:     st.SMTP.TLSMode,
		},
	}
}

func (nm *notificationManager) snapshotSettings() notificationSettingsStored {
	nm.mu.Lock()
	defer nm.mu.Unlock()
	return nm.settings
}

func hasCRLF(s string) bool {
	return strings.ContainsAny(s, "\r\n")
}

func stripCRLF(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func validateHTTPURL(raw string, required bool, label string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if required {
			return "", fmt.Errorf("%s不能为空", label)
		}
		return "", nil
	}
	if len(raw) > 2048 || strings.ContainsAny(raw, "\\ \t\r\n") {
		return "", fmt.Errorf("%s格式无效", label)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return "", fmt.Errorf("%s必须是有效的 http 或 https 地址", label)
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("%s端口必须在 1–65535 之间", label)
		}
	}
	return u.String(), nil
}

func parseEmailList(raw string) ([]string, error) {
	var addrs []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if hasCRLF(part) {
			return nil, errors.New("收件人地址不能包含换行符")
		}
		parsed, err := mail.ParseAddress(part)
		if err != nil || parsed.Address == "" {
			return nil, fmt.Errorf("收件人邮箱格式无效：%s", part)
		}
		addrs = append(addrs, parsed.Address)
	}
	return addrs, nil
}

func applyNotificationUpdate(cur notificationSettingsStored, upd notificationSettingsUpdate) (notificationSettingsStored, error) {
	next := cur
	if upd.Enabled != nil {
		next.Enabled = *upd.Enabled
	}
	if upd.TempThresholdC != nil {
		if *upd.TempThresholdC < 30 || *upd.TempThresholdC > 95 {
			return cur, errors.New("温度告警阈值必须在 30–95 ℃ 之间")
		}
		next.TempThresholdC = *upd.TempThresholdC
	}
	if upd.DiskFreePctThreshold != nil {
		if *upd.DiskFreePctThreshold < 1 || *upd.DiskFreePctThreshold > 50 {
			return cur, errors.New("磁盘剩余空间告警阈值必须在 1%–50% 之间")
		}
		next.DiskFreePctThreshold = *upd.DiskFreePctThreshold
	}
	if upd.CooldownMinutes != nil {
		if *upd.CooldownMinutes < 0 || *upd.CooldownMinutes > 10080 {
			return cur, errors.New("告警冷却时间必须在 0–10080 分钟之间")
		}
		next.CooldownMinutes = *upd.CooldownMinutes
	}
	if upd.Events != nil {
		next.Events = *upd.Events
	}
	if upd.Webhook != nil {
		u, err := validateHTTPURL(upd.Webhook.URL, upd.Webhook.Enabled, "Webhook 地址")
		if err != nil {
			return cur, err
		}
		next.Webhook.Enabled = upd.Webhook.Enabled
		next.Webhook.URL = u
		if upd.Webhook.ClearSecret {
			next.Webhook.Secret = ""
		} else if s := strings.TrimSpace(upd.Webhook.Secret); s != "" {
			next.Webhook.Secret = s
		}
	}
	if upd.Wecom != nil {
		corpID := strings.TrimSpace(upd.Wecom.CorpID)
		if corpID != "" && strings.ContainsAny(corpID, " \t\r\n/") {
			return cur, errors.New("企业微信 CorpID 格式无效")
		}
		if upd.Wecom.AgentID < 0 || (upd.Wecom.Enabled && upd.Wecom.AgentID <= 0) {
			return cur, errors.New("企业微信 AgentID 必须为正整数")
		}
		msgType := strings.ToLower(strings.TrimSpace(upd.Wecom.MsgType))
		if msgType == "" {
			msgType = "text"
		}
		if msgType != "text" && msgType != "markdown" {
			return cur, errors.New("企业微信 msgType 仅支持 text 或 markdown")
		}
		if hasCRLF(upd.Wecom.ToUser) {
			return cur, errors.New("企业微信接收成员不能包含换行符")
		}
		toUser := normalizeWecomToUser(upd.Wecom.ToUser)
		baseRaw := strings.TrimSpace(upd.Wecom.APIBaseURL)
		if baseRaw == "" {
			baseRaw = defaultWecomAPIBaseURL
		}
		baseURL, err := validateWecomAPIBaseURL(baseRaw)
		if err != nil {
			return cur, err
		}

		next.Wecom.Enabled = upd.Wecom.Enabled
		next.Wecom.CorpID = corpID
		next.Wecom.AgentID = upd.Wecom.AgentID
		next.Wecom.ToUser = toUser
		next.Wecom.MsgType = msgType
		next.Wecom.APIBaseURL = baseURL
		if upd.Wecom.ClearSecret {
			next.Wecom.Secret = ""
		} else if sec := strings.TrimSpace(upd.Wecom.Secret); sec != "" {
			if hasCRLF(sec) {
				return cur, errors.New("企业微信 Secret 不能包含换行符")
			}
			next.Wecom.Secret = sec
		}
		if next.Wecom.Enabled {
			if next.Wecom.CorpID == "" {
				return cur, errors.New("启用企业微信通知前请填写 CorpID")
			}
			if next.Wecom.AgentID <= 0 {
				return cur, errors.New("启用企业微信通知前请填写 AgentID")
			}
			if next.Wecom.Secret == "" {
				return cur, errors.New("启用企业微信通知前请填写应用 Secret")
			}
		}
	}
	if upd.Telegram != nil {
		next.Telegram.Enabled = upd.Telegram.Enabled
		chatID := strings.TrimSpace(upd.Telegram.ChatID)
		if chatID != "" && strings.ContainsAny(chatID, " \t\r\n") {
			return cur, errors.New("Telegram Chat ID 格式无效")
		}
		next.Telegram.ChatID = chatID
		if upd.Telegram.ClearBotToken {
			next.Telegram.BotToken = ""
		} else if tok := strings.TrimSpace(upd.Telegram.BotToken); tok != "" {
			if strings.ContainsAny(tok, " \t\r\n/") {
				return cur, errors.New("Telegram Bot Token 格式无效")
			}
			next.Telegram.BotToken = tok
		}
		if next.Telegram.Enabled {
			if next.Telegram.BotToken == "" {
				return cur, errors.New("启用 Telegram 通知前请填写 Bot Token")
			}
			if next.Telegram.ChatID == "" {
				return cur, errors.New("启用 Telegram 通知前请填写 Chat ID")
			}
		}
	}
	if upd.SMTP != nil {
		host := strings.TrimSpace(upd.SMTP.Host)
		username := strings.TrimSpace(upd.SMTP.Username)
		from := strings.TrimSpace(upd.SMTP.From)
		to := strings.TrimSpace(upd.SMTP.To)
		if hasCRLF(host) || hasCRLF(username) || hasCRLF(from) || hasCRLF(to) {
			return cur, errors.New("SMTP 字段不能包含换行符")
		}
		if strings.ContainsAny(host, " \t/") {
			return cur, errors.New("SMTP 主机地址格式无效")
		}
		tlsMode := strings.ToLower(strings.TrimSpace(upd.SMTP.TLSMode))
		if tlsMode == "" {
			tlsMode = "starttls"
		}
		if tlsMode != "starttls" && tlsMode != "tls" && tlsMode != "none" {
			return cur, errors.New("SMTP tlsMode 仅支持 starttls、tls 或 none")
		}
		port := upd.SMTP.Port
		if upd.SMTP.Enabled {
			if host == "" {
				return cur, errors.New("SMTP 主机不能为空")
			}
			if port < 1 || port > 65535 {
				return cur, errors.New("SMTP 端口必须在 1–65535 之间")
			}
			if from == "" {
				return cur, errors.New("发件人地址不能为空")
			}
			if _, err := mail.ParseAddress(from); err != nil {
				return cur, errors.New("发件人邮箱格式无效")
			}
			rcpts, err := parseEmailList(to)
			if err != nil || len(rcpts) == 0 {
				if err != nil {
					return cur, err
				}
				return cur, errors.New("收件人邮箱不能为空")
			}
		} else {
			if port != 0 && (port < 1 || port > 65535) {
				return cur, errors.New("SMTP 端口必须在 1–65535 之间")
			}
			if from != "" {
				if _, err := mail.ParseAddress(from); err != nil {
					return cur, errors.New("发件人邮箱格式无效")
				}
			}
			if to != "" {
				if _, err := parseEmailList(to); err != nil {
					return cur, err
				}
			}
		}
		next.SMTP.Enabled = upd.SMTP.Enabled
		next.SMTP.Host = host
		if port != 0 || upd.SMTP.Enabled {
			next.SMTP.Port = port
		}
		next.SMTP.Username = username
		next.SMTP.From = from
		next.SMTP.To = to
		next.SMTP.TLSMode = tlsMode
		if upd.SMTP.ClearPassword {
			next.SMTP.Password = ""
		} else if upd.SMTP.Password != "" {
			next.SMTP.Password = upd.SMTP.Password
		}
	}
	return next, nil
}

func (s *Server) notificationSettingsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.notifications == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "通知服务尚未就绪"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.notifications.mu.Lock()
		view := s.notifications.viewLocked()
		s.notifications.mu.Unlock()
		writeJSON(w, http.StatusOK, view)
	case http.MethodPut:
		if !managementOriginOK(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源修改通知设置"})
			return
		}
		var upd notificationSettingsUpdate
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&upd); err != nil || decoder.Decode(new(any)) != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "通知设置参数格式无效"})
			return
		}
		nm := s.notifications
		nm.mu.Lock()
		next, err := applyNotificationUpdate(nm.settings, upd)
		if err != nil {
			nm.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		toSave, err := encryptNotificationSecrets(next)
		if err != nil {
			nm.mu.Unlock()
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "加密通知凭据失败：" + err.Error()})
			return
		}
		data, err := json.Marshal(toSave)
		if err != nil {
			nm.mu.Unlock()
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if nm.settingsDoc != nil {
			if err := nm.settingsDoc.Save(data); err != nil {
				nm.mu.Unlock()
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存通知设置失败：" + err.Error()})
				return
			}
		}
		nm.settings = next
		if upd.Wecom != nil {
			nm.wecomToken = wecomTokenCache{}
		}
		view := nm.viewLocked()
		nm.mu.Unlock()
		writeJSON(w, http.StatusOK, view)
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET 和 PUT"})
	}
}

func (s *Server) notificationTestHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	if !managementOriginOK(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源测试通知"})
		return
	}
	if s.notifications == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "通知服务尚未就绪"})
		return
	}
	var req struct {
		Channel string `json:"channel"`
	}
	if r.Body != nil {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式无效"})
			return
		}
	}
	req.Channel = strings.ToLower(strings.TrimSpace(req.Channel))
	if req.Channel != "" && req.Channel != "webhook" && req.Channel != "wecom" && req.Channel != "telegram" && req.Channel != "smtp" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "不支持的通知渠道（仅支持 webhook、wecom、telegram、smtp）"})
		return
	}
	results, overallOK := s.notifications.sendTest(r.Context(), req.Channel)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      overallOK,
		"results": results,
	})
}

type historyFilter struct {
	event    string
	severity string
	channel  string
	status   string
	q        string
}

func parseHistoryFilter(r *http.Request) (historyFilter, error) {
	q := r.URL.Query()
	f := historyFilter{
		event:    strings.TrimSpace(q.Get("event")),
		severity: strings.TrimSpace(q.Get("severity")),
		channel:  strings.TrimSpace(q.Get("channel")),
		status:   strings.ToLower(strings.TrimSpace(q.Get("status"))),
		q:        strings.ToLower(strings.TrimSpace(q.Get("q"))),
	}
	if f.status != "" && f.status != "ok" && f.status != "fail" && f.status != "none" {
		return f, errors.New("status 参数仅支持 ok、fail 或 none")
	}
	return f, nil
}

func (f historyFilter) hasAny() bool {
	return f.event != "" || f.severity != "" || f.channel != "" || f.status != "" || f.q != ""
}

func (f historyFilter) matches(entry NotificationHistoryEntry) bool {
	if f.event != "" && !strings.EqualFold(entry.Event, f.event) {
		return false
	}
	if f.severity != "" && !strings.EqualFold(entry.Severity, f.severity) {
		return false
	}
	if f.channel != "" {
		found := false
		for _, res := range entry.Results {
			if strings.EqualFold(res.Channel, f.channel) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if f.status != "" {
		switch f.status {
		case "none":
			if len(entry.Results) != 0 {
				return false
			}
		case "ok":
			if len(entry.Results) == 0 {
				return false
			}
			for _, res := range entry.Results {
				if !res.OK {
					return false
				}
			}
		case "fail":
			hasFail := false
			for _, res := range entry.Results {
				if !res.OK {
					hasFail = true
					break
				}
			}
			if !hasFail {
				return false
			}
		}
	}
	if f.q != "" {
		matched := strings.Contains(strings.ToLower(entry.Title), f.q) ||
			strings.Contains(strings.ToLower(entry.Event), f.q) ||
			strings.Contains(strings.ToLower(entry.Body), f.q)
		if !matched {
			for _, res := range entry.Results {
				if strings.Contains(strings.ToLower(res.Error), f.q) {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func (s *Server) notificationHistoryHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.notifications == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "通知服务尚未就绪"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		filter, err := parseHistoryFilter(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		nm := s.notifications
		nm.mu.Lock()
		items := make([]NotificationHistoryEntry, 0, len(nm.history))
		for _, entry := range nm.history {
			if !filter.hasAny() || filter.matches(entry) {
				items = append(items, entry)
			}
		}
		nm.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodDelete:
		if !managementOriginOK(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源清理通知历史"})
			return
		}
		filter, err := parseHistoryFilter(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		removed, remaining, saveErr := s.notifications.clearHistory(filter)
		if saveErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "清理通知历史失败：" + saveErr.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"removed":   removed,
			"remaining": remaining,
		})
	default:
		w.Header().Set("Allow", "GET, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET 和 DELETE"})
	}
}

func (nm *notificationManager) clearHistory(filter historyFilter) (removed, remaining int, err error) {
	nm.mu.Lock()
	defer nm.mu.Unlock()
	if !filter.hasAny() {
		removed = len(nm.history)
		nm.history = []NotificationHistoryEntry{}
	} else {
		kept := make([]NotificationHistoryEntry, 0, len(nm.history))
		for _, entry := range nm.history {
			if filter.matches(entry) {
				removed++
				continue
			}
			kept = append(kept, entry)
		}
		nm.history = kept
	}
	remaining = len(nm.history)
	if nm.historyDoc != nil {
		data, mErr := json.Marshal(nm.history)
		if mErr != nil {
			return 0, remaining, mErr
		}
		if sErr := nm.historyDoc.Save(data); sErr != nil {
			return 0, remaining, sErr
		}
	}
	return removed, remaining, nil
}

func (nm *notificationManager) sendTest(ctx context.Context, channel string) ([]NotificationChannelResult, bool) {
	st := nm.snapshotSettings()
	now := nm.nowFn().UTC()
	payload := alertPayload{
		Event:    "test",
		Severity: "info",
		Title:    "HarborDesk 测试通知",
		Body:     fmt.Sprintf("这是一条来自 %s 的测试告警通知，发送时间：%s", nm.host, now.Format(time.RFC3339)),
		Host:     nm.host,
		At:       now.Format(time.RFC3339),
	}
	var targets []string
	if channel != "" {
		targets = []string{channel}
	} else {
		if st.Webhook.Enabled {
			targets = append(targets, "webhook")
		}
		if st.Wecom.Enabled {
			targets = append(targets, "wecom")
		}
		if st.Telegram.Enabled {
			targets = append(targets, "telegram")
		}
		if st.SMTP.Enabled {
			targets = append(targets, "smtp")
		}
	}
	if len(targets) == 0 {
		return []NotificationChannelResult{}, false
	}
	results := make([]NotificationChannelResult, 0, len(targets))
	allOK := true
	for _, ch := range targets {
		err := nm.sendToChannel(ctx, st, ch, payload)
		res := NotificationChannelResult{Channel: ch, OK: err == nil}
		if err != nil {
			res.Error = err.Error()
			allOK = false
		}
		results = append(results, res)
	}
	nm.appendHistory(NotificationHistoryEntry{
		ID:       newNotificationID(),
		At:       payload.At,
		Event:    payload.Event,
		Severity: payload.Severity,
		Title:    payload.Title,
		Body:     payload.Body,
		Test:     true,
		Results:  results,
	})
	return results, allOK
}

func (nm *notificationManager) isEventEnabledLocked(event string) bool {
	switch event {
	case "smart":
		return nm.settings.Events.Smart
	case "temp":
		return nm.settings.Events.Temp
	case "media":
		return nm.settings.Events.Media
	case "diskSpace":
		return nm.settings.Events.DiskSpace
	case "container":
		return nm.settings.Events.Container
	case "backup":
		return nm.settings.Events.Backup
	case "imageUpdate":
		return nm.settings.Events.ImageUpdate
	case "shareExpiry":
		return nm.settings.Events.ShareExpiry
	case "nixosUpgrade", "nixos":
		return nm.settings.Events.NixosUpgrade
	case "ups":
		return nm.settings.Events.UPS
	default:
		return true
	}
}

func isRecoverableAlertEvent(event string) bool {
	switch event {
	case "smart", "temp", "diskSpace", "container", "ups":
		return true
	default:
		return false
	}
}

func formatAlertDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalMin := int(d.Minutes())
	if totalMin < 1 {
		return "不到 1 分钟"
	}
	days := totalMin / (24 * 60)
	hours := (totalMin % (24 * 60)) / 60
	mins := totalMin % 60
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%d 天", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d 小时", hours))
	}
	if mins > 0 {
		parts = append(parts, fmt.Sprintf("%d 分钟", mins))
	}
	return strings.Join(parts, " ")
}

func (nm *notificationManager) persistCooldownsLocked() {
	if nm.cooldownsDoc == nil {
		return
	}
	if data, err := json.Marshal(nm.cooldowns); err == nil {
		if saveErr := nm.cooldownsDoc.Save(data); saveErr != nil {
			log.Printf("[notifications] save cooldowns failed: %v", saveErr)
		}
	}
}

func (nm *notificationManager) persistActiveAlertsLocked() {
	if nm.activeDoc == nil {
		return
	}
	if data, err := json.Marshal(nm.activeAlerts); err == nil {
		if saveErr := nm.activeDoc.Save(data); saveErr != nil {
			log.Printf("[notifications] save active alerts failed: %v", saveErr)
		}
	}
}

// dispatchAlert checks enabled state & cooldown, sends to all enabled channels,
// records cooldown ONLY after at least one channel succeeds, and records history.
func (nm *notificationManager) dispatchAlert(ctx context.Context, event, severity, dedupKey, title, body, at string) bool {
	dispatched, anyOK, _ := nm.dispatchAlertDetailed(ctx, event, severity, dedupKey, title, body, at)
	return dispatched && anyOK
}

func (nm *notificationManager) dispatchAlertDetailed(ctx context.Context, event, severity, dedupKey, title, body, at string) (dispatched, anyOK, suppressed bool) {
	if nm == nil {
		return false, false, true
	}
	event = strings.TrimSpace(event)
	if event == "" {
		event = "system"
	}
	severity = strings.ToLower(strings.TrimSpace(severity))
	if severity == "" {
		severity = "warning"
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "HarborDesk 告警"
	}
	body = strings.TrimSpace(body)
	now := nm.nowFn().UTC()
	if strings.TrimSpace(at) == "" {
		at = now.Format(time.RFC3339)
	}
	if dedupKey == "" {
		dedupKey = title
	}
	fullKey := event + ":" + dedupKey

	nm.mu.Lock()
	st := nm.settings
	if !st.Enabled || !nm.isEventEnabledLocked(event) {
		nm.mu.Unlock()
		return false, false, true
	}
	targets := enabledChannels(st)
	if len(targets) == 0 {
		nm.mu.Unlock()
		return false, false, true
	}
	cooldown := time.Duration(st.CooldownMinutes) * time.Minute
	if cooldown > 0 {
		if last, ok := nm.cooldowns[fullKey]; ok && now.Sub(last) < cooldown {
			nm.mu.Unlock()
			return false, false, true
		}
	}
	nm.mu.Unlock()

	payload := alertPayload{
		Event:    event,
		Severity: severity,
		Title:    title,
		Body:     body,
		Host:     nm.host,
		At:       at,
	}
	results := make([]NotificationChannelResult, 0, len(targets))
	for _, ch := range targets {
		err := nm.sendToChannel(ctx, st, ch, payload)
		res := NotificationChannelResult{Channel: ch, OK: err == nil}
		if err != nil {
			res.Error = err.Error()
			log.Printf("[notifications] channel=%s event=%s delivery failed: %s", ch, event, err.Error())
		} else {
			anyOK = true
		}
		results = append(results, res)
	}
	if anyOK {
		nm.mu.Lock()
		if cooldown > 0 {
			nm.cooldowns[fullKey] = now
			for k, t := range nm.cooldowns {
				if now.Sub(t) >= cooldown {
					delete(nm.cooldowns, k)
				}
			}
			nm.persistCooldownsLocked()
		}
		if isRecoverableAlertEvent(event) {
			if existing, ok := nm.activeAlerts[fullKey]; ok {
				existing.Severity = severity
				existing.Title = title
				nm.activeAlerts[fullKey] = existing
			} else {
				nm.activeAlerts[fullKey] = activeAlertState{
					Event:     event,
					Severity:  severity,
					Title:     title,
					DedupKey:  dedupKey,
					StartedAt: now,
				}
			}
			nm.persistActiveAlertsLocked()
		}
		nm.mu.Unlock()
	}
	nm.appendHistory(NotificationHistoryEntry{
		ID:       newNotificationID(),
		At:       at,
		Event:    event,
		Severity: severity,
		Title:    title,
		Body:     body,
		DedupKey: dedupKey,
		Results:  results,
	})
	return true, anyOK, false
}

func (nm *notificationManager) resolveAlertDetailed(ctx context.Context, event, dedupKey, summary string) (activeFound, anyOK, suppressed bool) {
	if nm == nil {
		return false, false, true
	}
	event = strings.TrimSpace(event)
	dedupKey = strings.TrimSpace(dedupKey)
	if event == "" || dedupKey == "" {
		return false, false, true
	}
	fullKey := event + ":" + dedupKey

	nm.mu.Lock()
	active, ok := nm.activeAlerts[fullKey]
	if !ok {
		nm.mu.Unlock()
		return false, false, false
	}
	startedAt := active.StartedAt
	st := nm.settings
	if !st.Enabled || !nm.isEventEnabledLocked(event) {
		nm.mu.Unlock()
		return true, false, true
	}
	targets := enabledChannels(st)
	if len(targets) == 0 {
		nm.mu.Unlock()
		return true, false, true
	}
	now := nm.nowFn().UTC()
	duration := formatAlertDuration(now.Sub(active.StartedAt))
	title := "已恢复：" + active.Title
	body := fmt.Sprintf("持续 %s", duration)
	if s := strings.TrimSpace(summary); s != "" {
		body += "。" + s
	}
	at := now.Format(time.RFC3339)
	nm.mu.Unlock()

	payload := alertPayload{
		Event:    active.Event,
		Severity: "info",
		Title:    title,
		Body:     body,
		Host:     nm.host,
		At:       at,
	}
	results := make([]NotificationChannelResult, 0, len(targets))
	for _, ch := range targets {
		err := nm.sendToChannel(ctx, st, ch, payload)
		res := NotificationChannelResult{Channel: ch, OK: err == nil}
		if err != nil {
			res.Error = err.Error()
			log.Printf("[notifications] recovery channel=%s event=%s delivery failed: %s", ch, active.Event, err.Error())
		} else {
			anyOK = true
		}
		results = append(results, res)
	}
	if anyOK {
		nm.mu.Lock()
		// Only delete if no newer alert with the same key replaced it while sending.
		if cur, exists := nm.activeAlerts[fullKey]; exists && cur.StartedAt.Equal(startedAt) {
			delete(nm.activeAlerts, fullKey)
			delete(nm.cooldowns, fullKey)
			nm.persistActiveAlertsLocked()
			nm.persistCooldownsLocked()
		}
		nm.mu.Unlock()
	}
	nm.appendHistory(NotificationHistoryEntry{
		ID:       newNotificationID(),
		At:       at,
		Event:    active.Event,
		Severity: "info",
		Title:    title,
		Body:     body,
		DedupKey: active.DedupKey,
		Resolved: true,
		Results:  results,
	})
	return true, anyOK, false
}

// resolveAlert sends a recovery notification (severity=info, resolved=true) if the
// given alert key is currently active, records it in history, and clears both the
// active alert state and cooldown entry.
func (nm *notificationManager) resolveAlert(ctx context.Context, event, dedupKey, summary string) bool {
	_, anyOK, _ := nm.resolveAlertDetailed(ctx, event, dedupKey, summary)
	return anyOK
}

func (nm *notificationManager) resolveEngineAlert(ctx context.Context, event, dedupKey, summary string) {
	if event == "container" {
		switch {
		case strings.HasSuffix(dedupKey, ":healthy"):
			base := strings.TrimSuffix(dedupKey, ":healthy")
			nm.resolveAlert(ctx, "container", base+":unhealthy", summary)
			return
		case strings.HasSuffix(dedupKey, ":running"),
			strings.HasSuffix(dedupKey, ":start"),
			strings.HasSuffix(dedupKey, ":started"),
			strings.HasSuffix(dedupKey, ":recovered"):
			base := dedupKey
			if idx := strings.LastIndex(dedupKey, ":"); idx > 0 {
				base = dedupKey[:idx]
			}
			for _, suffix := range []string{":oom", ":die", ":unhealthy"} {
				nm.resolveAlert(ctx, "container", base+suffix, summary)
			}
			nm.resolveAlert(ctx, "container", base, summary)
			return
		}
	}
	nm.resolveAlert(ctx, event, dedupKey, summary)
}

func enabledChannels(st notificationSettingsStored) []string {
	var out []string
	if st.Webhook.Enabled {
		out = append(out, "webhook")
	}
	if st.Wecom.Enabled {
		out = append(out, "wecom")
	}
	if st.Telegram.Enabled {
		out = append(out, "telegram")
	}
	if st.SMTP.Enabled {
		out = append(out, "smtp")
	}
	return out
}

func (nm *notificationManager) appendHistory(entry NotificationHistoryEntry) {
	nm.mu.Lock()
	defer nm.mu.Unlock()
	if entry.Results == nil {
		entry.Results = []NotificationChannelResult{}
	}
	nm.history = append([]NotificationHistoryEntry{entry}, nm.history...)
	if len(nm.history) > maxNotificationHistory {
		nm.history = nm.history[:maxNotificationHistory]
	}
	if nm.historyDoc != nil {
		if data, err := json.Marshal(nm.history); err == nil {
			if saveErr := nm.historyDoc.Save(data); saveErr != nil {
				log.Printf("[notifications] save history failed: %v", saveErr)
			}
		}
	}
}

func newNotificationID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (nm *notificationManager) sendToChannel(ctx context.Context, st notificationSettingsStored, channel string, p alertPayload) error {
	timeout := notificationTimeout
	if channel == "wecom" {
		// WeCom may perform gettoken + send (and one token-refresh retry).
		timeout = 2 * notificationTimeout
	}
	chCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	switch channel {
	case "webhook":
		return nm.sendWebhook(chCtx, st.Webhook, p)
	case "wecom":
		return nm.sendWecom(chCtx, st.Wecom, p)
	case "telegram":
		return nm.sendTelegram(chCtx, st.Telegram, p)
	case "smtp":
		return nm.sendSMTP(chCtx, st.SMTP, p)
	default:
		return fmt.Errorf("未知渠道：%s", channel)
	}
}

func (nm *notificationManager) sendWebhook(ctx context.Context, cfg webhookStored, p alertPayload) error {
	target, err := validateHTTPURL(cfg.URL, true, "Webhook 地址")
	if err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		return errors.New("构造 Webhook 请求失败")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if cfg.Secret != "" {
		mac := hmac.New(sha256.New, []byte(cfg.Secret))
		mac.Write(data)
		req.Header.Set("X-HarborDesk-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := nm.httpClient.Do(req)
	if err != nil {
		return errors.New("Webhook 请求失败或超时")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Webhook 返回 HTTP %d", resp.StatusCode)
	}
	return nil
}

func normalizeWecomMsgType(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "markdown") {
		return "markdown"
	}
	return "text"
}

func normalizeWecomAPIBaseURL(raw string) string {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" {
		return defaultWecomAPIBaseURL
	}
	return s
}

func normalizeWecomToUser(raw string) string {
	parts := strings.FieldsFunc(strings.TrimSpace(raw), func(r rune) bool {
		return r == '|' || r == ',' || r == '，' || r == ';' || r == '；' || r == ' ' || r == '\t'
	})
	if len(parts) == 0 {
		return "@all"
	}
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	if len(out) == 0 {
		return "@all"
	}
	return strings.Join(out, "|")
}

func wecomMarkdownColor(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical", "error", "warning", "warn":
		return "warning"
	default:
		return "info"
	}
}

func wecomCacheKeyHash(baseURL, corpID, secret string) string {
	sum := sha256.Sum256([]byte(baseURL + "\x00" + corpID + "\x00" + secret))
	return hex.EncodeToString(sum[:])
}

func validateWecomAPIBaseURL(raw string) (string, error) {
	uStr, err := validateHTTPURL(raw, true, "企业微信 API 地址")
	if err != nil {
		return "", err
	}
	u, err := url.Parse(uStr)
	if err != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("企业微信 API 地址不能包含查询参数或锚点")
	}
	return strings.TrimRight(uStr, "/"), nil
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const ellipsis = "…"
	if maxBytes <= len(ellipsis) {
		return ellipsis[:maxBytes]
	}
	limit := maxBytes - len(ellipsis)
	cut := 0
	for i, r := range s {
		n := utf8.RuneLen(r)
		if n < 0 {
			n = 1
		}
		if i+n > limit {
			break
		}
		cut = i + n
	}
	return s[:cut] + ellipsis
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	count := 0
	for i := range s {
		if count == maxRunes-1 {
			return s[:i] + "…"
		}
		count++
	}
	return s
}

func (nm *notificationManager) getWecomAccessToken(ctx context.Context, baseURL, corpID, secret string, forceRefresh bool) (string, error) {
	keyHash := wecomCacheKeyHash(baseURL, corpID, secret)
	now := nm.nowFn()
	if !forceRefresh {
		nm.mu.Lock()
		cached := nm.wecomToken
		nm.mu.Unlock()
		if cached.keyHash == keyHash && cached.token != "" && now.Before(cached.expiresAt) {
			return cached.token, nil
		}
	}

	nm.wecomTokenMu.Lock()
	defer nm.wecomTokenMu.Unlock()

	now = nm.nowFn()
	if !forceRefresh {
		nm.mu.Lock()
		cached := nm.wecomToken
		nm.mu.Unlock()
		if cached.keyHash == keyHash && cached.token != "" && now.Before(cached.expiresAt) {
			return cached.token, nil
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, notificationTimeout)
	defer cancel()
	endpoint := baseURL + "/cgi-bin/gettoken?corpid=" + url.QueryEscape(corpID) + "&corpsecret=" + url.QueryEscape(secret)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", errors.New("构造企业微信 token 请求失败")
	}
	resp, err := nm.httpClient.Do(req)
	if err != nil {
		// Never return raw *url.Error because it contains corpsecret in the query string.
		return "", errors.New("获取企业微信 access_token 失败或超时")
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("企业微信 token 接口返回 HTTP %d", resp.StatusCode)
	}
	var tokResp struct {
		ErrCode     int    `json:"errcode"`
		ErrMsg      string `json:"errmsg"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(respBody, &tokResp); err != nil {
		return "", errors.New("企业微信 token 响应格式无效")
	}
	if tokResp.ErrCode != 0 {
		if msg := stripCRLF(tokResp.ErrMsg); msg != "" {
			return "", fmt.Errorf("获取企业微信 token 失败（%d）：%s", tokResp.ErrCode, msg)
		}
		return "", fmt.Errorf("获取企业微信 token 失败（%d）", tokResp.ErrCode)
	}
	if strings.TrimSpace(tokResp.AccessToken) == "" {
		return "", errors.New("企业微信未返回有效 access_token")
	}
	ttl := time.Duration(tokResp.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 7200 * time.Second
	}
	if ttl > 2*time.Minute {
		ttl -= 2 * time.Minute
	} else {
		ttl = ttl / 2
	}
	nm.mu.Lock()
	nm.wecomToken = wecomTokenCache{
		keyHash:   keyHash,
		token:     tokResp.AccessToken,
		expiresAt: now.Add(ttl),
	}
	nm.mu.Unlock()
	return tokResp.AccessToken, nil
}

func (nm *notificationManager) sendWecom(ctx context.Context, cfg wecomStored, p alertPayload) error {
	corpID := strings.TrimSpace(cfg.CorpID)
	secret := strings.TrimSpace(cfg.Secret)
	if corpID == "" || secret == "" || cfg.AgentID <= 0 {
		return errors.New("企业微信 CorpID、AgentID 或 Secret 未配置")
	}
	baseURL, err := validateWecomAPIBaseURL(normalizeWecomAPIBaseURL(cfg.APIBaseURL))
	if err != nil {
		return err
	}
	msgType := normalizeWecomMsgType(cfg.MsgType)
	toUser := normalizeWecomToUser(cfg.ToUser)

	bodyMap := map[string]any{
		"touser":  toUser,
		"msgtype": msgType,
		"agentid": cfg.AgentID,
	}
	const wecomMaxContentBytes = 2048
	if msgType == "markdown" {
		color := wecomMarkdownColor(p.Severity)
		lines := []string{
			fmt.Sprintf(`<font color="%s">**[%s] %s**</font>`, color, strings.ToUpper(p.Severity), stripCRLF(p.Title)),
		}
		if b := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(p.Body, "\r\n", "\n"), "\r", "\n")); b != "" {
			lines = append(lines, "> "+strings.ReplaceAll(b, "\n", "\n> "))
		}
		lines = append(lines,
			fmt.Sprintf("> 主机：%s", stripCRLF(p.Host)),
			fmt.Sprintf("> 时间：%s", stripCRLF(p.At)),
		)
		bodyMap["markdown"] = map[string]string{
			"content": truncateUTF8Bytes(strings.Join(lines, "\n"), wecomMaxContentBytes),
		}
	} else {
		var lines []string
		lines = append(lines, fmt.Sprintf("[%s] %s", strings.ToUpper(p.Severity), p.Title))
		if b := strings.TrimSpace(p.Body); b != "" {
			lines = append(lines, b)
		}
		lines = append(lines, "", fmt.Sprintf("主机：%s", p.Host), fmt.Sprintf("时间：%s", p.At))
		bodyMap["text"] = map[string]string{
			"content": truncateUTF8Bytes(strings.Join(lines, "\n"), wecomMaxContentBytes),
		}
	}
	data, err := json.Marshal(bodyMap)
	if err != nil {
		return err
	}

	for attempt := 0; attempt < 2; attempt++ {
		token, err := nm.getWecomAccessToken(ctx, baseURL, corpID, secret, attempt > 0)
		if err != nil {
			return err
		}
		sendCtx, cancel := context.WithTimeout(ctx, notificationTimeout)
		endpoint := baseURL + "/cgi-bin/message/send?access_token=" + url.QueryEscape(token)
		req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, endpoint, bytes.NewReader(data))
		if err != nil {
			cancel()
			return errors.New("构造企业微信消息请求失败")
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		resp, err := nm.httpClient.Do(req)
		if err != nil {
			cancel()
			// Never return raw *url.Error because it contains access_token in the query string.
			return errors.New("企业微信消息请求失败或超时")
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		cancel()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("企业微信返回 HTTP %d", resp.StatusCode)
		}
		var wxResp struct {
			ErrCode     int    `json:"errcode"`
			ErrMsg      string `json:"errmsg"`
			InvalidUser string `json:"invaliduser"`
		}
		if err := json.Unmarshal(respBody, &wxResp); err != nil {
			return errors.New("企业微信响应格式无效")
		}
		if wxResp.ErrCode == 0 {
			if inv := stripCRLF(wxResp.InvalidUser); inv != "" {
				return fmt.Errorf("企业微信存在无效接收成员：%s", inv)
			}
			return nil
		}
		// Token expired / invalid: refresh once and retry.
		if attempt == 0 && (wxResp.ErrCode == 40001 || wxResp.ErrCode == 40014 || wxResp.ErrCode == 41001 || wxResp.ErrCode == 42001) {
			continue
		}
		if msg := stripCRLF(wxResp.ErrMsg); msg != "" {
			return fmt.Errorf("企业微信返回错误 %d：%s", wxResp.ErrCode, msg)
		}
		return fmt.Errorf("企业微信返回错误 %d", wxResp.ErrCode)
	}
	return errors.New("企业微信消息发送失败")
}

func (nm *notificationManager) sendTelegram(ctx context.Context, cfg telegramStored, p alertPayload) error {
	token := strings.TrimSpace(cfg.BotToken)
	chatID := strings.TrimSpace(cfg.ChatID)
	if token == "" || chatID == "" {
		return errors.New("Telegram Bot Token 或 Chat ID 未配置")
	}
	if strings.ContainsAny(token, " \t\r\n/") {
		return errors.New("Telegram Bot Token 格式无效")
	}
	text := truncateRunes(fmt.Sprintf("[%s] %s\n%s\n\n主机：%s\n时间：%s", strings.ToUpper(p.Severity), p.Title, p.Body, p.Host, p.At), 4096)
	body, err := json.Marshal(map[string]string{
		"chat_id": chatID,
		"text":    text,
	})
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(telegramAPIBaseURL, "/") + "/bot" + token + "/sendMessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("构造 Telegram 请求失败")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := nm.httpClient.Do(req)
	if err != nil {
		// Never return raw *url.Error because it contains the bot token in the path.
		return errors.New("Telegram API 请求失败或超时")
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Telegram API 返回 HTTP %d", resp.StatusCode)
	}
	var tgResp struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(respBody, &tgResp); err != nil || !tgResp.OK {
		return errors.New("Telegram API 返回发送失败")
	}
	return nil
}

func (nm *notificationManager) sendSMTP(ctx context.Context, cfg smtpStored, p alertPayload) error {
	host := strings.TrimSpace(cfg.Host)
	fromRaw := strings.TrimSpace(cfg.From)
	toRaw := strings.TrimSpace(cfg.To)
	subject := stripCRLF(p.Title)
	if host == "" || cfg.Port < 1 || cfg.Port > 65535 || fromRaw == "" || toRaw == "" {
		return errors.New("SMTP 配置不完整")
	}
	if hasCRLF(host) || hasCRLF(fromRaw) || hasCRLF(toRaw) || hasCRLF(cfg.Username) {
		return errors.New("SMTP 邮件头包含非法换行符")
	}
	fromAddr, err := mail.ParseAddress(fromRaw)
	if err != nil {
		return errors.New("SMTP 发件人地址无效")
	}
	rcpts, err := parseEmailList(toRaw)
	if err != nil || len(rcpts) == 0 {
		return errors.New("SMTP 收件人地址无效")
	}
	tlsMode := strings.ToLower(strings.TrimSpace(cfg.TLSMode))
	if tlsMode == "" {
		tlsMode = "starttls"
	}
	if tlsMode != "starttls" && tlsMode != "tls" && tlsMode != "none" {
		return errors.New("不支持的 SMTP TLS 模式")
	}

	addr := net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	rawConn, err := notificationSafeDialContext(ctx, "tcp", addr)
	if err != nil {
		return errors.New("连接 SMTP 服务器失败")
	}
	var conn net.Conn = rawConn
	if tlsMode == "tls" {
		tlsConn := tls.Client(rawConn, tlsCfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = rawConn.Close()
			return errors.New("SMTP TLS 握手失败")
		}
		conn = tlsConn
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(notificationTimeout))
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return errors.New("初始化 SMTP 会话失败")
	}
	defer func() { _ = client.Close() }()

	if tlsMode == "starttls" {
		if err := client.StartTLS(tlsCfg); err != nil {
			return errors.New("SMTP STARTTLS 握手失败")
		}
	}
	if cfg.Username != "" && cfg.Password != "" {
		if tlsMode == "none" && !isLoopbackHost(host) {
			return errors.New("SMTP 明文模式仅限本机地址使用认证")
		}
		auth := smtp.PlainAuth("", cfg.Username, cfg.Password, host)
		if err := client.Auth(auth); err != nil {
			return errors.New("SMTP 身份认证失败")
		}
	}
	if err := client.Mail(fromAddr.Address); err != nil {
		return errors.New("SMTP 发件人被拒绝")
	}
	for _, rcpt := range rcpts {
		if err := client.Rcpt(rcpt); err != nil {
			return errors.New("SMTP 收件人被拒绝")
		}
	}
	wc, err := client.Data()
	if err != nil {
		return errors.New("SMTP DATA 命令失败")
	}
	encodedSubject := mime.QEncoding.Encode("UTF-8", subject)
	msg := strings.Join([]string{
		"From: " + fromAddr.String(),
		"To: " + strings.Join(rcpts, ", "),
		"Subject: " + encodedSubject,
		"Date: " + nm.nowFn().UTC().Format(time.RFC1123Z),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		fmt.Sprintf("%s\n\n主机：%s\n级别：%s\n事件：%s\n时间：%s\n", p.Body, p.Host, p.Severity, p.Event, p.At),
	}, "\r\n")
	if _, err := wc.Write([]byte(msg)); err != nil {
		_ = wc.Close()
		return errors.New("SMTP 写入邮件内容失败")
	}
	if err := wc.Close(); err != nil {
		return errors.New("SMTP 提交邮件失败")
	}
	_ = client.Quit()
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// handleEngineAlert is wired into stackpier.Options.OnAlert and dispatches
// asynchronously via a bounded queue so Docker's event loop is never blocked.
func (s *Server) handleEngineAlert(event, severity, dedupKey, title, body string) {
	nm := s.notifications
	if nm == nil {
		return
	}
	sevLower := strings.ToLower(strings.TrimSpace(severity))
	isResolve := sevLower == "resolved" || sevLower == "recovery"
	if !isResolve && event == "container" {
		for _, suffix := range []string{":healthy", ":running", ":start", ":started", ":recovered"} {
			if strings.HasSuffix(dedupKey, suffix) {
				isResolve = true
				break
			}
		}
	}
	nm.startWorker()
	select {
	case nm.alertCh <- queuedEngineAlert{
		event:    event,
		severity: severity,
		dedupKey: dedupKey,
		title:    title,
		body:     body,
		resolve:  isResolve,
	}:
	default:
		log.Printf("[notifications] warning: engine alert queue full, dropping event=%s dedup=%s", event, dedupKey)
	}
}

func (s *Server) runAlertQueueWatcher(ctx context.Context) {
	s.processAlertQueue(ctx)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.processAlertQueue(ctx)
		}
	}
}

func (s *Server) processAlertQueue(ctx context.Context) {
	if s.notifications == nil || s.cfg.DataDir == "" {
		return
	}
	dirs := []string{}
	if envDir := strings.TrimSpace(os.Getenv("HD_ALERT_QUEUE_DIR")); envDir != "" {
		dirs = append(dirs, filepath.Clean(envDir))
	}
	for _, fallback := range []string{
		"/var/lib/harbordesk-alerts",
		filepath.Join(filepath.Dir(s.cfg.DataDir), "harbordesk-alerts"),
		filepath.Join(s.cfg.DataDir, "runtime", "alert-queue"),
	} {
		dup := false
		for _, d := range dirs {
			if d == fallback {
				dup = true
				break
			}
		}
		if !dup {
			dirs = append(dirs, fallback)
		}
	}
	for _, dir := range dirs {
		s.processAlertQueueDir(ctx, dir)
	}
}

func (s *Server) processAlertQueueDir(ctx context.Context, dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	now := time.Now()
	// Prune old quarantined .bad/.failed/.attempts artifacts (>14 days) to prevent disk buildup.
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".bad") || strings.HasSuffix(name, ".failed") {
			if info, ierr := entry.Info(); ierr == nil && now.Sub(info.ModTime()) > 14*24*time.Hour {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		fullPath := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(fullPath)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			log.Printf("[notifications] skipping non-regular/symlink alert queue entry %s", entry.Name())
			continue
		}
		if info.Size() > maxAlertQueueFileBytes {
			log.Printf("[notifications] quarantining oversized alert queue file %s (%d bytes)", entry.Name(), info.Size())
			if renameErr := os.Rename(fullPath, fullPath+".bad"); renameErr != nil {
				_ = os.Remove(fullPath)
			}
			continue
		}
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		var item queuedAlertFile
		if err := json.Unmarshal(data, &item); err != nil {
			log.Printf("[notifications] quarantining malformed alert queue file %s: %v", entry.Name(), err)
			quarantinePath := fullPath + ".bad"
			if renameErr := os.Rename(fullPath, quarantinePath); renameErr != nil {
				_ = os.Remove(fullPath)
			}
			continue
		}
		dedupKey := strings.TrimSpace(item.DedupKey)
		if dedupKey == "" {
			dedupKey = strings.TrimSpace(item.Title)
		}
		if dedupKey == "" {
			dedupKey = entry.Name()
		}
		attemptsPath := fullPath + ".attempts"
		if item.Resolve {
			activeFound, anyOK, suppressed := s.notifications.resolveAlertDetailed(ctx, item.Event, dedupKey, item.Body)
			if !activeFound || anyOK || suppressed {
				_ = os.Remove(attemptsPath)
				_ = os.Remove(fullPath)
				continue
			}
		} else {
			dispatched, anyOK, suppressed := s.notifications.dispatchAlertDetailed(ctx, item.Event, item.Severity, dedupKey, item.Title, item.Body, item.At)
			if anyOK || suppressed || !dispatched {
				_ = os.Remove(attemptsPath)
				_ = os.Remove(fullPath)
				continue
			}
		}
		// All enabled channels failed: keep file for retry up to maxAlertQueueRetries.
		attempts := 0
		if ainfo, aerr := os.Lstat(attemptsPath); aerr == nil && ainfo.Mode().IsRegular() && ainfo.Mode()&os.ModeSymlink == 0 {
			if raw, rerr := os.ReadFile(attemptsPath); rerr == nil {
				attempts, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
			}
		}
		attempts++
		if attempts >= maxAlertQueueRetries {
			log.Printf("[notifications] alert queue file %s failed %d times, quarantining as .failed", entry.Name(), attempts)
			_ = os.Remove(attemptsPath)
			_ = os.Rename(fullPath, fullPath+".failed")
		} else {
			if ainfo, aerr := os.Lstat(attemptsPath); aerr == nil && ainfo.Mode()&os.ModeSymlink != 0 {
				_ = os.Remove(attemptsPath)
			}
			_ = os.WriteFile(attemptsPath, []byte(strconv.Itoa(attempts)), 0o600)
		}
	}
}

func (s *Server) runResourceAlertPatrol(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(30 * time.Second):
	}
	s.checkResourceAlertsOnce(ctx)
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.checkResourceAlertsOnce(ctx)
		}
	}
}

func (s *Server) checkShareExpiry(ctx context.Context, now time.Time) {
	list, e := s.fsDB.ListShares(0, true)
	if e != nil {
		return
	}
	for _, sh := range list {
		if sh.Paused || sh.ExpiresAt == nil || !sh.ExpiresAt.After(now) || sh.ExpiresAt.Sub(now) > 24*time.Hour {
			continue
		}
		var sent int
		if e := s.fsDB.SQL.QueryRowContext(ctx, "SELECT expiry_notified FROM shares WHERE id=?", sh.ID).Scan(&sent); e != nil || sent != 0 {
			continue
		}
		if s.notifications.dispatchAlert(ctx, "shareExpiry", "info", fmt.Sprintf("share:%d", sh.ID), "外链分享即将到期", fmt.Sprintf("%s 将于 %s 到期", sh.Name, sh.ExpiresAt.Local().Format("2006-01-02 15:04")), "") {
			_, _ = s.fsDB.SQL.ExecContext(ctx, "UPDATE shares SET expiry_notified=1 WHERE id=?", sh.ID)
		}
	}
}
func (s *Server) checkResourceAlertsOnce(ctx context.Context) {
	if s.notifications == nil {
		return
	}
	st := s.notifications.snapshotSettings()
	if !st.Enabled {
		return
	}
	if st.Events.ShareExpiry && s.fsDB != nil {
		s.checkShareExpiry(ctx, time.Now())
	}
	tempThreshold := float64(st.TempThresholdC)
	diskFreeThreshold := float64(st.DiskFreePctThreshold)

	// 1. CPU and physical disk temperatures from hardware collector.
	hw := collectHardware(ctx)
	if hw.CPUTempC != nil {
		if *hw.CPUTempC >= tempThreshold {
			s.notifications.dispatchAlert(
				ctx,
				"temp",
				"warning",
				"cpu",
				fmt.Sprintf("CPU 温度过高（%.0f℃）", *hw.CPUTempC),
				fmt.Sprintf("当前 CPU 温度 %.1f℃，已达到阈值 %d℃。", *hw.CPUTempC, st.TempThresholdC),
				"",
			)
		} else {
			s.notifications.resolveAlert(
				ctx,
				"temp",
				"cpu",
				fmt.Sprintf("当前 CPU 温度 %.1f℃，已低于阈值 %d℃。", *hw.CPUTempC, st.TempThresholdC),
			)
		}
	}
	for _, d := range hw.Disks {
		if d.TempC != nil {
			if *d.TempC >= tempThreshold {
				s.notifications.dispatchAlert(
					ctx,
					"temp",
					"warning",
					d.Device,
					fmt.Sprintf("磁盘温度过高：%s（%.0f℃）", d.Device, *d.TempC),
					fmt.Sprintf("磁盘 %s（%s）当前温度 %.1f℃，已达到阈值 %d℃。", d.Device, d.Model, *d.TempC, st.TempThresholdC),
					"",
				)
			} else {
				s.notifications.resolveAlert(
					ctx,
					"temp",
					d.Device,
					fmt.Sprintf("磁盘 %s 当前温度 %.1f℃，已低于阈值 %d℃。", d.Device, *d.TempC, st.TempThresholdC),
				)
			}
		}
	}

	// 2. SMART health and syshelper-managed mount free space.
	hm := s.hostMgr()
	if hm.helper.SocketExists() {
		var ov syshelper.DiskOverview
		if err := hm.helper.Call(ctx, "disks.overview", "alert-patrol", nil, &ov); err == nil {
			s.checkDiskOverviewAlerts(ctx, st, ov)
		}
	}

	// 3. Mounted filesystem free space check via statfs (Linux/Unix).
	seenPaths := map[string]bool{}
	var paths []string
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if seenPaths[clean] {
			return
		}
		seenPaths[clean] = true
		paths = append(paths, clean)
	}
	addPath("/")
	addPath(s.cfg.DataDir)
	if s.fsDB != nil {
		if mounts, err := s.fsDB.ListMounts(); err == nil {
			for _, m := range mounts {
				if m.Kind == "local" {
					addPath(m.Path)
				}
			}
		}
	}
	for _, p := range paths {
		total, free, ok := diskFreeStats(p)
		if !ok || total == 0 {
			continue
		}
		freePct := float64(free) * 100.0 / float64(total)
		if freePct <= diskFreeThreshold {
			severity := "warning"
			if freePct <= 5 {
				severity = "critical"
			}
			s.notifications.dispatchAlert(
				ctx,
				"diskSpace",
				severity,
				p,
				fmt.Sprintf("磁盘空间不足：%s（剩余 %.1f%%）", p, freePct),
				fmt.Sprintf("挂载点 %s 当前剩余空间 %.1f%%（%s / %s），低于阈值 %d%%。",
					p, freePct, formatBytesIEC(free), formatBytesIEC(total), st.DiskFreePctThreshold),
				"",
			)
		} else {
			s.notifications.resolveAlert(
				ctx,
				"diskSpace",
				p,
				fmt.Sprintf("挂载点 %s 当前剩余空间 %.1f%%（%s / %s），已高于阈值 %d%%。",
					p, freePct, formatBytesIEC(free), formatBytesIEC(total), st.DiskFreePctThreshold),
			)
		}
	}
}

func (s *Server) checkDiskOverviewAlerts(ctx context.Context, st notificationSettingsStored, ov syshelper.DiskOverview) {
	if s.notifications == nil || !st.Enabled {
		return
	}
	tempThreshold := float64(st.TempThresholdC)
	diskFreeThreshold := float64(st.DiskFreePctThreshold)
	for _, d := range ov.Disks {
		health := strings.ToUpper(strings.TrimSpace(d.Health))
		if health == "FAILED" || health == "UNHEALTHY" {
			s.notifications.dispatchAlert(
				ctx,
				"smart",
				"critical",
				d.Path,
				fmt.Sprintf("磁盘 SMART 异常：%s", d.Path),
				fmt.Sprintf("磁盘 %s（%s）SMART 健康状态为 %s，请尽快备份数据并检查硬盘。", d.Path, d.Model, d.Health),
				"",
			)
		} else if health == "PASSED" || health == "OK" {
			s.notifications.resolveAlert(
				ctx,
				"smart",
				d.Path,
				fmt.Sprintf("磁盘 %s SMART 健康状态已恢复为 %s。", d.Path, d.Health),
			)
		}
		if d.TempC != nil {
			if *d.TempC >= tempThreshold {
				s.notifications.dispatchAlert(
					ctx,
					"temp",
					"warning",
					d.Path,
					fmt.Sprintf("磁盘温度过高：%s（%.0f℃）", d.Path, *d.TempC),
					fmt.Sprintf("磁盘 %s（%s）当前温度 %.1f℃，已达到阈值 %d℃。", d.Path, d.Model, *d.TempC, st.TempThresholdC),
					"",
				)
			} else {
				s.notifications.resolveAlert(
					ctx,
					"temp",
					d.Path,
					fmt.Sprintf("磁盘 %s 当前温度 %.1f℃，已低于阈值 %d℃。", d.Path, *d.TempC, st.TempThresholdC),
				)
			}
		}
	}
	checkMount := func(mountPoint string, total, used uint64) {
		if mountPoint == "" || total == 0 || used > total {
			return
		}
		free := total - used
		freePct := float64(free) * 100.0 / float64(total)
		if freePct <= diskFreeThreshold {
			severity := "warning"
			if freePct <= 5 {
				severity = "critical"
			}
			s.notifications.dispatchAlert(
				ctx,
				"diskSpace",
				severity,
				mountPoint,
				fmt.Sprintf("磁盘空间不足：%s（剩余 %.1f%%）", mountPoint, freePct),
				fmt.Sprintf("挂载点 %s 当前剩余空间 %.1f%%（%s / %s），低于阈值 %d%%。",
					mountPoint, freePct, formatBytesIEC(free), formatBytesIEC(total), st.DiskFreePctThreshold),
				"",
			)
		} else {
			s.notifications.resolveAlert(
				ctx,
				"diskSpace",
				mountPoint,
				fmt.Sprintf("挂载点 %s 当前剩余空间 %.1f%%（%s / %s），已高于阈值 %d%%。",
					mountPoint, freePct, formatBytesIEC(free), formatBytesIEC(total), st.DiskFreePctThreshold),
			)
		}
	}
	for _, m := range ov.ManagedMounts {
		if m.Mounted {
			checkMount(m.MountPoint, m.TotalBytes, m.UsedBytes)
		}
	}
	for _, pool := range ov.MergerFSPools {
		if pool.Mounted {
			checkMount(pool.MountPoint, pool.TotalBytes, pool.UsedBytes)
		}
	}
}

func formatBytesIEC(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
