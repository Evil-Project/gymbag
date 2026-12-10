package proxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeWSUpstream answers the forwarded upgrade request with acceptFor(key) as Sec-WebSocket-Accept and then
// echoes one line back, prefixed with "echo:".
func fakeWSUpstream(acceptFor func(key string) string) DialContextFunc {
	return func(_ context.Context, _, _ string) (net.Conn, error) {
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			_ = c2.SetDeadline(time.Now().Add(3 * time.Second))
			br := bufio.NewReader(c2)
			req, err := http.ReadRequest(br)
			if err != nil {
				return
			}
			accept := acceptFor(req.Header.Get("Sec-WebSocket-Key"))
			resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
			if accept != "" {
				resp += "Sec-WebSocket-Accept: " + accept + "\r\n"
			}
			if _, err := io.WriteString(c2, resp+"\r\n"); err != nil {
				return
			}
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			_, _ = io.WriteString(c2, "echo:"+line)
		}()
		return c1, nil
	}
}

func dialWebSocketThroughProxy(t *testing.T, dial DialContextFunc, key string) (status int, echoed string) {
	t.Helper()
	wsProxy := NewWebSocketProxy(dial, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wsProxy.ForwardUpstream(w, r, "ws.example.com", "http://backend:8080", "/socket", "203.0.113.5", "https")
	}))
	defer srv.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	req := "GET /socket HTTP/1.1\r\nHost: ws.example.com\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\n"
	if key != "" {
		req += "Sec-WebSocket-Key: " + key + "\r\n"
	}
	if _, err := io.WriteString(conn, req+"\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("reading proxy response: %v", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return resp.StatusCode, ""
	}
	if _, err := io.WriteString(conn, "hello\n"); err != nil {
		t.Fatal(err)
	}
	line, _ := br.ReadString('\n')
	return resp.StatusCode, line
}

const testWSKey = "dGhlIHNhbXBsZSBub25jZQ=="

func TestWebSocketTunnelRequiresValidHandshake(t *testing.T) {
	if got := webSocketAccept(testWSKey); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("webSocketAccept(RFC 6455 sample) = %q", got)
	}

	status, echoed := dialWebSocketThroughProxy(t, fakeWSUpstream(webSocketAccept), testWSKey)
	if status != http.StatusSwitchingProtocols || echoed != "echo:hello\n" {
		t.Fatalf("valid handshake: status %d, echoed %q", status, echoed)
	}

	for name, accept := range map[string]func(string) string{
		"missing accept": func(string) string { return "" },
		"wrong accept":   func(string) string { return "AAAAAAAAAAAAAAAAAAAAAAAAAAA=" },
	} {
		status, echoed := dialWebSocketThroughProxy(t, fakeWSUpstream(accept), testWSKey)
		if status != http.StatusBadGateway || echoed != "" {
			t.Fatalf("%s: upstream 101 must not open a tunnel, got status %d echoed %q", name, status, echoed)
		}
	}

	for _, key := range []string{"", "not-base64!", "c2hvcnQ="} {
		status, _ := dialWebSocketThroughProxy(t, fakeWSUpstream(webSocketAccept), key)
		if status != http.StatusBadRequest {
			t.Fatalf("Sec-WebSocket-Key %q: status %d, want 400", key, status)
		}
	}
}

func TestWebSocketNonUpgradeResponseDropsHopByHopHeaders(t *testing.T) {
	dial := func(_ context.Context, _, _ string) (net.Conn, error) {
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			_ = c2.SetDeadline(time.Now().Add(3 * time.Second))
			if _, err := http.ReadRequest(bufio.NewReader(c2)); err != nil {
				return
			}
			body := "no websocket here"
			_, _ = fmt.Fprintf(c2, "HTTP/1.1 426 Upgrade Required\r\nContent-Length: %d\r\nConnection: X-Internal\r\nX-Internal: secret\r\nStrict-Transport-Security: max-age=1\r\nX-Kept: yes\r\n\r\n%s", len(body), body)
		}()
		return c1, nil
	}
	wsProxy := NewWebSocketProxy(dial, nil)
	req := httptest.NewRequest(http.MethodGet, "http://ws.example.com/socket", nil)
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", testWSKey)
	rec := httptest.NewRecorder()
	wsProxy.ForwardUpstream(rec, req, "ws.example.com", "http://backend:8080", "/socket", "203.0.113.5", "https")
	if rec.Code != 426 || rec.Header().Get("X-Kept") != "yes" {
		t.Fatalf("unexpected response %d %v", rec.Code, rec.Header())
	}
	for _, h := range []string{"Connection", "X-Internal", "Strict-Transport-Security"} {
		if rec.Header().Get(h) != "" {
			t.Fatalf("hop-by-hop or HSTS header %s was relayed: %v", h, rec.Header())
		}
	}
}
