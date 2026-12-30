package main

import (
	"sync"
	"testing"
)

func checkSnapshot(t *testing.T, l *ResizableLimiter, wantActive, wantLimit int) {
	t.Helper()
	active, limit := l.Snapshot()
	if active != wantActive || limit != wantLimit {
		t.Fatalf("snapshot = (%d, %d), want (%d, %d)", active, limit, wantActive, wantLimit)
	}
}

func acquireSlot(t *testing.T, l Limiter) func() {
	t.Helper()
	release, ok := l.TryAcquire()
	if !ok || release == nil {
		t.Fatal("expected admission with a release function")
	}
	return release
}

func TestDuplicateReleasePreservesOtherPermits(t *testing.T) {
	for name, limiter := range map[string]Limiter{
		"channel":   NewChannelLimiter(2),
		"resizable": NewResizableLimiter(2),
	} {
		t.Run(name, func(t *testing.T) {
			first := acquireSlot(t, limiter)
			second := acquireSlot(t, limiter)

			var callers sync.WaitGroup
			callers.Go(first)
			callers.Go(first)
			callers.Wait()

			replacement := acquireSlot(t, limiter)
			checkAvailability(t, limiter, false)
			first() // A stale release must not free the replacement's slot.
			checkAvailability(t, limiter, false)
			second()
			replacement()

			// Both slots should be reusable independently.
			a := acquireSlot(t, limiter)
			b := acquireSlot(t, limiter)
			checkAvailability(t, limiter, false)
			a()
			b()
		})
	}
}

func TestResizableLimiterShrinkWhileBusy(t *testing.T) {
	l := NewResizableLimiter(10)
	var releases [7]func()
	for i := range releases {
		releases[i] = acquireSlot(t, l)
	}
	if err := l.SetLimit(4); err != nil {
		t.Fatal(err)
	}
	for active := 7; active >= 4; active-- {
		checkSnapshot(t, l, active, 4)
		checkAvailability(t, l, false)
		releases[active-1]()
	}
	checkSnapshot(t, l, 3, 4)
	replacement := acquireSlot(t, l)
	checkSnapshot(t, l, 4, 4)
	checkAvailability(t, l, false)
	replacement()
	for _, release := range releases[:3] {
		release()
	}
	checkSnapshot(t, l, 0, 4)
}

func TestResizableLimiterGrowWhileFull(t *testing.T) {
	l := NewResizableLimiter(1)
	first := acquireSlot(t, l)
	checkAvailability(t, l, false)
	if err := l.SetLimit(3); err != nil {
		t.Fatal(err)
	}
	checkSnapshot(t, l, 1, 3)
	second := acquireSlot(t, l)
	third := acquireSlot(t, l)
	checkAvailability(t, l, false)
	first()
	second()
	third()
	checkSnapshot(t, l, 0, 3)
}

func TestResizableLimiterRejectsInvalidUpdates(t *testing.T) {
	l := NewResizableLimiter(2)
	defer acquireSlot(t, l)()
	for _, limit := range []int{0, -1} {
		if err := l.SetLimit(limit); err == nil {
			t.Errorf("SetLimit(%d) succeeded", limit)
		}
		checkSnapshot(t, l, 1, 2)
	}
}

func TestResizableLimiterConcurrentResize(t *testing.T) {
	l := NewResizableLimiter(1)
	start := make(chan struct{})
	var workers sync.WaitGroup
	workers.Go(func() {
		<-start
		for i := range 500 {
			if err := l.SetLimit(1 + i%4); err != nil {
				t.Error(err)
				return
			}
		}
	})
	for range 8 {
		workers.Go(func() {
			<-start
			for range 100 {
				release, ok := l.TryAcquire()
				active, limit := l.Snapshot()
				// After a shrink, active may exceed the current limit.
				if active < 0 || active > 4 || limit < 1 || limit > 4 || (ok && active == 0) {
					t.Errorf("invalid snapshot (%d, %d), admitted=%t", active, limit, ok)
				}
				if ok {
					release()
				}
			}
		})
	}
	close(start)
	workers.Wait()
	checkSnapshot(t, l, 0, 4)
}

func TestResizableLimiterReusesReleasedSlot(t *testing.T) {
	limiter := NewResizableLimiter(2)
	first, ok := limiter.TryAcquire()
	if !ok || first == nil {
		t.Fatal("first request should be admitted")
	}
	second, ok := limiter.TryAcquire()
	if !ok || second == nil {
		t.Fatal("second request should be admitted")
	}
	checkAvailability(t, limiter, false)
	first()
	replacement, ok := limiter.TryAcquire()
	if !ok || replacement == nil {
		t.Fatal("released slot should be available immediately")
	}
	checkAvailability(t, limiter, false)
	second()
	replacement()
}

func TestResizableLimiterConcurrentAdmission(t *testing.T) {
	const limit, attempts = 4, 64
	limiter := NewResizableLimiter(limit)

	// Repeat on the same limiter to detect leaked or excess capacity.
	for round := 1; round <= 2; round++ {
		start := make(chan struct{})
		results := make(chan func(), attempts)
		var workers sync.WaitGroup
		for range attempts {
			workers.Go(func() {
				<-start
				release, ok := limiter.TryAcquire()
				if ok != (release != nil) {
					t.Error("release function must be present exactly on success")
				}
				if ok && release != nil {
					results <- release
				}
			})
		}
		close(start)
		workers.Wait()
		close(results)

		// Hold every permit until all attempts finish, then release concurrently.
		if got := len(results); got != limit {
			t.Errorf("round %d admitted %d requests, want %d", round, got, limit)
		}
		for release := range results {
			workers.Go(release)
		}
		workers.Wait()
	}
}
