package main

import (
    "log"
    "net/http"
    "time"
    "flag"
)

func handleAccount(w http.ResponseWriter, r *http.Request) {
    log.Printf("service=accounts route=%s event=started", r.URL.Path)
	timer := time.NewTimer(20 * time.Millisecond)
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
    flag.Parse()
    mux.HandleFunc("/accounts", handleAccount)

    log.Printf("service=accounts listening=%s", *listenAddr)
    log.Fatal(http.ListenAndServe(*listenAddr, mux))
}