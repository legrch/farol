package handoff

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/envelope"
)

// failures names what each refusal of the handoff operations is on the wire.
// Anything else is unknown.
var failures = []struct {
	err    error
	status string
}{
	// Another call is running the operation: never a refusal.
	{capability.ErrHandoffHeld, "unknown"},
	{handoffsvc.ErrRevision, "refused"},
	{handoffsvc.ErrDispatch, "refused"},
	{task.ErrInvalid, "refused"},
	{task.ErrIdentity, "refused"},
	{task.ErrNotFound, "refused"},
	{task.ErrConflict, "refused"},
	{task.ErrState, "refused"},
	{task.ErrBusy, "refused"},
	{task.ErrUnsupported, "unavailable"},
	{task.ErrUnavailable, "unavailable"},
}

// refusal answers a failed call. It carries no data. An error that nothing here
// names, and an answer that the wire cannot carry, leave the outcome unknown.
func refusal(err error) (*envelope.Outcome, error) {
	code := func(err error) string {
		// The wire has one name for a request that does not read.
		if errors.Is(err, task.ErrInvalid) {
			return "TASK_INPUT_INVALID"
		}
		return err.Error()
	}
	// Uncertainty wins over any refusal joined to it.
	if !errors.Is(err, task.ErrUnknown) {
		for _, known := range failures {
			if errors.Is(err, known.err) {
				return &envelope.Outcome{Status: known.status, Code: code(known.err)}, nil
			}
		}
	}
	return &envelope.Outcome{Status: "unknown", Code: task.ErrUnknown.Error()}, nil
}
