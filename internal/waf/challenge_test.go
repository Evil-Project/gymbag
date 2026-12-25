package waf

import (
	"context"
	"testing"

	"gymbag/internal/store"
)

// Return the same snapshot to both verifiers to force the interleaving where
// they both finish reading before the first consumes the challenge.
type staleChallengeStore struct {
	store.ChallengeStore
	snapshot *store.ChallengeRecord
}

func (s staleChallengeStore) GetChallenge(context.Context, string) (*store.ChallengeRecord, error) {
	return s.snapshot, nil
}

func TestVerifyRequiresSuccessfulConsumption(t *testing.T) {
	ctx := t.Context()
	mem := store.NewMemoryStore()
	const host, ip = "app.example.com", "192.0.2.5"
	rec := store.ChallengeRecord{Host: host, ClientIP: ip, Difficulty: 1}
	sub := Submission{ChallengeID: "same-proof", Verified: true}
	for !Accepts(sub.ChallengeID, sub.Nonce, rec.Difficulty) {
		sub.Nonce++
	}
	if err := mem.SaveChallenge(ctx, sub.ChallengeID, rec, 60); err != nil {
		t.Fatal(err)
	}
	svc := NewChallengeService(staleChallengeStore{mem, &rec}, 1, 60)
	for _, want := range []bool{true, false} {
		if ok, err := svc.Verify(ctx, host, ip, sub); err != nil || ok != want {
			t.Fatalf("Verify = %v, %v, want %v", ok, err, want)
		}
	}
}

func TestFailedAttemptsBurnChallenge(t *testing.T) {
	mem := store.NewMemoryStore()
	svc := NewChallengeService(mem, 1, 60)
	ctx := t.Context()
	id, _, err := svc.Issue(ctx, "site", "192.0.2.1", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= MaxChallengeAttempts; attempt++ {
		if ok, err := svc.Verify(ctx, "site", "192.0.2.1", Submission{ChallengeID: id}); err != nil || ok {
			t.Fatalf("failed attempt = %v, %v", ok, err)
		}
		rec, err := mem.GetChallenge(ctx, id)
		if err != nil || (attempt < MaxChallengeAttempts && (rec == nil || rec.Attempts != attempt)) || (attempt == MaxChallengeAttempts && rec != nil) {
			t.Fatalf("after attempt %d: record %v, %v", attempt, rec, err)
		}
	}
}
