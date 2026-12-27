package main

import (
    "log"
    "net/http"
    "net/http/httputil"
    "net/url"
    "context"
    "time"
    "flag"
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

func forward(
    w http.ResponseWriter,
    r *http.Request,
    permits chan struct{},
    proxy *httputil.ReverseProxy,
    timeout time.Duration,
) {
    log.Printf("client=%s route=%s event=arrived", r.RemoteAddr, r.URL.Path)
    if(permits != nil){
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
    policy := flag.String("policy", "isolated", "Admission policy: shared or isolated")
    sharedLimit := flag.Int("shared-limit", 2, "Shared concurrency limit")
    accountLimit := flag.Int("account-limit", 1, "Account concurrency limit")
    reportLimit := flag.Int("report-limit", 1, "Report concurrency limit")
    timeout := flag.Duration("timeout", 10*time.Second, "Forwarding deadline")
    listenAddr := flag.String("listen", "127.0.0.1:8080", "Gateway listening address")
    accountURL := flag.String("account-url", "http://127.0.0.1:8081", "Account backend URL")
    reportURL := flag.String("report-url", "http://127.0.0.1:8082", "Report backend URL")
    flag.Parse()
    accountProxy := makeProxy(*accountURL)
    reportProxy := makeProxy(*reportURL)

    var accountPermits chan struct{}
    var reportPermits chan struct{}
    switch *policy {
    case "shared":
        shared := make(chan struct{}, *sharedLimit)
        accountPermits = shared
        reportPermits = shared

    case "isolated":
        accountPermits = make(chan struct{}, *accountLimit)
        reportPermits = make(chan struct{}, *reportLimit)

    case "unlimited":
        accountPermits = nil
        reportPermits = nil
    default:
        log.Fatalf("unknown policy: %s", *policy)
    }
    log.Printf("event=startup policy=%s shared_limit=%d account_limit=%d report_limit=%d timeout=%s", *policy, *sharedLimit, *accountLimit, *reportLimit, *timeout)
    mux := http.NewServeMux()
    mux.HandleFunc("/accounts", func(w http.ResponseWriter, r *http.Request) {
        forward(w, r, accountPermits, accountProxy, *timeout)
    })
    mux.HandleFunc("/reports", func(w http.ResponseWriter, r *http.Request) {
        forward(w, r, reportPermits, reportProxy, *timeout)
    })
    log.Printf(
        "event=listening address=%s account_url=%s report_url=%s",
        *listenAddr, *accountURL, *reportURL,
    )
    log.Fatal(http.ListenAndServe(*listenAddr, mux))
}