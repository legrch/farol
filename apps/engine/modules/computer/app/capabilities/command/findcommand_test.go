package command

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func TestFindAnswersTheOneLookAtTheLedger(t *testing.T) {
	h := newHarness(t)
	lease := reader{
		Execution:  h.slot.Lease,
		caller:     identity.ChatGPT,
		connection: "configured",
	}
	found, err := h.capability().FindCommand(capabilityport.FindCommandParams{
		Operation: "operation",
		Reader:    lease,
	})
	if err != nil || !found.Missing || found.Reader == nil || found.Journal != h.journal || found.Process != nil || found.Stored != nil {
		t.Fatal("an operation this root does not own", found, err)
	}
	scope := commandfixture.Scope()
	for name, tc := range map[string]struct {
		state staged
		full  bool
		code  string
	}{
		"foreign": {staged{
			Origin:  scope,
			Service: h.owned.S,
		}, false, "PROCESS_RESULT_UNAVAILABLE"},
		"no-origin": {staged{
			Owner:   h.slot,
			Service: h.owned.S,
		}, false, "PROCESS_UNAVAILABLE"},
		"no-engine": {staged{Origin: scope}, false, "PROCESS_UNAVAILABLE"},
		"no-workspace": {staged{
			Origin:  scope,
			Service: h.owned.S,
		}, false, "PROCESS_UNAVAILABLE"},
		"full": {staged{
			Origin:  scope,
			Service: h.owned.S,
		}, true, ""},
	} {
		p := tc.state.Attempt()
		p.full = tc.full
		h.stage("operation", p, true)
		asked := lease
		if name == "foreign" {
			asked.connection = "another"
		}
		found, err := h.capability().FindCommand(capabilityport.FindCommandParams{
			Operation: "operation",
			Reader:    asked,
		})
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

func TestForeignAdmissionIsHiddenBeforeReservationAndAfterRefusal(t *testing.T) {
	h := newHarness(t)
	other := h.slot.Served
	other.Client = identity.ClaudeLocal
	lease := reader{
		Execution:  h.slot.Lease,
		caller:     other.Client,
		connection: other.ConnectionID(),
	}
	c := h.capability()
	start, err := c.Begin(t.Context(), attempted(h, "pending"))
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"pending", "refused"} {
		if phase == "refused" {
			start.Refuse(uncertain())
		}
		if result, err := c.FindCommand(capabilityport.FindCommandParams{
			Operation: "pending",
			Reader:    lease,
		}); result != nil || commandfixture.FailureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
			t.Fatal(phase, result, err)
		}
	}
}
