package selftest

import (
	"errors"
	"slices"
	"testing"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func TestReserveRefusesWithoutARetainedSelectionOrLiveMarker(t *testing.T) {
	for name, r := range map[string]*rig{
		"never selected":   {selectErr: errors.New("not retained")},
		"no live marker":   {execution: &selftestsvc.Execution{}},
		"no execution yet": {},
	} {
		if got := r.call(t, "computer.selftest.reserve", envelope.Request{OperationID: testOperation, Body: startBody(t, "work")}); got != "refused COMPUTER_SELFTEST_UNAVAILABLE " {
			t.Fatal(name, got)
		}
		if !slices.Equal(r.calls, []string{"slot", "reserved work " + testOperation + " 3"}) {
			t.Fatal(name, r.calls)
		}
	}
}

// An admitted selection is answered with the request's workspace and
// generation and the parent's plan version.
func TestReservedSpellsTheAdmittedSelection(t *testing.T) {
	out, err := reserved(t.Context(), &computerv1.SelfTestStart{WorkspaceId: "work", Publication: &computerv1.AuthorityPublication{Generation: "3"}}, &selftestsvc.Execution{})
	if err != nil {
		t.Fatal(err)
	}
	if got := written(t, out); got != `{"operationId":"","workspaceId":"work","computerGeneration":"3","planVersion":"0"}` {
		t.Fatal(got)
	}
}
