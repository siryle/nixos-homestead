package server

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The device token stays outside the workspace database and its backups.
func (s *Server) pushPath() string { return filepath.Join(s.cfg.DataDir, "apple-push-device") }
func (s *Server) pushDevice(p personalInput) (bool, error) {
	raw, e := hex.DecodeString(p.Value)
	if e != nil || len(raw) < 16 || len(raw) > 128 {
		return false, errors.New("设备令牌格式无效")
	}
	file := s.pushPath()
	if p.Action == "unregisterPush" {
		if b, e := os.ReadFile(file); e == nil && string(b) == p.Value {
			return true, os.Remove(file)
		}
		return true, nil
	}
	if s.notifications.apple == nil {
		return false, errors.New("NAS 尚未配置 Apple 推送证书")
	}
	tmp, e := os.CreateTemp(s.cfg.DataDir, ".apns-")
	if e != nil {
		return false, e
	}
	defer os.Remove(tmp.Name())
	_, e = tmp.WriteString(p.Value)
	ce := tmp.Close()
	if e != nil || ce != nil {
		return false, errors.New("保存设备失败")
	}
	return true, os.Rename(tmp.Name(), file)
}
func (s *Server) initPush() error {
	certFile, keyFile := os.Getenv("HD_APNS_CERT"), os.Getenv("HD_APNS_KEY")
	if certFile == "" && keyFile == "" {
		return nil
	}
	pair, e := tls.LoadX509KeyPair(certFile, keyFile)
	if e != nil {
		return errors.New("Apple 推送证书加载失败")
	}
	client := http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, ForceAttemptHTTP2: true, IdleConnTimeout: time.Minute}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	host := "https://api.push.apple.com"
	if os.Getenv("HD_APNS_SANDBOX") == "1" {
		host = "https://api.sandbox.push.apple.com"
	}
	s.notifications.appleReady = func() bool { _, e := os.Stat(s.pushPath()); return e == nil }
	s.notifications.apple = func(ctx context.Context) error {
		token, e := os.ReadFile(s.pushPath())
		if e != nil {
			return errors.New("未绑定推送设备")
		}
		if b, e := hex.DecodeString(string(token)); e != nil || len(b) < 16 || len(b) > 128 {
			return errors.New("设备令牌无效")
		}
		req, e := http.NewRequestWithContext(ctx, "POST", host+"/3/device/"+string(token), strings.NewReader("{\"aps\":{\"alert\":\"NAS 有新的系统通知，请打开 HarborDesk 查看。\",\"sound\":\"default\"}}"))
		if e != nil {
			return errors.New("构造推送失败")
		}
		req.Header.Set("apns-topic", "com.homestead.harbordesk")
		req.Header.Set("apns-push-type", "alert")
		req.Header.Set("Content-Type", "application/json")
		resp, e := client.Do(req)
		if e != nil {
			return errors.New("无法连接 Apple 推送服务")
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return errors.New("Apple 推送失败：" + resp.Status)
		}
		return nil
	}
	return nil
}
