package approval

import (
	"context"
	"fmt"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

func TestMintedGrantOnlyAndIndependentProjection(t *testing.T) {
	s, gate, _ := fixture(t)
	g := approve(t, s, "selected", 0)
	var projection account.Approval
	err := g.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
		Scope:       testScope,
		ApprovalID:  "selected",
		Observation: observation(),
	}, func(v account.Approval) error {
		if !gate.inside {
			t.Fatal("callback outside owner gate")
		}
		projection = v
		v.Scope.OwnerID, v.ApprovalID, v.Revision, v.PrincipalKey = "changed", "changed", 0, "changed"
		return nil
	})
	if err != nil || projection != (account.Approval{
		Scope:        testScope,
		ApprovalID:   "selected",
		Revision:     1,
		PrincipalKey: observation().PrincipalKey,
	}) {
		t.Fatal(projection, err)
	}
	accepted(t, g, "selected")
	refused(t, nil, context.Background(), testScope, "selected", observation(), domain.ErrApprovalInvalid)
	refused(t, &grant{}, context.Background(), testScope, "selected", observation(), domain.ErrApprovalInvalid)
	// Reconstruction with knowledge of every DTO field and even the owner cannot
	// substitute for the exact privately retained mint. No unsafe/reflection used.
	refused(t, &grant{
		owner:    s,
		approval: projection,
	}, context.Background(), testScope, "selected", observation(), domain.ErrApprovalStale)
	copy := *g
	refused(t, &copy, context.Background(), testScope, "selected", observation(), domain.ErrApprovalStale)
	other, _, _ := fixture(t)
	foreign := approve(t, other, "foreign", 0)
	refused(t, foreign, context.Background(), testScope, "selected", observation(), domain.ErrApprovalMismatch)
	refused(t, &grant{
		owner:    other,
		approval: projection,
	}, context.Background(), testScope, "selected", observation(), domain.ErrApprovalStale)
	if err := g.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
		Scope:       testScope,
		ApprovalID:  "selected",
		Observation: observation(),
	}, nil); err != domain.ErrApprovalInvalid {
		t.Fatal(err)
	}
}

func TestScopeAndSelectionAreIndependentlyRequired(t *testing.T) {
	s, _, _ := fixture(t)
	g := approve(t, s, "selected", 0)
	for field := 0; field < 4; field++ {
		scope := testScope
		fields := []*string{&scope.ProfileID, &scope.BackendGeneration, &scope.OwnerID, &scope.SessionID}
		*fields[field] += "-foreign"
		refused(t, g, context.Background(), scope, "selected", observation(), domain.ErrApprovalMismatch)
	}
	refused(t, g, context.Background(), testScope, "another", observation(), domain.ErrApprovalMismatch)
	refused(t, g, context.Background(), account.Scope{}, "selected", observation(), domain.ErrApprovalInvalid)
	refused(t, g, context.Background(), testScope, "", observation(), domain.ErrApprovalInvalid)
	accepted(t, g, "selected")
}

func TestInvalidAndStaleObservationsDoNotReplaceApproval(t *testing.T) {
	cases := []struct {
		name string
		edit func(*approval.AccountObservation)
		code domain.ApprovalCode
	}{
		{"unknown", func(o *approval.AccountObservation) { o.State = "unknown" }, domain.ErrApprovalUnavailable},
		{"unknown-empty", func(o *approval.AccountObservation) { *o = approval.AccountObservation{State: "unknown"} }, domain.ErrApprovalUnavailable},
		{"state", func(o *approval.AccountObservation) { o.State = "other" }, domain.ErrApprovalInvalid},
		{"source", func(o *approval.AccountObservation) { o.Source = "other" }, domain.ErrApprovalInvalid},
		{"principal-short", func(o *approval.AccountObservation) { o.PrincipalKey = "a" }, domain.ErrApprovalInvalid},
		{"principal-uppercase", func(o *approval.AccountObservation) { o.PrincipalKey = strings.Repeat("A", 64) }, domain.ErrApprovalInvalid},
		{"principal-nonhex", func(o *approval.AccountObservation) { o.PrincipalKey = strings.Repeat("g", 64) }, domain.ErrApprovalInvalid},
		{"principal-unicode", func(o *approval.AccountObservation) { o.PrincipalKey = strings.Repeat("é", 32) }, domain.ErrApprovalInvalid},
		{"zero", func(o *approval.AccountObservation) { o.ObservedAtMillis = 0 }, domain.ErrApprovalInvalid},
		{"unsafe-observed", func(o *approval.AccountObservation) { o.ObservedAtMillis = maxSafeMillis + 1 }, domain.ErrApprovalInvalid},
		{"unsafe-expiry", func(o *approval.AccountObservation) { o.ExpiresAtMillis = maxSafeMillis + 1 }, domain.ErrApprovalInvalid},
		{"overflow", func(o *approval.AccountObservation) {
			o.ObservedAtMillis, o.ExpiresAtMillis = ^uint64(0)-1, ^uint64(0)
		}, domain.ErrApprovalInvalid},
		{"same-expiry", func(o *approval.AccountObservation) { o.ExpiresAtMillis = o.ObservedAtMillis }, domain.ErrApprovalInvalid},
		{"zero-expiry", func(o *approval.AccountObservation) { o.ExpiresAtMillis = 0 }, domain.ErrApprovalInvalid},
		{"future", func(o *approval.AccountObservation) { o.ObservedAtMillis++ }, domain.ErrApprovalStale},
		{"expired", func(o *approval.AccountObservation) { o.ObservedAtMillis, o.ExpiresAtMillis = 9000, 10000 }, domain.ErrApprovalStale},
		{"old", func(o *approval.AccountObservation) { o.ObservedAtMillis = 4999 }, domain.ErrApprovalStale},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := fixture(t)
			g := approve(t, s, "selected", 0)
			o := observation()
			tc.edit(&o)
			refused(t, g, context.Background(), testScope, "selected", o, tc.code)
			if got, err := approveOn(s, context.Background(), "failed", 1, o); got != nil || err != tc.code {
				t.Fatal(got != nil, err)
			}
			revision(t, s, 1)
			accepted(t, g, "selected")
			// A failed ID is not historical; only successful approval consumes it.
			approve(t, s, "failed", 1)
		})
	}
}

