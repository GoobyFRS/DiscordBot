package main

import (
	"sync"
	"time"
)

// rateLimiter allows each user at most limit commands in any window.
// A nil limiter or a limit of 0 allows everything.
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	now    func() time.Time
	hits   map[string][]time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, now: time.Now, hits: map[string][]time.Time{}}
}

// allow records a command from user and reports whether it is within the limit.
// Rejected commands are not recorded, so a user who keeps spamming is let back in
// once their earlier commands age out.
func (l *rateLimiter) allow(user string) bool {
	if l == nil || l.limit <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	recent := l.hits[user]
	i := 0
	for i < len(recent) && !recent[i].After(cutoff) {
		i++
	}
	recent = recent[i:]
	if len(recent) >= l.limit {
		l.hits[user] = recent
		return false
	}
	l.hits[user] = append(recent, now)
	l.sweep(cutoff)
	return true
}

// sweep drops users with no recent commands so the map doesn't grow forever.
// It runs only when the map is large. It must be called with mu held.
func (l *rateLimiter) sweep(cutoff time.Time) {
	if len(l.hits) < 1000 {
		return
	}
	for user, times := range l.hits {
		if !times[len(times)-1].After(cutoff) {
			delete(l.hits, user)
		}
	}
}
