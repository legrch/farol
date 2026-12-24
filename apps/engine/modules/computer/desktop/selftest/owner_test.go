package selftest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestOwnerWithoutARootRefusesScratch(t *testing.T) {
	for _, o := range []Owner{{}, {Service: &selftestsvc.Service{}}} {
		if out, err := o.CreateScratch(context.Background(), nil, "op", "work", domain.Publication{}); out != nil || !invalidFailure(err) {
			t.Fatal("create", out, err)
		}
		if out, err := o.ObserveScratch(context.Background(), "op", "work", 3); out != nil || !invalidFailure(err) {
			t.Fatal("observe", out, err)
		}
	}
}

// The approval is renewed before the authority of the publication is read.
func TestOwnerEnginesRenewBeforeAuthority(t *testing.T) {
	cause := errors.New("cause")
	for _, failing := range []string{"renew", "authority", ""} {
		var calls []string
		step := func(name string) error {
			calls = append(calls, name)
			if name == failing {
				return cause
			}
			return nil
		}
		o := Owner{Renew: func(context.Context) error { return step("renew") },
			Authority: func(context.Context, domain.Publication) (capability.CurrentOwnerApproval, error) {
				return nil, step("authority")
			}}
		engines, err := o.engines(context.Background(), "op", domain.Publication{})
		want := []string{"renew", "authority"}
		if failing == "renew" {
			want = want[:1]
		}
		if !slices.Equal(calls, want) || (failing == "") != (err == nil) || (engines == nil) != (failing != "") {
			t.Fatal(failing, calls, err)
		}
	}
}

func TestOwnerSelectionNamesTheRootIdentity(t *testing.T) {
	o := Owner{Identity: selftestsvc.Owner{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}}
	want := mutationsvc.OwnerSelection{OperationID: "op", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer", ComputerGeneration: 3}
	if got := o.selection("op", 3); got != want {
		t.Fatalf("%+v", got)
	}
}

func TestScratchOutcomeKeepsTheEngineResponse(t *testing.T) {
	cause := errors.New("cause")
	if out, err := scratchOutcome(nil, cause); out != nil || err != cause {
		t.Fatal(out, err)
	}
	if ownerResponse(nil) != nil {
		t.Fatal("response without an outcome")
	}
	response := &mutationsvc.OwnerResult{Phase: "completed", Publication: "durable"}
	out, err := scratchOutcome(response, cause)
	if err != cause || out.Phase != "completed" || out.Publication != "durable" || out.Receipt || ownerResponse(out) != response {
		t.Fatal(out, err)
	}
}
