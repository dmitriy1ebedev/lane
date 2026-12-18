package migrationgate

import (
	"testing"
	"time"

	"github.com/dmitriy1ebedev/lane/routerbaseline"
	"github.com/dmitriy1ebedev/lane/transaction"
)

var gateNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func readyBaseline() routerbaseline.Baseline {
	b := routerbaseline.New("192.0.2.1")
	b.Blockers = nil
	b.Firmware = routerbaseline.Fact{Key: "firmware", Value: "1.0", Confidence: routerbaseline.Verified, Evidence: "readback:1"}
	b.DHCP = []routerbaseline.Fact{{Key: "dhcp_pool", Value: "192.0.2.10-192.0.2.20", Confidence: routerbaseline.Verified, Evidence: "readback:2"}}
	b.Features = []routerbaseline.Fact{{Key: "router_readback", Value: "confirmed", Confidence: routerbaseline.Verified, Evidence: "readback:3"}}
	b.Recovery = []routerbaseline.Fact{{Key: "independent_management", Value: "session", Confidence: routerbaseline.Verified, Evidence: "receipt:1"}}
	return b
}

func validRollback() transaction.RollbackTicket {
	return transaction.RollbackTicket{
		TxID:           "tx-1",
		Deadline:       gateNow.Add(time.Minute),
		Armed:          true,
		Independent:    true,
		SnapshotDigest: "digest-1",
	}
}

func goodManagement() []routerbaseline.ManagementPath {
	return []routerbaseline.ManagementPath{{
		Name:            "session-a",
		TransportOnline: true,
		Authenticated:   true,
		Independent:     true,
		LastVerified:    gateNow.Add(-time.Minute),
		Evidence:        "receipt:1",
	}}
}

func passedEvidence(name string) Evidence {
	return Evidence{Name: name, Source: "test", Digest: "digest-1", At: gateNow, Passed: true}
}

func TestOfflineDoesNotNeedManagement(t *testing.T) {
	r := Request{
		Phase:          Offline,
		Now:            gateNow,
		MaxEvidenceAge: time.Minute,
		Required:       []string{"unit"},
		Evidence:       []Evidence{passedEvidence("unit")},
	}
	d, err := Evaluate(r)
	if err != nil || !d.Allowed || d.ActualMutation {
		t.Fatal(d, err)
	}
}

func TestProductionFailClosed(t *testing.T) {
	r := Request{
		Phase:            Production,
		Now:              gateNow,
		MaxEvidenceAge:   time.Minute,
		OperatorApproved: true,
		Rollback:         validRollback(),
		Baseline:         routerbaseline.New("192.0.2.1"),
	}
	d, err := Evaluate(r)
	if err != nil || d.Allowed || len(d.Blockers) < 4 {
		t.Fatal(d, err)
	}
}

func TestEmptyRequiredEvidenceCannotPromote(t *testing.T) {
	d, err := Evaluate(Request{Phase: Lab, Now: gateNow, MaxEvidenceAge: time.Minute})
	if err != nil || d.Allowed {
		t.Fatal(d, err)
	}
}

func TestStaleEvidenceRejected(t *testing.T) {
	r := Request{
		Phase:          Lab,
		Now:            gateNow,
		MaxEvidenceAge: time.Minute,
		Required:       []string{"lab"},
		Evidence:       []Evidence{{Name: "lab", Source: "test", Digest: "digest-1", At: gateNow.Add(-time.Hour), Passed: true}},
	}
	d, err := Evaluate(r)
	if err != nil || d.Allowed {
		t.Fatal(d, err)
	}
}

func TestCanaryRequiresOperatorRollbackAndBaseline(t *testing.T) {
	r := Request{
		Phase:          Canary,
		Now:            gateNow,
		MaxEvidenceAge: time.Minute,
		Required:       []string{"canary_pass"},
		Evidence:       []Evidence{passedEvidence("canary_pass")},
	}
	d, err := Evaluate(r)
	if err != nil || d.Allowed {
		t.Fatal(d, err)
	}
	r.OperatorApproved = true
	r.Rollback = validRollback()
	r.Baseline = readyBaseline()
	r.Recovery = goodManagement()
	d, err = Evaluate(r)
	if err != nil || !d.Allowed || d.Action != "ELIGIBLE_FOR_NEXT_PHASE" || d.ActualMutation {
		t.Fatal(d, err)
	}
}
