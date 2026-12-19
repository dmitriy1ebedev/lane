package inventory

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/dmitriy1ebedev/lane/transaction"
)

var (
	ErrReservationUnsupported = errors.New("driver does not support DHCP reservations")
	ErrReservationConflict    = errors.New("DHCP reservation changed since planning")
)

// ReservationState identifies the address and revision for one device. An
// invalid address means no reservation; revisions must change on every write.
type ReservationState struct {
	Address  netip.Addr
	Revision string
}

// ReservationDriver is an optional adapter capability. StoreReservation must
// atomically compare the expected revision, write the address, and return the
// verified state. A stale revision must not mutate anything. An error after
// an uncertain write requires the caller to reconcile by reading the driver.
type ReservationDriver interface {
	ReadReservation(context.Context, string) (ReservationState, error)
	StoreReservation(context.Context, string, string, netip.Addr) (ReservationState, error)
}

// ReservationPlan is tied to the adapter instance used to prepare it.
type ReservationPlan struct {
	driver         ReservationDriver
	target, device string
	before         ReservationState
	after          netip.Addr
	approval       transaction.Plan
}

// PrepareReservation reads current state and prepares a change without writing.
// target must identify the adapter's router in the operator approval request.
func PrepareReservation(ctx context.Context, adapter any, target, device, id string, address netip.Addr, deadline time.Time) (*ReservationPlan, error) {
	driver, ok := adapter.(ReservationDriver)
	if !ok {
		return nil, ErrReservationUnsupported
	}
	if target == "" || device == "" || id == "" || deadline.IsZero() || !reservationAddressOK(address) {
		return nil, errors.New("invalid DHCP reservation request")
	}
	state, err := driver.ReadReservation(ctx, device)
	if err != nil {
		return nil, err
	}
	return prepareReservation(driver, target, device, id, state, address, deadline)
}

func reservationAddressOK(address netip.Addr) bool {
	return !address.IsValid() || address.Is4() && address.IsGlobalUnicast()
}

func prepareReservation(driver ReservationDriver, target, device, id string, before ReservationState, after netip.Addr, deadline time.Time) (*ReservationPlan, error) {
	if before.Revision == "" || !reservationAddressOK(before.Address) || before.Address == after {
		return nil, errors.New("DHCP reservation state invalid or unchanged")
	}
	return &ReservationPlan{driver: driver, target: target, device: device, before: before, after: after, approval: transaction.Plan{
		ID: id, Before: fmt.Sprintf("%q %q %s", device, before.Revision, before.Address),
		After: after.String(), Deadline: deadline, State: transaction.Prepared,
	}}, nil
}

// ReservationReceipt records the exact verified change used to plan a rollback.
type ReservationReceipt struct {
	plan    *ReservationPlan
	applied ReservationState
}

func (p *ReservationPlan) Apply(ctx context.Context, now func() time.Time, session transaction.OperatorSession, provider transaction.ApprovalProvider) (ReservationReceipt, error) {
	return p.apply(ctx, func(ctx context.Context, action, target string, plan transaction.Plan, execute func(context.Context, transaction.Plan) error) error {
		return transaction.WithApproval(ctx, now, session, provider, action, target, plan, execute)
	})
}

// ApplyAuthenticated resolves an operator bearer at the point of mutation.
func (p *ReservationPlan) ApplyAuthenticated(ctx context.Context, sessions *transaction.OperatorSessions, bearer string, provider transaction.ApprovalProvider) (ReservationReceipt, error) {
	return p.apply(ctx, func(ctx context.Context, action, target string, plan transaction.Plan, execute func(context.Context, transaction.Plan) error) error {
		return sessions.Execute(ctx, bearer, provider, action, target, plan, execute)
	})
}

func (p *ReservationPlan) apply(ctx context.Context, approve func(context.Context, string, string, transaction.Plan, func(context.Context, transaction.Plan) error) error) (ReservationReceipt, error) {
	var receipt ReservationReceipt
	if p == nil || p.driver == nil {
		return receipt, ErrReservationUnsupported
	}
	err := approve(ctx, "dhcp reservation", p.target, p.approval, func(ctx context.Context, _ transaction.Plan) error {
		state, err := p.driver.StoreReservation(ctx, p.device, p.before.Revision, p.after)
		if err != nil {
			return err
		}
		if state.Address != p.after || state.Revision == "" || state.Revision == p.before.Revision {
			return errors.New("DHCP reservation not verified; reconcile with driver")
		}
		receipt = ReservationReceipt{plan: p, applied: state}
		return nil
	})
	return receipt, err
}

// PrepareRollback creates a separately approved inverse plan. The inverse
// write will fail if the driver no longer has the applied revision.
func (r ReservationReceipt) PrepareRollback(id string, deadline time.Time) (*ReservationPlan, error) {
	if r.plan == nil || id == "" || deadline.IsZero() {
		return nil, errors.New("invalid DHCP rollback request")
	}
	p := r.plan
	return prepareReservation(p.driver, p.target, p.device, id, r.applied, p.before.Address, deadline)
}
