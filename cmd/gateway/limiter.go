package main

import (
	"fmt"
	"sync"
)

type Limiter interface {
	// TryAcquire returns an idempotent release function on success, or nil on rejection.
	TryAcquire() (release func(), ok bool)
}

type ChannelLimiter struct {
	permits chan struct{}
}

type ResizableLimiter struct {
	mu     sync.Mutex
	limit  int
	active int
}

func NewChannelLimiter(limit int) *ChannelLimiter {
	return &ChannelLimiter{
		permits: make(chan struct{}, limit),
	}
}

func NewResizableLimiter(limit int) *ResizableLimiter {
	return &ResizableLimiter{
		limit: limit,
	}
}

func (l *ChannelLimiter) TryAcquire() (func(), bool) {
	select {
	case l.permits <- struct{}{}:
		return sync.OnceFunc(func() {
			<-l.permits
		}), true
	default:
		return nil, false
	}
}

func (l *ResizableLimiter) TryAcquire() (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active >= l.limit {
		return nil, false
	}
	l.active++
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()

		l.active--
	}), true
}

func (l *ResizableLimiter) SetLimit(limit int) error {
	if limit <= 0 {
		return fmt.Errorf("limit must be positive, got %d", limit)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limit = limit
	return nil
}

func (l *ResizableLimiter) Snapshot() (active int, limit int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active, l.limit
}
