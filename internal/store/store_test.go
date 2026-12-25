package store

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMemoryStoreChallengeAndRateWindow(t *testing.T) {
	now := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
	ms := NewMemoryStoreWithClock(func() time.Time { return now })
	ctx := context.Background()

	rec := ChallengeRecord{ClientIP: "203.0.113.1", Host: "example.com", Difficulty: 4, Attempts: 0}
	if err := ms.SaveChallenge(ctx, "c1", rec, 60); err != nil {
		t.Fatal(err)
	}
	got, err := ms.GetChallenge(ctx, "c1")
	if err != nil || got == nil || got.ClientIP != "203.0.113.1" || got.Attempts != 0 {
		t.Fatalf("got = %+v, err = %v", got, err)
	}

	// Update attempts while preserving original TTL (ttlSeconds = 0)
	now = now.Add(20 * time.Second)
	if err := ms.SaveChallenge(ctx, "c1", rec.Failed(), 0); err != nil {
		t.Fatal(err)
	}
	got, _ = ms.GetChallenge(ctx, "c1")
	if got == nil || got.Attempts != 1 {
		t.Fatalf("expected attempts=1, got %+v", got)
	}

	// Advance past original 60s TTL
	now = now.Add(41 * time.Second)
	got, _ = ms.GetChallenge(ctx, "c1")
	if got != nil {
		t.Fatalf("expected expired nil challenge, got %+v", got)
	}

	// Rate window check
	c1, _ := ms.Increment(ctx, "ip:example.com:1.2.3.4", 60)
	c2, _ := ms.Increment(ctx, "ip:example.com:1.2.3.4", 60)
	if c1 != 1 || c2 != 2 {
		t.Fatalf("counts = (%d, %d), want (1, 2)", c1, c2)
	}
	now = now.Add(61 * time.Second)
	c3, _ := ms.Increment(ctx, "ip:example.com:1.2.3.4", 60)
	if c3 != 1 {
		t.Fatalf("after window expiry count = %d, want 1", c3)
	}
}

// miniRedisServer is a lightweight in-process RESP2 server over net.Pipe for testing RedisStore.
type miniRedisServer struct {
	mu   sync.Mutex
	kv   map[string]string
	ttls map[string]int
}

func startMiniRedis(t *testing.T) *miniRedisServer {
	t.Helper()
	return &miniRedisServer{
		kv:   make(map[string]string),
		ttls: make(map[string]int),
	}
}

func (s *miniRedisServer) dial(_ context.Context, _, _ string) (net.Conn, error) {
	clientConn, serverConn := net.Pipe()
	go s.handleConn(serverConn)
	return clientConn, nil
}

func (s *miniRedisServer) handleConn(conn net.Conn) {
	defer conn.Close()
	rd := bufio.NewReader(conn)
	for {
		raw, err := readRESP(rd)
		if err != nil {
			return
		}
		arr, ok := raw.([]any)
		if !ok || len(arr) == 0 {
			return
		}
		args := make([]string, len(arr))
		for i, v := range arr {
			args[i], _ = v.(string)
		}
		cmd := strings.ToUpper(args[0])
		s.mu.Lock()
		switch cmd {
		case "PING":
			_, _ = io.WriteString(conn, "+PONG\r\n")
		case "SET":
			key, val := args[1], args[2]
			if len(args) == 5 && args[3] == "XX" && args[4] == "KEEPTTL" {
				if _, exists := s.kv[key]; !exists {
					_, _ = io.WriteString(conn, "$-1\r\n")
					break
				}
			}
			s.kv[key] = val
			if len(args) >= 5 && strings.EqualFold(args[3], "EX") {
				ttl, _ := strconv.Atoi(args[4])
				s.ttls[key] = ttl
			}
			_, _ = io.WriteString(conn, "+OK\r\n")
		case "GET":
			val, exists := s.kv[args[1]]
			if !exists {
				_, _ = io.WriteString(conn, "$-1\r\n")
			} else {
				_, _ = io.WriteString(conn, fmt.Sprintf("$%d\r\n%s\r\n", len(val), val))
			}
		case "TTL":
			ttl, exists := s.ttls[args[1]]
			_, keyExists := s.kv[args[1]]
			if !exists && keyExists {
				_, _ = io.WriteString(conn, ":-1\r\n")
			} else if !exists {
				_, _ = io.WriteString(conn, ":-2\r\n")
			} else {
				_, _ = io.WriteString(conn, fmt.Sprintf(":%d\r\n", ttl))
			}
		case "DEL":
			if _, exists := s.kv[args[1]]; !exists {
				_, _ = io.WriteString(conn, ":0\r\n")
				break
			}
			delete(s.kv, args[1])
			delete(s.ttls, args[1])
			_, _ = io.WriteString(conn, ":1\r\n")
		case "INCR":
			cur, _ := strconv.Atoi(s.kv[args[1]])
			cur++
			s.kv[args[1]] = strconv.Itoa(cur)
			_, _ = io.WriteString(conn, fmt.Sprintf(":%d\r\n", cur))
		case "EXPIRE":
			ttl, _ := strconv.Atoi(args[2])
			s.ttls[args[1]] = ttl
			_, _ = io.WriteString(conn, ":1\r\n")
		default:
			_, _ = io.WriteString(conn, "-ERR unknown command\r\n")
		}
		s.mu.Unlock()
	}
}

