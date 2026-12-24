package selftest

import (
	"errors"
	"fmt"
	"testing"

	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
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
	var none *mutationct.Failure
	if f := classified(t, fmt.Errorf("typed nil: %w", none)); f.Mutation != nil {
		t.Fatal("typed nil mutation failure", f)
	}
}
