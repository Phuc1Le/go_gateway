package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestForwardUnreachableUpstream(t *testing.T) {
	// Force a dial failure without relying on a port staying unused.
	proxy := makeProxy("http://reports.invalid", newTransport())
	proxy.Transport = &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("upstream unreachable")
		},
	}
	limiter := NewResizableLimiter(1)
	response := httptest.NewRecorder()
	(&routeMetrics{}).forward(response, httptest.NewRequest(http.MethodGet, "/reports", nil), limiter, proxy, 5*time.Second)

	// Transport failures use the proxy's 502, not our local overload response.
	if response.Code != http.StatusBadGateway || response.Header().Get("X-Rejected-By") != "" {
		t.Fatalf("unexpected response: %d %v", response.Code, response.Header())
	}
	checkSnapshot(t, limiter, 0, 1)
	checkAvailability(t, limiter, true)
}

// Inspect admission at the moment the proxy writes the body to the client.
type observedWriter struct {
	http.ResponseWriter
	onWrite func()
}

func (w observedWriter) Write(p []byte) (int, error) {
	w.onWrite()
	return w.ResponseWriter.Write(p)
}

func TestForwardHoldsPermitDuringBodyCopy(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "report contents")
	}))
	defer backend.Close()

	limiter := NewResizableLimiter(1)
	response := httptest.NewRecorder()
	writer := observedWriter{response, func() {
		// Headers have arrived, but a second request must still be rejected.
		checkAvailability(t, limiter, false)
	}}
	req := httptest.NewRequest(http.MethodGet, "/reports", nil)
	(&routeMetrics{}).forward(writer, req, limiter, makeProxy(backend.URL, newTransport()), 5*time.Second)
	if response.Code != http.StatusOK || response.Body.String() != "report contents" {
		t.Fatalf("got %d %q, want 200 and the complete report", response.Code, response.Body.String())
	}
	checkSnapshot(t, limiter, 0, 1)
	checkAvailability(t, limiter, true)
}

func TestGatewayDrainsActiveReport(t *testing.T) {
	started := make(chan struct{})
	draining := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-draining:
			// Only send the body after the gateway starts shutting down.
			_, _ = io.WriteString(w, "complete")
		case <-r.Context().Done():
		}
	}))
	defer backend.Close()

	handler := buildHandler([]RouteConfig{{
		Name: "reports", Path: "/reports", Upstream: backend.URL, Limit: 1, Timeout: 10 * time.Second,
	}}, "isolated", 0)
	gateway := httptest.NewServer(handler)
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	// Trigger shutdown directly so this test does not depend on an OS signal.
	gateway.Config.RegisterOnShutdown(func() { close(draining) })
	done := make(chan error, 1)
	go func() {
		select {
		case <-started:
			done <- gateway.Config.Shutdown(ctx)
		case <-ctx.Done():
			done <- ctx.Err()
		}
	}()

	// A report admitted before shutdown must reach the client in full.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gateway.URL+"/reports", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := gateway.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "complete" {
		t.Fatalf("in-flight report interrupted during shutdown: %d %q", resp.StatusCode, body)
	}
	if err := <-done; err != nil {
		t.Fatalf("server failed to drain: %v", err)
	}
}
