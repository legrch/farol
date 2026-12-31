package approval

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

func TestMintedGrantOnlyAndIndependentProjection(t *testing.T) {
	s, gate, _ := fixture(t)
	g := approve(t, s, "selected", 0)
	var projection account.Approval
	err := g.WithCurrent(context.Background(), testScope, "selected", observation(), func(v account.Approval) error {
		if !gate.inside {
			t.Fatal("callback outside owner gate")
		}
		projection = v
		v.Scope.OwnerID, v.ApprovalID, v.Revision, v.PrincipalKey = "changed", "changed", 0, "changed"
		return nil
	})
	if err != nil || projection != (account.Approval{Scope: testScope, ApprovalID: "selected", Revision: 1, PrincipalKey: observation().PrincipalKey}) {
		t.Fatal(projection, err)
	}
	accepted(t, g, "selected")
	refused(t, nil, context.Background(), testScope, "selected", observation(), approval.Invalid)
	refused(t, &grant{}, context.Background(), testScope, "selected", observation(), approval.Invalid)
	// Reconstruction with knowledge of every DTO field and even the owner cannot
	// substitute for the exact privately retained mint. No unsafe/reflection used.
	refused(t, &grant{owner: s, approval: projection}, context.Background(), testScope, "selected", observation(), approval.Stale)
	copy := *g
	refused(t, &copy, context.Background(), testScope, "selected", observation(), approval.Stale)
	other, _, _ := fixture(t)
	foreign := approve(t, other, "foreign", 0)
	refused(t, foreign, context.Background(), testScope, "selected", observation(), approval.Mismatch)
	refused(t, &grant{owner: other, approval: projection}, context.Background(), testScope, "selected", observation(), approval.Stale)
	if err := g.WithCurrent(context.Background(), testScope, "selected", observation(), nil); err != approval.Invalid {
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
		refused(t, g, context.Background(), scope, "selected", observation(), approval.Mismatch)
	}
	refused(t, g, context.Background(), testScope, "another", observation(), approval.Mismatch)
	refused(t, g, context.Background(), account.Scope{}, "selected", observation(), approval.Invalid)
	refused(t, g, context.Background(), testScope, "", observation(), approval.Invalid)
	accepted(t, g, "selected")
}

func TestInvalidAndStaleObservationsDoNotReplaceApproval(t *testing.T) {
	cases := []struct {
		name string
		edit func(*approval.AccountObservation)
		code approval.Code
	}{
		{"unknown", func(o *approval.AccountObservation) { o.State = "unknown" }, approval.Unavailable},
		{"unknown-empty", func(o *approval.AccountObservation) { *o = approval.AccountObservation{State: "unknown"} }, approval.Unavailable},
		{"state", func(o *approval.AccountObservation) { o.State = "other" }, approval.Invalid},
		{"source", func(o *approval.AccountObservation) { o.Source = "other" }, approval.Invalid},
		{"principal-short", func(o *approval.AccountObservation) { o.PrincipalKey = "a" }, approval.Invalid},
		{"principal-uppercase", func(o *approval.AccountObservation) { o.PrincipalKey = strings.Repeat("A", 64) }, approval.Invalid},
		{"principal-nonhex", func(o *approval.AccountObservation) { o.PrincipalKey = strings.Repeat("g", 64) }, approval.Invalid},
		{"principal-unicode", func(o *approval.AccountObservation) { o.PrincipalKey = strings.Repeat("é", 32) }, approval.Invalid},
		{"zero", func(o *approval.AccountObservation) { o.ObservedAtMillis = 0 }, approval.Invalid},
		{"unsafe-observed", func(o *approval.AccountObservation) { o.ObservedAtMillis = maxSafeMillis + 1 }, approval.Invalid},
		{"unsafe-expiry", func(o *approval.AccountObservation) { o.ExpiresAtMillis = maxSafeMillis + 1 }, approval.Invalid},
		{"overflow", func(o *approval.AccountObservation) {
			o.ObservedAtMillis, o.ExpiresAtMillis = ^uint64(0)-1, ^uint64(0)
		}, approval.Invalid},
		{"same-expiry", func(o *approval.AccountObservation) { o.ExpiresAtMillis = o.ObservedAtMillis }, approval.Invalid},
		{"zero-expiry", func(o *approval.AccountObservation) { o.ExpiresAtMillis = 0 }, approval.Invalid},
		{"future", func(o *approval.AccountObservation) { o.ObservedAtMillis++ }, approval.Stale},
		{"expired", func(o *approval.AccountObservation) { o.ObservedAtMillis, o.ExpiresAtMillis = 9000, 10000 }, approval.Stale},
		{"old", func(o *approval.AccountObservation) { o.ObservedAtMillis = 4999 }, approval.Stale},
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
	if g, err := approveOn(s, ctx, "first", 0, observation()); g != nil || err != approval.Cancelled {
		t.Fatal(g != nil, err)
	}
	clock.hook = nil
	revision(t, s, 0)
	approve(t, s, "first", 0)
}

func TestCASFailureAndHistoricalIDsPreserveCurrent(t *testing.T) {
	s, _, _ := fixture(t)
	g := approve(t, s, "first", 0)
	if got, err := approveOn(s, context.Background(), "second", 0, observation()); got != nil || err != approval.Mismatch {
		t.Fatal(err)
	}
	if _, err := revokeOn(s, context.Background(), 0); err != approval.Mismatch {
		t.Fatal(err)
	}
	for _, id := range []string{"", "space id", strings.Repeat("x", 121), "bad\x00"} {
		if got, err := approveOn(s, context.Background(), id, 1, observation()); got != nil || err != approval.Invalid {
			t.Fatal(err)
		}
	}
	if got, err := approveOn(s, context.Background(), "first", 1, observation()); got != nil || err != approval.Mismatch {
		t.Fatal(err)
	}
	accepted(t, g, "first")
	if _, err := revokeOn(s, context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if got, err := approveOn(s, context.Background(), "first", 2, observation()); got != nil || err != approval.Mismatch {
		t.Fatal(err)
	}
	if _, err := revokeOn(s, context.Background(), 1); err != approval.Mismatch { // Stale no-op.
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
		} else if err != approval.Mismatch {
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
	if !((one == nil && two == approval.Mismatch) || (one == approval.Mismatch && two == nil)) {
		t.Fatal(one, two)
	}
	revision(t, s, 2)
}
