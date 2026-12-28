package delegation

import (
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	observationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/observation"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

// text is s with a mark for every byte that is no text: a message holds nothing
// else, and JSON would mark each of them too.
func text(s string) string { return string([]rune(s)) }

func optional(value string) *string {
	if value == "" {
		return nil
	}
	value = text(value)
	return &value
}

func reference(r controlct.Reference) *taskv1.DelegationReference {
	return &taskv1.DelegationReference{SessionId: optional(r.SessionID), ThreadId: optional(r.ThreadID), TurnId: optional(r.TurnID), InvocationId: optional(r.InvocationID)}
}

func observedReference(r observationct.Reference) *taskv1.DelegationReference {
	return reference(controlct.Reference{SessionID: r.SessionID, ThreadID: r.ThreadID, TurnID: r.TurnID, InvocationID: r.InvocationID})
}

func root(r controlct.Root) *taskv1.Root {
	return &taskv1.Root{Path: text(r.Path), Device: text(r.Device), Inode: text(r.Inode), GitCommonDirectory: text(r.GitCommonDirectory)}
}

func bound(b controlct.Binding) *taskv1.Binding {
	return &taskv1.Binding{Provider: text(string(b.Provider)), ProfileId: text(b.ProfileID), HostId: text(b.HostID), ProjectId: text(b.ProjectID), WorkspaceId: text(b.WorkspaceID),
		Project: root(b.Project), Writer: root(b.Writer), ModelAlias: text(b.ModelAlias), Model: text(b.Model), Effort: text(b.Effort), ConfigDigest: text(b.ConfigDigest)}
}

func resolution(r *controlct.ResolveResponse) *taskv1.DelegationResolution {
	c := r.Capabilities
	return &taskv1.DelegationResolution{Binding: bound(r.Binding), Capabilities: &taskv1.DelegationCapabilities{Create: c.Create, Continue: c.Continue, Resume: c.Resume, Message: c.Message, Cancel: c.Cancel}}
}

func receipt(r controlct.Receipt) *taskv1.DelegationReceipt {
	return &taskv1.DelegationReceipt{State: text(string(r.State)), Code: text(r.Code), Reference: reference(r.Reference), Lifecycle: optional(string(r.Lifecycle)), Result: text(r.Result), CancelRequested: r.CancelRequested}
}

func mutation(r *controlct.MutationResponse) *taskv1.DelegationMutation {
	return &taskv1.DelegationMutation{OperationId: text(r.OperationID), TaskId: text(r.TaskID), Receipt: receipt(r.Receipt)}
}

// certain makes the certainty of a retained receipt that of the outcome, which
// still carries the receipt.
func certain(out *taskv1.DelegationMutation) (status, code string) {
	told := out.GetReceipt()
	switch controlct.ReceiptState(told.GetState()) {
	case controlct.Uncertain:
		return "unknown", told.GetCode()
	case controlct.Rejected:
		return "refused", told.GetCode()
	}
	return "", ""
}

func status(r *controlct.StatusResponse) *taskv1.DelegationStatus {
	return &taskv1.DelegationStatus{TaskId: text(r.TaskID), Binding: bound(r.Binding), ParentThreadId: text(r.Parent.ThreadID), ParentTurnId: text(r.Parent.TurnID), Reference: reference(r.Reference), Lifecycle: text(string(r.Lifecycle)),
		DispatchId: optional(r.DispatchID), PendingOperationId: optional(r.PendingOperationID), DeliveryDispatchId: optional(r.DeliveryDispatchID), CancelRequested: r.CancelRequested}
}

func dispatched(r *DispatchResponse) *taskv1.DelegationDispatch {
	return &taskv1.DelegationDispatch{TaskId: text(r.TaskID), DispatchId: text(r.DispatchID), Reference: reference(r.Reference), Lifecycle: text(string(r.Lifecycle)), Pending: r.Pending, Retained: r.Retained,
		Text: text(r.Text), ResultEvidence: text(r.ResultEvidence), Delivery: text(r.Delivery)}
}

func operation(r *controlct.OperationResponse) *taskv1.DelegationOperation {
	return &taskv1.DelegationOperation{OperationId: text(r.OperationID), TaskId: text(r.TaskID), Action: text(string(r.Action)), Lineage: reference(r.Lineage), Receipt: receipt(r.Receipt)}
}

func observation(r *observationct.Response) *taskv1.DelegationObservation {
	events := make([]*taskv1.DelegationEvent, 0, len(r.Events))
	for _, e := range r.Events {
		events = append(events, &taskv1.DelegationEvent{RunId: text(e.RunID), DispatchId: text(e.DispatchID), EventId: text(e.EventID), StreamId: text(e.StreamID),
			Generation: e.Generation, SourceSequence: e.SourceSequence, Sequence: e.Sequence, TimestampMillis: e.TimestampMillis,
			Kind: text(e.Kind), Source: text(e.Source), ReportedLifecycle: text(e.ReportedLifecycle), Reference: observedReference(e.Reference), ItemId: optional(e.ItemID),
			HasExitCode: e.HasExitCode, ExitCode: int32(e.ExitCode), PlanSteps: uint32(e.PlanSteps), CompletedSteps: uint32(e.CompletedSteps)})
	}
	return &taskv1.DelegationObservation{TaskId: text(r.TaskID), DispatchId: text(r.DispatchID), Reference: observedReference(r.Reference), Events: events,
		Next: &taskv1.DelegationCursor{StreamId: text(r.Next.StreamID), Generation: r.Next.Generation, Sequence: r.Next.Sequence},
		Gap:  r.Gap, More: r.More, SourceGap: r.SourceGap, Pending: r.Pending, Retained: r.Retained, Lifecycle: text(r.Lifecycle), Result: text(r.Result), ResultEvidence: text(r.ResultEvidence), Delivery: text(r.Delivery)}
}
