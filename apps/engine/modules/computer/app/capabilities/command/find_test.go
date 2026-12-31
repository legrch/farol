package command

import (
	"testing"

	"github.com/legrch/farol/tests/support/commandfixture"
)

func TestFindAnswersTheOneLookAtTheLedger(t *testing.T) {
	h := newHarness(t)
	lease := reader{Execution: h.slot.Lease, connection: "configured"}
	found, err := h.capability().Find("operation", lease)
	if err != nil || !found.Missing || found.Reader == nil || found.Journal != h.journal || found.Process != nil || found.Stored != nil {
		t.Fatal("an operation this root does not own", found, err)
	}
	scope := commandfixture.Scope()
	for name, tc := range map[string]struct {
		state staged
		full  bool
		code  string
	}{
		"foreign":      {staged{Origin: scope, Service: h.owned.S}, false, "PROCESS_RESULT_UNAVAILABLE"},
		"no-origin":    {staged{Service: h.owned.S}, false, "PROCESS_UNAVAILABLE"},
		"no-engine":    {staged{Origin: scope}, false, "PROCESS_UNAVAILABLE"},
		"no-workspace": {staged{Origin: scope, Service: h.owned.S}, false, "PROCESS_UNAVAILABLE"},
		"full":         {staged{Origin: scope, Service: h.owned.S}, true, ""},
	} {
		p := tc.state.Attempt()
		p.full = tc.full
		h.stage("operation", p, true)
		asked := lease
		if name == "foreign" {
			asked.connection = "another"
		}
		found, err := h.capability().Find("operation", asked)
		if tc.code == "" {
			if err != nil || found.Missing || found.Process != h.owned.S || found.Workspace != nil || found.Stored != nil {
				t.Fatal(name, found, err)
			}
			continue
		}
		if f := commandfixture.FailureOf(t, err); f.Code != tc.code || f.Unknown || found != nil {
			t.Fatal(name, f)
		}
	}
}