func TestRedisStoreAndFallback(t *testing.T) {
	srv := startMiniRedis(t)
	ctx := context.Background()

	rs, err := NewRedisStoreWithDialer(ctx, "redis://127.0.0.1:6379/0", srv.dial)
	if err != nil {
		t.Fatalf("NewRedisStore failed: %v", err)
	}
	defer rs.Close()

	rec := ChallengeRecord{ClientIP: "198.51.100.2", Host: "app.example.com", Difficulty: 3, Attempts: 0}
	if err := rs.SaveChallenge(ctx, "chal-redis", rec, 120); err != nil {
		t.Fatal(err)
	}
	if err := rs.SaveChallenge(ctx, "chal-redis", rec.Failed(), 0); err != nil {
		t.Fatal(err)
	}
	got, err := rs.GetChallenge(ctx, "chal-redis")
	if err != nil || got == nil || got.Attempts != 1 || got.Host != "app.example.com" {
		t.Fatalf("GetChallenge = %+v, err = %v", got, err)
	}
	if ok, err := rs.ConsumeChallenge(ctx, "chal-redis"); err != nil || !ok {
		t.Fatalf("consume = %v, %v", ok, err)
	}
	got, _ = rs.GetChallenge(ctx, "chal-redis")
	if got != nil {
		t.Fatalf("expected deleted challenge, got %+v", got)
	}

	n1, err := rs.Increment(ctx, "ip:app.example.com:198.51.100.2", 60)
	if err != nil || n1 != 1 {
		t.Fatalf("Increment 1 = %d, %v", n1, err)
	}
	n2, err := rs.Increment(ctx, "ip:app.example.com:198.51.100.2", 60)
	if err != nil || n2 != 2 {
		t.Fatalf("Increment 2 = %d, %v", n2, err)
	}

	// Open fallback when Redis is unreachable
	fallback := Open(ctx, "redis://127.0.0.1:1/0", nil)
	defer fallback.Close()
	if c, err := fallback.Increment(ctx, "k", 10); err != nil || c != 1 {
		t.Fatalf("fallback Increment = %d, %v", c, err)
	}
}

