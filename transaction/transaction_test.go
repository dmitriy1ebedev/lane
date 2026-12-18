package transaction

import (
	"testing"
	"time"
)

func TestPlanValidation(t *testing.T) {
	now := time.Now().UTC().Add(time.Hour)
	good := Plan{ID: "plan-1", Before: "old", After: "new", Deadline: now, State: Prepared}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, plan := range map[string]Plan{
		"missing id":     {Before: "old", After: "new", Deadline: now, State: Prepared},
		"missing after":  {ID: "plan-1", Before: "old", Deadline: now, State: Prepared},
		"missing window": {ID: "plan-1", Before: "old", After: "new", State: Prepared},
		"bad state":      {ID: "plan-1", Before: "old", After: "new", Deadline: now, State: State("OTHER")},
	} {
		if err := plan.Validate(); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestIdempotencyReplayAndConflict(t *testing.T) {
	index := NewIdempotencyIndex()
	first, replay, err := index.Remember("key-1", "digest-1", "tx-1", Prepared)
	if replay || err != nil {
		t.Fatal(replay, err)
	}
	again, replay, err := index.Remember("key-1", "digest-1", "tx-1", Prepared)
	if err != nil || !replay || again != first {
		t.Fatal("exact replay not recognized")
	}
	if _, _, err := index.Remember("key-1", "digest-2", "tx-1", Prepared); err == nil {
		t.Fatal("digest conflict accepted")
	}
	if _, _, err := index.Remember("key-1", "digest-1", "tx-2", Prepared); err == nil {
		t.Fatal("transaction conflict accepted")
	}
	if got, ok := index.Get("key-1"); !ok || got != first {
		t.Fatal("stored record changed")
	}
	if _, ok := NewIdempotencyIndex().Get("missing"); ok {
		t.Fatal("empty index returned a record")
	}
}

func TestJournalChainAndTampering(t *testing.T) {
	now := time.Now().UTC()
	events, err := AppendEvent(nil, "tx-1", "PREPARED", now)
	if err != nil {
		t.Fatal(err)
	}
	events, err = AppendEvent(events, "tx-1", "ARMED", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyJournal(events); err != nil {
		t.Fatal(err)
	}
	events[0].Kind = "COMMITTED"
	if err := VerifyJournal(events); err == nil {
		t.Fatal("tampering accepted")
	}
	if _, err := AppendEvent(events, "tx-2", "ARMED", now); err == nil {
		t.Fatal("mixed transactions accepted")
	}
}

func TestPreflightFailClosed(t *testing.T) {
	report, err := Preflight([]PreflightCheck{
		{Name: "snapshot", Passed: true, Evidence: "ok", Required: true},
		{Name: "rescue", Required: true},
	})
	if err != nil || report.Ready || len(report.Unknown) != 1 {
		t.Fatal(report, err)
	}
	report, err = Preflight([]PreflightCheck{{Name: "snapshot", Passed: true, Evidence: "ok", Required: true}})
	if err != nil || !report.Ready {
		t.Fatal(report, err)
	}
	if _, err := Preflight([]PreflightCheck{{Name: "duplicate"}, {Name: "duplicate"}}); err == nil {
		t.Fatal("duplicate accepted")
	}
	if report, err := Preflight(nil); err != nil || report.Ready {
		t.Fatal("empty checks accepted", report, err)
	}
}

func TestRollbackTicketFailClosed(t *testing.T) {
	now := time.Now().UTC()
	ticket := RollbackTicket{
		TxID:           "tx-1",
		Deadline:       now.Add(time.Minute),
		Armed:          true,
		Independent:    true,
		SnapshotDigest: "digest-1",
	}
	if err := ticket.CanApply(now); err != nil {
		t.Fatal(err)
	}
	if _, err := ticket.Disarm(false, now); err == nil {
		t.Fatal("disarmed without verification")
	}
	closed, err := ticket.Disarm(true, now)
	if err != nil || !closed.Disarmed || closed.Armed {
		t.Fatal(closed, err)
	}
	if err := closed.CanApply(now); err == nil {
		t.Fatal("disarmed ticket still applies")
	}
	if err := ticket.CanApply(now.Add(time.Hour)); err == nil {
		t.Fatal("expired ticket still applies")
	}
}

func TestReconcileFailClosed(t *testing.T) {
	now := time.Now().UTC()
	ticket := RollbackTicket{Armed: true, Independent: true, SnapshotDigest: "digest", Deadline: now.Add(time.Minute)}
	if Reconcile(ObservedOld, ticket, true, now) != KeepOld {
		t.Fatal("old state not kept")
	}
	if Reconcile(ObservedNew, ticket, false, now) != Hold {
		t.Fatal("unconfirmed result promoted")
	}
	if Reconcile(ObservedNew, ticket, true, now) != VerifyNew {
		t.Fatal("confirmed result held")
	}
	if Reconcile(ObservedMixed, ticket, false, now) != RestoreOld {
		t.Fatal("mixed result not restored")
	}
	if Reconcile(ObservedMixed, ticket, false, ticket.Deadline) != Hold {
		t.Fatal("expired rollback accepted")
	}
	if Reconcile(ObservedUnknown, ticket, true, now) != Hold {
		t.Fatal("unknown result retried")
	}
	if RequireKnownState(ObservedUnknown) == nil || RequireKnownState(ObservedState("OTHER")) == nil {
		t.Fatal("unknown state accepted")
	}
	if err := RequireKnownState(ObservedNew); err != nil {
		t.Fatal(err)
	}
}
