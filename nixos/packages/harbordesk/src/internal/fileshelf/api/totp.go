package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/store"
)

const (
	totpSecretPurpose    = "totp-secret"
	totpPendingTTL       = 10 * time.Minute
	maxWebDAVPasswords   = 16
	maxWebDAVLabelLength = 64
)

func (s *Server) verifyUserTOTPOrRecovery(u *store.User, code string) (ok bool, usedRecovery bool, err error) {
	if u == nil || !u.TOTPEnabled {
		return true, false, nil
	}
	cleaned := strings.TrimSpace(code)
	if cleaned == "" {
		return false, false, nil
	}
	secret, err := s.DB.UnprotectPurposeJSON(totpSecretPurpose, u.TOTPSecret)
	if err != nil || secret == "" {
		return false, false, err
	}
	if step, matched := auth.VerifyTOTPStep(secret, cleaned, time.Now()); matched {
		consumed, cerr := s.DB.ConsumeUserTOTPStep(u.ID, step)
		if cerr != nil {
			return false, false, cerr
		}
		if !consumed {
			return false, false, nil
		}
		return true, false, nil
	}
	// Check single-use recovery codes with atomic compare-and-swap.
	oldRaw := u.TOTPRecoveryHashes
	var hashes []string
	if oldRaw != "" {
		_ = json.Unmarshal([]byte(oldRaw), &hashes)
	}
	cand := auth.HashRecoveryCode(cleaned)
	for i, h := range hashes {
		if subtle.ConstantTimeCompare([]byte(h), []byte(cand)) == 1 {
			remaining := make([]string, 0, len(hashes)-1)
			remaining = append(remaining, hashes[:i]...)
			remaining = append(remaining, hashes[i+1:]...)
			raw, _ := json.Marshal(remaining)
			swapped, serr := s.DB.ConsumeUserTOTPRecovery(u.ID, oldRaw, string(raw))
			if serr != nil {
				return false, false, serr
			}
			if !swapped {
				return false, false, nil
			}
			return true, true, nil
		}
	}
	return false, false, nil
}

func (s *Server) reissueSessionCookie(w http.ResponseWriter, r *http.Request, userID int64) (string, error) {
	updated, err := s.DB.GetUserByID(userID)
	if err != nil || updated == nil {
		return "", err
	}
	tok, err := s.Auth.IssueToken(updated, 7*24*time.Hour)
	if err != nil {
		return "", err
	}
	s.Auth.SetSessionCookie(w, r, tok)
	return tok, nil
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
	pwCount := 0
	if list, err := s.DB.ListWebDAVAppPasswords(u.ID); err == nil {
		pwCount = len(list)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":                u.TOTPEnabled,
		"remainingRecoveryCodes": remaining,
		"webdavPasswordCount":    pwCount,
	})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if !s.allowAuthAttempt(r, "totp", u.Username) {
		writeError(w, http.StatusTooManyRequests, "请求过于频繁，请稍后重试")
		return
	}
	if u.TOTPEnabled {
		writeError(w, http.StatusConflict, "当前已启用两步验证，请先关闭后再重新绑定")
		return
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成两步验证密钥失败")
		return
	}
	encPending, err := s.DB.ProtectPurposeJSON(totpSecretPurpose, secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "保存待验证密钥失败")
		return
	}
	if err := s.DB.SetUserTOTPPending(u.ID, encPending, time.Now().Add(totpPendingTTL).Unix()); err != nil {
		writeError(w, http.StatusInternalServerError, "保存待验证密钥失败")
		return
	}
	uri := auth.BuildOTPAuthURI("HarborDesk", u.Username, secret)
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":     secret,
		"otpauthUrl": uri,
	})
}

