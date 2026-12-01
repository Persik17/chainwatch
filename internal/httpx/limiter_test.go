package httpx

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestLimiterAllowsBurstImmediately(t *testing.T) {
	t.Parallel()

	l := NewLimiter(3, time.Hour) // refill so slow it cannot interfere
	defer l.Close()

	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := l.Wait(context.Background()); err != nil {
			t.Fatalf("Wait %d returned error: %v", i, err)
		}
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Errorf("burst of 3 took %v, should be immediate", elapsed)
	}
}

func TestLimiterThrottlesBeyondBurst(t *testing.T) {
	t.Parallel()

	const interval = 30 * time.Millisecond
	l := NewLimiter(1, interval)
	defer l.Close()

	if err := l.Wait(context.Background()); err != nil {
		t.Fatalf("first Wait returned error: %v", err)
	}

	start := time.Now()
	if err := l.Wait(context.Background()); err != nil {
		t.Fatalf("second Wait returned error: %v", err)
	}
	// Allow slack for a loaded CI machine, but it must have waited at all.
	if elapsed := time.Since(start); elapsed < interval/2 {
		t.Errorf("second Wait returned after %v, expected to be throttled", elapsed)
	}
}

func TestLimiterRespectsContext(t *testing.T) {
	t.Parallel()

	l := NewLimiter(1, time.Hour)
	defer l.Close()

	if err := l.Wait(context.Background()); err != nil {
		t.Fatalf("first Wait returned error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	err := l.Wait(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Wait error = %v, want DeadlineExceeded", err)
	}
}

func TestLimiterReturnsContextErrorWhenAlreadyDone(t *testing.T) {
	t.Parallel()

	l := NewLimiter(5, time.Hour)
	defer l.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// A token is free, but a cancelled context must still lose. Otherwise a
	// shutdown would quietly keep making requests while tokens last.
	if err := l.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Wait error = %v, want Canceled", err)
	}
}

func TestLimiterWaitAfterClose(t *testing.T) {
	t.Parallel()

	l := NewLimiter(1, time.Hour)
	_ = l.Wait(context.Background())
	l.Close()

	if err := l.Wait(context.Background()); !errors.Is(err, ErrLimiterClosed) {
		t.Errorf("Wait error = %v, want ErrLimiterClosed", err)
	}
}

func TestLimiterCloseIsIdempotent(t *testing.T) {
	t.Parallel()

	l := NewLimiter(1, time.Millisecond)
	l.Close()
	l.Close() // must not panic on a double close of the stop channel
}

func TestLimiterIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	l := PerSecond(50)
	defer l.Close()

	var wg sync.WaitGroup
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = l.Wait(ctx)
		}()
	}
	wg.Wait() // run under -race; this is the point of the test
}

func TestPerSecondClampsNonPositive(t *testing.T) {
	t.Parallel()

	l := PerSecond(0)
	defer l.Close()

	if err := l.Wait(context.Background()); err != nil {
		t.Errorf("PerSecond(0) produced an unusable limiter: %v", err)
	}
}
