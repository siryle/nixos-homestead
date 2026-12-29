package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
)

const (
	CookieName       = "harbordesk_session"
	legacyCookieName = "fileshelf_session"
	LevelNone        = "none"
	LevelRO          = "ro"
	LevelRW          = "rw"
)

type Claims struct {
	Purpose  string `json:"purpose"`
	UserID   int64  `json:"uid"`
	Username string `json:"usr"`
	Role     string `json:"rol"`
	Version  int64  `json:"ver"`
	Exp      int64  `json:"exp"`
}

type Service struct {
	DB           *store.DB
	Secret       []byte
	CookieSecure bool
}

func New(db *store.DB, secret []byte) *Service {
	return &Service{DB: db, Secret: secret}
}

var dummyBcryptHash = func() []byte {
	b, _ := bcrypt.GenerateFromPassword([]byte("harbordesk-dummy-password-compare"), bcrypt.DefaultCost)
	return b
}()

func HashPassword(pw string) (string, error) {
	if len(pw) > 72 {
		return "", errors.New("密码长度不能超过 72 字节")
	}
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

func CheckPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

func (s *Service) IssueToken(u *store.User, ttl time.Duration) (string, error) {
	return s.issue(u, ttl, "session")
}

func (s *Service) IssueShareToken(sh *store.Share) (string, error) {
	return s.issue(&store.User{ID: sh.ID, Username: sh.Token, Role: "share"}, 24*time.Hour, "share")
}

func (s *Service) issue(u *store.User, ttl time.Duration, purpose string) (string, error) {
	c := Claims{Purpose: purpose,
		UserID:   u.ID,
		Username: u.Username,
		Role:     u.Role,
		Version:  u.TokenVersion,
		Exp:      time.Now().Add(ttl).Unix(),
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding.EncodeToString(payload)
	sig := s.sign(enc)
	return enc + "." + sig, nil
}

func (s *Service) VerifyToken(tok string) (*Claims, error) {
	return s.verify(tok, "session")
}

func (s *Service) ValidShareToken(tok string, sh *store.Share) bool {
	c, err := s.verify(tok, "share")
	return err == nil && c.Role == "share" && c.UserID == sh.ID && c.Username == sh.Token
}

func (s *Service) verify(tok, purpose string) (*Claims, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 2 {
		return nil, errors.New("malformed token")
	}
	expected := s.sign(parts[0])
	if !hmac.Equal([]byte(parts[1]), []byte(expected)) {
		return nil, errors.New("invalid signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	var c Claims
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	if c.Purpose != purpose || time.Now().Unix() >= c.Exp {
		return nil, errors.New("token expired")
	}
	return &c, nil
}

func (s *Service) sign(data string) string {
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Service) SetSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.CookieSecure || r.TLS != nil,
		MaxAge:   int((7 * 24 * time.Hour).Seconds()),
	})
}

func (s *Service) ClearSessionCookie(w http.ResponseWriter, r *http.Request) {
	secure := s.CookieSecure || (r != nil && r.TLS != nil)
	for _, name := range []string{CookieName, legacyCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   secure,
			MaxAge:   -1,
		})
	}
}

func (s *Service) AuthenticateRequest(r *http.Request) (*store.User, error) {
	token := requestToken(r)
	if token == "" {
		return nil, nil
	}
	claims, err := s.VerifyToken(token)
	if err != nil {
		return nil, nil
	}
	if revoked, err := s.DB.SessionRevoked(sessionHash(token)); err != nil || revoked {
		return nil, err
	}
	u, err := s.DB.GetUserByID(claims.UserID)
	if err != nil || u == nil || claims.Version != u.TokenVersion || claims.Role != u.Role || claims.Username != u.Username {
		return nil, nil
	}
	return u, nil
}

func sessionHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return fmt.Sprintf("%x", sum[:])
}

func (s *Service) RevokeRequestSession(r *http.Request) error {
	token := requestToken(r)
	if token == "" {
		return nil
	}
	claims, err := s.VerifyToken(token)
	if err != nil {
		return nil
	}
	return s.DB.RevokeSession(sessionHash(token), claims.Exp)
}

func requestToken(r *http.Request) string {
	var token string
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		token = c.Value
	} else if c, err := r.Cookie(legacyCookieName); err == nil && c.Value != "" {
		token = c.Value
	}
	if token == "" {
		authz := r.Header.Get("Authorization")
		if strings.HasPrefix(authz, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
		}
	}
	return token
}

func (s *Service) AuthenticateBasic(username, password string) (*store.User, error) {
	u, err := s.DB.GetUserByUsername(username)
	if err != nil {
		return nil, err
	}
	if u == nil {
		_ = bcrypt.CompareHashAndPassword(dummyBcryptHash, []byte(password))
		return nil, nil
	}
	if !CheckPassword(u.PasswordHash, password) {
		return nil, nil
	}
	return u, nil
}

// Access is a request-scoped permission snapshot. On a DB failure it denies access.
type Access struct {
	admin bool
	rules []store.Permission
}

func (s *Service) AccessFor(u *store.User) Access {
	if u == nil {
		return Access{}
	}
	if u.Role == "admin" {
		return Access{admin: true}
	}
	rules, err := s.DB.ListPermissionsByUser(u.ID)
	if err != nil {
		return Access{}
	}
	return Access{rules: rules}
}

func permissionPath(m *store.Mount, p string) string {
	p = fsops.NormalizeRel(p)
	if m.Kind == store.MountKindSMB || (runtime.GOOS == "windows" && m.Kind != store.MountKind115) {
		return strings.ToLower(p)
	}
	return p
}

func (a Access) Level(m *store.Mount, rel string) string {
	if m == nil {
		return LevelNone
	}
	best, bestLen := LevelNone, -1
	if a.admin {
		best = LevelRW
	}
	rel = permissionPath(m, rel)
	for _, rule := range a.rules {
		if rule.MountID != m.ID {
			continue
		}
		sub := permissionPath(m, rule.SubPath)
		if (sub == "" || rel == sub || strings.HasPrefix(rel, sub+"/")) && len(sub) > bestLen {
			best, bestLen = rule.Level, len(sub)
		}
	}
	if m.ReadOnly && best == LevelRW {
		return LevelRO
	}
	return best
}

// AllowTree rejects a whole operation before any changes if a more specific
// rule excludes even one descendant. Also works for server-side cloud moves.
func (a Access) AllowTree(m *store.Mount, rel string, write bool) bool {
	allowed := CanRead
	if write {
		allowed = CanWrite
	}
	if !allowed(a.Level(m, rel)) {
		return false
	}
	rel = permissionPath(m, rel)
	for _, rule := range a.rules {
		if rule.MountID != m.ID {
			continue
		}
		sub := permissionPath(m, rule.SubPath)
		if (rel == "" || strings.HasPrefix(sub, rel+"/")) && !allowed(rule.Level) {
			return false
		}
	}
	return true
}

func CanRead(level string) bool  { return level == LevelRO || level == LevelRW }
func CanWrite(level string) bool { return level == LevelRW }

// HasReadableSubtree reports whether the user can read the mount root or any descendant path under m.
func (a Access) HasReadableSubtree(m *store.Mount) bool {
	if m == nil {
		return false
	}
	if CanRead(a.Level(m, "")) {
		return true
	}
	for _, rule := range a.rules {
		if rule.MountID == m.ID && CanRead(rule.Level) {
			return true
		}
	}
	return false
}
