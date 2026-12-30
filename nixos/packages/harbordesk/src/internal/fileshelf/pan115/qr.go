package pan115

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"harbordesk/internal/httpx"
)

const (
	qrBaseURL           = "https://qrcodeapi.115.com"
	defaultQRClientType = "alipaymini"
)

var ValidQRClientTypes = map[string]bool{
	"alipaymini": true,
	"wechatmini": true,
	"115android": true,
	"115ios":     true,
	"web":        true,
	"115ipad":    true,
	"tv":         true,
}

type QRSession struct {
	ID         string    `json:"sessionId"`
	UID        string    `json:"-"`
	Time       string    `json:"-"`
	Sign       string    `json:"-"`
	ClientType string    `json:"clientType"`
	QRBase64   string    `json:"qrImageBase64"`
	CreatedAt  time.Time `json:"-"`
}

type QRManager struct {
	http     *http.Client
	qrURL    string
	mu       sync.Mutex
	sessions map[string]*QRSession
}

func NewQRManager() *QRManager {
	tr := httpx.NewSafeTransport(20 * time.Second)
	return &QRManager{
		http: &http.Client{
			Timeout:       20 * time.Second,
			Transport:     tr,
			CheckRedirect: httpx.SafeRedirectCheck(5, nil),
		},
		qrURL:    qrBaseURL,
		sessions: make(map[string]*QRSession),
	}
}

type qrResp struct {
	State   json.RawMessage `json:"state"`
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
}

func (r qrResp) ok() bool {
	s := strings.Trim(strings.TrimSpace(string(r.State)), `"`)
	return (s == "true" || s == "1") && r.Code == 0
}

func (m *QRManager) doQR(ctx context.Context, method, endpoint string, form url.Values) (qrResp, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return qrResp{}, err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	resp, err := m.http.Do(req)
	if err != nil {
		return qrResp{}, fmt.Errorf("request 115 QR API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return qrResp{}, fmt.Errorf("115 QR API HTTP %d", resp.StatusCode)
	}
	var out qrResp
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return qrResp{}, err
	}
	return out, nil
}

