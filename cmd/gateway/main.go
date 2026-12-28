package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

type RouteConfig struct {
	Name     string
	Path     string
	Upstream string
	Timeout  time.Duration
	Limit    int
}

func makeProxy(address string) *httputil.ReverseProxy {
	target, err := url.Parse(address)
	if err != nil {
		log.Fatal(err)
	}

	return &httputil.ReverseProxy{
		Rewrite: func(req *httputil.ProxyRequest) {
			req.SetURL(target)
		},
	}
}

func buildHandler(routes []RouteConfig, policy string, sharedLimit int) http.Handler {
	mux := http.NewServeMux()
	var shared chan struct{}
	if policy == "shared" {
		shared = make(chan struct{}, sharedLimit)
	}
	for _, route := range routes {
		proxy := makeProxy(route.Upstream)
		var permits chan struct{}
		switch policy {
		case "shared":
			permits = shared
		case "isolated":
			permits = make(chan struct{}, route.Limit)
		case "unlimited":
			permits = nil
		default:
			log.Fatalf("unknown policy: %s", policy)
		}
		mux.HandleFunc(route.Path, func(w http.ResponseWriter, r *http.Request) {
			forward(w, r, permits, proxy, route.Timeout)
		})
	}
	return mux
}

func forward(
	w http.ResponseWriter,
	r *http.Request,
	permits chan struct{},
	proxy *httputil.ReverseProxy,
	timeout time.Duration,
) {
	log.Printf("client=%s route=%s event=arrived", r.RemoteAddr, r.URL.Path)
	if permits != nil {
		select {
		case permits <- struct{}{}:
			log.Printf("client=%s route=%s event=admitted", r.RemoteAddr, r.URL.Path)
		default:
			log.Printf("client=%s route=%s event=rejected", r.RemoteAddr, r.URL.Path)
			w.Header().Set("X-Rejected-By", "gateway")
			http.Error(w, "Server overloaded", http.StatusServiceUnavailable)
			return
		}
		defer func() {
			<-permits
			log.Printf("client=%s route=%s event=released", r.RemoteAddr, r.URL.Path)
		}()
	}
	// Permit already acquired.
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	requestWithDeadline := r.WithContext(ctx)
	proxy.ServeHTTP(w, requestWithDeadline)
}

func main() {
	policy := flag.String("policy", "isolated", "Admission policy: shared, isolated or unlimited")
	sharedLimit := flag.Int("shared-limit", 2, "Shared concurrency limit")
	accountLimit := flag.Int("account-limit", 1, "Account concurrency limit")
	reportLimit := flag.Int("report-limit", 1, "Report concurrency limit")
	timeout := flag.Duration("timeout", 10*time.Second, "Forwarding deadline")
	listenAddr := flag.String("listen", "127.0.0.1:8080", "Gateway listening address")
	accountURL := flag.String("account-url", "http://127.0.0.1:8081", "Account backend URL")
	reportURL := flag.String("report-url", "http://127.0.0.1:8082", "Report backend URL")
	flag.Parse()

	routes := []RouteConfig{
		{Name: "accounts", Path: "/accounts", Upstream: *accountURL, Timeout: *timeout, Limit: *accountLimit},
		{Name: "reports", Path: "/reports", Upstream: *reportURL, Timeout: *timeout, Limit: *reportLimit},
	}
	handler := buildHandler(routes, *policy, *sharedLimit)
	log.Printf("event=startup policy=%s shared_limit=%d", *policy, *sharedLimit)
	for _, route := range routes {
		log.Printf("event=route name=%s path=%s limit=%d timeout=%s", route.Name, route.Path, route.Limit, route.Timeout)
	}
	log.Printf("event=listening address=%s", *listenAddr)
	log.Fatal(http.ListenAndServe(*listenAddr, handler))
}
