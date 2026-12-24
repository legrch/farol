package selftest

import (
	"context"
	"errors"
	"testing"

	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestCleanupWithoutARootIsUnavailable(t *testing.T) {
	for _, o := range []Owner{{}, {Service: &selftestsvc.Service{}}} {
		if out, err := o.CleanupScratch(context.Background(), nil, domain.Publication{}); out != nil || !unavailableFailure(err) {
			t.Fatal(out, err)
		}
	}
}

func TestCleanupOutcomeKeepsTheEngineResponse(t *testing.T) {
	cause := errors.New("cause")
	if out, err := cleanupOutcome(nil, cause); out != nil || err != cause {
		t.Fatal(out, err)
	}
	response := &mutationsvc.ScratchCleanupResult{Phase: "outcome_unknown", Publication: "memory_only"}
	out, err := cleanupOutcome(response, cause)
	if err != cause || out.Phase != "outcome_unknown" || out.Publication != "memory_only" || out.Response != response {
		t.Fatal(out, err)
	}
}
