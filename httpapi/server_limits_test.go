package httpapi

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// rawRequest schickt eine GET-Anfrage mit einem Header X-Pad von padBytes
// Bytes an den Server von NewServer und liefert den Status der Antwort.
func rawRequest(t *testing.T, padBytes int) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	conn, err := net.DialTimeout("tcp", ln.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	req := fmt.Sprintf("GET / HTTP/1.1\r\nHost: domainhaven.test\r\nX-Pad: %s\r\nConnection: close\r\n\r\n",
		strings.Repeat("a", padBytes))
	// Ein Fehler beim Schreiben ist erlaubt: der Server darf die Verbindung
	// schließen, bevor er alles gelesen hat. Die Antwort zählt.
	_, _ = io.WriteString(conn, req)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestServerAcceptsHeadersBelowTheLimit(t *testing.T) {
	t.Parallel()
	// Act
	status := rawRequest(t, MaxHeaderBytes/2)

	// Assert
	if status != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", status, http.StatusNoContent)
	}
}

func TestServerRejectsHeadersAboveTheLimit(t *testing.T) {
	t.Parallel()
	// Arrange: net/http gibt 4 KiB Puffer auf MaxHeaderBytes; das Doppelte
	// der Grenze liegt sicher darüber und weit unter der Vorgabe von 1 MiB
	pad := 2 * MaxHeaderBytes

	// Act
	status := rawRequest(t, pad)

	// Assert
	if status != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("status = %d, want %d", status, http.StatusRequestHeaderFieldsTooLarge)
	}
}

func TestServerHeaderLimitIsBelowTheDefault(t *testing.T) {
	t.Parallel()
	// Act
	srv := NewServer(http.NotFoundHandler(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Assert
	if srv.MaxHeaderBytes != MaxHeaderBytes || MaxHeaderBytes >= http.DefaultMaxHeaderBytes {
		t.Fatalf("MaxHeaderBytes = %d, want %d (below %d)", srv.MaxHeaderBytes, MaxHeaderBytes, http.DefaultMaxHeaderBytes)
	}
}
