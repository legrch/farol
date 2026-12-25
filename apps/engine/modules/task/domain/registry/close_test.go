package registry

import (
	"slices"
	"testing"
)

func TestCloseRemovesOneTaskAndFreesItsPlace(t *testing.T) {
	r := admit(t, Registry{}, 1, 2, 3, 4, 5)
	r = ok(t)(r.Close("task-2"))
	if !slices.Equal(ids(r), []string{"task-1", "task-3", "task-4", "task-5"}) || r.Revision() != 6 {
		t.Fatalf("%d %v", r.Revision(), ids(r))
	}
	if _, found := r.Task("task-2"); found {
		t.Fatal("the closed task is still there")
	}
	refused(t, r, ErrMissing)(r.Close("task-2"))
	admit(t, r, 6)
}

func TestAnAgentThatOwesAResultHoldsItsTask(t *testing.T) {
	r := admit(t, Registry{}, 1)
	for _, owed := range []AgentSummary{summary(AgentRunning, DeliveryNone), summary(AgentCompleted, DeliveryPending)} {
		held := ok(t)(r.SetAgent("task-1", owed))
		refused(t, held, ErrBusy)(held.Close("task-1"))
	}
	ok(t)(ok(t)(r.SetAgent("task-1", summary(AgentCompleted, DeliveryAcknowledged))).Close("task-1"))
}

// KNOWN defect, kept until it is fixed on its own: an unknown outcome can be
// closed, which drops the obligation an update waits on.
func TestKNOWNAnUnknownTaskCanBeClosed(t *testing.T) {
	r := admit(t, Registry{}, 1)
	ok(t)(ok(t)(r.Observe("task-1", ActivityUnknown)).Close("task-1"))
	ok(t)(ok(t)(r.SetAgent("task-1", summary(AgentUnknown, DeliveryPending))).Close("task-1"))
}
