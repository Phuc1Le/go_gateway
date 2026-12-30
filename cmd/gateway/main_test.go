package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"testing"
	"time"
)

// Probe admission through the interface and return any permit we acquire.
func checkAvailability(t *testing.T, limiter Limiter, want bool) {
	t.Helper()
	release, ok := limiter.TryAcquire()
	if ok {
		release()
	} else if release != nil {
		t.Error("rejected acquisition returned a release function")
	}
	if ok != want {
		t.Fatalf("TryAcquire() succeeded = %t, want %t", ok, want)
	}
}

func TestForwardRejectsWhenFull(t *testing.T) {
	limiter := NewChannelLimiter(1)
	release, ok := limiter.TryAcquire()
	if !ok {
		t.Fatal("could not acquire initial permit")
	}

	forwardingAttempted := false

	proxy := &httputil.ReverseProxy{
		Rewrite: func(req *httputil.ProxyRequest) {
			forwardingAttempted = true
		},
	}

	request := httptest.NewRequest(
		http.MethodGet,
		"http://gateway/reports",
		nil,
	)
	response := httptest.NewRecorder()
	(&routeMetrics{}).forward(response, request, limiter, proxy, time.Second)
	if response.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d; want %d",
			response.Code, http.StatusServiceUnavailable)
	}

	if forwardingAttempted {
		t.Error("rejected request attempted forwarding")
	}

	if got := response.Header().Get("X-Rejected-By"); got != "gateway" {
		t.Errorf("X-Rejected-By = %q, want gateway", got)
	}
	checkAvailability(t, limiter, false)
	release()
	checkAvailability(t, limiter, true)
}

func TestForwardSuccessReleasesPermit(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Test-Backend", "accounts")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("created"))
		},
	))
	defer backend.Close()

	limiter := NewChannelLimiter(1)
	proxy := makeProxy(backend.URL, newTransport())

	request := httptest.NewRequest(http.MethodGet, "/accounts", nil)
	response := httptest.NewRecorder()

	(&routeMetrics{}).forward(response, request, limiter, proxy, 2*time.Second)

	if response.Code != http.StatusCreated {
		t.Errorf("status = %d; want 201", response.Code)
	}
	if got := response.Body.String(); got != "created" {
		t.Errorf("body = %q; want %q", got, "created")
	}
	if got := response.Header().Get("X-Test-Backend"); got != "accounts" {
		t.Errorf("backend header = %q; want accounts", got)
	}
	checkAvailability(t, limiter, true)
}

func TestForwardDeadlineCancelsBackendAndReleasesPermit(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	stop := make(chan struct{})

	backend := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			close(started)

			select {
			case <-r.Context().Done():
				close(canceled)
			case <-stop:
				// Allows test cleanup even if cancellation is broken.
			}
		},
	))
	defer backend.Close()
	defer close(stop)

	limiter := NewChannelLimiter(1)
	proxy := makeProxy(backend.URL, newTransport())

	request := httptest.NewRequest(http.MethodGet, "/reports", nil)
	response := httptest.NewRecorder()

	(&routeMetrics{}).forward(response, request, limiter, proxy, time.Second)

	select {
	case <-started:
	default:
		t.Fatal("backend was never reached")
	}

	// Our current proxy uses its default error response.
	if response.Code != http.StatusBadGateway {
		t.Errorf("status = %d; want 502", response.Code)
	}
	checkAvailability(t, limiter, true)

	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("backend did not observe cancellation")
	}
}

