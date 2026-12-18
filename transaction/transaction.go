// Package transaction provides dependency-neutral primitives for guarded
// changes: plan states, idempotent requests, a hash chain journal, preflight
// checks, rollback tickets and reconciliation. It performs no I/O and applies
// nothing; drivers and private modules supply the actual operations.
package transaction

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

// State is the lifecycle of one guarded change.
type State string

const (
	Prepared   State = "PREPARED"
	Armed      State = "ARMED"
	Applied    State = "APPLIED"
	Verified   State = "VERIFIED"
	Committed  State = "COMMITTED"
	RolledBack State = "ROLLED_BACK"
)

// Plan describes a change without carrying a driver or site data.
type Plan struct {
	ID       string
	Before   string
	After    string
	Deadline time.Time
	State    State
}

// Validate rejects incomplete plans before any module can apply them.
func (p Plan) Validate() error {
	if p.ID == "" || p.Before == "" || p.After == "" || p.Deadline.IsZero() {
		return errors.New("incomplete plan")
	}
	switch p.State {
	case Prepared, Armed, Applied, Verified, Committed, RolledBack:
		return nil
	default:
		return errors.New("invalid plan state")
	}
}

// RequestRecord ties one idempotency key to one request digest and transaction.
type RequestRecord struct {
	Key    string
	Digest string
	TxID   string
	State  State
}

// IdempotencyIndex remembers accepted requests. A key with a different digest
// or transaction is a conflict, not a replay.
type IdempotencyIndex struct {
	mu      sync.Mutex
	records map[string]RequestRecord
}

// NewIdempotencyIndex returns an empty in-memory index.
func NewIdempotencyIndex() *IdempotencyIndex { return &IdempotencyIndex{} }

