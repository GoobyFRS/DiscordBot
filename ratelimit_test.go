package main

import (
	"fmt"
	"testing"
	"time"
)

func TestRateLimiterSlidingWindow(t *testing.T) {
	l := newRateLimiter(2, time.Second)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	step := func(d time.Duration, want bool) {
		t.Helper()
		now = now.Add(d)
		if got := l.allow("u"); got != want {
			t.Errorf("at +%v allow = %v, want %v", now.Sub(time.Unix(1000, 0)), got, want)
		}
	}
	step(0, true)                     // t=0
	step(500*time.Millisecond, true)  // t=0.5
	step(400*time.Millisecond, false) // t=0.9: two in last second
	step(100*time.Millisecond, true)  // t=1.0: t=0 aged out
	step(100*time.Millisecond, false) // t=1.1: 0.5 and 1.0 still in window
	step(400*time.Millisecond, true)  // t=1.5: 0.5 aged out
}

func TestRateLimiterDisabled(t *testing.T) {
	var nilLimiter *rateLimiter
	off := newRateLimiter(0, time.Second)
	for range 100 {
		if !nilLimiter.allow("u") || !off.allow("u") {
			t.Fatal("disabled limiter rejected a command")
		}
	}
}

func TestRateLimiterSweep(t *testing.T) {
	l := newRateLimiter(1, time.Second)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	for i := range 1500 {
		l.allow(fmt.Sprint(i))
	}
	now = now.Add(2 * time.Second)
	l.allow("fresh")
	if len(l.hits) != 1 {
		t.Errorf("after sweep %d users tracked, want 1", len(l.hits))
	}
}
