package workspace

import (
	"context"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func verifyQuery(r CatalogueQuery, workspaceID string) capability.VerificationInspection {
	return capability.VerificationInspection{Execution: connector.Execution{OwnerID: r.OwnerID, SessionID: r.SessionID, TaskID: r.TaskID,
		TaskEpoch: strconv.FormatUint(r.TaskEpoch, 10), ParticipantID: r.ParticipantID, TurnID: r.TurnID, Generation: strconv.FormatUint(r.Generation, 10)}, WorkspaceID: workspaceID, CallID: r.CallID,
		Catalogue: workspaceID == ""}
}

// A workspace verification inspects that workspace's root once and lists
// nothing else; a catalogue verification needs an explicitly empty catalogue.
func TestVerifyInspectsTheWorkspaceOrTheEmptyCatalogue(t *testing.T) {
	s, p, _, n, _, r := discoveryFixture(t)
	out, err := s.verify(context.Background(), verifyQuery(r, "work"))
	if err != nil || out == nil || out.WorkspaceID != "work" || out.CallID != r.CallID || len(n.lists) != 1 || n.lists[0] != "work:." || len(n.reads) != 0 {
		t.Fatal("workspace verification", out, err, n.lists)
	}
	out, err = s.verify(context.Background(), verifyQuery(r, ""))
	if out != nil || err == nil {
		t.Fatal("a catalogue with a workspace proved emptiness", out, err)
	}
	expectFailure(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	p.p.Grant.Workspaces, n.lists = nil, nil
	out, err = s.verify(context.Background(), verifyQuery(r, ""))
	if err != nil || out == nil || out.WorkspaceID != "" || out.CallID != r.CallID || len(n.lists) != 0 {
		t.Fatal("empty catalogue verification", out, err, n.lists)
	}
}

// The inspection's own failures pass through classified, and a malformed or
// crossed execution is refused before any native effect.
func TestVerifyKeepsTheInspectionFailure(t *testing.T) {
	s, _, _, n, _, r := discoveryFixture(t)
	n.list = func(store.ListRequest) (*store.ListResponse, error) {
		return nil, authority.Fail("WORKSPACE_RACE_DETECTED", "native-workspace")
	}
	out, err := s.verify(context.Background(), verifyQuery(r, "work"))
	if out != nil {
		t.Fatal("failed inspection proved", out)
	}
	expectFailure(t, err, "WORKSPACE_RACE_DETECTED", "native-workspace")
	n.lists = nil
	for name, crossed := range map[string]func(*connector.Execution){
		"malformed epoch":        func(e *connector.Execution) { e.TaskEpoch = "x" },
		"malformed generation":   func(e *connector.Execution) { e.Generation = "x" },
		"overflowing generation": func(e *connector.Execution) { e.Generation = "18446744073709551616" },
		"another turn":           func(e *connector.Execution) { e.TurnID = "other" },
	} {
		for _, workspaceID := range []string{"work", ""} {
			query := verifyQuery(r, workspaceID)
			crossed(&query.Execution)
			out, err = s.verify(context.Background(), query)
			if out != nil || len(n.lists) != 0 {
				t.Fatal(name, "passed", out, n.lists)
			}
			expectFailure(t, err, "AUTHORITY_TASK_MISMATCH", "task-grant")
		}
	}
}

// Every correlation field of an answer is compared; a catalogue must be an
// explicit empty list and a context the whole subtree of the workspace's root.
func TestVerifyComparesEveryFieldOfTheAnswer(t *testing.T) {
	catalogue := CatalogueQuery{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", Generation: 2, CallID: "call"}
	listed := func() *CatalogueResult {
		return &CatalogueResult{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn",
			Generation: 2, CallID: "call", Workspaces: []CatalogueEntry{}}
	}
	if !emptyCatalogueOf(catalogue, listed()) {
		t.Fatal("exact empty catalogue refused")
	}
	for name, change := range map[string]func(*CatalogueResult){
		"owner":       func(o *CatalogueResult) { o.OwnerID = "other" },
		"session":     func(o *CatalogueResult) { o.SessionID = "other" },
		"task":        func(o *CatalogueResult) { o.TaskID = "other" },
		"epoch":       func(o *CatalogueResult) { o.TaskEpoch = 9 },
		"participant": func(o *CatalogueResult) { o.ParticipantID = "other" },
		"turn":        func(o *CatalogueResult) { o.TurnID = "other" },
		"generation":  func(o *CatalogueResult) { o.Generation = 9 },
		"call":        func(o *CatalogueResult) { o.CallID = "other" },
		"no list":     func(o *CatalogueResult) { o.Workspaces = nil },
		"listed":      func(o *CatalogueResult) { o.Workspaces = []CatalogueEntry{{WorkspaceID: "work"}} },
	} {
		out := listed()
		change(out)
		if emptyCatalogueOf(catalogue, out) {
			t.Fatal("another catalogue accepted:", name)
		}
	}
	inspection := ContextQuery{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn",
		Generation: 2, CallID: "call", WorkspaceID: "work", RelativePath: "."}
	answered := func() *ContextResult {
		return &ContextResult{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn",
			Generation: 2, CallID: "call", WorkspaceID: "work", RelativePath: ".", Scope: "subtree"}
	}
	if !subtreeOf(inspection, answered()) {
		t.Fatal("exact subtree refused")
	}
	for name, change := range map[string]func(*ContextResult){
		"owner":       func(o *ContextResult) { o.OwnerID = "other" },
		"session":     func(o *ContextResult) { o.SessionID = "other" },
		"task":        func(o *ContextResult) { o.TaskID = "other" },
		"epoch":       func(o *ContextResult) { o.TaskEpoch = 9 },
		"participant": func(o *ContextResult) { o.ParticipantID = "other" },
		"turn":        func(o *ContextResult) { o.TurnID = "other" },
		"generation":  func(o *ContextResult) { o.Generation = 9 },
		"call":        func(o *ContextResult) { o.CallID = "other" },
		"workspace":   func(o *ContextResult) { o.WorkspaceID = "other" },
		"directory":   func(o *ContextResult) { o.RelativePath = "src" },
		"scope":       func(o *ContextResult) { o.Scope = "exact" },
	} {
		out := answered()
		change(out)
		if subtreeOf(inspection, out) {
			t.Fatal("another context accepted:", name)
		}
	}
}
