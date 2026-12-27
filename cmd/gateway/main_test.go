package main

import (
    "net/http"
    "net/http/httptest"
    "net/http/httputil"
    "testing"
    "time"
)

func TestForwardRejectsWhenFull(t *testing.T) {
    permits := make(chan struct{}, 1)
    permits <- struct{}{} // Simulate an existing admitted request.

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
    forward(response, request, permits, proxy, time.Second)
    if response.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d; want %d",
			response.Code, http.StatusServiceUnavailable)
	}

	if forwardingAttempted {
		t.Error("rejected request attempted forwarding")
	}

	if got := len(permits); got != 1 {
		t.Errorf("occupied permits = %d; want 1", got)
	}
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

    permits := make(chan struct{}, 1)
    proxy := makeProxy(backend.URL)

    request := httptest.NewRequest(http.MethodGet, "/accounts", nil)
    response := httptest.NewRecorder()

    forward(response, request, permits, proxy, 2*time.Second)

    if response.Code != http.StatusCreated {
        t.Errorf("status = %d; want 201", response.Code)
    }
    if got := response.Body.String(); got != "created" {
        t.Errorf("body = %q; want %q", got, "created")
    }
    if got := response.Header().Get("X-Test-Backend"); got != "accounts" {
        t.Errorf("backend header = %q; want accounts", got)
    }
    if got := len(permits); got != 0 {
        t.Errorf("occupied permits = %d; want 0", got)
    }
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

    permits := make(chan struct{}, 1)
    proxy := makeProxy(backend.URL)

    request := httptest.NewRequest(http.MethodGet, "/reports", nil)
    response := httptest.NewRecorder()

    forward(response, request, permits, proxy, time.Second)

    select {
    case <-started:
    default:
        t.Fatal("backend was never reached")
    }

    // Our current proxy uses its default error response.
    if response.Code != http.StatusBadGateway {
        t.Errorf("status = %d; want 502", response.Code)
    }
    if got := len(permits); got != 0 {
        t.Errorf("occupied permits = %d; want 0", got)
    }

    select {
    case <-canceled:
    case <-time.After(2 * time.Second):
        t.Fatal("backend did not observe cancellation")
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

    accountPermits := make(chan struct{}, 1)
    reportPermits := make(chan struct{}, 1)
    proxy := makeProxy(backend.URL)

    // Start report A concurrently. It will wait inside the backend.
    reportAResponse := httptest.NewRecorder()
    reportADone := make(chan struct{})

    go func() {
        defer close(reportADone)

        request := httptest.NewRequest(http.MethodGet, "/reports", nil)
        forward(reportAResponse, request, reportPermits, proxy, 5*time.Second)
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

    forward(reportBResponse, reportBRequest, reportPermits, proxy, time.Second)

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

    forward(accountResponse, accountRequest, accountPermits, proxy, time.Second)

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

    if got := len(reportPermits); got != 1 {
        t.Errorf("occupied report permits = %d; want 1", got)
    }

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
    if got := len(reportPermits); got != 0 {
        t.Errorf("remaining report permits = %d; want 0", got)
    }
    if got := len(accountPermits); got != 0 {
        t.Errorf("remaining account permits = %d; want 0", got)
    }
}