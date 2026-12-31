package browse

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	browsing "github.com/legrch/farol/apps/engine/modules/computer/domain/browse"
)

// Preserve callback failures even if a broken port swallows them. A skipped,
// repeated, late or mutated callback snapshot cannot admit or disclose output.
func (s *Service) withCurrent(ctx context.Context, inspect func(authority.Approval) error) error {
	calls := 0
	closed := false
	var callbackErr error
	var original *authority.Approval
	var captured authority.Approval
	err := s.current.WithCurrent(ctx, func(a *authority.Approval) error {
		if closed {
			return browsing.Unavailable()
		}
		calls++
		if calls != 1 {
			callbackErr = browsing.Unavailable()
			return callbackErr
		}
		if a == nil {
			callbackErr = authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "computer-approval")
			return callbackErr
		}
		original, captured = a, a.Clone()
		callbackErr = inspect(captured.Clone())
		return callbackErr
	})
	closed = true
	if calls > 1 || calls == 0 && err == nil {
		return browsing.Unavailable()
	}
	if callbackErr != nil {
		return callbackErr
	}
	if calls == 1 && (original == nil || !authority.SameApprovalPolicy(*original, captured) || !original.ExpiresAt.Equal(captured.ExpiresAt)) {
		return browsing.Unavailable()
	}
	if err != nil {
		return browsing.CurrentFailure(err)
	}
	return nil
}

func malformed() error { return authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace") }

func active(ctx context.Context, now time.Time) error {
	if ctx == nil || ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	if d, ok := ctx.Deadline(); ok && !now.Before(d) {
		return authority.Fail("AUTHORITY_EXPIRED", "computer-approval")
	}
	return nil
}

func liveLease(ctx context.Context, now, deadline time.Time) error {
	if err := active(ctx, now); err != nil {
		return err
	}
	if now.UnixMilli() <= 0 || now.UnixMilli() > 9007199254740991 || !now.Before(deadline) {
		return authority.Fail("AUTHORITY_EXPIRED", "computer-approval")
	}
	return nil
}
