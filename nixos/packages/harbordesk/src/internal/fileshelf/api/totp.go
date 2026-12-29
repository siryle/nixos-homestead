package api

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/store"
)

func (s *Server) verifyUserTOTPOrRecovery(u *store.User, code string) (ok bool, usedRecovery bool, err error) {
	if u == nil || !u.TOTPEnabled {
		return true, false, nil
	}
	cleaned := strings.TrimSpace(code)
	if cleaned == "" {
		return false, false, nil
	}
	secret, err := store.UnprotectConfigJSON(u.TOTPSecret)
	if err != nil || secret == "" {
		return false, false, err
	}
	if auth.VerifyTOTP(secret, cleaned, time.Now()) {
		return true, false, nil
	}
	// Check single-use recovery codes.
	var hashes []string
	if u.TOTPRecoveryHashes != "" {
		_ = json.Unmarshal([]byte(u.TOTPRecoveryHashes), &hashes)
	}
	cand := auth.HashRecoveryCode(cleaned)
	for i, h := range hashes {
		if subtle.ConstantTimeCompare([]byte(h), []byte(cand)) == 1 {
			remaining := append(hashes[:i], hashes[i+1:]...)
			raw, _ := json.Marshal(remaining)
			if err := s.DB.UpdateUserTOTPRecovery(u.ID, string(raw)); err != nil {
				return false, false, err
			}
			return true, true, nil
		}
	}
	return false, false, nil
}

func (s *Server) handleTOTPStatus(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	remaining := 0
	if u.TOTPRecoveryHashes != "" {
		var hashes []string
		if json.Unmarshal([]byte(u.TOTPRecoveryHashes), &hashes) == nil {
			remaining = len(hashes)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":                u.TOTPEnabled,
		"remainingRecoveryCodes": remaining,
	})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成两步验证密钥失败")
		return
	}
	uri := auth.BuildOTPAuthURI("HarborDesk", u.Username, secret)
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":     secret,
		"otpauthUrl": uri,
	})
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Secret   string `json:"secret"`
		Code     string `json:"code"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	u := currentUser(r)
	if !s.allowAuthAttempt(r, "totp", u.Username) {
		writeError(w, http.StatusTooManyRequests, "验证请求过于频繁")
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) {
		writeError(w, http.StatusForbidden, "当前密码错误")
		return
	}
	secret := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(req.Secret), " ", ""))
	if !auth.VerifyTOTP(secret, req.Code, time.Now()) {
		writeError(w, http.StatusBadRequest, "动态验证码不正确，请确认手机时间准确后重试")
		return
	}
	encSecret, err := store.ProtectConfigJSON(secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "加密保存两步验证密钥失败")
		return
	}
	plainCodes, hashes, err := auth.GenerateRecoveryCodes(8)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成恢复码失败")
		return
	}
	rawHashes, _ := json.Marshal(hashes)
	if err := s.DB.SetUserTOTP(u.ID, true, encSecret, string(rawHashes)); err != nil {
		writeError(w, http.StatusInternalServerError, "保存两步验证设置失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"enabled":       true,
		"recoveryCodes": plainCodes,
	})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	u := currentUser(r)
	if !s.allowAuthAttempt(r, "totp", u.Username) {
		writeError(w, http.StatusTooManyRequests, "验证请求过于频繁")
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) {
		writeError(w, http.StatusForbidden, "当前密码错误")
		return
	}
	if u.TOTPEnabled {
		ok, _, err := s.verifyUserTOTPOrRecovery(u, req.Code)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "校验两步验证码失败")
			return
		}
		if !ok {
			writeError(w, http.StatusBadRequest, "动态验证码或恢复码错误")
			return
		}
	}
	if err := s.DB.SetUserTOTP(u.ID, false, "", "[]"); err != nil {
		writeError(w, http.StatusInternalServerError, "关闭两步验证失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": false})
}