func TestGateStoreMemoryAndRedis(t *testing.T) {
	now := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	ms := NewMemoryStoreWithClock(func() time.Time { return now })
	ctx := context.Background()

	ticket := GateTicket{
		Service:    "minecraft",
		ClientIP:   "203.0.113.10",
		Username:   "Steve",
		Difficulty: 4,
		ClearTTL:   3600,
	}
	if err := ms.SaveGateTicket(ctx, "tok-1", ticket, 300); err != nil {
		t.Fatal(err)
	}
	gotTicket, err := ms.GetGateTicket(ctx, "tok-1")
	if err != nil || gotTicket == nil || gotTicket.Username != "Steve" || gotTicket.Service != "minecraft" {
		t.Fatalf("GetGateTicket = %+v, err = %v", gotTicket, err)
	}

	now = now.Add(301 * time.Second)
	if expired, err := ms.GetGateTicket(ctx, "tok-1"); err != nil || expired != nil {
		t.Fatalf("expected expired ticket to be nil, got %+v, err=%v", expired, err)
	}

	if err := ms.SaveGateTicket(ctx, "tok-2", ticket, 300); err != nil {
		t.Fatal(err)
	}
	if ok, err := ms.ConsumeGateTicket(ctx, "tok-2"); err != nil || !ok {
		t.Fatalf("consume = %v, %v", ok, err)
	}
	if deleted, _ := ms.GetGateTicket(ctx, "tok-2"); deleted != nil {
		t.Fatalf("expected deleted ticket, got %+v", deleted)
	}

	if err := ms.SaveClearance(ctx, "ssh", "203.0.113.10", 60); err != nil {
		t.Fatal(err)
	}
	exp, ok, err := ms.IsCleared(ctx, "ssh", "203.0.113.10")
	if err != nil || !ok || exp <= now.Unix() {
		t.Fatalf("IsCleared = (%d, %v, %v), want cleared", exp, ok, err)
	}
	if _, mcOK, _ := ms.IsCleared(ctx, "minecraft", "203.0.113.10"); mcOK {
		t.Fatal("clearance must be scoped per service")
	}

	now = now.Add(60 * time.Second)
	if _, ok, _ := ms.IsCleared(ctx, "ssh", "203.0.113.10"); ok {
		t.Fatal("expected clearance to expire")
	}

	// Redis GateStore test
	srv := startMiniRedis(t)
	rs, err := NewRedisStoreWithDialer(ctx, "redis://127.0.0.1:6379/0", srv.dial)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()

	if err := rs.SaveGateTicket(ctx, "rtok", ticket, 120); err != nil {
		t.Fatal(err)
	}
	gotRedisTicket, err := rs.GetGateTicket(ctx, "rtok")
	if err != nil || gotRedisTicket == nil || gotRedisTicket.ClientIP != "203.0.113.10" {
		t.Fatalf("Redis GetGateTicket = %+v, err = %v", gotRedisTicket, err)
	}
	if ok, err := rs.ConsumeGateTicket(ctx, "rtok"); err != nil || !ok {
		t.Fatalf("consume = %v, %v", ok, err)
	}
	if gotAfter, _ := rs.GetGateTicket(ctx, "rtok"); gotAfter != nil {
		t.Fatalf("expected deleted Redis ticket, got %+v", gotAfter)
	}

	if err := rs.SaveClearance(ctx, "minecraft", "203.0.113.10", 300); err != nil {
		t.Fatal(err)
	}
	rExp, rOK, err := rs.IsCleared(ctx, "minecraft", "203.0.113.10")
	if err != nil || !rOK || rExp <= time.Now().Unix() {
		t.Fatalf("Redis IsCleared = (%d, %v, %v), want cleared", rExp, rOK, err)
	}
}

// A flood of new challenges or gate tickets must not grow the in-memory maps without bound.
func TestMemoryStoreBoundsChallengesAndTickets(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryStore()
	m.maxChallenges, m.maxTickets = 64, 32
	saveChallenge := func(id string, attempts, ttl int) {
		t.Helper()
		if err := m.SaveChallenge(ctx, id, ChallengeRecord{ClientIP: "203.0.113.7", Difficulty: 4, Attempts: attempts}, ttl); err != nil {
			t.Fatal(err)
		}
	}

	// Fill the challenge map exactly to its limit; updating an existing entry then must not evict anything.
	for i := 0; i < 64; i++ {
		saveChallenge(fmt.Sprintf("chal-%d", i), 0, 300)
	}
	if n := len(m.challenges); n != 64 {
		t.Fatalf("challenge map holds %d entries after 64 saves, want 64", n)
	}
	saveChallenge("chal-7", 1, 0)
	if n := len(m.challenges); n != 64 {
		t.Fatalf("updating an existing challenge in a full map changed its size to %d", n)
	}
	for i := 0; i < 64; i++ {
		if rec, _ := m.GetChallenge(ctx, fmt.Sprintf("chal-%d", i)); rec == nil {
			t.Fatalf("updating an existing challenge evicted chal-%d", i)
		}
	}

	// Flood both maps with new keys.
	for i := 64; i < 1000; i++ {
		saveChallenge(fmt.Sprintf("chal-%d", i), 0, 300)
		if err := m.SaveGateTicket(ctx, fmt.Sprintf("tok-%d", i), GateTicket{Service: "ssh", ClientIP: "203.0.113.7"}, 300); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(m.challenges); n > 64 {
		t.Fatalf("challenge map holds %d entries, want at most 64", n)
	}
	if n := len(m.tickets); n > 32 {
		t.Fatalf("ticket map holds %d entries, want at most 32", n)
	}
	if rec, _ := m.GetChallenge(ctx, "chal-999"); rec == nil {
		t.Fatal("the newest challenge was evicted")
	}
	if tk, _ := m.GetGateTicket(ctx, "tok-999"); tk == nil {
		t.Fatal("the newest ticket was evicted")
	}
}

// A rate-limit key whose EXPIRE was lost must not rate limit its client forever.
func TestRedisIncrementRepairsKeyWithoutExpiry(t *testing.T) {
	srv := startMiniRedis(t)
	ctx := context.Background()
	rs, err := NewRedisStoreWithDialer(ctx, "redis://127.0.0.1:6379/0", srv.dial)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()

	key := "gymbag:rate:ip:app.example.com:198.51.100.9"
	srv.mu.Lock()
	srv.kv[key] = "63" // counted past 1 without the EXPIRE ever landing
	srv.mu.Unlock()
	if n, err := rs.Increment(ctx, "ip:app.example.com:198.51.100.9", 60); err != nil || n != 64 {
		t.Fatalf("Increment = %d, %v", n, err)
	}
	srv.mu.Lock()
	ttl, ok := srv.ttls[key]
	srv.mu.Unlock()
	if !ok || ttl != 60 {
		t.Fatalf("expected the missing expiry to be repaired to 60s, got %d (set=%v)", ttl, ok)
	}
}

// The error for a redis_url that doesn't parse is logged, so it must not quote the URL and its password.
func TestUnparseableRedisURLErrorHidesThePassword(t *testing.T) {
	_, err := NewRedisStore(context.Background(), "redis://:secret%zz@localhost:6379")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("NewRedisStore error = %v, want one without the password", err)
	}
}

