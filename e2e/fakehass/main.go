// A fake Home Assistant for the end-to-end tests: HTTPS on port 443. It answers
// with its name and the headers that it received.
package main

import (
	"bufio"
	"crypto/sha1" //nolint:gosec // The WebSocket protocol needs SHA-1.
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"os"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"name": os.Getenv("NAME"), "host": r.Host, "headers": r.Header})
	})
	http.HandleFunc("/api/websocket", websocket)
	log.Fatal(http.ListenAndServeTLS(":443", "/certs/hass.pem", "/certs/hass.key", nil)) //nolint:gosec // Only for tests.
}

// websocket accepts the connection and sends one message.
func websocket(w http.ResponseWriter, r *http.Request) {
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // See above.
	connection, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer func() { _ = connection.Close() }()
	out := bufio.NewWriter(connection)
	_, _ = out.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n\x81\x05hello")
	_ = out.Flush()
}