func (s *Server) handleTOTPQR(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u.TOTPPendingSecret == "" || time.Now().Unix() > u.TOTPPendingExpires {
		writeError(w, http.StatusNotFound, "请先生成两步验证密钥")
		return
	}
	secret, err := s.DB.UnprotectPurposeJSON(totpSecretPurpose, u.TOTPPendingSecret)
	if err != nil || secret == "" {
		writeError(w, http.StatusInternalServerError, "读取待验证密钥失败")
		return
	}
	uri := auth.BuildOTPAuthURI("HarborDesk", u.Username, secret)
	qrencodeBin, err := exec.LookPath("qrencode")
	if err != nil {
		writeError(w, http.StatusNotImplemented, "qrencode 不可用")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, qrencodeBin, "-t", "SVG", "-m", "2", "-o", "-")
	cmd.Stdin = strings.NewReader(uri)
	svg, err := cmd.Output()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成二维码失败")
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(svg)
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	u := currentUser(r)
	if u.TOTPEnabled {
		writeError(w, http.StatusConflict, "当前已启用两步验证，请先关闭后再重新绑定")
		return
	}
	if !s.allowAuthAttempt(r, "totp", u.Username) {
		writeError(w, http.StatusTooManyRequests, "验证请求过于频繁")
		return
	}
	if allowed, _ := s.authLimiter.AllowAccount("totp", u.Username); !allowed {
		writeError(w, http.StatusTooManyRequests, "失败次数过多，请稍后再试")
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) {
		s.authLimiter.RecordAccountFailure("totp", u.Username)
		writeError(w, http.StatusForbidden, "当前密码错误")
		return
	}
	if u.TOTPPendingSecret == "" || time.Now().Unix() > u.TOTPPendingExpires {
		writeError(w, http.StatusBadRequest, "两步验证密钥已过期，请重新生成")
		return
	}
	secret, err := s.DB.UnprotectPurposeJSON(totpSecretPurpose, u.TOTPPendingSecret)
	if err != nil || !auth.IsStrongTOTPSecret(secret) {
		writeError(w, http.StatusInternalServerError, "读取待验证密钥失败")
		return
	}
	step, matched := auth.VerifyTOTPStep(secret, req.Code, time.Now())
	if !matched {
		s.authLimiter.RecordAccountFailure("totp", u.Username)
		writeError(w, http.StatusBadRequest, "动态验证码不正确，请确认手机时间准确后重试")
		return
	}
	encSecret, err := s.DB.ProtectPurposeJSON(totpSecretPurpose, secret)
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
	if err := s.DB.SetUserTOTPWithStep(u.ID, true, encSecret, string(rawHashes), step); err != nil {
		writeError(w, http.StatusInternalServerError, "保存两步验证设置失败")
		return
	}
	if s.WebDAV != nil {
		s.WebDAV.InvalidateUser(u.ID)
	}
	s.authLimiter.ResetAccountFailure("totp", u.Username)
	tok, rerr := s.reissueSessionCookie(w, r, u.ID)
	if rerr != nil {
		writeError(w, http.StatusInternalServerError, "两步验证已启用，但刷新登录会话失败，请重新登录")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"enabled":       true,
		"recoveryCodes": plainCodes,
		"token":         tok,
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
	if allowed, _ := s.authLimiter.AllowAccount("totp", u.Username); !allowed {
		writeError(w, http.StatusTooManyRequests, "失败次数过多，请稍后再试")
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) {
		s.authLimiter.RecordAccountFailure("totp", u.Username)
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
			s.authLimiter.RecordAccountFailure("totp", u.Username)
			writeError(w, http.StatusBadRequest, "动态验证码或恢复码错误")
			return
		}
	}
	if err := s.DB.SetUserTOTP(u.ID, false, "", "[]"); err != nil {
		writeError(w, http.StatusInternalServerError, "关闭两步验证失败")
		return
	}
	if err := s.DB.DeleteAllWebDAVAppPasswords(u.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "清理 WebDAV 应用密码失败")
		return
	}
	if s.WebDAV != nil {
		s.WebDAV.InvalidateUser(u.ID)
	}
	s.authLimiter.ResetAccountFailure("totp", u.Username)
	tok, rerr := s.reissueSessionCookie(w, r, u.ID)
	if rerr != nil {
		writeError(w, http.StatusInternalServerError, "两步验证已关闭，但刷新登录会话失败，请重新登录")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": false, "token": tok})
}

