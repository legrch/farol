package registry

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is an admitted body that has no meaning.
var errRequest = errors.New("registry_request_refused")

// codes are the words of the domain's refusals on the wire. A code a caller of
// the desktop app already sees keeps its spelling.
var codes = []struct {
	err  error
	code string
}{
	{conversation.ErrCapacity, "TASK_CAPACITY_REACHED"},
	// Today's "New task" answers a taken identity with this word.
	{conversation.ErrDuplicate, "TASK_ROUTE_UNAVAILABLE"},
	{conversation.ErrMissing, "TASK_NOT_FOUND"},
	{conversation.ErrIdle, "TASK_NOT_RUNNING"},
	{conversation.ErrStale, "TASK_TURN_STALE"},
	{conversation.ErrValue, "TASK_COMMAND_INVALID"},
	{conversation.ErrRevision, owner.ErrUnavailable.Code()},
	{conversation.ErrPending, "TASK_OPERATION_IN_PROGRESS"},
	{conversation.ErrFixtures, "TASKS_UNAVAILABLE"},
	{conversation.ErrUnwritable, "TASK_STATE_UNAVAILABLE"},
	{conversation.ErrUnverified, "CHATGPT_CONNECTION_NOT_VERIFIED"},
	{conversation.ErrPageless, "TASK_ROUTE_UNAVAILABLE"},
}

// refusal is the closed answer to a change that was not made, or that may have
// been stored. Any other failure stays an error, which the server reports as
// unknown.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	var own *failure.Error
	if errors.As(err, &own) {
		status := "refused"
		switch own.Kind() {
		case failure.Unavailable:
			status = "unavailable"
		case failure.Unknown:
			status = "unknown"
		}
		return &envelope.Outcome{Status: status, Code: own.Code()}, nil
	}
	for _, known := range codes {
		if errors.Is(err, known.err) {
			return &envelope.Outcome{Status: "refused", Code: known.code}, nil
		}
	}
	return nil, err
}
