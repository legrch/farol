package registry

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestARefusalKeepsItsCodeAndCertainty(t *testing.T) {
	for _, c := range []struct {
		err          error
		status, code string
	}{
		{owner.ErrUnavailable, "refused", "TASK_STATE_UNAVAILABLE"},
		{failure.New(failure.Unavailable, "TASK_STATE_UNAVAILABLE"), "unavailable", "TASK_STATE_UNAVAILABLE"},
		{failure.New(failure.Refused, "TASK_ROUTE_UNAVAILABLE"), "refused", "TASK_ROUTE_UNAVAILABLE"},
		{failure.New(failure.Refused, "TASK_OPERATION_IN_PROGRESS"), "refused", "TASK_OPERATION_IN_PROGRESS"},
		{failure.New(failure.Unknown, "TASK_STATE_UNCONFIRMED"), "unknown", "TASK_STATE_UNCONFIRMED"},
		{conversation.ErrCapacity, "refused", "TASK_CAPACITY_REACHED"},
		{conversation.ErrDuplicate, "refused", "TASK_ROUTE_UNAVAILABLE"},
		{conversation.ErrMissing, "refused", "TASK_NOT_FOUND"},
		{conversation.ErrIdle, "refused", "TASK_NOT_RUNNING"},
		{conversation.ErrStale, "refused", "TASK_TURN_STALE"},
		{conversation.ErrValue, "refused", "TASK_COMMAND_INVALID"},
		{conversation.ErrRevision, "refused", "TASK_STATE_UNAVAILABLE"},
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
