package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// control changes a known dispatch. A continue and a message name the dispatch
// only, and bind it to the same snapshot whose revision the journal admits: the
// latest state is never put in its place and no new admission epoch is selected.
// A cancel names the dispatch and the complete provider reference, and may take
// the place of a message or stop of unknown outcome, which is never known once
// this one is stored, and pending until then.
func (t *turn) control(ctx context.Context, req capability.HandoffEffect) (none task.Receipt, err error) {
	expectedDispatchID, replaces := req.DispatchID, ""
	var expectedReference *task.Reference
	if req.Action == task.Cancel {
		if !exactTargetValid(req.DispatchID, req.Expected) {
			return none, task.ErrInvalid
		}
		req.Message, expectedReference, replaces = "", &req.Expected, req.Replaces
	} else if !task.ID(req.DispatchID) {
		return none, task.ErrInvalid
	}
	if !validRequest(req) {
		return none, task.ErrInvalid
	}
	if replay, found, err := t.replay(ctx, req, expectedDispatchID, expectedReference); found {
		return replay, err
	}
	if !t.effects {
		return none, task.ErrUnsupported
	}
	before, err := t.route.Read(ctx, req.TaskID)
	if err != nil {
		return none, classifiedRead(err)
	}
	if before == nil {
		return none, task.ErrNotFound
	}
	if expectedDispatchID != "" && before.Task.DispatchID != expectedDispatchID {
		return none, task.ErrIdentity
	}
	if expectedReference != nil && before.Task.Reference != *expectedReference {
		return none, task.ErrIdentity
	}
	if before.Pending != replaces {
		return none, task.ErrUnknown
	}
	if err := t.permitted(ctx, req.Action, before.Task.Binding); err != nil {
		return none, err
	}
	if before.Task.Binding.Provider != task.Codex {
		return none, task.ErrUnavailable
	}
	caps, err := t.provider.Supports(ctx, before.Task.Binding)
	if err != nil {
		return none, err
	}
	if !caps.Supports(req.Action) {
		return none, task.ErrUnsupported
	}
	if !before.Task.Allows(req.Action, caps) {
		return none, task.ErrState
	}
	intent := task.Intent{OperationID: req.OperationID, TaskID: req.TaskID, Action: req.Action, Binding: before.Task.Binding, Parent: before.Task.Parent, Expected: before.Task.Reference}
	if expectedReference != nil {
		intent.ExactDispatchID = expectedDispatchID
	}
	return t.execute(ctx, req.Message, intent, *before, expectedDispatchID)
}

func classifiedRead(err error) error {
	if errors.Is(err, task.ErrNotFound) {
		return task.ErrNotFound
	}
	return task.ErrUnknown
}

func exactTargetValid(dispatchID string, reference task.Reference) bool {
	return task.ID(dispatchID) && (reference.Complete(task.Codex) || reference.Complete(task.Claude))
}
