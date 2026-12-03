package tcpguard

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"gymbag/internal/config"
	"gymbag/internal/store"
)

// A malformed handshake must go through the same policy as a login before a verify link is issued: otherwise a
// threat-blocked IP could fetch a link, solve it and clear itself, and garbage floods could store tickets unthrottled.
func TestMinecraftMalformedHandshakeIsEvaluatedFirst(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemoryStore()
	intelStub := &stubIntel{threat: map[string]bool{"198.51.100.66": true}}

	mcCfg := config.DefaultMinecraftConfig()
	mcCfg.Enabled = true
	mcCfg.Upstream = "127.0.0.1:45565"
	mcCfg.Difficulty = 1
	mcCfg.VerifyLevel = config.VerifyLevelOnlySuspicious
	mcCfg.RateLimit = 2
	mcCfg.RateWindow = 60

	proxy := NewMinecraftProxy(mcCfg, config.VerifyServerConfig{}, nil, "block", st, st, intelStub, "203.0.113.200", nil)
	proxy.dialer = func(context.Context, string, string) (net.Conn, error) {
		t.Error("a malformed handshake must never be relayed upstream")
		return nil, errors.New("no upstream")
	}

	sendGarbage := func(clientIP string) string {
		cClient, cServer := net.Pipe()
		wrapped := &addrConn{Conn: cServer, local: mustTCPAddr("203.0.113.200", 25565), remote: mustTCPAddr(clientIP, 55000)}
		done := make(chan struct{})
		go func() {
			defer close(done)
			proxy.HandleConn(ctx, wrapped)
		}()
		_, _ = cClient.Write([]byte{0x01, 0x05}) // a one-byte frame with packet ID 0x05 instead of a handshake
		_ = cClient.SetReadDeadline(time.Now().Add(2 * time.Second))
		out, _ := io.ReadAll(cClient)
		_ = cClient.Close()
		<-done
		return string(out)
	}

	if out := sendGarbage("203.0.113.10"); !strings.Contains(out, "://") {
		t.Fatalf("expected a verify link for an ordinary client, got %q", out)
	}
	if out := sendGarbage("198.51.100.66"); strings.Contains(out, "://") {
		t.Fatalf("threat-blocked IP received a verify link: %q", out)
	}
	for i := 1; i <= 3; i++ {
		out := sendGarbage("203.0.113.20")
		if got := strings.Contains(out, "://"); got != (i <= mcCfg.RateLimit) {
			t.Fatalf("garbage connection %d from one IP: verify link = %v, want %v (rate limit %d)", i, got, i <= mcCfg.RateLimit, mcCfg.RateLimit)
		}
	}
}
