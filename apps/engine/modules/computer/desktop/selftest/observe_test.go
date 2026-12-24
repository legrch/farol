package selftest

import (
	"encoding/json"
	"errors"
	"testing"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func observeBody(t *testing.T, generation string, version *string) []byte {
	t.Helper()
	raw, err := json.Marshal(wire.ComputerSelfTestObserve{OperationId: testOperation, WorkspaceId: "work", ComputerGeneration: generation, PlanVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPlanVersionDefaultsOldClientsToOne(t *testing.T) {
	text := func(v string) *string { return &v }
	for _, c := range []struct {
		in   *string
		want uint8
	}{{nil, 1}, {text("1"), 1}, {text("2"), 2}, {text("3"), 3}, {text("4"), 4}, {text("5"), 1}, {text("04"), 1}} {
		if got := planVersion(c.in); got != c.want {
			t.Fatal(c.in, got)
		}
	}
}

// Observe binds the selection to the root's own identity and the requested
// version, and discloses the stored report under that binding.
func TestObserveReadsTheBoundSelection(t *testing.T) {
	version := "4"
	r := &rig{report: selftestsvc.Report{Status: "partial", Steps: []selftestsvc.Step{{Name: "scratch", Status: "pass", Operation: testOperation}, {Name: "git and hooks", Status: "not_tested"}}}}
	got := r.call(t, "computer.selftest.observe", desktop.Request{Body: observeBody(t, "3", &version)})
	if got != `ok  {"operationId":"00000000-0000-4000-8000-000000000001","workspaceId":"work","computerGeneration":"3","planVersion":"4","status":"partial","steps":[{"name":"scratch","status":"pass","operationId":"00000000-0000-4000-8000-000000000001"},{"name":"git and hooks","status":"not_tested"}]}` {
		t.Fatal(got)
	}
	if len(r.observed) != 1 || r.observed[0] != listedBinding(testOperation, 4) {
		t.Fatal("observed binding", r.observed)
	}
	r = &rig{observeErr: errors.New("outside the approved workspaces")}
	if got := r.call(t, "computer.selftest.observe", desktop.Request{Body: observeBody(t, "3", nil)}); got != "unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE " || r.observed[0].Version != 1 {
		t.Fatal(got, r.observed)
	}
}

func TestObserveRefusesANonCanonicalGenerationBeforeTheSlot(t *testing.T) {
	for _, generation := range []string{"03", "9007199254740992", "18446744073709551616"} {
		r := &rig{}
		if got := r.call(t, "computer.selftest.observe", desktop.Request{Body: observeBody(t, generation, nil)}); got != "refused invalid_ingress_request " || len(r.calls) != 0 {
			t.Fatal(generation, got, r.calls)
		}
	}
}
