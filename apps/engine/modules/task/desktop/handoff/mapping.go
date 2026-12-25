package handoff

import (
	"cmp"
	"encoding/json"
	"strconv"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// answer is an ok outcome of one closed shape. A value the wire cannot name is
// not answered.
func answer(shape string, value any) (*envelope.Outcome, bool) {
	raw, err := json.Marshal(value)
	if err != nil || ipc.ValidateJSON(raw) != nil || wire.Validate(shape, raw) != nil {
		return nil, false
	}
	return &envelope.Outcome{Status: "ok", Data: raw}, true
}

// certain makes the certainty of a change's receipt explicit at the transport
// boundary: accepted is not started.
func certain(out *envelope.Outcome, value any) *envelope.Outcome {
	var receipt wire.TaskReceipt
	switch made := value.(type) {
	case wire.TaskHandoffMutation:
		receipt = made.Receipt
	case wire.TaskHandoffStopped:
		receipt = made.Receipt
	default:
		return out
	}
	switch receipt.State {
	case string(task.Known):
	case string(task.Rejected):
		out.Status, out.Code = "refused", cmp.Or(receipt.Code, task.ErrState.Error())
	default:
		out.Status, out.Code = "unknown", cmp.Or(receipt.Code, task.ErrUnknown.Error())
	}
	return out
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func wireCapabilities(c task.Capabilities) wire.TaskCapabilities {
	return wire.TaskCapabilities{Create: c.Create, Continue: c.Continue, Resume: c.Resume, Message: c.Message, Cancel: c.Cancel}
}

func wireReference(r task.Reference) wire.TaskReference {
	return wire.TaskReference{SessionId: optional(r.SessionID), ThreadId: optional(r.ThreadID), TurnId: optional(r.TurnID), InvocationId: optional(r.InvocationID)}
}

func wireReceipt(r task.Receipt) wire.TaskReceipt {
	return wire.TaskReceipt{State: string(r.State), Code: r.Code, Reference: wireReference(r.Reference), Lifecycle: optional(string(r.Lifecycle)), Result: r.Result, CancelRequested: r.CancelRequested}
}

func wireCatalogue(r *handoffsvc.CatalogueResult) wire.TaskHandoffCatalogue {
	out := wire.TaskHandoffCatalogue{Projects: []wire.TaskHandoffProject{}}
	if p := r.Project; p != nil {
		out.Projects = append(out.Projects, wire.TaskHandoffProject{ProjectId: p.ProjectID, WorkspaceId: p.WorkspaceID, Folder: p.Folder, Revision: optional(p.Revision),
			Provider: string(p.Provider), Model: p.Model, Sandbox: p.Sandbox, ApprovalPolicy: p.ApprovalPolicy, ExpiresAt: p.ExpiresAt.UTC().Format(time.RFC3339Nano),
			See: p.See, Control: p.Control, Capabilities: wireCapabilities(p.Capabilities)})
	}
	return out
}

func wireRow(r handoffsvc.Row) wire.TaskHandoffRow {
	return wire.TaskHandoffRow{TaskId: r.TaskID, DispatchId: optional(r.DispatchID), Lifecycle: string(r.Lifecycle), Pending: optional(string(r.Pending)),
		CancelRequested: r.CancelRequested, Revision: strconv.FormatUint(r.Revision, 10)}
}

func wireList(r *handoffsvc.ListResult) wire.TaskHandoffList {
	out := wire.TaskHandoffList{Rows: []wire.TaskHandoffRow{}, Next: optional(r.Next)}
	for _, row := range r.Rows {
		out.Rows = append(out.Rows, wireRow(row))
	}
	return out
}

func wireStatus(r *handoffsvc.StatusResult) wire.TaskHandoffStatus {
	return wire.TaskHandoffStatus{Row: wireRow(r.Row), Reference: wireReference(r.Reference), Capabilities: wireCapabilities(r.Capabilities), MayNeedApproval: r.MayNeedApproval, Observed: r.Observed,
		Evidence: wireEvidence(r.Evidence), EvidenceState: optional(string(r.EvidenceState))}
}

// wireEvidence is what Codex reported of an ended turn, nil when none was read.
// An exit code is given only where one was stored.
func wireEvidence(e *clientport.TurnEvidence) *wire.TaskHandoffEvidence {
	if e == nil {
		return nil
	}
	out := &wire.TaskHandoffEvidence{ReportedCommands: []wire.TaskHandoffReportedCommand{}, CommandCount: uint32(e.CommandCount),
		ReportedPaths: []wire.TaskHandoffReportedPath{}, UnnamedPathCount: uint32(e.UnnamedPathCount),
		FileChangeCount: uint32(e.FileChangeCount), FailedFileChangeCount: uint32(e.FailedFileChangeCount),
		OtherCount: uint32(e.OtherCount), Gaps: []wire.TaskHandoffGap{}}
	for _, command := range e.ReportedCommands {
		var reported wire.TaskHandoffReportedCommand
		if command.HasExitCode {
			code := uint32(command.ReportedExitCode)
			reported.ReportedExitCode = &code
		}
		out.ReportedCommands = append(out.ReportedCommands, reported)
	}
	for _, path := range e.ReportedPaths {
		out.ReportedPaths = append(out.ReportedPaths, wire.TaskHandoffReportedPath{Path: path})
	}
	for _, gap := range e.Gaps {
		out.Gaps = append(out.Gaps, wire.TaskHandoffGap{Kind: string(gap)})
	}
	return out
}

func wireResult(r *handoffsvc.ResultResult) wire.TaskHandoffResult {
	return wire.TaskHandoffResult{TaskId: r.TaskID, DispatchId: r.DispatchID, Lifecycle: string(r.Lifecycle), Retained: r.Retained, Observed: r.Observed, Text: r.Text}
}

func wireOperation(r *handoffsvc.OperationResult) wire.TaskHandoffOperation {
	return wire.TaskHandoffOperation{OperationId: r.OperationID, TaskId: r.TaskID, Action: string(r.Action), Accepted: r.Accepted, Receipt: wireReceipt(r.Receipt)}
}

func wireMutation(r *handoffsvc.CreateResult) wire.TaskHandoffMutation {
	return wire.TaskHandoffMutation{TaskId: r.TaskID, DispatchId: optional(r.DispatchID), Accepted: r.Accepted, Receipt: wireReceipt(r.Receipt)}
}

// wireFollow is that of a message and of a continue.
func wireFollow(r handoffsvc.MessageResult) wire.TaskHandoffMutation {
	return wire.TaskHandoffMutation{TaskId: r.TaskID, DispatchId: optional(r.DispatchID), Accepted: r.Accepted, Receipt: wireReceipt(r.Receipt)}
}

func wireStopped(r *handoffsvc.StopResult) wire.TaskHandoffStopped {
	return wire.TaskHandoffStopped{TaskId: r.TaskID, Requested: r.Requested, Ended: r.Ended, Receipt: wireReceipt(r.Receipt)}
}
