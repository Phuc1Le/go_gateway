package main

import (
    "bufio"
    "fmt"
    "log"
    "net"
    "time"
)

func handleClient(conn net.Conn, permits chan struct{}) {
    // TODO:
    defer func(){
        <-permits
        log.Println("client=%s event=released permit", conn.RemoteAddr())
    }()
    // 1. Ensure the connection is closed on return.
	defer conn.Close()
    err := conn.SetReadDeadline(time.Now().Add(3 * time.Second))
    if err != nil {
        log.Println("Set read deadline error:", err)
        return
    }
    // 2. Read a newline-terminated message.
	reader := bufio.NewReader(conn)
	message, err := reader.ReadString('\n')
    // 3. Handle errors.
	if err != nil {
		log.Println("Read error:", err)
		return
	}
    // 4. Print the received message.
	fmt.Println(message)
    time.Sleep(10 * time.Second)
    // 5. Send "Message received\n" back.
	_, err = conn.Write([]byte("Message received\n"))
    if err != nil {
        log.Println("Write error:", err)
        return
    }
}

func main() {
    log.SetFlags(log.LstdFlags | log.Lmicroseconds)
    // TODO:
    // 1. Create a TCP listener on 127.0.0.1:8080.
	listener, err := net.Listen("tcp", "127.0.0.1:8080")
    // 2. Handle errors.
	if err != nil{
		log.Fatal(err)
	}
    // 3. Ensure the listener is closed on return.
	defer listener.Close()
    // 4. Print "Server listening on port 8080".
	fmt.Println("Server listening on port 8080")
    permits := make(chan struct{}, 2)
    for {
        // TODO:
        // 5. Accept an incoming connection.
		conn, err := listener.Accept()
        // 6. Handle acceptance errors.
		if err != nil{
			log.Fatal(err)
		}
        log.Println("client=%s event=accepted", conn.RemoteAddr())
        timer := time.NewTimer(500 * time.Millisecond)
        select{
        case permits <- struct{}{}:
            log.Println("client=%s event=acquired permit", conn.RemoteAddr())
            log.Println("client=%s event=admitted", conn.RemoteAddr())
            go handleClient(conn, permits)
        case <-timer.C:
            log.Println("client=%s event=rejected", conn.RemoteAddr())
            conn.Close()
        }
        timer.Stop() 
    }
}