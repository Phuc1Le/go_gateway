package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBuildHandlerRoutes(t *testing.T) {
	var routes []RouteConfig
	for _, name := range []string{"accounts", "reports", "orders"} {
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(name + ":" + r.URL.RequestURI()))
		}))
		defer backend.Close()
		routes = append(routes, RouteConfig{Name: name, Path: "/" + name, Upstream: backend.URL, Limit: 1, Timeout: 5 * time.Second})
	}
	handler := buildHandler(routes, "isolated", 0)
	for _, route := range routes {
		target := route.Path + "?id=42"
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
		if response.Code != http.StatusOK || response.Body.String() != route.Name+":"+target {
			t.Errorf("%s returned %d %q", target, response.Code, response.Body.String())
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/reports-old", nil))
	if response.Code != http.StatusNotFound {
		t.Errorf("unmatched path returned %d, want 404", response.Code)
	}
}

func TestBuildHandlerPolicies(t *testing.T) {
	for _, tc := range []struct {
		policy            string
		reports, accounts int
	}{
		{"shared", 503, 503},
		{"isolated", 503, 200},
		{"unlimited", 200, 200},
	} {
		t.Run(tc.policy, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("hold") == "1" {
					close(started)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer backend.Close()
			routes := []RouteConfig{
				{Name: "accounts", Path: "/accounts", Upstream: backend.URL, Limit: 1, Timeout: 5 * time.Second},
				{Name: "reports", Path: "/reports", Upstream: backend.URL, Limit: 1, Timeout: 5 * time.Second},
			}
			handler := buildHandler(routes, tc.policy, 1)
			request := func(path string) *httptest.ResponseRecorder {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
				return response
			}
			done := make(chan int, 1)
			go func() { done <- request("/reports?hold=1").Code }()
			defer func() {
				close(release)
				if code := <-done; code != http.StatusOK {
					t.Errorf("held report returned %d, want 200", code)
				}
				if code := request("/reports").Code; code != http.StatusOK {
					t.Errorf("after release got %d, want 200", code)
				}
			}()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("held report never reached backend")
			}
			for path, want := range map[string]int{"/reports": tc.reports, "/accounts": tc.accounts} {
				response := request(path)
				if response.Code != want {
					t.Errorf("%s returned %d, want %d", path, response.Code, want)
				}
				if want == 503 && response.Header().Get("X-Rejected-By") != "gateway" {
					t.Errorf("%s missing gateway rejection marker", path)
				}
			}
		})
	}
}

func buildHandler(routes []RouteConfig, policy string, sharedLimit int) http.Handler {
	return Config{Routes: routes, Policy: policy, SharedLimit: sharedLimit, RequestLogging: true}.handler()
}