func (s *Server) handleTOTPRecoveryRegenerate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	u := currentUser(r)
	if !u.TOTPEnabled {
		writeError(w, http.StatusBadRequest, "尚未启用两步验证")
		return
	}
	if !s.allowAuthAttempt(r, "totp", u.Username) {
		writeError(w, http.StatusTooManyRequests, "验证请求过于频繁")
		return
	}
	if allowed, _ := s.authLimiter.AllowAccount("totp", u.Username); !allowed {
		writeError(w, http.StatusTooManyRequests, "失败次数过多，请稍后再试")
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) {
		s.authLimiter.RecordAccountFailure("totp", u.Username)
		writeError(w, http.StatusForbidden, "当前密码错误")
		return
	}
	ok, _, err := s.verifyUserTOTPOrRecovery(u, req.Code)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "校验两步验证码失败")
		return
	}
	if !ok {
		s.authLimiter.RecordAccountFailure("totp", u.Username)
		writeError(w, http.StatusBadRequest, "动态验证码或恢复码错误")
		return
	}
	plainCodes, hashes, err := auth.GenerateRecoveryCodes(8)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成恢复码失败")
		return
	}
	rawHashes, _ := json.Marshal(hashes)
	if err := s.DB.UpdateUserTOTPRecovery(u.ID, string(rawHashes)); err != nil {
		writeError(w, http.StatusInternalServerError, "保存恢复码失败")
		return
	}
	s.authLimiter.ResetAccountFailure("totp", u.Username)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "recoveryCodes": plainCodes})
}

func (s *Server) handleAdminResetTOTP(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "无效的用户 ID")
		return
	}
	if currentUser(r).ID == id {
		writeError(w, http.StatusBadRequest, "不能通过管理员重置接口关闭本人两步验证，请在账号设置中输入密码与验证码关闭")
		return
	}
	target, err := s.DB.GetUserByID(id)
	if err != nil || target == nil {
		writeError(w, http.StatusNotFound, "用户不存在")
		return
	}
	if err := s.DB.SetUserTOTP(id, false, "", "[]"); err != nil {
		writeError(w, http.StatusInternalServerError, "重置两步验证失败")
		return
	}
	if err := s.DB.DeleteAllWebDAVAppPasswords(id); err != nil {
		writeError(w, http.StatusInternalServerError, "清理 WebDAV 应用密码失败")
		return
	}
	if s.WebDAV != nil {
		s.WebDAV.InvalidateUser(id)
	}
	s.authLimiter.ResetAccountFailure("totp", target.Username)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": false})
}

func (s *Server) handleListWebDAVPasswords(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.DB.ListWebDAVAppPasswords(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateWebDAVPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label    string `json:"label"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	u := currentUser(r)
	if !s.allowAuthAttempt(r, "password", u.Username) {
		writeError(w, http.StatusTooManyRequests, "请求过于频繁，请稍后重试")
		return
	}
	if allowed, _ := s.authLimiter.AllowAccount("password", u.Username); !allowed {
		writeError(w, http.StatusTooManyRequests, "密码验证失败次数过多，请稍后再试")
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) {
		s.authLimiter.RecordAccountFailure("password", u.Username)
		writeError(w, http.StatusForbidden, "当前密码错误")
		return
	}
	s.authLimiter.ResetAccountFailure("password", u.Username)
	label := strings.TrimSpace(req.Label)
	if label == "" || len([]rune(label)) > maxWebDAVLabelLength {
		writeError(w, http.StatusBadRequest, "备注名称长度需在 1–64 字符之间")
		return
	}
	plain, hash, err := auth.GenerateWebDAVAppPassword()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成应用密码失败")
		return
	}
	item, err := s.DB.CreateWebDAVAppPasswordLimited(u.ID, label, hash, maxWebDAVPasswords)
	if err != nil {
		if errors.Is(err, store.ErrWebDAVAppPasswordLimit) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "保存应用密码失败")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"item":     item,
		"password": plain,
	})
}

func (s *Server) handleDeleteWebDAVPassword(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "无效的密码 ID")
		return
	}
	deleted, err := s.DB.DeleteWebDAVAppPassword(u.ID, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "应用密码不存在")
		return
	}
	if s.WebDAV != nil {
		s.WebDAV.InvalidateUser(u.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