func (m *QRManager) Start(ctx context.Context, clientType string) (*QRSession, error) {
	ct := strings.ToLower(strings.TrimSpace(clientType))
	if ct == "" {
		ct = defaultQRClientType
	}
	if !ValidQRClientTypes[ct] {
		return nil, fmt.Errorf("不支持的 115 登录终端类型: %s", clientType)
	}

	r, err := m.doQR(ctx, http.MethodGet, m.qrURL+"/api/1.0/web/1.0/token/", nil)
	if err != nil {
		return nil, err
	}
	if !r.ok() {
		return nil, fmt.Errorf("获取 115 二维码失败: %s", firstNonEmpty(r.Error, r.Message))
	}
	var data struct {
		UID  json.RawMessage `json:"uid"`
		Time json.Number     `json:"time"`
		Sign string          `json:"sign"`
	}
	if err := json.Unmarshal(r.Data, &data); err != nil {
		return nil, err
	}
	var uid string
	if err := json.Unmarshal(data.UID, &uid); err != nil {
		var n json.Number
		if err := json.Unmarshal(data.UID, &n); err == nil {
			uid = n.String()
		}
	}
	if uid == "" || data.Time == "" || data.Sign == "" {
		return nil, fmt.Errorf("115 二维码响应字段不完整")
	}

	imgReq, err := http.NewRequestWithContext(ctx, http.MethodGet, m.qrURL+"/api/1.0/web/1.0/qrcode?uid="+url.QueryEscape(uid), nil)
	if err != nil {
		return nil, err
	}
	imgReq.Header.Set("User-Agent", defaultUserAgent)
	imgResp, err := m.http.Do(imgReq)
	if err != nil {
		return nil, fmt.Errorf("下载 115 二维码失败: %w", err)
	}
	defer imgResp.Body.Close()
	if imgResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载 115 二维码失败: HTTP %d", imgResp.StatusCode)
	}
	imgBytes, err := io.ReadAll(io.LimitReader(imgResp.Body, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(imgBytes) > 1<<20 {
		return nil, fmt.Errorf("115 二维码图片超过大小限制")
	}
	if _, err := png.DecodeConfig(bytes.NewReader(imgBytes)); err != nil {
		return nil, fmt.Errorf("115 二维码响应不是有效的 PNG 图片")
	}

	sess := &QRSession{
		ID:         uuid.NewString(),
		UID:        uid,
		Time:       data.Time.String(),
		Sign:       data.Sign,
		ClientType: ct,
		QRBase64:   "data:image/png;base64," + base64.StdEncoding.EncodeToString(imgBytes),
		CreatedAt:  time.Now(),
	}
	m.mu.Lock()
	// Prune old sessions (>10m)
	for k, v := range m.sessions {
		if time.Since(v.CreatedAt) > 10*time.Minute {
			delete(m.sessions, k)
		}
	}
	m.sessions[sess.ID] = sess
	m.mu.Unlock()
	return sess, nil
}

// Poll returns state: "waiting" | "scanned" | "authorized" | "expired" | "canceled", and cookie when authorized.
func (m *QRManager) Poll(ctx context.Context, sessionID string) (status string, cookie string, err error) {
	m.mu.Lock()
	sess := m.sessions[sessionID]
	m.mu.Unlock()
	if sess == nil {
		return "expired", "", nil
	}

	q := url.Values{"uid": {sess.UID}, "time": {sess.Time}, "sign": {sess.Sign}}
	r, err := m.doQR(ctx, http.MethodGet, m.qrURL+"/get/status/?"+q.Encode(), nil)
	if err != nil {
		return "", "", err
	}
	if !r.ok() {
		if strings.Contains(strings.ToLower(r.Message), "key invalid") {
			return "expired", "", nil
		}
		return "", "", fmt.Errorf("轮询 115 扫码状态失败: %s", firstNonEmpty(r.Error, r.Message))
	}
	if len(r.Data) == 0 || string(r.Data) == "null" {
		return "waiting", "", nil
	}
	var data struct {
		Status *int `json:"status"`
	}
	if err := json.Unmarshal(r.Data, &data); err != nil {
		return "", "", err
	}
	if data.Status == nil {
		return "waiting", "", nil
	}
	switch *data.Status {
	case 0:
		return "waiting", "", nil
	case 1:
		return "scanned", "", nil
	case 2:
		ck, err := m.finish(ctx, sess)
		if err != nil {
			return "", "", err
		}
		m.mu.Lock()
		delete(m.sessions, sessionID)
		m.mu.Unlock()
		return "authorized", ck, nil
	case -1:
		return "expired", "", nil
	case -2:
		return "canceled", "", nil
	default:
		return "waiting", "", nil
	}
}

func (m *QRManager) finish(ctx context.Context, sess *QRSession) (string, error) {
	r, err := m.doQR(ctx, http.MethodPost,
		m.qrURL+"/app/1.0/"+sess.ClientType+"/1.0/login/qrcode/",
		url.Values{"account": {sess.UID}})
	if err != nil {
		return "", err
	}
	if !r.ok() {
		return "", fmt.Errorf("换取 115 Cookie 失败: %s", firstNonEmpty(r.Error, r.Message))
	}
	var data struct {
		Cookie json.RawMessage `json:"cookie"`
	}
	if err := json.Unmarshal(r.Data, &data); err != nil {
		return "", err
	}
	if len(data.Cookie) == 0 {
		return "", fmt.Errorf("115 登录结果中未包含 Cookie")
	}
	if data.Cookie[0] == '"' {
		var s string
		if err := json.Unmarshal(data.Cookie, &s); err != nil {
			return "", err
		}
		return strings.TrimSpace(s), nil
	}
	var kv map[string]string
	if err := json.Unmarshal(data.Cookie, &kv); err != nil {
		return "", err
	}
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if v := strings.TrimSpace(kv[k]); v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	return strings.Join(parts, "; "), nil
}