// Simulate two verifiers reading a record before either removes it. Only the
// first may grant clearance, even when the other runs on a different replica.
func TestSingleUseRecords(t *testing.T) {
	ctx := t.Context()
	type records interface {
		ChallengeStore
		GateStore
	}
	check := func(t *testing.T, a, b records) {
		t.Helper()
		rec := ChallengeRecord{ClientIP: "192.0.2.7", Difficulty: 2}
		if err := a.SaveChallenge(ctx, "proof", rec, 60); err != nil {
			t.Fatal(err)
		}
		if got, err := b.GetChallenge(ctx, "proof"); err != nil || got == nil || *got != rec {
			t.Fatalf("shared record = %v, %v", got, err)
		}
		if ok, err := a.ConsumeChallenge(ctx, "proof"); err != nil || !ok {
			t.Fatalf("first consumption = %v, %v", ok, err)
		}
		if err := b.SaveChallenge(ctx, "proof", rec.Failed(), 0); err != nil {
			t.Fatal(err)
		}
		if ok, err := b.ConsumeChallenge(ctx, "proof"); err != nil || ok {
			t.Fatalf("stale attempt revived proof = %v, %v", ok, err)
		}
		if err := a.SaveGateTicket(ctx, "ticket", GateTicket{Service: "ssh", ClientIP: rec.ClientIP}, 60); err != nil {
			t.Fatal(err)
		}
		if ok, err := b.ConsumeGateTicket(ctx, "ticket"); err != nil || !ok {
			t.Fatalf("first ticket consumption = %v, %v", ok, err)
		}
		if ok, err := a.ConsumeGateTicket(ctx, "ticket"); err != nil || ok {
			t.Fatalf("ticket replay = %v, %v", ok, err)
		}
	}
	t.Run("memory", func(t *testing.T) {
		m := NewMemoryStore()
		check(t, m, m)
	})
	t.Run("redis", func(t *testing.T) {
		srv := startMiniRedis(t)
		replica := func() *RedisStore {
			rs, err := NewRedisStoreWithDialer(ctx, "redis://localhost", srv.dial)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = rs.Close() })
			return rs
		}
		check(t, replica(), replica())
	})
}

func TestConsumeAfterExpiry(t *testing.T) {
	now := time.Now()
	m := NewMemoryStoreWithClock(func() time.Time { return now })
	ctx := t.Context()
	if err := m.SaveGateTicket(ctx, "ticket", GateTicket{}, 1); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveChallenge(ctx, "proof", ChallengeRecord{}, 1); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if ok, err := m.ConsumeGateTicket(ctx, "ticket"); ok || err != nil {
		t.Fatalf("expired ticket = %v, %v", ok, err)
	}
	if ok, err := m.ConsumeChallenge(ctx, "proof"); ok || err != nil {
		t.Fatalf("expired proof = %v, %v", ok, err)
	}
}
