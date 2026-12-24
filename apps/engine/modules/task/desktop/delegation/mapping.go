package delegation

import (
	control "github.com/legrch/farol/apps/engine/modules/task/contracts/control"
	observation "github.com/legrch/farol/apps/engine/modules/task/contracts/observation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Explicit value mapping keeps module DTOs independent from the shared wire.
func wireOptional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
func wireReference(r control.Reference) wire.TaskReference {
	return wire.TaskReference{SessionId: wireOptional(r.SessionID), ThreadId: wireOptional(r.ThreadID), TurnId: wireOptional(r.TurnID), InvocationId: wireOptional(r.InvocationID)}
}
func wireObservedReference(r observation.Reference) wire.TaskReference {
	return wireReference(control.Reference{SessionID: r.SessionID, ThreadID: r.ThreadID, TurnID: r.TurnID, InvocationID: r.InvocationID})
}
func wireRoot(r control.Root) wire.TaskRoot {
	return wire.TaskRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
}

// WireBinding and WireOutcome also shape the selected Codex read.
func WireBinding(b control.Binding) wire.TaskBinding {
	return wire.TaskBinding{Provider: string(b.Provider), ProfileId: b.ProfileID, HostId: b.HostID, ProjectId: b.ProjectID, WorkspaceId: b.WorkspaceID, Project: wireRoot(b.Project), Writer: wireRoot(b.Writer), ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest}
}
func wireResolution(r *control.ResolveResponse) wire.TaskResolution {
	return wire.TaskResolution{Binding: WireBinding(r.Binding), Capabilities: wire.TaskCapabilities{Create: r.Capabilities.Create, Continue: r.Capabilities.Continue, Resume: r.Capabilities.Resume, Message: r.Capabilities.Message, Cancel: r.Capabilities.Cancel}}
}
func wireReceipt(r control.Receipt) wire.TaskReceipt {
	return wire.TaskReceipt{State: string(r.State), Code: r.Code, Reference: wireReference(r.Reference), Lifecycle: wireOptional(string(r.Lifecycle)), Result: r.Result, CancelRequested: r.CancelRequested}
}
func wireMutation(r *control.MutationResponse) (*envelope.Outcome, error) {
	out, err := WireOutcome("TaskMutation", wire.TaskMutation{OperationId: r.OperationID, TaskId: r.TaskID, Receipt: wireReceipt(r.Receipt)})
	if err != nil {
		return nil, err
	}
	// The retained receipt's certainty is explicit at the transport boundary.
	switch r.Receipt.State {
	case control.Uncertain:
		out.Status = "unknown"
		out.Code = r.Receipt.Code
	case control.Rejected:
		out.Status = "refused"
		out.Code = r.Receipt.Code
	}
	return out, nil
}
func wireStatus(r *control.StatusResponse) wire.TaskStatus {
	return wire.TaskStatus{TaskId: r.TaskID, Binding: WireBinding(r.Binding), ParentThreadId: r.Parent.ThreadID, ParentTurnId: r.Parent.TurnID, Reference: wireReference(r.Reference), Lifecycle: string(r.Lifecycle), DispatchId: wireOptional(r.DispatchID), PendingOperationId: wireOptional(r.PendingOperationID), DeliveryDispatchId: wireOptional(r.DeliveryDispatchID), CancelRequested: r.CancelRequested}
}
func wireDispatch(r *DispatchResponse) wire.TaskDispatch {
	return wire.TaskDispatch{TaskId: r.TaskID, DispatchId: r.DispatchID, Reference: wireReference(r.Reference), Lifecycle: string(r.Lifecycle), Pending: r.Pending, Retained: r.Retained, Text: r.Text, ResultEvidence: r.ResultEvidence, Delivery: r.Delivery}
}
func wireOperation(r *control.OperationResponse) wire.TaskOperation {
	return wire.TaskOperation{OperationId: r.OperationID, TaskId: r.TaskID, Action: string(r.Action), Lineage: wireReference(r.Lineage), Receipt: wireReceipt(r.Receipt)}
}
func wireObservation(r *observation.Response) wire.TaskObservation {
	events := make([]wire.TaskEvent, 0, len(r.Events))
	for _, e := range r.Events {
		events = append(events, wire.TaskEvent{RunId: e.RunID, DispatchId: e.DispatchID, EventId: e.EventID, StreamId: e.StreamID, Generation: envelope.Decimal(e.Generation), SourceSequence: envelope.Decimal(e.SourceSequence), Sequence: envelope.Decimal(e.Sequence), TimestampMillis: envelope.Decimal(e.TimestampMillis), Kind: e.Kind, Source: e.Source, ReportedLifecycle: e.ReportedLifecycle, Reference: wireObservedReference(e.Reference), ItemId: wireOptional(e.ItemID), HasExitCode: e.HasExitCode, ExitCode: int32(e.ExitCode), PlanSteps: uint32(e.PlanSteps), CompletedSteps: uint32(e.CompletedSteps)})
	}
	return wire.TaskObservation{TaskId: r.TaskID, DispatchId: r.DispatchID, Reference: wireObservedReference(r.Reference), Events: events, Next: wire.TaskCursor{StreamId: r.Next.StreamID, Generation: envelope.Decimal(r.Next.Generation), Sequence: envelope.Decimal(r.Next.Sequence)}, Gap: r.Gap, More: r.More, SourceGap: r.SourceGap, Pending: r.Pending, Retained: r.Retained, Lifecycle: r.Lifecycle, Result: r.Result, ResultEvidence: r.ResultEvidence, Delivery: r.Delivery}
}
