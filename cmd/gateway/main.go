package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func newTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()

	transport.MaxIdleConns = 500
	transport.MaxIdleConnsPerHost = 250

	return transport
}
func makeProxy(address string, transport http.RoundTripper) *httputil.ReverseProxy {
	target, err := url.Parse(address)
	if err != nil {
		log.Fatal(err)
	}

	return &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(req *httputil.ProxyRequest) {
			req.SetURL(target)
		},
	}
}

func (cfg Config) handler() http.Handler {
	routes, policy, sharedLimit := cfg.Routes, cfg.Policy, cfg.SharedLimit
	mux := http.NewServeMux()
	transport := newTransport()
	buffers := newBufferPool()
	var shared Limiter
	if policy == "shared" {
		shared = NewChannelLimiter(sharedLimit)
	}
	for _, route := range routes {
		proxy := makeProxy(route.Upstream, transport)
		proxy.BufferPool = buffers
		var limiter Limiter
		switch policy {
		case "shared":
			limiter = shared
		case "isolated":
			limiter = NewChannelLimiter(route.Limit)
		case "unlimited":
			limiter = nil
		default:
			log.Fatalf("unknown policy: %s", policy)
		}
		metrics := &routeMetrics{name: route.Name, quiet: !cfg.RequestLogging}
		handle := func(w http.ResponseWriter, r *http.Request) {
			metrics.forward(w, r, limiter, proxy, route.Timeout)
		}
		mux.HandleFunc(route.Path, handle)
		if route.Path != "/" {
			mux.HandleFunc(route.Path+"/", handle)
		}
	}
	return mux
}

func (m *routeMetrics) forward(
	w http.ResponseWriter,
	r *http.Request,
	limiter Limiter,
	proxy *httputil.ReverseProxy,
	timeout time.Duration,
) {
	started := time.Now()
	m.collector.RecordAttempt()
	if limiter != nil {
		release, ok := limiter.TryAcquire()
		if !ok {
			m.record("rejected", 503, started)
			w.Header().Set("X-Rejected-By", "gateway")
			http.Error(w, "Server overloaded", http.StatusServiceUnavailable)
			return
		}
		defer release()
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	requestWithDeadline := r.WithContext(ctx)
	m.serve(w, requestWithDeadline, proxy, started)
}

func main() {
	cfg, err := parseConfig(os.Args[1:])
	if err == flag.ErrHelp {
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	handler := cfg.handler()
	log.Printf("event=startup policy=%s shared_limit=%d", cfg.Policy, cfg.SharedLimit)
	for _, route := range cfg.Routes {
		log.Printf("event=route name=%s path=%s limit=%d timeout=%s", route.Name, route.Path, route.Limit, route.Timeout)
	}
	log.Printf("event=listening address=%s", cfg.Listen)
	server := &http.Server{
		Addr:    cfg.Listen,
		Handler: handler,
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupt)
	serverErr := make(chan error, 1)
	go func() {
		serverErr <- server.ListenAndServe()
	}()
	select {
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server failed: %v", err)
		}

	case <-interrupt:
		log.Println("event=shutdown_started")
		var maxTimeout time.Duration
		for _, route := range cfg.Routes {
			maxTimeout = max(maxTimeout, route.Timeout)
		}
		shutdownTimeout := maxTimeout + time.Second
		ctx, cancel := context.WithTimeout(
			context.Background(),
			shutdownTimeout,
		)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Printf("graceful shutdown failed: %v", err)
			if err := server.Close(); err != nil {
				log.Printf("forced shutdown failed: %v", err)
			}
			return
		}
		log.Println("event=shutdown_completed")
	}
}
