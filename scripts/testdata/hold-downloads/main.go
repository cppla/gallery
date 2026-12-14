// hold-downloads is an isolated regression fixture, not part of Gallery.
// Running inside the service container avoids Docker Desktop's host forwarding
// buffers, which can drain a response even when the host client stops reading.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

func main() {
	if err := run(); err != nil {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"error": err.Error()})
		os.Exit(1)
	}
}

func run() error {
	input := json.NewDecoder(os.Stdin)
	var config struct{ Authorization string }
	if err := input.Decode(&config); err != nil {
		return fmt.Errorf("missing test configuration")
	}
	var connections []*net.TCPConn
	defer func() {
		for _, connection := range connections {
			_ = connection.Close()
		}
	}()
	output := json.NewEncoder(os.Stdout)
	for i := 0; i < 4; i++ {
		connection, err := net.DialTimeout("tcp", "127.0.0.1:8080", 5*time.Second)
		if err != nil {
			return fmt.Errorf("connect paused download: %w", err)
		}
		tcp := connection.(*net.TCPConn)
		connections = append(connections, tcp)
		if err := tcp.SetReadBuffer(1024); err != nil {
			return err
		}
		_ = tcp.SetDeadline(time.Now().Add(10 * time.Second))
		request, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/download_dir_zip?dir=zip-fixture", nil)
		request.Header.Set("Authorization", config.Authorization)
		if err := request.Write(tcp); err != nil {
			return err
		}
		response, err := http.ReadResponse(bufio.NewReader(tcp), request)
		if err != nil {
			return err
		}
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("paused download returned HTTP %d", response.StatusCode)
		}
		_ = tcp.SetDeadline(time.Time{})
		// Deliberately keep the connection and leave the response body unread.
	}
	if err := output.Encode(map[string]int{"admitted": len(connections)}); err != nil {
		return err
	}
	for {
		var command string
		if err := input.Decode(&command); err != nil {
			return nil // Parent exit must release every socket.
		}
		switch command {
		case "keep-first":
			for _, connection := range connections[1:] {
				_ = connection.Close()
			}
			if err := output.Encode(map[string]bool{"closed_others": true}); err != nil {
				return err
			}
		case "close":
			return nil
		default:
			return fmt.Errorf("unknown test command")
		}
	}
}
