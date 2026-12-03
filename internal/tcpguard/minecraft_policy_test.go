package tcpguard

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gymbag/internal/config"
	"gymbag/internal/store"
	"gymbag/internal/waf"
)

// countingGateStore counts stored gate tickets so tests can tell whether a connection created one.
type countingGateStore struct {
	store.GateStore
	saved atomic.Int32
}

func (c *countingGateStore) SaveGateTicket(ctx context.Context, token string, ticket store.GateTicket, ttlSeconds int) error {
	c.saved.Add(1)
	return c.GateStore.SaveGateTicket(ctx, token, ticket, ttlSeconds)
}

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

	gates := &countingGateStore{GateStore: st}
	proxy := NewMinecraftProxy(mcCfg, config.VerifyServerConfig{}, nil, "block", st, gates, intelStub, "203.0.113.200", nil)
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
	// One ticket per link sent: the ordinary client and the two connections within the rate limit. The blocked
	// and the rate-limited connections must not store one.
	if n := gates.saved.Load(); n != 3 {
		t.Fatalf("%d gate tickets stored, want 3 (one per verify link sent)", n)
	}
}

// An IP on a blocklist stays blocked even if it holds a clearance; only an explicit allow rule lets it through.
func TestClearanceNeverOutranksThreatBlock(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemoryStore()
	intelStub := &stubIntel{threat: map[string]bool{"198.51.100.66": true}}
	pol := ServicePolicy{Protect: true, VerifyLevel: config.VerifyLevelAlways}
	for _, ip := range []string{"198.51.100.66", "203.0.113.10"} {
		if err := st.SaveClearance(ctx, "ssh", ip, 3600); err != nil {
			t.Fatal(err)
		}
	}
	threat := ConnInfo{Service: "ssh", ClientIP: "198.51.100.66"}

	eng := NewPolicyEngine("ssh", pol, nil, nil, st, intelStub, "block")
	if allowed, decided, _ := eng.IsFastAllow(ctx, threat.ClientIP); allowed && decided {
		t.Fatal("fast path relayed a cleared IP that threat intel blocks")
	}
	if d := eng.Evaluate(ctx, threat); d.Action != waf.ActionDeny {
		t.Fatalf("cleared, blocked threat IP got %+v, want deny", d)
	}
	if allowed, decided, _ := eng.IsFastAllow(ctx, "203.0.113.10"); !allowed || !decided {
		t.Fatal("fast path no longer relays an ordinary cleared IP")
	}

	verifyRule := []config.CustomRule{{Action: config.RuleActionVerify, IPs: []string{"198.51.100.0/24"}}}
	if d := NewPolicyEngine("ssh", pol, verifyRule, nil, st, intelStub, "block").Evaluate(ctx, threat); d.Action != waf.ActionDeny {
		t.Fatalf("custom verify rule let a cleared, blocked threat IP through: %+v", d)
	}
	allowRule := []config.CustomRule{{Action: config.RuleActionAllow, IPs: []string{"198.51.100.66"}}}
	if d := NewPolicyEngine("ssh", pol, allowRule, nil, st, intelStub, "block").Evaluate(ctx, threat); d.Action != waf.ActionAllow {
		t.Fatalf("explicit allow rule no longer wins over threat intel: %+v", d)
	}
	if allowed, decided, _ := NewPolicyEngine("ssh", pol, nil, nil, st, intelStub, "verify").IsFastAllow(ctx, threat.ClientIP); !allowed || !decided {
		t.Fatal("in verify mode a clearance should satisfy the threat check")
	}
}
