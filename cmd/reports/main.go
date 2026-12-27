package main

import (
    "log"
    "net/http"
    "time"
    "flag"
)

func handleReport(
    w http.ResponseWriter,
    r *http.Request,
    totalSlots chan struct{},
    workers chan struct{},
    delay time.Duration,
) {
    log.Printf("client=%s event=arrived", r.RemoteAddr)
    // 1. Enter the backend's bounded capacity.
    select {
    case totalSlots <- struct{}{}:
        log.Printf("client=%s event=accepted", r.RemoteAddr)
    default:
        w.Header().Set("X-Rejected-By", "backend")
        http.Error(w, "Report backend overloaded", http.StatusServiceUnavailable)
        log.Printf("client=%s event=rejected", r.RemoteAddr)
        return
    }
    // TODO: Defer releasing totalSlots.
    defer func(){
        <-totalSlots
        log.Printf("client=%s route=%s event=slot_released", r.RemoteAddr, r.URL.Path)
    }()
    log.Printf("client=%s event=waiting_for_worker", r.RemoteAddr)
    // 2. Wait for execution capacity or cancellation.
    select {
    case workers <- struct{}{}:
        log.Printf("client=%s event=work_started", r.RemoteAddr)
    case <-r.Context().Done():
        log.Printf("client=%s event=canceled_while_waiting", r.RemoteAddr)
        return
    }
    // TODO: Defer releasing workers.
    // Register this ONLY after acquiring a worker.
    defer func(){
        <-workers
        log.Printf("client=%s route=%s event=worker_released", r.RemoteAddr, r.URL.Path)
    }()
    timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		log.Printf("client=%s route=%s event=work_completed", r.RemoteAddr, r.URL.Path)
	case <-r.Context().Done():
		log.Printf("client=%s route=%s event=canceled", r.RemoteAddr, r.URL.Path)
		return
	}
	_, err := w.Write([]byte("Report created\n"))
    if err != nil {
        log.Println("Write error:", err)
        return
    }
}

func main() {
    mux := http.NewServeMux()
    totalSlots := make(chan struct{}, 4)
    workers := make(chan struct{}, 2)
    listenAddr := flag.String("listen", "127.0.0.1:8082", "Report backend listening address")
    delay := flag.Duration("delay", 5*time.Second, "Report processing time")
    flag.Parse()
    if *delay < 0 {
        log.Fatal("delay must not be negative")
    }
    mux.HandleFunc("/reports", func(w http.ResponseWriter, r *http.Request) {
        handleReport(w, r, totalSlots, workers, *delay)
    })
    log.Printf("service=reports listening=%s delay=%s", *listenAddr, *delay)
    log.Fatal(http.ListenAndServe(*listenAddr, mux))
}