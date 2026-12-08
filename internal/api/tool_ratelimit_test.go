package api

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestPacingLimiterSpacesStarts verifies reserved slots are spaced by the
// configured interval starting from the first call.
func TestPacingLimiterSpacesStarts(t *testing.T) {
	l := newPacingLimiter(60*time.Millisecond, 5*time.Second)
	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := l.Wait(context.Background()); err != nil {
			t.Fatalf("Wait %d: %v", i, err)
		}
	}
	elapsed := time.Since(start)
	// Slots at ~0ms, ~60ms, ~120ms.
	if elapsed < 110*time.Millisecond {
		t.Errorf("expected starts to be paced over >=110ms, got %v", elapsed)
	}
	if elapsed > 2*time.Second {
		t.Errorf("pacing took unexpectedly long: %v", elapsed)
	}
}

// TestPacingLimiterFailsFastBeyondMaxWait verifies a queue deeper than
// maxWait is rejected instead of parked.
func TestPacingLimiterFailsFastBeyondMaxWait(t *testing.T) {
	l := newPacingLimiter(10*time.Second, 10*time.Millisecond)
	if err := l.Wait(context.Background()); err != nil {
		t.Fatalf("first Wait: %v", err)
	}
	start := time.Now()
	err := l.Wait(context.Background())
	if !errors.Is(err, errUpstreamBusy) {
		t.Fatalf("second Wait: expected errUpstreamBusy, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("fail-fast took too long: %v", elapsed)
	}
}

// TestPacingLimiterPauseDelaysNextCall verifies Pause (the post-429
// backoff) pushes the next start out by the paused duration.
func TestPacingLimiterPauseDelaysNextCall(t *testing.T) {
	l := newPacingLimiter(10*time.Millisecond, 5*time.Second)
	if err := l.Wait(context.Background()); err != nil {
		t.Fatalf("first Wait: %v", err)
	}
	l.Pause(200 * time.Millisecond)
	start := time.Now()
	if err := l.Wait(context.Background()); err != nil {
		t.Fatalf("Wait after Pause: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 180*time.Millisecond {
		t.Errorf("expected Pause to delay the next start by ~200ms, got %v", elapsed)
	}
}

// TestPacingLimiterWaitHonoursContext verifies a cancelled run does not
// stay parked in the queue.
func TestPacingLimiterWaitHonoursContext(t *testing.T) {
	l := newPacingLimiter(10*time.Second, time.Minute)
	if err := l.Wait(context.Background()); err != nil {
		t.Fatalf("first Wait: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := l.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait with cancelled ctx: expected context.Canceled, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("cancelled Wait took too long: %v", elapsed)
	}
}
