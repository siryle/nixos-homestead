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

// AttemptLimiter keeps separate short-lived buckets per endpoint and
// client address. A failed share-code guess cannot consume the login budget.
type AttemptLimiter struct {
	mu      sync.Mutex
	buckets map[string]*list.Element
	recent  list.List
}

func NewAttemptLimiter() *AttemptLimiter {
	return &AttemptLimiter{buckets: make(map[string]*list.Element)}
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
