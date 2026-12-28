package handoff

import (
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAStatusTellsWhatWasLookedAt(t *testing.T) {
	full := handoffsvc.Row{TaskID: id24, DispatchID: "dispatch", Lifecycle: task.Unknown, Pending: task.Create, CancelRequested: true, Revision: 1<<64 - 1}
	tasks := &scripted{looked: &handoffsvc.StatusResult{Row: full, Reference: task.Reference{ThreadID: "thread", TurnID: "turn"}, Capabilities: task.Capabilities{Message: true}, MayNeedApproval: true}}
	ask := func() string {
		out := call(t, methods(tasks), "task.handoff.status", "", map[string]string{"taskId": id24}, nil)
		if out.Status != "ok" || out.Code != "" {
			t.Fatal(out.Status, out.Code)
		}
		return string(out.Data)
	}
	told := `{"row":{"taskId":"` + id24 + `","dispatchId":"dispatch","lifecycle":"outcome_unknown","pending":"create","cancelRequested":true,"revision":"18446744073709551615"},` +
		`"reference":{"threadId":"thread","turnId":"turn"},"capabilities":{"create":false,"continue":false,"resume":false,"message":true,"cancel":false},"mayNeedApproval":true,"observed":`
	// What was not looked at just now is never told as observed.
	if got := ask(); got != told+`false}` {
		t.Fatal(got)
	}
	tasks.looked.Observed = true
	if got := ask(); got != told+`true}` {
		t.Fatal(got)
	}
	// Evidence of nothing names its lists, never null.
	tasks.looked.Evidence = &clientport.TurnEvidence{}
	if got := ask(); got != told+`true,"evidence":{"reportedCommands":[],"commandCount":0,"reportedPaths":[],"unnamedPathCount":0,"fileChangeCount":0,"failedFileChangeCount":0,"otherCount":0,"gaps":[]}}` {
		t.Fatal(got)
	}
	tasks.looked.Evidence, tasks.looked.EvidenceState = &clientport.TurnEvidence{CommandCount: 2, ReportedPaths: []string{"src/\xffa.go"}, UnnamedPathCount: 3, FileChangeCount: 2, FailedFileChangeCount: 1, OtherCount: 4,
		ReportedCommands: []clientport.ReportedCommand{{HasExitCode: true}, {}}, Gaps: []clientport.EvidenceGap{clientport.GapHistory}}, handoffsvc.EvidenceRead
	if got := ask(); got != told+`true,"evidence":{"reportedCommands":[{"reportedExitCode":0},{}],"commandCount":2,"reportedPaths":[{"path":"src/�a.go"}],"unnamedPathCount":3,"fileChangeCount":2,`+
		`"failedFileChangeCount":1,"otherCount":4,"gaps":[{"kind":"history_completeness"}]},"evidenceState":"read"}` {
		t.Fatal(got)
	}
	for _, state := range []handoffsvc.EvidenceState{handoffsvc.EvidenceUnreadable, handoffsvc.EvidenceTurnNotSeenEnded} {
		tasks.looked.Evidence, tasks.looked.EvidenceState = nil, state
		if got := ask(); got != told+`true,"evidenceState":"`+string(state)+`"}` {
			t.Fatal(got)
		}
	}
}

func TestTheFullestEvidenceFits(t *testing.T) {
	full := &clientport.TurnEvidence{CommandCount: 70, ReportedPaths: []string{strings.Repeat("d/", 511) + "f", "src/a.go"}, UnnamedPathCount: 3, FileChangeCount: 2, FailedFileChangeCount: 1, OtherCount: 1,
		Gaps: []clientport.EvidenceGap{clientport.GapChangedPaths, clientport.GapCommandLines, clientport.GapHistory, clientport.GapExitCodes, clientport.GapOtherItems, clientport.GapTruncated}}
	for range 64 {
		full.ReportedCommands = append(full.ReportedCommands, clientport.ReportedCommand{ReportedExitCode: 255, HasExitCode: true})
	}
	tasks := &scripted{looked: &handoffsvc.StatusResult{Row: handoffsvc.Row{TaskID: id24, Lifecycle: task.Completed}, Evidence: full, EvidenceState: handoffsvc.EvidenceRead}}
	out := call(t, methods(tasks), "task.handoff.status", "", map[string]string{"taskId": id24}, nil)
	if out.Status != "ok" || strings.Count(string(out.Data), `"reportedExitCode":255`) != 64 || !strings.Contains(string(out.Data), `{"path":"src/a.go"}`) {
		t.Fatal(out.Status, out.Code, string(out.Data))
	}
}
