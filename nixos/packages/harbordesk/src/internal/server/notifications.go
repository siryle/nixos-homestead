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

	"harbordesk/internal/syshelper"
	"harbordesk/internal/workspace"
)

const (
	maxNotificationHistory = 200
	defaultTempThresholdC  = 55
	defaultDiskFreePct     = 10
	defaultCooldownMinutes = 360
	notificationTimeout    = 10 * time.Second
)

type notificationEvents struct {
	Smart        bool `json:"smart"`
	Temp         bool `json:"temp"`
	DiskSpace    bool `json:"diskSpace"`
	Container    bool `json:"container"`
	Backup       bool `json:"backup"`
	ImageUpdate  bool `json:"imageUpdate"`
	NixosUpgrade bool `json:"nixosUpgrade"`
}

func defaultNotificationEvents() notificationEvents {
	return notificationEvents{
		Smart:        true,
		Temp:         true,
		DiskSpace:    true,
		Container:    true,
		Backup:       true,
		ImageUpdate:  true,
		NixosUpgrade: true,
	}
}

// Overridable in unit tests so Telegram calls can hit httptest.NewServer.
var telegramAPIBaseURL = "https://api.telegram.org"

type webhookStored struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	Secret  string `json:"secret,omitempty"`
}

type ntfyStored struct {
	Enabled   bool   `json:"enabled"`
	ServerURL string `json:"serverUrl"`
	Topic     string `json:"topic"`
	Token     string `json:"token,omitempty"`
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
	Ntfy                 ntfyStored         `json:"ntfy"`
	Telegram             telegramStored     `json:"telegram"`
	SMTP                 smtpStored         `json:"smtp"`
}

type webhookView struct {
	Enabled   bool   `json:"enabled"`
	URL       string `json:"url"`
	HasSecret bool   `json:"hasSecret"`
}

type ntfyView struct {
	Enabled   bool   `json:"enabled"`
	ServerURL string `json:"serverUrl"`
	Topic     string `json:"topic"`
	HasToken  bool   `json:"hasToken"`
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
	Ntfy                 ntfyView           `json:"ntfy"`
	Telegram             telegramView       `json:"telegram"`
	SMTP                 smtpView           `json:"smtp"`
}

type webhookUpdate struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	Secret      string `json:"secret,omitempty"`
	ClearSecret bool   `json:"clearSecret,omitempty"`
}

type ntfyUpdate struct {
	Enabled    bool   `json:"enabled"`
	ServerURL  string `json:"serverUrl"`
	Topic      string `json:"topic"`
	Token      string `json:"token,omitempty"`
	ClearToken bool   `json:"clearToken,omitempty"`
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
	Ntfy                 *ntfyUpdate         `json:"ntfy,omitempty"`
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
	Test     bool                        `json:"test,omitempty"`
	Results  []NotificationChannelResult `json:"results"`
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
}

type notificationManager struct {
	mu          sync.Mutex
	settingsDoc *workspace.Document
	historyDoc  *workspace.Document
	settings    notificationSettingsStored
	history     []NotificationHistoryEntry
	cooldowns   map[string]time.Time
	httpClient  *http.Client
	host        string
	dataDir     string
	nowFn       func() time.Time
}

func defaultNotificationSettings() notificationSettingsStored {
	return notificationSettingsStored{
		Enabled:              false,
		TempThresholdC:       defaultTempThresholdC,
		DiskFreePctThreshold: defaultDiskFreePct,
		CooldownMinutes:      defaultCooldownMinutes,
		Events:               defaultNotificationEvents(),
		SMTP: smtpStored{
			Port:    587,
			TLSMode: "starttls",
		},
	}
}

