package handoff

import (
	"errors"
	"slices"
	"testing"

	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestOwnerStopCarriesItsNamesAndTellsItsReceipt(t *testing.T) {
	owned := &ownerScript{}
	owned.stopped = ownersvc.StopHandoffResult{
		TaskID:    "t-000000000000000000000001",
		Requested: true,
		Receipt:   task.Receipt{State: task.Uncertain},
	}
	asked := press()
	out := callOwner(t, owned, "task.owner.stop", "press", asked)
	if out.Status != "unknown" || len(out.Data) == 0 ||
		!slices.Equal(owned.stops, []ownersvc.StopHandoffCommand{{
			OperationID:    "press",
			TaskID:         "t-000000000000000000000001",
			DispatchID:     "dispatch-1",
			DeadlineMillis: asked.DeadlineMillis,
		}}) {
		t.Fatal(out.Status, out.Code, owned.stops)
	}
	for _, c := range []struct {
		err    error
		status string
		code   string
	}{
		{domain.ErrUnavailable, "unavailable", "TASK_UNAVAILABLE"},
		{domain.ErrNotFound, "refused", "TASK_NOT_FOUND"},
		{errors.Join(domain.ErrUnknown, domain.ErrNotFound), "unknown", "TASK_OUTCOME_UNKNOWN"},
	} {
		owned.err = c.err
		if out := callOwner(t, owned, "task.owner.stop", "press", press()); out.Status != c.status || out.Code != c.code || len(out.Data) != 0 {
			t.Fatal(c.err, out.Status, out.Code)
		}
	}
}
