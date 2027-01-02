package main

import (
	"net/http"
	"sync"
	"time"
)

type Window struct {
	Attempts        int64
	Successes       int64
	GatewayRejected int64
	BackendRejected int64
	Deadlines       int64
	ClientCanceled  int64
	PeakActive      int64
	TotalLatency    time.Duration
}

type WindowCollector struct {
	mu      sync.Mutex
	current Window
	active  int64
}

func (c *WindowCollector) SnapshotAndReset() Window {
	// TODO: Acquire lock
	c.mu.Lock()
	defer c.mu.Unlock()
	snapshot := c.current
	c.current = Window{PeakActive: c.active}
	return snapshot
}
func (c *WindowCollector) RecordAttempt() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.current.Attempts++
}

func (c *WindowCollector) RecordAdmission() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active++
	c.current.PeakActive = max(c.current.PeakActive, c.active)
	return c.active
}

func (c *WindowCollector) RecordCompletion() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active--
}

func (c *WindowCollector) Active() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active
}
func (c *WindowCollector) RecordOutcome(
	outcome string,
	status int,
	elapsed time.Duration,
) {
	c.mu.Lock()
	defer c.mu.Unlock()

	switch outcome {
	case "rejected":
		c.current.GatewayRejected++

	case "deadline":
		c.current.Deadlines++

	case "client_canceled":
		c.current.ClientCanceled++

	case "backend":
		switch {
		case status >= 200 && status < 300:
			c.current.Successes++
			c.current.TotalLatency += elapsed

		case status == http.StatusTooManyRequests ||
			status == http.StatusServiceUnavailable:
			c.current.BackendRejected++
		}
	}
}