// Remember records a request and reports whether it is a replay. Conflicting
// or incomplete requests return an error and never change the index.
func (i *IdempotencyIndex) Remember(key, digest, tx string, state State) (RequestRecord, bool, error) {
	if i == nil || key == "" || digest == "" || tx == "" {
		return RequestRecord{}, false, errors.New("incomplete idempotency request")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if old, ok := i.records[key]; ok {
		if old.Digest != digest || old.TxID != tx {
			return RequestRecord{}, false, errors.New("idempotency key conflict")
		}
		return old, true, nil
	}
	if i.records == nil {
		i.records = map[string]RequestRecord{}
	}
	record := RequestRecord{Key: key, Digest: digest, TxID: tx, State: state}
	i.records[key] = record
	return record, false, nil
}

// Get returns a previously accepted request.
func (i *IdempotencyIndex) Get(key string) (RequestRecord, bool) {
	if i == nil {
		return RequestRecord{}, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	record, ok := i.records[key]
	return record, ok
}

// Event is one immutable link in a transaction journal.
type Event struct {
	Sequence uint64    `json:"sequence"`
	TxID     string    `json:"tx_id"`
	Kind     string    `json:"kind"`
	At       time.Time `json:"at"`
	Previous string    `json:"previous"`
	Digest   string    `json:"digest"`
}

// AppendEvent adds an event to a copy of the journal. Events of different
// transactions cannot share one chain.
func AppendEvent(events []Event, tx, kind string, at time.Time) ([]Event, error) {
	if tx == "" || kind == "" || at.IsZero() {
		return nil, errors.New("incomplete event")
	}
	out := append([]Event(nil), events...)
	sequence := uint64(len(out) + 1)
	previous := ""
	if len(out) > 0 {
		previous = out[len(out)-1].Digest
		if out[len(out)-1].TxID != tx {
			return nil, errors.New("mixed transaction journal")
		}
	}
	raw, err := json.Marshal(struct {
		Sequence       uint64
		Tx, Kind, Prev string
		At             time.Time
	}{sequence, tx, kind, previous, at.UTC()})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	out = append(out, Event{
		Sequence: sequence,
		TxID:     tx,
		Kind:     kind,
		At:       at.UTC(),
		Previous: previous,
		Digest:   hex.EncodeToString(sum[:]),
	})
	return out, nil
}

// VerifyJournal recomputes every link and rejects tampering, gaps and mixed
// transactions.
func VerifyJournal(events []Event) error {
	var rebuilt []Event
	for _, event := range events {
		next, err := AppendEvent(rebuilt, event.TxID, event.Kind, event.At)
		if err != nil {
			return err
		}
		if want := next[len(next)-1]; want != event {
			return errors.New("journal chain mismatch")
		}
		rebuilt = next
	}
	return nil
}

// PreflightCheck is a named gate with optional evidence.
type PreflightCheck struct {
	Name     string
	Passed   bool
	Evidence string
	Required bool
}

// PreflightReport is stable and sorted so callers can compare it safely.
type PreflightReport struct {
	Ready   bool
	Failed  []string
	Unknown []string
	Passed  []string
}

// Preflight evaluates gates. Missing evidence on a required check is unknown,
// not passed; an empty set is never ready.
func Preflight(checks []PreflightCheck) (PreflightReport, error) {
	seen := map[string]bool{}
	report := PreflightReport{Failed: []string{}, Unknown: []string{}, Passed: []string{}}
	for _, check := range checks {
		if check.Name == "" || seen[check.Name] {
			return report, errors.New("invalid or duplicate preflight check")
		}
		seen[check.Name] = true
		if check.Evidence == "" {
			if check.Required {
				report.Unknown = append(report.Unknown, check.Name)
			}
			continue
		}
		if !check.Passed {
			if check.Required {
				report.Failed = append(report.Failed, check.Name)
			}
			continue
		}
		report.Passed = append(report.Passed, check.Name)
	}
	sort.Strings(report.Failed)
	sort.Strings(report.Unknown)
	sort.Strings(report.Passed)
	report.Ready = len(checks) > 0 && len(report.Failed) == 0 && len(report.Unknown) == 0
	return report, nil
}

// RollbackTicket is independent evidence that a change can be undone.
type RollbackTicket struct {
	TxID           string
	Deadline       time.Time
	Armed          bool
	Independent    bool
	SnapshotDigest string
	Disarmed       bool
}

// CanApply fails closed unless the ticket is armed, independent, digest-bound
// and still inside its deadline.
func (r RollbackTicket) CanApply(now time.Time) error {
	if !r.Armed || r.Disarmed || !r.Independent || r.SnapshotDigest == "" || !now.Before(r.Deadline) {
		return errors.New("rollback not available")
	}
	return nil
}

// Disarm closes a ticket only after successful verification.
func (r RollbackTicket) Disarm(verified bool, now time.Time) (RollbackTicket, error) {
	if err := r.CanApply(now); err != nil {
		return r, err
	}
	if !verified {
		return r, errors.New("verification missing")
	}
	r.Disarmed = true
	r.Armed = false
	return r, nil
}

// ObservedState is what an independent observer saw after an apply attempt.
type ObservedState string

const (
	ObservedOld     ObservedState = "OLD"
	ObservedNew     ObservedState = "NEW"
	ObservedMixed   ObservedState = "MIXED"
	ObservedUnknown ObservedState = "UNKNOWN"
)

// ReconcileAction is the safe next step for an observed state.
type ReconcileAction string

const (
	KeepOld    ReconcileAction = "KEEP_OLD"
	VerifyNew  ReconcileAction = "VERIFY_NEW"
	RestoreOld ReconcileAction = "RESTORE_OLD"
	Hold       ReconcileAction = "HOLD"
)

// Reconcile never promotes an unknown or unconfirmed result.
func Reconcile(observed ObservedState, ticket RollbackTicket, operatorConfirmed bool, now time.Time) ReconcileAction {
	switch observed {
	case ObservedOld:
		return KeepOld
	case ObservedNew:
		if operatorConfirmed && ticket.CanApply(now) == nil {
			return VerifyNew
		}
		return Hold
	case ObservedMixed:
		if ticket.CanApply(now) == nil {
			return RestoreOld
		}
		return Hold
	default:
		return Hold
	}
}

// RequireKnownState rejects unknown and invalid observations before reporting
// success.
func RequireKnownState(state ObservedState) error {
	if state == ObservedUnknown || state == "" {
		return errors.New("unknown outcome requires reconciliation")
	}
	if state != ObservedOld && state != ObservedNew && state != ObservedMixed {
		return errors.New("invalid observed state")
	}
	return nil
}
