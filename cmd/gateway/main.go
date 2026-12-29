package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"
)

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
	var shared Limiter
	if policy == "shared" {
		shared = NewChannelLimiter(sharedLimit)
	}
	for _, route := range routes {
		proxy := makeProxy(route.Upstream)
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
		handle := func(w http.ResponseWriter, r *http.Request) {
			forward(w, r, limiter, proxy, route.Timeout)
		}
		mux.HandleFunc(route.Path, handle)
		if route.Path != "/" {
			mux.HandleFunc(route.Path+"/", handle)
		}
	}
	return mux
}

func forward(
	w http.ResponseWriter,
	r *http.Request,
	limiter Limiter,
	proxy *httputil.ReverseProxy,
	timeout time.Duration,
) {
	log.Printf("client=%s route=%s event=arrived", r.RemoteAddr, r.URL.Path)
	if limiter != nil {
		release, ok := limiter.TryAcquire()
		if !ok {
			log.Printf("client=%s route=%s event=rejected", r.RemoteAddr, r.URL.Path)
			w.Header().Set("X-Rejected-By", "gateway")
			http.Error(w, "Server overloaded", http.StatusServiceUnavailable)
			return
		}
		log.Printf("client=%s route=%s event=admitted",
			r.RemoteAddr, r.URL.Path)

		defer func() {
			release()
			log.Printf("client=%s route=%s event=released",
				r.RemoteAddr, r.URL.Path)
		}()
	}
	// Permit already acquired.
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	requestWithDeadline := r.WithContext(ctx)
	proxy.ServeHTTP(w, requestWithDeadline)
}

func main() {
	cfg, err := parseConfig(os.Args[1:])
	if err == flag.ErrHelp {
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	handler := buildHandler(cfg.Routes, cfg.Policy, cfg.SharedLimit)
	log.Printf("event=startup policy=%s shared_limit=%d", cfg.Policy, cfg.SharedLimit)
	for _, route := range cfg.Routes {
		log.Printf("event=route name=%s path=%s limit=%d timeout=%s", route.Name, route.Path, route.Limit, route.Timeout)
	}
	log.Printf("event=listening address=%s", cfg.Listen)
	log.Fatal(http.ListenAndServe(cfg.Listen, handler))
}
