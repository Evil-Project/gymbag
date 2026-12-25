package store

import (
	"context"
	"sync"
	"time"
)

type challengeEntry struct {
	record    ChallengeRecord
	expiresAt time.Time
}

type ticketEntry struct {
	ticket    GateTicket
	expiresAt time.Time
}

type windowEntry struct {
	startedAt time.Time
	count     int
	window    time.Duration
}

const rateShardCount = 64

// Size bounds for the in-memory challenge and gate-ticket maps, so a flood of challenge requests or verification
// attempts cannot grow memory without limit. They sit far above legitimate needs: with the default 300 s TTL,
// 1<<18 challenges is a sustained ~870 new challenges per second.
const (
	defaultMaxChallenges  = 1 << 18
	defaultMaxGateTickets = 1 << 16
)

type rateShard struct {
	mu      sync.Mutex
	windows map[string]windowEntry
	ops     uint64
	_       [40]byte // prevent false sharing across CPU cache lines
}

// MemoryStore is a concurrency-safe, sharded in-memory implementation of Store.
type MemoryStore struct {
	chalMu     sync.Mutex
	challenges map[string]challengeEntry
	chalOps    uint64

	gateMu     sync.Mutex
	tickets    map[string]ticketEntry
	clearances map[string]int64
	gateOps    uint64

	shards [rateShardCount]rateShard
	now    func() time.Time

	maxChallenges int
	maxTickets    int
}

// NewMemoryStore creates a new in-memory Store using the system clock.
func NewMemoryStore() *MemoryStore {
	return NewMemoryStoreWithClock(time.Now)
}

// NewMemoryStoreWithClock creates a MemoryStore with a custom clock function for testing.
func NewMemoryStoreWithClock(clock func() time.Time) *MemoryStore {
	m := &MemoryStore{
		challenges:    make(map[string]challengeEntry),
		tickets:       make(map[string]ticketEntry),
		clearances:    make(map[string]int64),
		now:           clock,
		maxChallenges: defaultMaxChallenges,
		maxTickets:    defaultMaxGateTickets,
	}
	for i := range m.shards {
		m.shards[i].windows = make(map[string]windowEntry)
	}
	return m
}

// SaveChallenge issues a challenge or updates a live record without extending its lifetime.
func (m *MemoryStore) SaveChallenge(_ context.Context, challengeID string, record ChallengeRecord, ttlSeconds int) error {
	m.chalMu.Lock()
	defer m.chalMu.Unlock()

	now := m.now()
	m.maybeSweepChallengesLocked(now)
	cur, exists := m.challenges[challengeID]
	if ttlSeconds <= 0 {
		// A delayed failed attempt must never recreate a consumed or expired challenge.
		if !exists || !cur.expiresAt.After(now) {
			return nil
		}
	} else {
		if !exists {
			makeRoom(m.challenges, m.maxChallenges, func(e challengeEntry) bool { return !e.expiresAt.After(now) })
		}
		cur.expiresAt = now.Add(time.Duration(ttlSeconds) * time.Second)
	}
	cur.record = record
	m.challenges[challengeID] = cur
	return nil
}

// GetChallenge returns a copy of a live challenge, or nil if absent.
func (m *MemoryStore) GetChallenge(_ context.Context, challengeID string) (*ChallengeRecord, error) {
	m.chalMu.Lock()
	defer m.chalMu.Unlock()

	cur, ok := m.challenges[challengeID]
	if !ok {
		return nil, nil
	}
	if !cur.expiresAt.After(m.now()) {
		delete(m.challenges, challengeID)
		return nil, nil
	}
	rec := cur.record
	return &rec, nil
}

// ConsumeChallenge removes a challenge and reports whether it was still valid.
func (m *MemoryStore) ConsumeChallenge(_ context.Context, challengeID string) (bool, error) {
	m.chalMu.Lock()
	defer m.chalMu.Unlock()
	cur, ok := m.challenges[challengeID]
	delete(m.challenges, challengeID)
	return ok && cur.expiresAt.After(m.now()), nil
}

// SaveGateTicket stores a short-lived verification ticket for SSH or Minecraft clients.
func (m *MemoryStore) SaveGateTicket(_ context.Context, token string, ticket GateTicket, ttlSeconds int) error {
	if ttlSeconds <= 0 {
		ttlSeconds = 300
	}
	m.gateMu.Lock()
	defer m.gateMu.Unlock()

	now := m.now()
	m.maybeSweepGateLocked(now)
	if _, exists := m.tickets[token]; !exists {
		makeRoom(m.tickets, m.maxTickets, func(e ticketEntry) bool { return !e.expiresAt.After(now) })
	}
	m.tickets[token] = ticketEntry{
		ticket:    ticket,
		expiresAt: now.Add(time.Duration(ttlSeconds) * time.Second),
	}
	return nil
}

