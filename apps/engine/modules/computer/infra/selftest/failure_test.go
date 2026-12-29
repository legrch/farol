package selftest

import (
	"errors"
	"fmt"
	"testing"

	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

func classified(t *testing.T, err error) *mutation.SelfTestFailure {
	t.Helper()
	var f *mutation.SelfTestFailure
	if !errors.As(Failure(err), &f) || f == nil {
		t.Fatal("not classified", err)
	}
	return f
}

func TestFailureKeepsEveryContractFact(t *testing.T) {
	if Failure(nil) != nil {
		t.Fatal("nil error classified")
	}
	if f := classified(t, errors.New("lost")); f.Unsettled || f.Mutation != nil || f.Workspace != nil {
		t.Fatal("raw error gained a fact", f)
	}
	if f := classified(t, authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")); f.Unsettled || f.Mutation != nil || f.Workspace != nil {
		t.Fatal("authority refusal gained a fact", f)
	}
	f := classified(t, &mutationsvc.Unsettled{Cause: &mutationct.Failure{Code: "AUTHORITY_PATH_DENIED", Retry: "never"}})
	if !f.Unsettled || f.Mutation == nil || *f.Mutation != (mutation.SelfTestCode{Code: "AUTHORITY_PATH_DENIED", Retry: "never"}) {
		t.Fatal("unsettled", f)
	}
	f = classified(t, workspacect.StoreUnavailable())
	if f.Unsettled || f.Mutation != nil || f.Workspace == nil || *f.Workspace != (mutation.SelfTestCode{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Retry: "never"}) {
		t.Fatal("workspace", f)
	}
	f = classified(t, errors.Join(&mutationct.Failure{Code: "M", Retry: "later"}, fmt.Errorf("wrapped: %w", &workspacect.Failure{Code: "W", Retry: "never"})))
	if f.Mutation == nil || f.Mutation.Code != "M" || f.Workspace == nil || f.Workspace.Code != "W" {
		t.Fatal("both", f)
	}
	// An attempt keeps the facts of both contracts, and no refusal beside it hides it.
	f = classified(t, &mutationsvc.Unsettled{Cause: errors.Join(&mutationct.Failure{Code: "M"}, &workspacect.Failure{Code: "W"})})
	if !f.Unsettled || f.Mutation == nil || f.Mutation.Code != "M" || f.Workspace == nil || f.Workspace.Code != "W" {
		t.Fatal("unsettled with both", f)
	}
	denied := &mutationsvc.Boundary{Err: authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")}
	for _, marker := range []error{&mutationct.UnsettledError{}, &mutationsvc.Unsettled{}} {
		for _, joined := range []error{errors.Join(marker, denied), errors.Join(denied, marker)} {
			if f := classified(t, joined); !f.Unsettled {
				t.Fatal("a refusal hides the attempt", f)
			}
		}
	}
	var none *mutationct.Failure
	if f := classified(t, fmt.Errorf("typed nil: %w", none)); f.Mutation != nil {
		t.Fatal("typed nil mutation failure", f)
	}
}

// The self-test hands its refusals on as the two contracts' own failures, and a
// marked mutation error is classified as the contract shows it.
func TestFailureMapsAMarkedMutationErrorAsItsContract(t *testing.T) {
	if f := classified(t, Invalid()); f.Unsettled || f.Workspace != nil || f.Mutation == nil || *f.Mutation != (mutation.SelfTestCode{Code: "COMPUTER_INVALID_REQUEST", Retry: "never"}) {
		t.Fatal("invalid", f)
	}
	denied := authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
	if f := classified(t, &mutationsvc.Boundary{Err: denied}); f.Unsettled || f.Mutation == nil || f.Mutation.Code != "AUTHORITY_PATH_DENIED" {
		t.Fatal("marked refusal", f)
	}
	if f := classified(t, &mutationsvc.Boundary{}); f.Unsettled || f.Mutation == nil || f.Mutation.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatal("empty response", f)
	}
	if f := classified(t, &mutationsvc.Unsettled{Cause: &mutationsvc.Boundary{Err: denied}}); !f.Unsettled || f.Mutation == nil || f.Mutation.Code != "AUTHORITY_PATH_DENIED" {
		t.Fatal("unsettled refusal", f)
	}
}
