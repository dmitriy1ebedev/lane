package transaction

import (
	"context"
	"errors"
	"time"
)

var (
	ErrSessionExpired      = errors.New("operator session missing or expired")
	ErrApprovalUnavailable = errors.New("approval provider unavailable")
	ErrApprovalDenied      = errors.New("operation approval denied")
)

// OperatorSession must come from the embedding application's authenticated
// session store. Request fields supplied by clients are not session evidence.
type OperatorSession struct {
	ID        string
	Operator  string
	ExpiresAt time.Time
}

// ApprovalRequest describes the exact change the operator is asked to approve.
type ApprovalRequest struct {
	SessionID string
	Operator  string
	Action    string
	Target    string
	Plan      Plan
}

// ApprovalProvider makes a fresh decision for the supplied session and plan.
type ApprovalProvider interface {
	Approve(context.Context, ApprovalRequest) (bool, error)
}

// WithApproval gates one protected operation. The caller owns authentication,
// durable transaction execution and idempotency. Approval is not returned as a
// reusable grant. The clock is sampled again after the approval provider returns.
func WithApproval(ctx context.Context, now func() time.Time, session OperatorSession,
	provider ApprovalProvider, action, target string, plan Plan,
	execute func(context.Context, Plan) error,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if now == nil || action == "" || target == "" || execute == nil || plan.State != Prepared {
		return errors.New("incomplete protected operation")
	}
	if err := plan.Validate(); err != nil {
		return err
	}
	at := now()
	if session.ID == "" || session.Operator == "" || !at.Before(session.ExpiresAt) {
		return ErrSessionExpired
	}
	if !at.Before(plan.Deadline) {
		return errors.New("protected plan expired")
	}
	if provider == nil {
		return ErrApprovalUnavailable
	}
	approved, err := provider.Approve(ctx, ApprovalRequest{
		SessionID: session.ID, Operator: session.Operator, Action: action, Target: target, Plan: plan,
	})
	if err != nil {
		return errors.Join(ErrApprovalUnavailable, err)
	}
	if !approved {
		return ErrApprovalDenied
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	at = now()
	if !at.Before(session.ExpiresAt) {
		return ErrSessionExpired
	}
	if !at.Before(plan.Deadline) {
		return errors.New("protected plan expired")
	}
	return execute(ctx, plan)
}
