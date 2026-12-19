package releases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/dmitriy1ebedev/lane/releasegc"
	"github.com/dmitriy1ebedev/lane/transaction"
)

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func ticket(tx, snapshot string, now time.Time) transaction.RollbackTicket {
	return transaction.RollbackTicket{
		TxID:           tx,
		Deadline:       now.Add(5 * time.Minute),
		Armed:          true,
		Independent:    true,
		SnapshotDigest: snapshot,
	}
}

func TestAssessRejectsInvalidMetadata(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	valid := Metadata{ID: "r2", Version: "0.0.1", Digest: digest("r2")}
	for _, bad := range []Metadata{
		{Version: valid.Version, Digest: valid.Digest},
		{ID: valid.ID, Digest: valid.Digest},
		{ID: valid.ID, Version: valid.Version, Digest: "not-hex"},
	} {
		res, err := Assess(bad, Observed{}, transaction.RollbackTicket{}, now)
		if err == nil {
			t.Fatalf("expected error for %+v, got %+v", bad, res)
		}
		if res.Decision != "" {
			t.Fatalf("invalid metadata returned a decision: %+v", res)
		}
	}
}

func TestAssessReportsMissingEvidence(t *testing.T) {
	candidate := Metadata{ID: "r2", Version: "0.0.1", Digest: digest("r2"), TransactionID: "r2", RollbackDigest: digest("r1")}
	res, err := Assess(candidate, Observed{}, transaction.RollbackTicket{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != DecisionHold || res.Ready() {
		t.Fatalf("decision = %s, ready = %v", res.Decision, res.Ready())
	}
	for _, want := range []string{"assessment: no clock", "observation: no generation", "observation: no digest", "rollback: no ticket"} {
		found := false
		for _, u := range res.Unavailable {
			if u == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("unavailable %q missing from %v", want, res.Unavailable)
		}
	}
	if res.ActualMutation {
		t.Fatal("assessment must not mutate")
	}
}

func TestAssessInstallWithValidTicket(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	candidate := Metadata{ID: "r2", Version: "0.0.1", Digest: digest("r2"), Previous: "r1", TransactionID: "r2", RollbackDigest: digest("r1")}
	obs := Observed{Generation: "r2", Digest: digest("r2"), At: now}
	res, err := Assess(candidate, obs, ticket("r2", digest("r1"), now), now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ready() || res.Decision != DecisionInstall {
		t.Fatalf("assessment = %+v", res)
	}
	if !res.DigestOK || !res.TicketOK {
		t.Fatalf("evidence flags = %+v", res)
	}
}

func TestAssessHoldsOnBadEvidence(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	candidate := Metadata{ID: "r2", Version: "0.0.1", Digest: digest("r2"), TransactionID: "r2", RollbackDigest: digest("r1")}

	res, err := Assess(candidate, Observed{Generation: "r1", Digest: digest("r2")}, ticket("r2", digest("r1"), now), now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != DecisionHold || !strings.Contains(strings.Join(res.Reasons, " "), "generation mismatch") {
		t.Fatalf("generation mismatch = %+v", res)
	}

	res, err = Assess(candidate, Observed{Generation: "r2", Digest: digest("other")}, ticket("r2", digest("r1"), now), now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != DecisionHold || res.DigestOK {
		t.Fatalf("digest mismatch = %+v", res)
	}

	oldTicket := ticket("r2", digest("r1"), now.Add(-10*time.Minute))
	res, err = Assess(candidate, Observed{Generation: "r2", Digest: digest("r2")}, oldTicket, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != DecisionHold || res.TicketOK || len(res.Reasons) == 0 {
		t.Fatalf("expired ticket = %+v", res)
	}
	res, err = Assess(candidate, Observed{Generation: "r2", Digest: digest("r2"), At: now}, ticket("other", digest("r1"), now), now)
	if err != nil || res.Decision != DecisionHold || res.TicketOK {
		t.Fatalf("unrelated ticket = %+v, %v", res, err)
	}
}

func TestAssessCleanupProtectsGenerations(t *testing.T) {
	report := releasegc.Report{OK: true, DryRun: true, Entries: []releasegc.Entry{
		{Path: "releases/r1", Action: "keep"},
		{Path: "releases/r2", Action: "keep"},
		{Path: "releases/r3", Action: "delete"},
	}}
	ready := AssessCleanup([]string{"releases/r1", "releases/r2"}, report)
	if !ready.Ready || len(ready.Missing) != 0 || ready.ActualMutation {
		t.Fatalf("ready = %+v", ready)
	}

	missing := AssessCleanup([]string{"releases/r1", "other/r1"}, report)
	if missing.Ready || len(missing.Missing) != 1 || missing.Missing[0] != "other/r1" {
		t.Fatalf("missing = %+v", missing)
	}

	none := AssessCleanup(nil, report)
	if none.Ready || len(none.Unavailable) == 0 {
		t.Fatalf("empty protection = %+v", none)
	}

	failed := AssessCleanup([]string{"r1"}, releasegc.Report{OK: false, Entries: report.Entries})
	if failed.Ready || len(failed.Unavailable) == 0 {
		t.Fatalf("failed report = %+v", failed)
	}
}

func TestIsolatedInstallAndRollback(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(60, 0)
	dir := t.TempDir()
	store, err := OpenIsolatedStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	baseline := Metadata{ID: "r1", Version: "1", Digest: digest("baseline"), TransactionID: "seed", RollbackDigest: digest("empty")}
	candidate := Metadata{ID: "r2", Version: "2", Digest: digest("candidate"), TransactionID: "upgrade", RollbackDigest: baseline.Digest, Previous: baseline.ID}
	observation := Observed{Generation: candidate.ID, Digest: candidate.Digest, At: now}
	armed := ticket(candidate.TransactionID, baseline.Digest, now)
	assertActive := func(want Metadata, artifact string) {
		t.Helper()
		got, data, err := store.Active()
		if err != nil || got != want || string(data) != artifact {
			t.Fatalf("active = %+v, %q, %v", got, data, err)
		}
	}
	if err := store.Seed(ctx, baseline, []byte("baseline")); err != nil {
		t.Fatal(err)
	}
	if err := store.Install(ctx, candidate, []byte("wrong"), observation, armed, now); err == nil {
		t.Fatal("wrong artifact accepted")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := store.Install(canceled, candidate, []byte("candidate"), observation, armed, now); err == nil {
		t.Fatal("canceled installation accepted")
	}
	assertActive(baseline, "baseline")
	if err := store.Install(ctx, candidate, []byte("candidate"), observation, armed, now); err != nil {
		t.Fatal(err)
	}
	assertActive(candidate, "candidate")

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenIsolatedStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	store = reopened
	assertActive(candidate, "candidate")
	if err := store.Rollback(ctx, "another-transaction", now); err == nil {
		t.Fatal("unrelated rollback accepted")
	}
	if err := store.Rollback(ctx, "upgrade", armed.Deadline); err == nil {
		t.Fatal("expired rollback accepted")
	}
	assertActive(candidate, "candidate")
	if err := store.Rollback(ctx, "upgrade", now); err != nil {
		t.Fatal(err)
	}
	assertActive(baseline, "baseline")
	if err := store.Rollback(ctx, "upgrade", now); err == nil {
		t.Fatal("rollback was reusable")
	}
}
