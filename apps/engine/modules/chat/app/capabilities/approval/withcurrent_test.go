package approval

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
)

func TestFreshPrincipalEqualityAndNoImplicitRevocation(t *testing.T) {
	s, _, _ := fixture(t)
	g := approve(t, s, "selected", 0)
	for _, label := range []string{"provider-user-changed", "provider-account-changed"} {
		t.Run(label, func(t *testing.T) {
			o := observation()
			o.PrincipalKey = strings.Repeat("b", 64) // Hashing belongs to the observer.
			refused(t, g, context.Background(), testScope, "selected", o, domain.ErrApprovalMismatch)
		})
	}
	o := observation()
	o.State = "unknown" // Populated old fields confer no authority.
	refused(t, g, context.Background(), testScope, "selected", o, domain.ErrApprovalUnavailable)
	accepted(t, g, "selected")
	revision(t, s, 1)
}

func TestClockChangesDuringCallbackRefuseSuccess(t *testing.T) {
	for _, tc := range []struct {
		name   string
		now    uint64
		expiry uint64
	}{
		{"expiry", 10001, 10001},
		{"max-age", 15001, 20000},
		{"rollback", 9999, 20000},
		{"unsafe-clock", maxSafeMillis + 1, 20000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, clock := fixture(t)
			g := approve(t, s, "selected", 0)
			o := observation()
			o.ExpiresAtMillis = tc.expiry
			calls := 0
			err := g.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
				Scope:       testScope,
				ApprovalID:  "selected",
				Observation: o,
			}, func(account.Approval) error {
				calls++
				clock.now = tc.now
				return nil
			})
			if err != domain.ErrApprovalStale || calls != 1 {
				t.Fatal(err, calls)
			}
			revision(t, s, 1)
		})
	}
}

func TestCancellationAndCallbackFailure(t *testing.T) {
	s, _, clock := fixture(t)
	g := approve(t, s, "selected", 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	refused(t, g, ctx, testScope, "selected", observation(), domain.ErrApprovalCancelled)
	refused(t, g, nil, testScope, "selected", observation(), domain.ErrApprovalInvalid)
	if got, err := approveOn(s, ctx, "cancelled", 1, observation()); got != nil || err != domain.ErrApprovalCancelled {
		t.Fatal(err)
	}
	if _, err := revokeOn(s, ctx, 1); err != domain.ErrApprovalCancelled {
		t.Fatal(err)
	}
	if err := s.ready(ctx); err != domain.ErrApprovalCancelled {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	err := g.WithCurrent(ctx, capabilityport.WithCurrentParams{
		Scope:       testScope,
		ApprovalID:  "selected",
		Observation: observation(),
	}, func(account.Approval) error { cancel(); return nil })
	if err != domain.ErrApprovalCancelled {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	clock.hook = cancel // Cancellation during injected sampling, before callback.
	refused(t, g, ctx, testScope, "selected", observation(), domain.ErrApprovalCancelled)
	clock.hook = nil
	ctx, cancel = context.WithCancel(context.Background())
	err = g.WithCurrent(ctx, capabilityport.WithCurrentParams{
		Scope:       testScope,
		ApprovalID:  "selected",
		Observation: observation(),
	}, func(account.Approval) error {
		clock.hook = cancel // Cancellation during the final time recheck.
		return nil
	})
	clock.hook = nil
	if err != domain.ErrApprovalCancelled {
		t.Fatal(err)
	}
	err = g.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
		Scope:       testScope,
		ApprovalID:  "selected",
		Observation: observation(),
	}, func(account.Approval) error { return errors.New("synthetic private callback content") })
	if err != domain.ErrApprovalUnavailable || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	revision(t, s, 1)
	accepted(t, g, "selected")
}

func TestFailedCallbackStillRechecksTime(t *testing.T) {
	s, _, clock := fixture(t)
	g := approve(t, s, "selected", 0)
	err := g.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
		Scope:       testScope,
		ApprovalID:  "selected",
		Observation: observation(),
	}, func(account.Approval) error {
		clock.now = 20000
		return errors.New("synthetic callback failure")
	})
	if err != domain.ErrApprovalStale {
		t.Fatal(err)
	}
}

func TestPostCallbackCurrentAndRevisionRecheck(t *testing.T) {
	// Test-only adversarial state corruption isolates both defensive comparisons;
	// public callers cannot write these fields or legally reenter under the Gate.
	for _, mutate := range []func(*Capability){func(s *Capability) { s.current = nil }, func(s *Capability) { s.revision++ }} {
		s, _, _ := fixture(t)
		g := approve(t, s, "selected", 0)
		err := g.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
			Scope:       testScope,
			ApprovalID:  "selected",
			Observation: observation(),
		}, func(account.Approval) error { mutate(s); return nil })
		if err != domain.ErrApprovalStale {
			t.Fatal(err)
		}
	}
}

// The grant a turn retains is the one its owner minted: a zero value or a value
// copy of it, held where consent holds it, never reaches the disclosure.
func TestFabricatedAndCopiedGrantsAreRefused(t *testing.T) {
	s, _, _ := fixture(t)
	minted := approve(t, s, "selected", 0)
	copied := *minted
	for name, c := range map[string]struct {
		grant capabilityport.AccountGrant
		want  error
	}{
		"unminted-grant": {&grant{}, domain.ErrApprovalInvalid},
		"copied-grant":   {&copied, domain.ErrApprovalStale},
		"typed-nil":      {(*grant)(nil), domain.ErrApprovalInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			retained := capabilityport.ApprovedAccount{
				Grant:      c.grant,
				ApprovalID: "selected",
			}
			err := retained.Grant.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
				Scope:       testScope,
				ApprovalID:  retained.ApprovalID,
				Observation: observation(),
			}, func(account.Approval) error {
				t.Fatal("refused grant inspected")
				return nil
			})
			if err != c.want {
				t.Fatal(err)
			}
		})
	}
	accepted(t, minted, "selected")
}