// GetGateTicket retrieves an active GateTicket by token, returning nil if missing or expired.
func (m *MemoryStore) GetGateTicket(_ context.Context, token string) (*GateTicket, error) {
	m.gateMu.Lock()
	defer m.gateMu.Unlock()

	cur, ok := m.tickets[token]
	if !ok {
		return nil, nil
	}
	if !cur.expiresAt.After(m.now()) {
		delete(m.tickets, token)
		return nil, nil
	}
	t := cur.ticket
	return &t, nil
}

// ConsumeGateTicket removes a ticket and reports whether it was still valid.
func (m *MemoryStore) ConsumeGateTicket(_ context.Context, token string) (bool, error) {
	m.gateMu.Lock()
	defer m.gateMu.Unlock()
	cur, ok := m.tickets[token]
	delete(m.tickets, token)
	return ok && cur.expiresAt.After(m.now()), nil
}

// SaveClearance marks (service, clientIP) as cleared for ttlSeconds.
func (m *MemoryStore) SaveClearance(_ context.Context, service, clientIP string, ttlSeconds int) error {
	if ttlSeconds <= 0 {
		ttlSeconds = 86400
	}
	m.gateMu.Lock()
	defer m.gateMu.Unlock()

	now := m.now()
	m.maybeSweepGateLocked(now)
	m.clearances[clearanceKey(service, clientIP)] = now.Add(time.Duration(ttlSeconds) * time.Second).Unix()
	return nil
}

// IsCleared reports whether (service, clientIP) currently holds an active clearance and its expiry Unix timestamp.
func (m *MemoryStore) IsCleared(_ context.Context, service, clientIP string) (int64, bool, error) {
	m.gateMu.Lock()
	defer m.gateMu.Unlock()

	key := clearanceKey(service, clientIP)
	exp, ok := m.clearances[key]
	if !ok {
		return 0, false, nil
	}
	if exp <= m.now().Unix() {
		delete(m.clearances, key)
		return 0, false, nil
	}
	return exp, true, nil
}

func (m *MemoryStore) maybeSweepGateLocked(now time.Time) {
	m.gateOps++
	if m.gateOps&255 != 0 {
		return
	}
	for k, v := range m.tickets {
		if !v.expiresAt.After(now) {
			delete(m.tickets, k)
		}
	}
	nowUnix := now.Unix()
	for k, exp := range m.clearances {
		if exp <= nowUnix {
			delete(m.clearances, k)
		}
	}
}

func clearanceKey(service, clientIP string) string {
	return service + "|" + clientIP
}

func (m *MemoryStore) Increment(_ context.Context, key string, windowSeconds int) (int, error) {
	shard := &m.shards[fnv1a64(key)&(rateShardCount-1)]
	now := m.now()
	win := time.Duration(windowSeconds) * time.Second

	shard.mu.Lock()
	shard.ops++
	if shard.ops&255 == 0 {
		for k, v := range shard.windows {
			if now.Sub(v.startedAt) >= v.window {
				delete(shard.windows, k)
			}
		}
	}

	cur, ok := shard.windows[key]
	if !ok || now.Sub(cur.startedAt) >= win {
		cur = windowEntry{startedAt: now, count: 1, window: win}
	} else {
		cur.count++
		cur.window = win
	}
	shard.windows[key] = cur
	count := cur.count
	shard.mu.Unlock()
	return count, nil
}

func (m *MemoryStore) Close() error {
	return nil
}

// makeRoom keeps m below limit entries before a new key is added. It drops expired entries first and, if the map
// is still full, evicts an arbitrary eighth of the rest (Go randomizes map iteration order). A flood therefore
// cannot grow memory without bound, and a legitimate user whose entry was evicted just gets a new challenge.
func makeRoom[V any](m map[string]V, limit int, expired func(V) bool) {
	if limit <= 0 || len(m) < limit {
		return
	}
	for k, v := range m {
		if expired(v) {
			delete(m, k)
		}
	}
	target := limit - limit/8
	for k := range m {
		if len(m) < target {
			break
		}
		delete(m, k)
	}
}

func (m *MemoryStore) maybeSweepChallengesLocked(now time.Time) {
	m.chalOps++
	if m.chalOps&255 != 0 {
		return
	}
	for k, v := range m.challenges {
		if !v.expiresAt.After(now) {
			delete(m.challenges, k)
		}
	}
}

func fnv1a64(s string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime64
	}
	return h
}
