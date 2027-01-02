package main

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestComposeConfig(t *testing.T) {
	cfg, err := parseConfig([]string{"-config", filepath.Join("..", "..", "gateway.compose.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Routes) != 2 || cfg.Listen != ":8080" {
		t.Fatalf("unexpected compose settings: %+v", cfg)
	}
}

func TestRouteMeasurements(t *testing.T) {
	// Capture the same terminal events the benchmark counts. Keep this test serial.
	var logs bytes.Buffer
	original := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(original)

	m := &routeMetrics{name: "reports"}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.collector.Active() != 1 {
			t.Error("expected one active proxy operation")
		}
		// A relayed 502 must never be counted as a deadline or dial failure.
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer backend.Close()
	proxy := makeProxy(backend.URL, newTransport())
	limiter := NewChannelLimiter(1)
	check := func(ctx context.Context, timeout time.Duration, want string) {
		t.Helper()
		logs.Reset()
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/reports/42", nil)
		m.forward(httptest.NewRecorder(), req, limiter, proxy, timeout)
		if !strings.Contains(logs.String(), "route=\"reports\" outcome="+want+" active=0 elapsed_us=") ||
			strings.Count(logs.String(), "outcome=") != 1 || m.collector.Active() != 0 {
			t.Fatalf("expected %s and no active work, got %s", want, logs.String())
		}
	}
	check(t.Context(), time.Second, "backend status=502")
	check(t.Context(), 0, "deadline status=502")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	check(canceled, time.Second, "client_canceled status=502")
	release := acquireSlot(t, limiter)
	check(t.Context(), time.Second, "rejected status=503")
	release()
	backend.Close()
	check(t.Context(), time.Second, "transport_error status=502")
}

func TestRequestLoggingSwitch(t *testing.T) {
	// Both configuration paths must preserve logging unless explicitly disabled.
	for _, args := range [][]string{nil, {"-config", configFile(t, sample)}} {
		cfg, err := parseConfig(args)
		if err != nil || !cfg.RequestLogging {
			t.Fatalf("default logging: %v, %v", cfg.RequestLogging, err)
		}
	}
	var logs bytes.Buffer
	original := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(original)

	// Disabling logs must not suppress either half of occupancy accounting.
	m := &routeMetrics{quiet: true}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.collector.Active() != 1 {
			t.Error("missing active request")
		}
	}))
	defer backend.Close()
	req := httptest.NewRequest(http.MethodGet, "/reports", nil)
	m.forward(httptest.NewRecorder(), req, nil, makeProxy(backend.URL, newTransport()), time.Second)
	if m.collector.Active() != 0 {
		t.Fatal("leaked occupancy")
	}
	data := strings.Replace(sample, "https://localhost:8082", backend.URL, 1) + "request_logging: false\n"
	cfg, err := parseConfig([]string{"-config", configFile(t, data)})
	if err != nil {
		t.Fatal(err)
	}
	// Use a fresh server for the config path, which owns its own counter.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer other.Close()
	cfg.Routes[0].Upstream = other.URL
	response := httptest.NewRecorder()
	cfg.handler().ServeHTTP(response, req)
	if response.Code != 204 || logs.Len() != 0 {
		t.Fatalf("status=%d logs=%q", response.Code, logs.String())
	}
}

// A request spanning a reset contributes to the peak in both windows.
func TestWindowPeakAcrossReset(t *testing.T) {
	var c WindowCollector
	c.RecordAdmission()
	c.RecordAdmission()
	c.RecordCompletion()
	if got := c.SnapshotAndReset().PeakActive; got != 2 {
		t.Fatalf("first peak = %d, want 2", got)
	}
	if got := c.Active(); got != 1 {
		t.Fatalf("active after reset = %d, want 1", got)
	}
	// No new admissions occur in this window.
	c.RecordCompletion()
	if got := c.SnapshotAndReset().PeakActive; got != 1 {
		t.Fatalf("carried peak = %d, want 1", got)
	}
	if got := c.SnapshotAndReset().PeakActive; got != 0 {
		t.Fatalf("idle peak = %d, want 0", got)
	}
}
