package main

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// ipLimiters holds one token bucket per client IP.
type ipLimiters struct {
	limit    rate.Limit
	burst    int
	mu       sync.Mutex
	limiters map[string]*ipEntry
}

type ipEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// newIPLimiters allows perMinute requests per IP, with a burst of the same
// size, so a new IP can spend its whole first minute immediately.
func newIPLimiters(perMinute int) *ipLimiters {
	return &ipLimiters{
		limit:    rate.Every(time.Minute / time.Duration(perMinute)),
		burst:    perMinute,
		limiters: map[string]*ipEntry{},
	}
}

// allow takes one token for ip and reports whether the request may proceed.
func (l *ipLimiters) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.limiters[ip]
	if !ok {
		entry = &ipEntry{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.limiters[ip] = entry
	}
	entry.lastSeen = now

	return entry.limiter.AllowN(now, 1)
}

// evictIdle forgets IPs that have not been seen since olderThan.
func (l *ipLimiters) evictIdle(olderThan time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	for ip, entry := range l.limiters {
		if entry.lastSeen.Before(olderThan) {
			delete(l.limiters, ip)
		}
	}
}
