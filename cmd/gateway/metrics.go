package main

import (
	"context"
	"log"
	"net/http"
	"net/http/httputil"
	"time"
)

// One counter per configured route, even when admission is shared or bypassed.
type routeMetrics struct {
	quiet     bool
	name      string
	collector WindowCollector
}

func (m *routeMetrics) record(outcome string, status int, started time.Time) {
	elapsed := time.Since(started)
	m.collector.RecordOutcome(outcome, status, elapsed)
	if m.quiet {
		return
	}
	log.Printf("route=%q outcome=%s status=%d active=%d elapsed_us=%d", m.name, outcome, status, m.collector.Active(), time.Since(started).Microseconds())
}

func (m *routeMetrics) serve(w http.ResponseWriter, r *http.Request, proxy *httputil.ReverseProxy, started time.Time) {
	active := m.collector.RecordAdmission()
	if !m.quiet {
		log.Printf("route=%q event=admitted active=%d", m.name, active)
	}
	status := 0
	outcome := "interrupted"
	// Keep hooks local to this request. Other requests share the original proxy.
	p := *proxy
	p.ModifyResponse = func(resp *http.Response) error {
		status = resp.StatusCode
		return nil
	}
	p.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		status = http.StatusBadGateway
		outcome = "transport_error"
		w.WriteHeader(status)
	}
	defer func() {
		m.collector.RecordCompletion()
		switch r.Context().Err() {
		case context.DeadlineExceeded:
			outcome = "deadline"
		case context.Canceled:
			outcome = "client_canceled"
		}
		m.record(outcome, status, started)
	}()
	p.ServeHTTP(w, r)
	if outcome == "interrupted" {
		outcome = "backend"
	}
}
