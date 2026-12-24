package registry

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	"github.com/legrch/farol/transport/desktop"
)

// codes are the words of the domain's refusals on the wire. A code a caller of
// the desktop app already sees keeps its spelling.
var codes = []struct {
	err  error
	code string
}{
	{registry.ErrCapacity, "TASK_CAPACITY_REACHED"},
	// Today's "New task" answers a taken identity with this word.
	{registry.ErrDuplicate, "TASK_ROUTE_UNAVAILABLE"},
	{registry.ErrMissing, "TASK_NOT_FOUND"},
	{registry.ErrIdle, "TASK_NOT_RUNNING"},
	{registry.ErrStale, "TASK_TURN_STALE"},
	{registry.ErrValue, "TASK_COMMAND_INVALID"},
	{registry.ErrRevision, owner.ErrUnavailable.Code()},
	{registry.ErrBusy, "AGENT_ALREADY_RUNNING"},
	{registry.ErrUnresolved, "AGENT_ASSIGNMENT_OUTCOME_UNKNOWN"},
	{registry.ErrPending, "TASK_OPERATION_IN_PROGRESS"},
	{registry.ErrFixtures, "TASKS_UNAVAILABLE"},
	{registry.ErrUnwritable, "TASK_STATE_UNAVAILABLE"},
	{registry.ErrUnverified, "CHATGPT_CONNECTION_NOT_VERIFIED"},
	{registry.ErrPageless, "TASK_ROUTE_UNAVAILABLE"},
	{registry.ErrUnbound, "TASK_CANCEL_NOT_YET_BOUND"},
	{registry.ErrClosing, "TASK_CLOSING"},
	{registry.ErrClaimed, "TASK_ROUTE_BUSY"},
	{registry.ErrIdentity, "TASK_IDENTITY_INVALID"},
}

// refusal is the closed answer to a change that was not made, or that may have
// been stored. Any other failure stays an error, which the server reports as
// unknown.
func refusal(err error) (*desktop.Outcome, error) {
	var own *failure.Error
	if errors.As(err, &own) {
		status := "refused"
		switch own.Kind() {
		case failure.Unavailable:
			status = "unavailable"
		case failure.Unknown:
			status = "unknown"
		}
		return &desktop.Outcome{Status: status, Code: own.Code()}, nil
	}
	for _, known := range codes {
		if errors.Is(err, known.err) {
			return &desktop.Outcome{Status: "refused", Code: known.code}, nil
		}
	}
	return nil, err
}