func newNotificationManager(settingsDoc, historyDoc *workspace.Document, dataDir string) (*notificationManager, error) {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "harbordesk"
	}
	nm := &notificationManager{
		settingsDoc: settingsDoc,
		historyDoc:  historyDoc,
		settings:    defaultNotificationSettings(),
		history:     []NotificationHistoryEntry{},
		cooldowns:   map[string]time.Time{},
		httpClient:  &http.Client{Timeout: notificationTimeout},
		host:        hostname,
		dataDir:     dataDir,
		nowFn:       time.Now,
	}
	if settingsDoc != nil {
		if data, err := settingsDoc.Load(); err == nil && len(data) > 0 {
			loaded := defaultNotificationSettings()
			if err := json.Unmarshal(data, &loaded); err != nil {
				return nil, fmt.Errorf("解析通知设置失败：%w", err)
			}
			var rawKeys map[string]json.RawMessage
			if err := json.Unmarshal(data, &rawKeys); err == nil {
				if _, ok := rawKeys["events"]; !ok {
					loaded.Events = defaultNotificationEvents()
				}
			}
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
			if err := json.Unmarshal(data, &items); err == nil {
				if len(items) > maxNotificationHistory {
					items = items[:maxNotificationHistory]
				}
				nm.history = items
			}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return nm, nil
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
	nm, err := newNotificationManager(settingsDoc, historyDoc, s.cfg.DataDir)
	if err != nil {
		return err
	}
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
		Ntfy: ntfyView{
			Enabled:   st.Ntfy.Enabled,
			ServerURL: st.Ntfy.ServerURL,
			Topic:     st.Ntfy.Topic,
			HasToken:  st.Ntfy.Token != "",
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
	if upd.Ntfy != nil {
		u, err := validateHTTPURL(upd.Ntfy.ServerURL, upd.Ntfy.Enabled, "ntfy 服务地址")
		if err != nil {
			return cur, err
		}
		topic := strings.TrimSpace(upd.Ntfy.Topic)
		if upd.Ntfy.Enabled && topic == "" {
			return cur, errors.New("ntfy Topic 不能为空")
		}
		if topic != "" && strings.ContainsAny(topic, "/\\ \t\r\n") {
			return cur, errors.New("ntfy Topic 不能包含斜杠或空白字符")
		}
		next.Ntfy.Enabled = upd.Ntfy.Enabled
		next.Ntfy.ServerURL = strings.TrimRight(u, "/")
		next.Ntfy.Topic = topic
		if upd.Ntfy.ClearToken {
			next.Ntfy.Token = ""
		} else if tok := strings.TrimSpace(upd.Ntfy.Token); tok != "" {
			if hasCRLF(tok) {
				return cur, errors.New("ntfy Token 不能包含换行符")
			}
			next.Ntfy.Token = tok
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
		data, err := json.Marshal(next)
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
	if req.Channel != "" && req.Channel != "webhook" && req.Channel != "ntfy" && req.Channel != "telegram" && req.Channel != "smtp" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "不支持的通知渠道（仅支持 webhook、ntfy、telegram、smtp）"})
		return
	}
	results, overallOK := s.notifications.sendTest(r.Context(), req.Channel)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      overallOK,
		"results": results,
	})
}

func (s *Server) notificationHistoryHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
		return
	}
	if s.notifications == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "通知服务尚未就绪"})
		return
	}
	nm := s.notifications
	nm.mu.Lock()
	items := make([]NotificationHistoryEntry, len(nm.history))
	copy(items, nm.history)
	nm.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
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
		if st.Ntfy.Enabled {
			targets = append(targets, "ntfy")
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
	case "diskSpace":
		return nm.settings.Events.DiskSpace
	case "container":
		return nm.settings.Events.Container
	case "backup":
		return nm.settings.Events.Backup
	case "imageUpdate":
		return nm.settings.Events.ImageUpdate
	case "nixosUpgrade", "nixos":
		return nm.settings.Events.NixosUpgrade
	default:
		return true
	}
}

