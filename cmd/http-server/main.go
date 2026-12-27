package main

import (
    "fmt"
    "log"
    "net/http"
    "time"
)

func handleAccounts(w http.ResponseWriter, r *http.Request, permits chan struct{}) {
    // TODO 1: Log request arrival.
	log.Printf("client=%s route=%s event=arrived", r.RemoteAddr, r.URL.Path)
    // TODO 2: Try to acquire a permit using select.
	select{
	case permits <- struct{}{}:
		log.Printf("client=%s route=%s event=admitted", r.RemoteAddr, r.URL.Path)
	default:
		log.Printf("client=%s route=%s event=rejected", r.RemoteAddr, r.URL.Path)
		http.Error(w, "Server overloaded", http.StatusServiceUnavailable)
		return
	}
    // TODO 3: Ensure the permit is released when the function returns.
	defer func(){
        <-permits
        log.Printf("client=%s route=%s event=released", r.RemoteAddr, r.URL.Path)
    }()
    // TODO 4: Simulate 20ms of processing.
	timer := time.NewTimer(20 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
		log.Printf("client=%s route=%s event=work_completed", r.RemoteAddr, r.URL.Path)
	case <-r.Context().Done():
		log.Printf("client=%s route=%s event=canceled", r.RemoteAddr, r.URL.Path)
		return
	}
    // TODO 5: Write a successful response.
	_, err := w.Write([]byte("Account retrieved\n"))
    if err != nil {
        log.Println("Write error:", err)
        return
    }
}

func handleReports(w http.ResponseWriter, r *http.Request, permits chan struct{}) {
    log.Printf("client=%s route=%s event=arrived", r.RemoteAddr, r.URL.Path)
	select{
	case permits <- struct{}{}:
		log.Printf("client=%s route=%s event=admitted", r.RemoteAddr, r.URL.Path)
	default:
		log.Printf("client=%s route=%s event=rejected", r.RemoteAddr, r.URL.Path)
		http.Error(w, "Server overloaded", http.StatusServiceUnavailable)
		return
	}
	defer func(){
        <-permits
        log.Printf("client=%s route=%s event=released", r.RemoteAddr, r.URL.Path)
    }()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
		// Simulated work finished.
		// TODO: Log event=completed.
		log.Printf("client=%s route=%s event=work_completed", r.RemoteAddr, r.URL.Path)
		// Let execution continue to your existing response write.
	case <-r.Context().Done():
		// Client no longer needs the response.
		// TODO: Log event=canceled.
		log.Printf("client=%s route=%s event=canceled", r.RemoteAddr, r.URL.Path)
		// TODO: Exit the handler.
		return
	}
	_, err := w.Write([]byte("Report created\n"))
    if err != nil {
        log.Println("Write error:", err)
        return
    }
}

func main() {
    permit1 := make(chan struct{}, 1)
	permit2 := make(chan struct{}, 1)
    mux := http.NewServeMux()

    mux.HandleFunc("/accounts", func(w http.ResponseWriter, r *http.Request) {
        handleAccounts(w, r, permit1)
    })

    mux.HandleFunc("/reports", func(w http.ResponseWriter, r *http.Request) {
        handleReports(w, r, permit2)
    })

    fmt.Println("HTTP server listening on port 8080")
    log.Fatal(http.ListenAndServe(":8080", mux))
}