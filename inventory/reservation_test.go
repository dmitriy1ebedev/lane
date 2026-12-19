package inventory

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/dmitriy1ebedev/lane/transaction"
)

type reservationFixture struct {
	state  ReservationState
	writes int
}

func (f *reservationFixture) ReadReservation(context.Context, string) (ReservationState, error) {
	return f.state, nil
}

func (f *reservationFixture) StoreReservation(_ context.Context, _ string, expected string, address netip.Addr) (ReservationState, error) {
	if expected != f.state.Revision {
		return ReservationState{}, ErrReservationConflict
	}
	f.writes++
	f.state = ReservationState{Address: address, Revision: f.state.Revision + "-next"}
	return f.state, nil
}

type reservationApproval bool

func (a reservationApproval) Approve(context.Context, transaction.ApprovalRequest) (bool, error) {
	return bool(a), nil
}

func TestReservationApprovalConflictAndRollback(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1, 0)
	now := func() time.Time { return at }
	deadline := at.Add(time.Minute)
	session := transaction.OperatorSession{ID: "example-session", Operator: "example-operator", ExpiresAt: deadline}
	ip := netip.MustParseAddr("192.0.2.15")
	f := &reservationFixture{state: ReservationState{Revision: "initial"}}
	plan, err := PrepareReservation(ctx, f, "example-router", "example-device", "plan", ip, deadline)
	if err != nil || f.writes != 0 {
		t.Fatalf("prepare: %v, writes: %d", err, f.writes)
	}
	if _, err := plan.Apply(ctx, now, session, reservationApproval(false)); !errors.Is(err, transaction.ErrApprovalDenied) || f.writes != 0 {
		t.Fatalf("denied: %v, writes: %d", err, f.writes)
	}
	receipt, err := plan.Apply(ctx, now, session, reservationApproval(true))
	if err != nil || f.state.Address != ip {
		t.Fatalf("apply: %v, state: %+v", err, f.state)
	}
	if _, err := plan.Apply(ctx, now, session, reservationApproval(true)); !errors.Is(err, ErrReservationConflict) || f.writes != 1 {
		t.Fatalf("replay: %v, writes: %d", err, f.writes)
	}
	inverse, err := receipt.PrepareRollback("rollback", deadline)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inverse.Apply(ctx, now, session, reservationApproval(true)); err != nil || f.state.Address.IsValid() {
		t.Fatalf("rollback: %v, state: %+v", err, f.state)
	}
	if _, err := PrepareReservation(ctx, struct{}{}, "example-router", "example-device", "plan", ip, deadline); !errors.Is(err, ErrReservationUnsupported) {
		t.Fatalf("unsupported: %v", err)
	}
}
