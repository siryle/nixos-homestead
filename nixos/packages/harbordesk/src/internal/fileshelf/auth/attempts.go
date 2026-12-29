package auth

import (
	"container/list"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"harbordesk/internal/httpx"
)

const maxAuthBuckets = 4096

type attemptBucket struct {
	key      string
	limiter  *rate.Limiter
	lastSeen time.Time
}

type accountLock struct {
	failures    int
	lockedUntil time.Time
	lastSeen    time.Time
}

// AttemptLimiter keeps separate short-lived buckets per endpoint and
// client address. A failed share-code guess cannot consume the login budget.
type AttemptLimiter struct {
	mu       sync.Mutex
	buckets  map[string]*list.Element
	recent   list.List
	accounts map[string]*accountLock
}

func NewAttemptLimiter() *AttemptLimiter {
	return &AttemptLimiter{
		buckets:  make(map[string]*list.Element),
		accounts: make(map[string]*accountLock),
	}
}

// AllowAccount enforces per-account exponential backoff independent of client IP (for 2FA/TOTP).
func (l *AttemptLimiter) AllowAccount(scope, account string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	k := scope + ":" + strings.ToLower(strings.TrimSpace(account))
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	st := l.accounts[k]
	if st == nil {
		return true, 0
	}
	if now.Before(st.lockedUntil) {
		return false, time.Until(st.lockedUntil)
	}
	return true, 0
}

// RecordAccountFailure increments per-account failure count and sets exponential backoff after 5 failures.
func (l *AttemptLimiter) RecordAccountFailure(scope, account string) {
	if l == nil {
		return
	}
	k := scope + ":" + strings.ToLower(strings.TrimSpace(account))
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for key, v := range l.accounts {
		if now.Sub(v.lastSeen) > 30*time.Minute && !now.Before(v.lockedUntil) {
			delete(l.accounts, key)
		}
	}
	st := l.accounts[k]
	if st == nil {
		if len(l.accounts) >= maxAuthBuckets {
			return
		}
		st = &accountLock{}
		l.accounts[k] = st
	}
	if now.Sub(st.lastSeen) > 15*time.Minute {
		st.failures = 0
	}
	st.failures++
	st.lastSeen = now
	if st.failures >= 5 {
		shift := st.failures - 5
		if shift > 6 {
			shift = 6
		}
		backoff := time.Duration(15*(1<<shift)) * time.Second
		if backoff > 15*time.Minute {
			backoff = 15 * time.Minute
		}
		st.lockedUntil = now.Add(backoff)
	}
}

// ResetAccountFailure clears failure backoff after successful verification.
func (l *AttemptLimiter) ResetAccountFailure(scope, account string) {
	if l == nil {
		return
	}
	k := scope + ":" + strings.ToLower(strings.TrimSpace(account))
	l.mu.Lock()
	delete(l.accounts, k)
	l.mu.Unlock()
}

func (l *AttemptLimiter) take(key string, perSecond rate.Limit, burst int, consume bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if !consume {
		elem := l.buckets[key]
		if elem == nil {
			return true
		}
		b := elem.Value.(*attemptBucket)
		return b.limiter.TokensAt(now) >= 1
	}
	for oldest := l.recent.Back(); oldest != nil; oldest = l.recent.Back() {
		b := oldest.Value.(*attemptBucket)
		if now.Sub(b.lastSeen) < 10*time.Minute && (len(l.buckets) < maxAuthBuckets || l.buckets[key] != nil) {
			break
		}
		delete(l.buckets, b.key)
		l.recent.Remove(oldest)
	}
	elem := l.buckets[key]
	if elem == nil {
		elem = l.recent.PushFront(&attemptBucket{key: key, limiter: rate.NewLimiter(perSecond, burst)})
		l.buckets[key] = elem
	} else {
		l.recent.MoveToFront(elem)
	}
	b := elem.Value.(*attemptBucket)
	b.lastSeen = now
	return b.limiter.AllowN(now, 1)
}

// Allow checks and counts a login or share-unlock attempt.
func (l *AttemptLimiter) Allow(r *http.Request, scope, subject string) bool {
	return l.attempt(r, scope, subject, true)
}

// AllowFailure checks a WebDAV failure budget without charging healthy reads.
func (l *AttemptLimiter) AllowFailure(r *http.Request, subject string) bool {
	return l.attempt(r, "webdav", subject, false)
}
func (l *AttemptLimiter) Failed(r *http.Request, subject string) {
	l.attempt(r, "webdav", subject, true)
}
func (l *AttemptLimiter) attempt(r *http.Request, scope, subject string, consume bool) bool {
	if l == nil {
		return true
	}
	host := httpx.ClientIP(r)
	if host == "" {
		host = r.RemoteAddr
	}
	key := scope + ":" + host
	if scope == "setup" {
		return l.take(key, 1, 5, consume)
	}
	if !l.take(key, 5, 25, consume) {
		return false
	}
	subject = strings.ToLower(strings.TrimSpace(subject))
	if len(subject) > 256 {
		subject = subject[:256]
	}
	return l.take(key+"|"+subject, 1, 5, consume)
}
