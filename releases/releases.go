// Package releases describes release metadata and rollback readiness without
// installing anything. Callers supply artifact digests, observations and a
// transaction rollback ticket; the core only evaluates them and fails closed.
package releases

import (
	"encoding/hex"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dmitriy1ebedev/lane/releasegc"
	"github.com/dmitriy1ebedev/lane/transaction"
)

// Metadata identifies one release artifact. It carries no path, credential or
// site-specific detail.
type Metadata struct {
	TransactionID  string    `json:"transaction_id"`
	RollbackDigest string    `json:"rollback_digest"`
	ID             string    `json:"id"`
	Version        string    `json:"version"`
	Digest         string    `json:"digest"`
	Previous       string    `json:"previous,omitempty"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
}

// Validate requires an identity, a version and a SHA-256 digest. Previous and
// CreatedAt are optional because a bootstrap release may have neither.
func (m Metadata) Validate() error {
	if strings.TrimSpace(m.ID) == "" {
		return errors.New("releases: empty generation id")
	}
	if strings.TrimSpace(m.Version) == "" {
		return errors.New("releases: empty version")
	}
	raw, err := hex.DecodeString(m.Digest)
	if err != nil || len(raw) != 32 {
		return errors.New("releases: digest must be a SHA-256 hex string")
	}
	raw, err = hex.DecodeString(m.RollbackDigest)
	if strings.TrimSpace(m.TransactionID) == "" || err != nil || len(raw) != 32 {
		return errors.New("releases: transaction identity and rollback SHA-256 digest required")
	}
	return nil
}

// Observed is what an independent verifier saw for the candidate release.
type Observed struct {
	Generation string    `json:"generation"`
	Digest     string    `json:"digest"`
	At         time.Time `json:"at,omitempty"`
}

// Decision is the explicit outcome of an assessment. HOLD is never a success.
type Decision string

const (
	DecisionHold    Decision = "HOLD"
	DecisionInstall Decision = "INSTALL"
)

// Assessment is read-only. It reports why a candidate may proceed, never that
// it was installed or verified by the core itself.
type Assessment struct {
	Decision       Decision `json:"decision"`
	Reasons        []string `json:"reasons,omitempty"`
	Unavailable    []string `json:"unavailable,omitempty"`
	TicketOK       bool     `json:"ticket_ok"`
	DigestOK       bool     `json:"digest_ok"`
	ActualMutation bool     `json:"actual_mutation"`
}

// Ready reports whether the assessment allows a guarded commit.
func (a Assessment) Ready() bool {
	return a.Decision == DecisionInstall && len(a.Unavailable) == 0 && len(a.Reasons) == 0
}

func sortedUnique(items []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

// Assess combines candidate metadata, an independent observation and a
// rollback ticket. Missing evidence stays unavailable; bad evidence is a HOLD
// with reasons. Invalid metadata is an error, never a silent pass.
func Assess(candidate Metadata, observed Observed, ticket transaction.RollbackTicket, now time.Time) (Assessment, error) {
	if err := candidate.Validate(); err != nil {
		return Assessment{}, err
	}

	unavailable := []string{}
	reasons := []string{}
	if now.IsZero() {
		unavailable = append(unavailable, "assessment: no clock")
	}
	if strings.TrimSpace(observed.Generation) == "" {
		unavailable = append(unavailable, "observation: no generation")
	} else if observed.Generation != candidate.ID {
		reasons = append(reasons, "observation generation mismatch")
	}
	if strings.TrimSpace(observed.Digest) == "" {
		unavailable = append(unavailable, "observation: no digest")
	}

	if observed.At.IsZero() {
		unavailable = append(unavailable, "observation: no timestamp")
	} else if !now.IsZero() && (observed.At.After(now) || observed.At.Before(candidate.CreatedAt)) {
		reasons = append(reasons, "observation timestamp outside candidate window")
	}
	digestOK := strings.EqualFold(observed.Digest, candidate.Digest)
	if observed.Digest != "" && !digestOK {
		reasons = append(reasons, "artifact digest mismatch")
	}

	ticketOK := false
	if ticket.TxID == "" || ticket.SnapshotDigest == "" {
		unavailable = append(unavailable, "rollback: no ticket")
	} else if ticket.TxID != candidate.TransactionID || !strings.EqualFold(ticket.SnapshotDigest, candidate.RollbackDigest) {
		reasons = append(reasons, "rollback: ticket binding mismatch")
	} else if now.IsZero() {
		// No clock means the ticket cannot be evaluated.
	} else if err := ticket.CanApply(now); err != nil {
		reasons = append(reasons, "rollback: "+err.Error())
	} else {
		ticketOK = true
	}

	decision := DecisionHold
	if len(unavailable) == 0 && len(reasons) == 0 && digestOK && ticketOK {
		decision = DecisionInstall
	}
	return Assessment{
		Decision:       decision,
		Reasons:        sortedUnique(reasons),
		Unavailable:    sortedUnique(unavailable),
		TicketOK:       ticketOK,
		DigestOK:       digestOK,
		ActualMutation: false,
	}, nil
}

// CleanupAssessment checks that protected generations survived a dry-run GC
// report. It does not delete anything and does not trust a report that failed.
type CleanupAssessment struct {
	Ready          bool     `json:"ready"`
	Missing        []string `json:"missing,omitempty"`
	Unavailable    []string `json:"unavailable,omitempty"`
	ActualMutation bool     `json:"actual_mutation"`
}

// AssessCleanup verifies that every protected generation is still marked keep
// by the supplied releasegc report. Empty protection or a failed report is
// explicit unavailable/HOLD, never a ready result.
func AssessCleanup(protected []string, report releasegc.Report) CleanupAssessment {
	if len(protected) == 0 {
		return CleanupAssessment{
			Unavailable:    []string{"cleanup: no protected generations"},
			ActualMutation: false,
		}
	}
	if !report.OK || !report.DryRun {
		return CleanupAssessment{
			Unavailable:    []string{"cleanup: successful dry run required"},
			ActualMutation: false,
		}
	}

	kept := map[string]bool{}
	for _, entry := range report.Entries {
		if entry.Action == "keep" {
			kept[filepath.Clean(entry.Path)] = true
		}
	}
	missing := []string{}
	for _, id := range protected {
		if strings.TrimSpace(id) == "" {
			return CleanupAssessment{Unavailable: []string{"cleanup: empty protected path"}}
		}
		if !kept[filepath.Clean(id)] {
			missing = append(missing, id)
		}
	}
	missing = sortedUnique(missing)
	return CleanupAssessment{
		Ready:          len(missing) == 0,
		Missing:        missing,
		ActualMutation: false,
	}
}
