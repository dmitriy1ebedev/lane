package transaction

import (
	"context"
	"errors"
	"testing"
	"time"
)

type approvalFunc func(context.Context, ApprovalRequest) (bool, error)

func (f approvalFunc) Approve(ctx context.Context, req ApprovalRequest) (bool, error) {
	return f(ctx, req)
}

func TestWithApproval(t *testing.T) {
	start := time.Unix(100, 0)
	plan := Plan{ID: "example", Before: "before", After: "after", Deadline: start.Add(time.Hour), State: Prepared}
	for _, tc := range []struct {
		name                                                   string
		available, allow, expires, cancelled, initiallyExpired bool
		want                                                   error
	}{
		{name: "approved", available: true, allow: true},
		{name: "missing provider", want: ErrApprovalUnavailable},
		{name: "denied", available: true, want: ErrApprovalDenied},
		{name: "expired before approval", available: true, allow: true, initiallyExpired: true, want: ErrSessionExpired},
		{name: "expires during approval", available: true, allow: true, expires: true, want: ErrSessionExpired},
		{name: "cancelled during approval", available: true, allow: true, cancelled: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			at := start
			session := OperatorSession{ID: "session", Operator: "operator", ExpiresAt: start.Add(time.Minute)}
			if tc.initiallyExpired {
				at = session.ExpiresAt
			}
			var provider ApprovalProvider
			if tc.available {
				provider = approvalFunc(func(_ context.Context, req ApprovalRequest) (bool, error) {
					if tc.initiallyExpired || req.Plan != plan || req.SessionID != session.ID || req.Operator != session.Operator || req.Action != "change" || req.Target != "example-target" {
						t.Fatalf("unexpected approval request: %+v", req)
					}
					if tc.expires {
						at = session.ExpiresAt
					}
					if tc.cancelled {
						cancel()
					}
					return tc.allow, nil
				})
			}
			called := 0
			err := WithApproval(ctx, func() time.Time { return at }, session, provider, "change", "example-target", plan, func(_ context.Context, got Plan) error {
				called++
				if got != plan {
					t.Fatalf("executed wrong plan: %+v", got)
				}
				return nil
			})
			if !errors.Is(err, tc.want) || (tc.want == nil && called != 1) || (tc.want != nil && called != 0) {
				t.Fatalf("error %v, calls %d; wanted %v", err, called, tc.want)
			}
		})
	}
}
