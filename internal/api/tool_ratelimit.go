package api

import (
	"context"
	"errors"
	"sync"
	"time"
)

// errUpstreamBusy is returned by pacingLimiter.Wait when the queue of
// reserved slots is already longer than maxWait: failing fast (as a soft
// tool error the model can route around) beats parking a chat run in a
// queue that only grows while the upstream keeps rejecting calls.
var errUpstreamBusy = errors.New("upstream tool is rate limited: too many queued calls")

// pacingLimiter spaces out the *starts* of calls to a shared upstream
// (one API key, one endpoint, many chats/users/runs competing for it).
//
// It deliberately differs from rateLimiter (ratelimit.go), which guards
// inbound HTTP: that one keys by IP/user and *rejects* when the bucket is
// empty. Outbound tool calls must instead *wait* for the next slot — a
// rejected web_search just degrades the answer mid-run — and the key is
// global, not per user, because the plan's quota is attached to the
// shared API key. Burst is zero on purpose: the upstream allowance (e.g.
// Brave Free: 1 request/second) is a pacing limit, not a burst allowance,
// so starts are spaced `interval` apart with no bucket to drain into.
//
// The limiter is in-memory and per-process. With a single-server
// deployment (the supported shape here) that is exact; behind N replicas
// the effective upstream rate would be N× the configured one, so divide
// the interval by the replica count if that ever changes.
type pacingLimiter struct {
	mu          sync.Mutex
	next        time.Time // earliest start of the next reserved slot
	pausedUntil time.Time // no call may start before this (set by Pause after a 429)
	interval    time.Duration
	maxWait     time.Duration
}

func newPacingLimiter(interval, maxWait time.Duration) *pacingLimiter {
	return &pacingLimiter{interval: interval, maxWait: maxWait}
}

// Wait reserves the next slot at least interval after the previous one
// (and never before any Pause deadline), then blocks until that slot or
// until ctx is cancelled. It returns errUpstreamBusy instead of queueing
// beyond maxWait. A nil limiter (or non-positive interval) is a no-op so
// callers in tests can opt out.
//
// Cancellation wastes the reserved slot (later reservations keep their
// times): the lost capacity is at most one interval per cancelled call,
// which is the right trade for a limiter this small.
func (l *pacingLimiter) Wait(ctx context.Context) error {
	if l == nil || l.interval <= 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		l.mu.Lock()
		now := time.Now()
		slot := now
		if l.next.After(slot) {
			slot = l.next
		}
		if l.pausedUntil.After(slot) {
			slot = l.pausedUntil
		}
		wait := slot.Sub(now)
		if l.maxWait > 0 && wait > l.maxWait {
			l.mu.Unlock()
			return errUpstreamBusy
		}
		l.next = slot.Add(l.interval)
		l.mu.Unlock()

		if wait <= 0 {
			return nil
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}

		// A Pause may have landed while we slept; if our slot fell
		// inside the paused window, re-reserve instead of calling
		// into an upstream that just told us to back off.
		l.mu.Lock()
		stale := slot.Before(l.pausedUntil)
		l.mu.Unlock()
		if !stale {
			return nil
		}
	}
}

// PauseUntil records that no call may start before now+d. Pausing is
// global: when the upstream 429s one caller, every caller sharing the
// key should back off, not just the one that happened to hit the limit.
func (l *pacingLimiter) Pause(d time.Duration) {
	if l == nil || d <= 0 {
		return
	}
	until := time.Now().Add(d)
	l.mu.Lock()
	if until.After(l.pausedUntil) {
		l.pausedUntil = until
	}
	l.mu.Unlock()
}
