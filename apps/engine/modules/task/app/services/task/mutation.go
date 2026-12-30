package task

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type mutationCommand struct {
	OperationID, TaskID, Message string
	Action                       task.Action
}

type mutationResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

func response(op task.Intent, receipt task.Receipt) *mutationResult {
	return &mutationResult{op.OperationID, op.TaskID, receipt}
}

func validRequest(req mutationCommand) bool {
	return task.ID(req.OperationID) && task.ID(req.TaskID) && ((req.Action == task.Cancel && req.Message == "") || (req.Action != task.Cancel && task.Text(req.Message, 32768)))
}

func exactTargetValid(dispatchID string, reference task.Reference) bool {
	return task.ID(dispatchID) && (reference.Complete(task.Codex) || reference.Complete(task.Claude))
}

// Exact targets cannot be supplied to legacy replay, or changed after an
// original operation is published. Reference is already part of that intent.
func exactTargetMatches(intent task.Intent, dispatchID string, reference *task.Reference) bool {
	if reference == nil {
		return intent.ExactDispatchID == ""
	}
	return intent.ExactDispatchID == dispatchID && intent.Expected == *reference
}