// dispatchAlert checks enabled state & cooldown, sends to all enabled channels,
// and records history. Returns true if dispatched (not disabled / not suppressed).
func (nm *notificationManager) dispatchAlert(ctx context.Context, event, severity, dedupKey, title, body, at string) bool {
	if nm == nil {
		return false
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
		return false
	}
	targets := enabledChannels(st)
	if len(targets) == 0 {
		nm.mu.Unlock()
		return false
	}
	cooldown := time.Duration(st.CooldownMinutes) * time.Minute
	if cooldown > 0 {
		if last, ok := nm.cooldowns[fullKey]; ok && now.Sub(last) < cooldown {
			nm.mu.Unlock()
			return false
		}
	}
	nm.cooldowns[fullKey] = now
	// Prune stale cooldown entries opportunistically.
	if len(nm.cooldowns) > 1000 && cooldown > 0 {
		for k, t := range nm.cooldowns {
			if now.Sub(t) >= cooldown {
				delete(nm.cooldowns, k)
			}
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
		}
		results = append(results, res)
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
	return true
}

func enabledChannels(st notificationSettingsStored) []string {
	var out []string
	if st.Webhook.Enabled {
		out = append(out, "webhook")
	}
	if st.Ntfy.Enabled {
		out = append(out, "ntfy")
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
	chCtx, cancel := context.WithTimeout(ctx, notificationTimeout)
	defer cancel()
	switch channel {
	case "webhook":
		return nm.sendWebhook(chCtx, st.Webhook, p)
	case "ntfy":
		return nm.sendNtfy(chCtx, st.Ntfy, p)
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

func ntfyPriority(severity string) string {
	switch strings.ToLower(severity) {
	case "critical", "error":
		return "urgent"
	case "warning", "warn":
		return "high"
	default:
		return "default"
	}
}

func (nm *notificationManager) sendNtfy(ctx context.Context, cfg ntfyStored, p alertPayload) error {
	serverURL, err := validateHTTPURL(cfg.ServerURL, true, "ntfy 服务地址")
	if err != nil {
		return err
	}
	topic := strings.TrimSpace(cfg.Topic)
	if topic == "" || strings.ContainsAny(topic, "/\\ \t\r\n") {
		return errors.New("ntfy Topic 未配置或无效")
	}
	endpoint := strings.TrimRight(serverURL, "/") + "/" + url.PathEscape(topic)
	text := p.Body
	if text == "" {
		text = p.Title
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(text))
	if err != nil {
		return errors.New("构造 ntfy 请求失败")
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("Title", stripCRLF(p.Title))
	req.Header.Set("Priority", ntfyPriority(p.Severity))
	if cfg.Token != "" {
		if hasCRLF(cfg.Token) {
			return errors.New("ntfy Token 无效")
		}
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	resp, err := nm.httpClient.Do(req)
	if err != nil {
		return errors.New("ntfy 请求失败或超时")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ntfy 返回 HTTP %d", resp.StatusCode)
	}
	return nil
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
	text := fmt.Sprintf("[%s] %s\n%s\n\n主机：%s\n时间：%s", strings.ToUpper(p.Severity), p.Title, p.Body, p.Host, p.At)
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
	subject := p.Title
	if host == "" || cfg.Port < 1 || cfg.Port > 65535 || fromRaw == "" || toRaw == "" {
		return errors.New("SMTP 配置不完整")
	}
	if hasCRLF(host) || hasCRLF(fromRaw) || hasCRLF(toRaw) || hasCRLF(subject) || hasCRLF(cfg.Username) {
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
	dialer := &net.Dialer{Timeout: notificationTimeout}
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	var conn net.Conn
	if tlsMode == "tls" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return errors.New("连接 SMTP 服务器失败")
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

// handleEngineAlert is wired into stackpier.Options.OnAlert.
func (s *Server) handleEngineAlert(event, severity, dedupKey, title, body string) {
	if s.notifications == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.notifications.dispatchAlert(ctx, event, severity, dedupKey, title, body, "")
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
	dir := filepath.Join(s.cfg.DataDir, "runtime", "alert-queue")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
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
		s.notifications.dispatchAlert(ctx, item.Event, item.Severity, dedupKey, item.Title, item.Body, item.At)
		_ = os.Remove(fullPath)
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

func (s *Server) checkResourceAlertsOnce(ctx context.Context) {
	if s.notifications == nil {
		return
	}
	st := s.notifications.snapshotSettings()
	if !st.Enabled {
		return
	}
	tempThreshold := float64(st.TempThresholdC)
	diskFreeThreshold := float64(st.DiskFreePctThreshold)

	// 1. CPU and physical disk temperatures from hardware collector.
	hw := collectHardware(ctx)
	if hw.CPUTempC != nil && *hw.CPUTempC >= tempThreshold {
		s.notifications.dispatchAlert(
			ctx,
			"temp",
			"warning",
			"cpu",
			fmt.Sprintf("CPU 温度过高（%.0f℃）", *hw.CPUTempC),
			fmt.Sprintf("当前 CPU 温度 %.1f℃，已达到阈值 %d℃。", *hw.CPUTempC, st.TempThresholdC),
			"",
		)
	}
	for _, d := range hw.Disks {
		if d.TempC != nil && *d.TempC >= tempThreshold {
			s.notifications.dispatchAlert(
				ctx,
				"temp",
				"warning",
				d.Device,
				fmt.Sprintf("磁盘温度过高：%s（%.0f℃）", d.Device, *d.TempC),
				fmt.Sprintf("磁盘 %s（%s）当前温度 %.1f℃，已达到阈值 %d℃。", d.Device, d.Model, *d.TempC, st.TempThresholdC),
				"",
			)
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
		}
		if d.TempC != nil && *d.TempC >= tempThreshold {
			s.notifications.dispatchAlert(
				ctx,
				"temp",
				"warning",
				d.Path,
				fmt.Sprintf("磁盘温度过高：%s（%.0f℃）", d.Path, *d.TempC),
				fmt.Sprintf("磁盘 %s（%s）当前温度 %.1f℃，已达到阈值 %d℃。", d.Path, d.Model, *d.TempC, st.TempThresholdC),
				"",
			)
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
