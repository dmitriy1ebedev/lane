// Package migrationgate decides whether an observation set is sufficient to
// enter the next migration phase. It only evaluates supplied evidence and
// never changes network state.
package migrationgate

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/dmitriy1ebedev/lane/routerbaseline"
	"github.com/dmitriy1ebedev/lane/transaction"
)

type Phase string

const (
	Offline    Phase = "OFFLINE"
	Lab        Phase = "LAB"
	Canary     Phase = "CANARY"
	Production Phase = "PRODUCTION"
)

type Evidence struct {
	Name   string    `json:"name"`
	Source string    `json:"source"`
	Digest string    `json:"digest"`
	At     time.Time `json:"at"`
	Passed bool      `json:"passed"`
}

type Decision struct {
	Requested      Phase    `json:"requested"`
	Allowed        bool     `json:"allowed"`
	Action         string   `json:"action"`
	Blockers       []string `json:"blockers"`
	Evidence       []string `json:"evidence"`
	ActualMutation bool     `json:"actual_mutation"`
}

type Request struct {
	Phase            Phase                           `json:"phase"`
	Now              time.Time                       `json:"now"`
	MaxEvidenceAge   time.Duration                   `json:"max_evidence_age"`
	Required         []string                        `json:"required"`
	Evidence         []Evidence                      `json:"evidence"`
	Baseline         routerbaseline.Baseline         `json:"baseline"`
	Recovery         []routerbaseline.ManagementPath `json:"recovery"`
	Rollback         transaction.RollbackTicket      `json:"rollback"`
	OperatorApproved bool                            `json:"operator_approved"`
}

func Evaluate(r Request) (Decision, error) {
	if r.Now.IsZero() || r.MaxEvidenceAge <= 0 {
		return Decision{}, errors.New("observation window required")
	}
	switch r.Phase {
	case Offline, Lab, Canary, Production:
	default:
		return Decision{}, errors.New("unknown phase")
	}
	d := Decision{Requested: r.Phase, Action: "HOLD", Blockers: []string{}, Evidence: []string{}, ActualMutation: false}
	if len(r.Required) == 0 {
		d.Blockers = append(d.Blockers, "required_evidence_missing")
	}
	seen := map[string]Evidence{}
	for _, e := range r.Evidence {
		if strings.TrimSpace(e.Name) == "" || e.Source == "" || e.Digest == "" || e.At.IsZero() {
			d.Blockers = append(d.Blockers, "invalid_evidence")
			continue
		}
		if e.At.After(r.Now) || r.Now.Sub(e.At) > r.MaxEvidenceAge {
			d.Blockers = append(d.Blockers, "stale_evidence:"+e.Name)
			continue
		}
		if old, ok := seen[e.Name]; ok && old.Digest != e.Digest {
			d.Blockers = append(d.Blockers, "conflicting_evidence:"+e.Name)
			continue
		}
		seen[e.Name] = e
	}
	for _, name := range r.Required {
		e, ok := seen[name]
		if !ok {
			d.Blockers = append(d.Blockers, "missing:"+name)
		} else if !e.Passed {
			d.Blockers = append(d.Blockers, "failed:"+name)
		} else {
			d.Evidence = append(d.Evidence, name)
		}
	}
	if r.Phase == Canary || r.Phase == Production {
		if !r.OperatorApproved {
			d.Blockers = append(d.Blockers, "operator_approval_missing")
		}
		if err := r.Rollback.CanApply(r.Now); err != nil {
			d.Blockers = append(d.Blockers, "independent_rollback_unavailable")
		}
		if err := r.Baseline.Validate(); err != nil {
			d.Blockers = append(d.Blockers, "baseline_invalid")
		} else if !r.Baseline.ReadyForMutation() {
			d.Blockers = append(d.Blockers, "baseline_not_ready")
		}
		if !routerbaseline.AssessManagement(r.Recovery, r.Now, r.MaxEvidenceAge).Safe {
			d.Blockers = append(d.Blockers, "independent_management_unverified")
		}
	}
	if r.Phase == Production {
		for _, name := range []string{"lab_pass", "canary_pass", "real_client", "ipv4_ipv6", "management_guard", "rollback_verified"} {
			e, ok := seen[name]
			if !ok || !e.Passed {
				d.Blockers = append(d.Blockers, "production_gate:"+name)
			}
		}
	}
	sort.Strings(d.Blockers)
	sort.Strings(d.Evidence)
	if len(d.Blockers) == 0 {
		d.Allowed = true
		d.Action = "ELIGIBLE_FOR_NEXT_PHASE"
	}
	return d, nil
}
