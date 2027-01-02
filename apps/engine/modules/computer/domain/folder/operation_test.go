package folder

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestAttemptRetainsTheOnlyResult(t *testing.T) {
	b := mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: "op",
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		WorkspaceID:   "work",
		RelativePath:  "note",
		RequestDigest: strings.Repeat("a", 64),
	}
	prepared, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	completed, err := prepared.Complete(mutation.Receipt{
		Operation:    mutation.WriteKind,
		RelativePath: b.RelativePath,
		AfterSHA256:  strings.Repeat("b", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	var a Attempt
	if got, _, err := a.Begin(b); err != nil || got != nil || !a.Pending() {
		t.Fatal(got, err)
	}
	if _, _, err := a.Begin(b); err == nil {
		t.Fatal("admitted twice")
	}
	if _, _, err := a.Inspect(completed); err == nil {
		t.Fatal("disclosed while pending")
	}
	a.Finish(completed, "memory_only", nil)
	a.Finish(prepared, "durable", nil)
	*completed = *prepared
	got, publication, err := a.Inspect(prepared)
	if err != nil || got.Phase() != mutation.Completed || publication != "memory_only" {
		t.Fatal(got, publication, err)
	}
	*got = *prepared
	if again, p, err := a.Begin(b); err != nil || again.Phase() != mutation.Completed || p != "memory_only" {
		t.Fatal(again, p, err)
	}
	b.WorkspaceID = "other"
	if _, _, err := a.Begin(b); err == nil {
		t.Fatal("rebound")
	}
}

func TestAttemptSnapshotsClassifiedFailure(t *testing.T) {
	var a Attempt
	b := mutation.Binding{}
	a.Begin(b)
	supplied := authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "operation-store")
	want := *supplied
	_, _, returned := a.Finish(nil, "", supplied)
	supplied.Code = "WORKSPACE_MUTATION_CONFLICT"
	_, _, observed := a.Inspect(nil)
	if got := observed.(*domain.AuthorityFailure); *got != want {
		t.Errorf("supplied error changed retained failure: %+v", *got)
	}
	returned.(*domain.AuthorityFailure).Source = "caller"
	observed.(*domain.AuthorityFailure).Retry = "changed"
	_, _, again := a.Begin(b)
	if got := again.(*domain.AuthorityFailure); *got != want {
		t.Fatalf("returned error changed retained failure: %+v", *got)
	}
}

func TestAttemptFencesALostClaim(t *testing.T) {
	var a Attempt
	b := mutation.Binding{}
	a.Begin(b)
	lost := errors.New("lost claim")
	a.Finish(nil, "", lost)
	if _, _, err := a.Inspect(nil); err != lost {
		t.Fatal(err)
	}
	if _, _, err := a.Begin(b); err != lost {
		t.Fatal(err)
	}
}

// These are classified observations, with no filesystem effects.
func TestTerminalRequiresEvidenceOfTheOriginalVersion(t *testing.T) {
	before, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	op := mutation.Remove{
		RelativePath:   "note",
		ExpectedSHA256: before,
	}
	record, err := mutation.NewPrepared(mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: "op",
			OwnerID:     "owner",
			ProfileID:   "profile",
			ComputerID:  "computer",
		},
		WorkspaceID:   "work",
		RelativePath:  "note",
		RequestDigest: before,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		hash *string
		err  error
		want mutation.Phase
	}{
		{"matched", &before, nil, mutation.Completed},
		{"changed", &other, nil, mutation.OutcomeUnknown},
		{"refused before replacement", nil, authority.Fail("WORKSPACE_MUTATION_CONFLICT", "native-workspace"), mutation.Failed},
		{"lost after replacement", nil, errors.New("lost acknowledgement"), mutation.OutcomeUnknown},
	} {
		var receipt *mutation.Receipt
		if tc.hash != nil {
			receipt = &mutation.Receipt{
				Operation:    op.Kind(),
				RelativePath: op.Path(),
				BeforeSHA256: tc.hash,
			}
		}
		got, err := Terminal(*record, op, receipt, tc.err)
		if err != nil || got.Phase() != tc.want {
			t.Fatal(tc.name, got, err)
		}
	}
}
