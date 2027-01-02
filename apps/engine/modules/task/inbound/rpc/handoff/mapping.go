package handoff

import (
	"cmp"
	"strings"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

// text is a string that Codex or the file system gave, as a message can carry it.
func text(value string) string {
	return strings.ToValidUTF8(value, "\uFFFD")
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func capabilities(c task.Capabilities) *taskv1.HandoffCapabilities {
	return &taskv1.HandoffCapabilities{
		Create:   c.Create,
		Continue: c.Continue,
		Resume:   c.Resume,
		Message:  c.Message,
		Cancel:   c.Cancel,
	}
}

func reference(r task.Reference) *taskv1.HandoffReference {
	return &taskv1.HandoffReference{
		SessionId:    optional(r.SessionID),
		ThreadId:     optional(r.ThreadID),
		TurnId:       optional(r.TurnID),
		InvocationId: optional(r.InvocationID),
	}
}

func receipt(r task.Receipt) *taskv1.HandoffReceipt {
	return &taskv1.HandoffReceipt{
		State:           string(r.State),
		Code:            text(r.Code),
		Reference:       reference(r.Reference),
		Lifecycle:       optional(string(r.Lifecycle)),
		Result:          text(r.Result),
		CancelRequested: r.CancelRequested,
	}
}

func row(r handoffsvc.Row) *taskv1.HandoffRow {
	return &taskv1.HandoffRow{
		TaskId:          r.TaskID,
		DispatchId:      optional(r.DispatchID),
		Lifecycle:       string(r.Lifecycle),
		Pending:         optional(string(r.Pending)),
		CancelRequested: r.CancelRequested,
		Revision:        r.Revision,
	}
}

func mutation(taskID, dispatchID string, accepted bool, told task.Receipt) *taskv1.HandoffMutation {
	return &taskv1.HandoffMutation{
		TaskId:     taskID,
		DispatchId: optional(dispatchID),
		Accepted:   accepted,
		Receipt:    receipt(told),
	}
}

// certain makes the certainty of a change's receipt that of its outcome: accepted
// is not started.
func certain[Out interface {
	GetReceipt() *taskv1.HandoffReceipt
}](out Out) (status, code string) {
	told := out.GetReceipt()
	switch task.ReceiptState(told.GetState()) {
	case task.Known:
		return "", ""
	case task.Rejected:
		return "refused", cmp.Or(told.GetCode(), domain.ErrState.Error())
	}
	return "unknown", cmp.Or(told.GetCode(), domain.ErrUnknown.Error())
}
