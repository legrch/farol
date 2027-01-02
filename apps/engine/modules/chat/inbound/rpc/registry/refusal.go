package registry

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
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
	{domain.ErrCapacity, "TASK_CAPACITY_REACHED"},
	// Today's "New task" answers a taken identity with this word.
	{domain.ErrDuplicate, "TASK_ROUTE_UNAVAILABLE"},
	{domain.ErrConversationMissing, "TASK_NOT_FOUND"},
	{domain.ErrIdle, "TASK_NOT_RUNNING"},
	{domain.ErrStale, "TASK_TURN_STALE"},
	{domain.ErrConversationValue, "TASK_COMMAND_INVALID"},
	{domain.ErrRevision, registrysvc.ErrUnavailable.Code()},
	{domain.ErrOperationPending, "TASK_OPERATION_IN_PROGRESS"},
	{domain.ErrFixtures, "TASKS_UNAVAILABLE"},
	{domain.ErrUnwritable, "TASK_STATE_UNAVAILABLE"},
	{domain.ErrUnverified, "CHATGPT_CONNECTION_NOT_VERIFIED"},
	{domain.ErrPageless, "TASK_ROUTE_UNAVAILABLE"},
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
		return &envelope.Outcome{
			Status: status,
			Code:   own.Code(),
		}, nil
	}
	for _, known := range codes {
		if errors.Is(err, known.err) {
			return &envelope.Outcome{
				Status: "refused",
				Code:   known.code,
			}, nil
		}
	}
	return nil, err
}
