package main

import (
	"flag"
	"log"
	"net/http"
	"time"
)

func handleAccount(w http.ResponseWriter, r *http.Request, delay time.Duration) {
	log.Printf("service=accounts route=%s event=started", r.URL.Path)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		log.Printf("client=%s route=%s event=work_completed", r.RemoteAddr, r.URL.Path)
	case <-r.Context().Done():
		log.Printf("client=%s route=%s event=canceled", r.RemoteAddr, r.URL.Path)
		return
	}
	_, err := w.Write([]byte("Account retrieved\n"))
	if err != nil {
		log.Println("Write error:", err)
		return
	}
}

func main() {
	mux := http.NewServeMux()
	listenAddr := flag.String("listen", "127.0.0.1:8081", "Account backend listening address")
	delay := flag.Duration("delay", 20*time.Millisecond, "Account processing time")
	flag.Parse()
	if *delay < 0 {
		log.Fatal("delay must not be negative")
	}
	mux.HandleFunc("/accounts", func(w http.ResponseWriter, r *http.Request) { handleAccount(w, r, *delay) })

	log.Printf("service=accounts listening=%s", *listenAddr)
	log.Fatal(http.ListenAndServe(*listenAddr, mux))
}
