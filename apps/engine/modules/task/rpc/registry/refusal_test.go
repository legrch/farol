package registry

import (
	"errors"
	"fmt"
	"testing"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func TestARefusalKeepsItsCodeAndCertainty(t *testing.T) {
	for _, c := range []struct {
		err          error
		status, code string
	}{
		{owner.ErrUnavailable, "refused", "TASK_STATE_UNAVAILABLE"},
		{owner.ErrUnready, "unavailable", "TASK_STATE_UNAVAILABLE"},
		{owner.ErrExcluded, "refused", "TASK_ROUTE_UNAVAILABLE"},
		{owner.ErrDraining, "refused", "TASK_OPERATION_IN_PROGRESS"},
		{owner.ErrUnconfirmed, "unknown", "TASK_STATE_UNCONFIRMED"},
		{registry.ErrCapacity, "refused", "TASK_CAPACITY_REACHED"},
		{registry.ErrDuplicate, "refused", "TASK_ROUTE_UNAVAILABLE"},
		{registry.ErrMissing, "refused", "TASK_NOT_FOUND"},
		{registry.ErrIdle, "refused", "TASK_NOT_RUNNING"},
		{registry.ErrStale, "refused", "TASK_TURN_STALE"},
		{registry.ErrValue, "refused", "TASK_COMMAND_INVALID"},
		{registry.ErrRevision, "refused", "TASK_STATE_UNAVAILABLE"},
		{registry.ErrBusy, "refused", "AGENT_ALREADY_RUNNING"},
	} {
		out, err := refusal(fmt.Errorf("wrapped: %w", c.err))
		if err != nil || out.Status != c.status || out.Code != c.code {
			t.Fatal(c.err, out, err)
		}
	}
	if out, err := refusal(fmt.Errorf("wrapped: %w", errRequest)); err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
		t.Fatal(out, err)
	}
	// Anything else is left to the server, which reports it as unknown.
	other := errors.New("other")
	if out, err := refusal(other); out != nil || !errors.Is(err, other) {
		t.Fatal(out, err)
	}
}