func TestCancellationDuringApproveSamplingDoesNotMint(t *testing.T) {
	s, _, clock := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	clock.hook = cancel
	if g, err := approveOn(s, ctx, "first", 0, observation()); g != nil || err != domain.ErrApprovalCancelled {
		t.Fatal(g != nil, err)
	}
	clock.hook = nil
	revision(t, s, 0)
	approve(t, s, "first", 0)
}

func TestCASFailureAndHistoricalIDsPreserveCurrent(t *testing.T) {
	s, _, _ := fixture(t)
	g := approve(t, s, "first", 0)
	if got, err := approveOn(s, context.Background(), "second", 0, observation()); got != nil || err != domain.ErrApprovalMismatch {
		t.Fatal(err)
	}
	if _, err := revokeOn(s, context.Background(), 0); err != domain.ErrApprovalMismatch {
		t.Fatal(err)
	}
	for _, id := range []string{"", "space id", strings.Repeat("x", 121), "bad\x00"} {
		if got, err := approveOn(s, context.Background(), id, 1, observation()); got != nil || err != domain.ErrApprovalInvalid {
			t.Fatal(err)
		}
	}
	if got, err := approveOn(s, context.Background(), "first", 1, observation()); got != nil || err != domain.ErrApprovalMismatch {
		t.Fatal(err)
	}
	accepted(t, g, "first")
	if _, err := revokeOn(s, context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if got, err := approveOn(s, context.Background(), "first", 2, observation()); got != nil || err != domain.ErrApprovalMismatch {
		t.Fatal(err)
	}
	if _, err := revokeOn(s, context.Background(), 1); err != domain.ErrApprovalMismatch { // Stale no-op.
		t.Fatal(err)
	}
	if got, err := revokeOn(s, context.Background(), 2); got != 2 || err != nil {
		t.Fatal(got, err)
	}
	approve(t, s, "second", 2)
}

func TestCASRacesSerializedByOwnerGate(t *testing.T) {
	s, _, _ := fixture(t)
	const contenders = 16
	start := make(chan struct{})
	results := make(chan error, contenders)
	for n := 0; n < contenders; n++ {
		go func() {
			<-start
			_, err := approveOn(s, context.Background(), fmt.Sprintf("race-%d", n), 0, observation())
			results <- err
		}()
	}
	close(start)
	success := 0
	for range contenders {
		if err := <-results; err == nil {
			success++
		} else if err != domain.ErrApprovalMismatch {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatal(success)
	}
	revision(t, s, 1)
	// Approve and Revoke with the same CAS cannot both succeed.
	start = make(chan struct{})
	go func() {
		<-start
		_, err := approveOn(s, context.Background(), "replacement", 1, observation())
		results <- err
	}()
	go func() { <-start; _, err := revokeOn(s, context.Background(), 1); results <- err }()
	close(start)
	one, two := <-results, <-results
	if !((one == nil && two == domain.ErrApprovalMismatch) || (one == domain.ErrApprovalMismatch && two == nil)) {
		t.Fatal(one, two)
	}
	revision(t, s, 2)
}
