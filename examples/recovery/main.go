// Command recovery walks through a transaction against an in-memory fixture.
package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/dmitriy1ebedev/lane/transaction"
)

type fakeDriver struct{ state string }

func (d *fakeDriver) apply(plan transaction.Plan, fail bool) {
	d.state = plan.After
	if fail {
		d.state = "mixed"
	}
}

func (d *fakeDriver) rollback(plan transaction.Plan) { d.state = plan.Before }

func run(fail bool) error {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	driver := fakeDriver{state: "old"}
	plan := transaction.Plan{ID: "demo", Before: driver.state, After: "new", Deadline: now.Add(time.Minute), State: transaction.Prepared}
	if err := plan.Validate(); err != nil {
		return err
	}
	fmt.Printf("preview: %s -> %s\n", plan.Before, plan.After)
	report, err := transaction.Preflight([]transaction.PreflightCheck{
		{Name: "saved fixture state", Evidence: plan.Before, Passed: true, Required: true},
	})
	if err != nil {
		return err
	}
	if !report.Ready {
		return errors.New("preflight blocked")
	}
	fmt.Println("preflight: ready")
	ticket := transaction.RollbackTicket{TxID: plan.ID, Deadline: plan.Deadline, Armed: true, Independent: true, SnapshotDigest: "fixture-digest"}
	if err := ticket.CanApply(now); err != nil {
		return err
	}
	var events []transaction.Event
	record := func(kind string) error {
		next, err := transaction.AppendEvent(events, plan.ID, kind, now.Add(time.Duration(len(events))*time.Second))
		if err == nil {
			events = next
		}
		return err
	}
	if err := record("armed"); err != nil {
		return err
	}
	driver.apply(plan, fail)
	if err := record("apply-attempt"); err != nil {
		return err
	}
	observed := transaction.ObservedMixed
	if driver.state == plan.After {
		observed = transaction.ObservedNew
	}
	switch transaction.Reconcile(observed, ticket, true, now) {
	case transaction.RestoreOld:
		driver.rollback(plan)
		if driver.state != plan.Before {
			return errors.New("rollback verification failed")
		}
		if err := record("rolled-back"); err != nil {
			return err
		}
	case transaction.VerifyNew:
		if _, err := ticket.Disarm(driver.state == plan.After, now); err != nil {
			return err
		}
		if err := record("committed"); err != nil {
			return err
		}
	default:
		return errors.New("transaction held for reconciliation")
	}
	if err := transaction.VerifyJournal(events); err != nil {
		return err
	}
	fmt.Printf("journal: verified %d events; final state: %s\n", len(events), driver.state)
	return nil
}

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "success" && os.Args[1] != "recover") {
		fmt.Fprintln(os.Stderr, "usage: recovery success|recover")
		os.Exit(2)
	}
	if err := run(os.Args[1] == "recover"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
