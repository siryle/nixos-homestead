package server

import (
	"sync"
	"time"
)

// simpleRateLimiter enforces a fixed-window request limit per key.
type simpleRateLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newSimpleRateLimiter(max int, window time.Duration) *simpleRateLimiter {
	return &simpleRateLimiter{
		max:    max,
		window: window,
		hits:   map[string][]time.Time{},
	}
}

func (rl *simpleRateLimiter) allow(key string) bool {
	if rl == nil || rl.max <= 0 || rl.window <= 0 {
		return true
	}
	now := time.Now()
	cutoff := now.Add(-rl.window)
	rl.mu.Lock()
	defer rl.mu.Unlock()
	prev := rl.hits[key]
	kept := prev[:0]
	for _, t := range prev {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= rl.max {
		rl.hits[key] = kept
		return false
	}
	rl.hits[key] = append(kept, now)
	// Periodically prune stale keys if the map grows large.
	if len(rl.hits) > 512 {
		for k, times := range rl.hits {
			if k == key {
				continue
			}
			active := false
			for _, t := range times {
				if t.After(cutoff) {
					active = true
					break
				}
			}
			if !active {
				delete(rl.hits, k)
			}
		}
	}
	return true
}
