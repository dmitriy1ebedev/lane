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

type observedRouter struct {
	reservationFixture
	observations *EventLog
	at           time.Time
}

func (f *observedRouter) StoreReservation(ctx context.Context, device, expected string, address netip.Addr) (ReservationState, error) {
	state, err := f.reservationFixture.StoreReservation(ctx, device, expected, address)
	if err != nil {
		return state, err
	}
	_, err = f.observations.Publish(ctx, DeviceEvent{DeviceID: device, Kind: "reservation-changed", At: f.at})
	return state, err
}

func (f *observedRouter) ReadDeviceEvents(ctx context.Context, after uint64, limit int) ([]DeviceEvent, error) {
	return f.observations.ReadDeviceEvents(ctx, after, limit)
}

func TestReservationAndDriverObservationWatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	at := time.Unix(60, 0)
	deadline := at.Add(time.Minute)
	session := transaction.OperatorSession{ID: "example-session", Operator: "example-operator", ExpiresAt: deadline}
	upstream, err := NewEventLog(4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upstream.Publish(ctx, DeviceEvent{DeviceID: "other-device", Kind: "observed", At: at}); err != nil {
		t.Fatal(err)
	}
	f := &observedRouter{
		reservationFixture: reservationFixture{state: ReservationState{Revision: "initial"}},
		observations:       upstream,
		at:                 at,
	}
	relay, err := NewObservationRelay(f, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewObservationRelay(&f.reservationFixture, 0, 1); !errors.Is(err, ErrEventSourceUnavailable) {
		t.Fatalf("unsupported: %v", err)
	}

	plan, err := PrepareReservation(ctx, f, "example-router", "example-device", "apply", netip.MustParseAddr("192.0.2.15"), deadline)
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return at }
	if _, err := plan.Apply(ctx, now, session, reservationApproval(false)); !errors.Is(err, transaction.ErrApprovalDenied) {
		t.Fatalf("denied: %v", err)
	}
	if n, err := relay.Pull(ctx, 1); err != nil || n != 0 {
		t.Fatalf("denied request published an observation: %d, %v", n, err)
	}

	receipt, err := plan.Apply(ctx, now, session, reservationApproval(true))
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := receipt.PrepareRollback("rollback", deadline)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inverse.Apply(ctx, now, session, reservationApproval(true)); err != nil {
		t.Fatal(err)
	}
	if n, err := relay.Pull(ctx, 2); err == nil || n != 0 {
		t.Fatalf("oversized batch: %d, %v", n, err)
	}

	var cursor uint64
	for want := uint64(1); want <= 2; want++ {
		if n, err := relay.Pull(ctx, 1); err != nil || n != 1 {
			t.Fatalf("pull: %d, %v", n, err)
		}
		page, err := relay.Watch(ctx, cursor, 1)
		if err != nil || page.Next != want || len(page.Events) != 1 {
			t.Fatalf("watch: %+v, %v", page, err)
		}
		event := page.Events[0]
		if event.DeviceID != "example-device" || event.Kind != "reservation-changed" || !event.At.Equal(at) {
			t.Fatalf("unexpected observation: %+v", event)
		}
		cursor = page.Next
	}
	if n, err := relay.Pull(ctx, 1); err != nil || n != 0 {
		t.Fatalf("observations replayed: %d, %v", n, err)
	}
	if _, err := relay.Watch(ctx, 0, 1); !errors.Is(err, ErrEventCursor) {
		t.Fatalf("expired local cursor: %v", err)
	}
}
