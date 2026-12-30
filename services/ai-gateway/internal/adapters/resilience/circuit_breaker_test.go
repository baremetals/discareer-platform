package resilience

import (
	"sync"
	"testing"
	"time"
)

func TestCircuitBreaker_OpensAfterThresholdAndRecoversHalfOpen(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	cb := NewCircuitBreaker(3, 30*time.Second)
	cb.nowFunc = func() time.Time { return now }

	model := "gemini-2.5-flash"
	for i := 0; i < 3; i++ {
		if !cb.Allow(model) {
			t.Fatalf("expected closed circuit on failure %d", i)
		}
		cb.RecordFailure(model)
	}

	if cb.Allow(model) {
		t.Fatal("expected circuit to be open after 3 consecutive failures")
	}

	// Advance past reset timeout -> exactly one half-open probe allowed.
	now = now.Add(31 * time.Second)
	if !cb.Allow(model) {
		t.Fatal("expected single half-open probe after reset timeout")
	}
	if cb.Allow(model) {
		t.Fatal("expected second concurrent half-open probe to be blocked")
	}

	// Success closes the circuit again.
	cb.RecordSuccess(model)
	if !cb.Allow(model) {
		t.Fatal("expected circuit closed after half-open success")
	}

	// Concurrent safety check under -race.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_ = cb.Allow(model)
			if idx%2 == 0 {
				cb.RecordSuccess(model)
			} else {
				cb.RecordFailure(model)
			}
		}(i)
	}
	wg.Wait()
}