func TestClientCancellationReleasesPermit(t *testing.T) {
	for _, cooperative := range []bool{true, false} {
		name := "backend keeps working"
		if cooperative {
			name = "backend stops"
		}
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{})
			stopped := make(chan struct{})
			stop := make(chan struct{})
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Has("next") {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				defer close(stopped)
				close(started)
				if !cooperative {
					<-stop // Simulate work that ignores the disconnected client.
					return
				}
				select {
				case <-r.Context().Done():
				case <-stop:
				}
			}))
			defer backend.Close()

			// Observe the gateway handler returning separately from the client disconnecting.
			finished := make(chan struct{})
			handler := buildHandler([]RouteConfig{{
				Name: "reports", Path: "/reports", Upstream: backend.URL, Limit: 1, Timeout: 30 * time.Second,
			}}, "isolated", 0)
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !r.URL.Query().Has("next") {
					defer close(finished)
				}
				handler.ServeHTTP(w, r)
			}))
			defer gateway.Close()
			defer close(stop) // Unblock the backend before either server shuts down.

			client := gateway.Client()
			client.Timeout = 5 * time.Second
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, gateway.URL+"/reports", nil)
			if err != nil {
				t.Fatal(err)
			}
			// Cancel only once the first request holds the route's sole permit.
			go func() {
				select {
				case <-started:
					cancel()
				case <-ctx.Done():
				}
			}()
			resp, err := client.Do(req)
			if err == nil {
				resp.Body.Close()
				t.Fatal("expected the client request to be canceled")
			}
			if ctx.Err() != context.Canceled {
				t.Fatalf("request failed before explicit cancellation: %v", err)
			}
			select {
			case <-finished:
			case <-time.After(3 * time.Second):
				t.Fatal("gateway kept waiting after client cancellation")
			}

			// A new request must succeed even if the first backend handler is still running.
			next, err := client.Get(gateway.URL + "/reports?next")
			if err != nil {
				t.Fatal(err)
			}
			defer next.Body.Close()
			if next.StatusCode != http.StatusNoContent {
				t.Fatalf("next request got %d, want 204", next.StatusCode)
			}
			if cooperative {
				select {
				case <-stopped:
				case <-time.After(3 * time.Second):
					t.Fatal("backend did not observe cancellation")
				}
			} else {
				select {
				case <-stopped:
					t.Fatal("expected original backend work to still be running")
				default:
				}
			}
		})
	}
}

func TestForwardIsolatesAccountsFromReports(t *testing.T) {
	reportStarted := make(chan struct{}, 1)
	releaseReport := make(chan struct{}, 1)

	backend := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/reports":
				reportStarted <- struct{}{}

				select {
				case <-releaseReport:
					_, _ = w.Write([]byte("report"))
				case <-r.Context().Done():
					return
				}

			case "/accounts":
				_, _ = w.Write([]byte("account"))

			default:
				http.NotFound(w, r)
			}
		},
	))
	defer backend.Close()

	// Runs before backend.Close(), including if the test fails early.
	defer close(releaseReport)

	accountLimiter := NewChannelLimiter(1)
	reportLimiter := NewChannelLimiter(1)
	proxy := makeProxy(backend.URL, newTransport())

	// Start report A concurrently. It will wait inside the backend.
	reportAResponse := httptest.NewRecorder()
	reportADone := make(chan struct{})

	go func() {
		defer close(reportADone)

		request := httptest.NewRequest(http.MethodGet, "/reports", nil)
		(&routeMetrics{}).forward(reportAResponse, request, reportLimiter, proxy, 5*time.Second)
	}()

	// Synchronize on an actual event, rather than sleeping and guessing.
	select {
	case <-reportStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("report A did not reach the backend")
	}

	// Report B must be rejected while A occupies the report permit.
	reportBResponse := httptest.NewRecorder()
	reportBRequest := httptest.NewRequest(http.MethodGet, "/reports", nil)

	(&routeMetrics{}).forward(reportBResponse, reportBRequest, reportLimiter, proxy, time.Second)

	if reportBResponse.Code != http.StatusServiceUnavailable {
		t.Fatalf("report B status = %d; want 503", reportBResponse.Code)
	}

	select {
	case <-reportStarted:
		t.Fatal("report B reached the backend despite saturation")
	default:
	}

	// Accounts must remain usable while report A is still blocked.
	accountResponse := httptest.NewRecorder()
	accountRequest := httptest.NewRequest(http.MethodGet, "/accounts", nil)

	(&routeMetrics{}).forward(accountResponse, accountRequest, accountLimiter, proxy, time.Second)

	if accountResponse.Code != http.StatusOK {
		t.Errorf("account status = %d; want 200", accountResponse.Code)
	}
	if accountResponse.Body.String() != "account" {
		t.Errorf("unexpected account body: %q", accountResponse.Body.String())
	}

	select {
	case <-reportADone:
		t.Fatal("report A ended before we verified isolation")
	default:
	}

	checkAvailability(t, reportLimiter, false)

	// Let report A finish, then check its response and cleanup.
	releaseReport <- struct{}{}

	select {
	case <-reportADone:
	case <-time.After(2 * time.Second):
		t.Fatal("report A did not finish after release")
	}

	if reportAResponse.Code != http.StatusOK {
		t.Errorf("report A status = %d; want 200", reportAResponse.Code)
	}
	checkAvailability(t, reportLimiter, true)
	checkAvailability(t, accountLimiter, true)
}
