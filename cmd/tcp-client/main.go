package main

import (
    "bufio"
    "fmt"
    "log"
    "net"
    "time"
)

func main() {
    conn, err := net.Dial("tcp", "127.0.0.1:8080")
    fmt.Println("Connecting:", time.Now())
    if err != nil {
        log.Fatal(err)
    }
    defer conn.Close()
    fmt.Println("Connected:", time.Now())
    _, err = conn.Write([]byte("Hello from client\n"))
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println("Message sent:", time.Now())
    reader := bufio.NewReader(conn)
    response, err := reader.ReadString('\n')
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println("Response received:", time.Now())
    fmt.Print(response)
}