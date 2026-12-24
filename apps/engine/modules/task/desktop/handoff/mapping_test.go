package handoff

import (
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const id24 = "t-0123456789abcdef01234567"

func TestEveryAnswerFitsItsShape(t *testing.T) {
	row := handoffsvc.Row{TaskID: id24, Lifecycle: task.Running, Revision: 7}
	full := handoffsvc.Row{TaskID: id24, DispatchID: "dispatch", Lifecycle: task.Unknown, Pending: task.Create, CancelRequested: true, Revision: 1<<64 - 1}
	receipt := task.Receipt{State: task.Known, Code: "CODE", Reference: task.Reference{ThreadID: "thread", TurnID: "turn"}, Lifecycle: task.Completed, Result: "done"}
	project := &handoffsvc.Project{ProjectID: "project", WorkspaceID: "workspace", Folder: "/fixture/project", Provider: task.Codex, Model: "model",
		Sandbox: "read-only", ApprovalPolicy: "untrusted", ExpiresAt: time.Unix(2000, 5).In(time.FixedZone("east", 3600)), See: true}
	for name, value := range map[string]any{
		"TaskHandoffCatalogue": wireCatalogue(&handoffsvc.CatalogueResult{Project: project}),
		"TaskHandoffList":      wireList(&handoffsvc.ListResult{Rows: []handoffsvc.Row{row, full}, Next: id24}),
		"TaskHandoffStatus":    wireStatus(&handoffsvc.StatusResult{Row: full, Reference: receipt.Reference, Capabilities: task.Capabilities{Message: true}, MayNeedApproval: true}),
		"TaskHandoffResult":    wireResult(&handoffsvc.ResultResult{TaskID: id24, DispatchID: "dispatch", Lifecycle: task.Completed, Retained: true, Text: strings.Repeat("x", 65536)}),
		"TaskHandoffOperation": wireOperation(&handoffsvc.OperationResult{OperationID: "operation", TaskID: id24, Action: task.Create, Accepted: true, Receipt: receipt}),
		"TaskHandoffMutation":  wireMutation(&handoffsvc.CreateResult{TaskID: id24, Accepted: true, Receipt: task.Receipt{State: task.Uncertain}}),
		"TaskHandoffStopped":   wireStopped(&handoffsvc.StopResult{TaskID: id24, Requested: true, Ended: true, Receipt: receipt}),
	} {
		if out, ok := answer(name, value); !ok || out.Status != "ok" || out.Code != "" || len(out.Data) == 0 {
			t.Fatal(name, out, ok)
		}
	}
	// The fullest evidence fits, and none is nil rather than an empty one.
	full64 := &clientport.TurnEvidence{CommandCount: 70, ReportedPaths: []string{strings.Repeat("d/", 511) + "f", "src/a.go"}, UnnamedPathCount: 3, FileChangeCount: 2, FailedFileChangeCount: 1, OtherCount: 1,
		Gaps: []clientport.EvidenceGap{clientport.GapChangedPaths, clientport.GapCommandLines, clientport.GapHistory, clientport.GapExitCodes, clientport.GapOtherItems, clientport.GapTruncated}}
	for range 64 {
		full64.ReportedCommands = append(full64.ReportedCommands, clientport.ReportedCommand{ReportedExitCode: 255, HasExitCode: true})
	}
	if out, ok := answer("TaskHandoffStatus", wireStatus(&handoffsvc.StatusResult{Row: full, Reference: receipt.Reference, Evidence: full64, EvidenceState: handoffsvc.EvidenceRead})); !ok ||
		!strings.Contains(string(out.Data), `"reportedExitCode":255`) || !strings.Contains(string(out.Data), `{"path":"src/a.go"}`) || !strings.Contains(string(out.Data), `"evidenceState":"read"`) {
		t.Fatal(out, ok)
	}
	for _, state := range []handoffsvc.EvidenceState{handoffsvc.EvidenceUnreadable, handoffsvc.EvidenceTurnNotSeenEnded} {
		out, ok := answer("TaskHandoffStatus", wireStatus(&handoffsvc.StatusResult{Row: full, EvidenceState: state}))
		if !ok || !strings.Contains(string(out.Data), `"evidenceState":"`+string(state)+`"`) || strings.Contains(string(out.Data), `"evidence":`) {
			t.Fatal(state, out, ok)
		}
	}
	if out, ok := answer("TaskHandoffStatus", wireStatus(&handoffsvc.StatusResult{Row: full, Evidence: &clientport.TurnEvidence{}})); !ok || !strings.Contains(string(out.Data), `"reportedPaths":[]`) {
		t.Fatal(out, ok)
	}
	if none := wireStatus(&handoffsvc.StatusResult{}); none.Evidence != nil || none.EvidenceState != nil {
		t.Fatal("evidence out of nothing")
	}
	// What was not looked at just now is never told as observed.
	if wireStatus(&handoffsvc.StatusResult{}).Observed || !wireStatus(&handoffsvc.StatusResult{Observed: true}).Observed ||
		wireResult(&handoffsvc.ResultResult{}).Observed || !wireResult(&handoffsvc.ResultResult{Observed: true}).Observed {
		t.Fatal("observed is not carried")
	}
	// An empty catalogue and an empty list name their lists, never null.
	for name, value := range map[string]any{
		"TaskHandoffCatalogue": wireCatalogue(&handoffsvc.CatalogueResult{}),
		"TaskHandoffList":      wireList(&handoffsvc.ListResult{}),
	} {
		out, ok := answer(name, value)
		if !ok || !strings.Contains(string(out.Data), "[]") {
			t.Fatal(name, out, ok)
		}
	}
	if got := wireCatalogue(&handoffsvc.CatalogueResult{Project: project}).Projects[0]; got.ExpiresAt != "1970-01-01T00:33:20.000000005Z" || got.Revision != nil {
		t.Fatal(got)
	}
	project.ApprovalPolicy = "never"
	if out, ok := answer("TaskHandoffCatalogue", wireCatalogue(&handoffsvc.CatalogueResult{Project: project})); ok || out != nil {
		t.Fatal("a policy the wire does not name was told", out)
	}
}
