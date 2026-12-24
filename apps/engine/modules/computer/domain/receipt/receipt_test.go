package receipt

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

const id = "22222222-2222-4222-8222-222222222222"

func receipt() Receipt {
	sha := strings.Repeat("a", 64)
	return Receipt{
		OwnerID: "owner-desktop", SessionID: "secure-mcp-session-" + id, TaskID: "secure-mcp-task-" + id,
		TaskEpoch: 7, ParticipantID: "secure-mcp-main-" + id, TurnID: "secure-mcp-turn-" + id,
		Generation: 7, Schema: 1, ChallengeSHA256: sha, CallIDSHA256: sha, WorkspaceID: "work",
		Operation: Operation, EntryCount: 500, RecordedAt: "2026-12-01T10:00:00.000Z",
	}
}

func expected() Expectation {
	return Expectation{
		ChallengeSHA256: strings.Repeat("a", 64), PreparedAt: "2026-12-01T10:00:00Z",
		ComputerGeneration: 7, Approved: []string{"work"},
	}
}

func TestOnlyThisConnectorsAnswerAtThisGenerationAttaches(t *testing.T) {
	if got := receipt().Judge(expected()); got != Attached {
		t.Fatal(got)
	}
	for name, change := range map[string]func(*Receipt){
		"generation behind": func(r *Receipt) { r.Generation = 6 },
		"generation ahead":  func(r *Receipt) { r.Generation = 8 },
		"epoch":             func(r *Receipt) { r.TaskEpoch = 6 },
		"owner":             func(r *Receipt) { r.OwnerID = "owner" },
		"session":           func(r *Receipt) { r.SessionID = "secure-mcp-session-other" },
		"task":              func(r *Receipt) { r.TaskID = "secure-mcp-task-other" },
		"turn":              func(r *Receipt) { r.TurnID = "secure-mcp-turn-other" },
		"participant":       func(r *Receipt) { r.ParticipantID = id },
		"runtime":           func(r *Receipt) { r.ParticipantID = "secure-mcp-main-x" },
		"operation":         func(r *Receipt) { r.Operation = "workspace.read" },
	} {
		r := receipt()
		change(&r)
		if got := r.Judge(expected()); got != Binding {
			t.Error(name, got)
		}
	}
	later := expected()
	later.ComputerGeneration = 8
	if got := receipt().Judge(later); got != Binding {
		t.Fatal("accepted for another generation", got)
	}
}

func TestEveryOtherCheckRefuses(t *testing.T) {
	for want, change := range map[Verdict]func(*Receipt, *Expectation){
		Challenge: func(_ *Receipt, e *Expectation) { e.ChallengeSHA256 = strings.Repeat("b", 64) },
		Workspace: func(_ *Receipt, e *Expectation) { e.Approved = nil },
		Requested: func(_ *Receipt, e *Expectation) { e.Workspace = "other" },
		Recorded:  func(r *Receipt, _ *Expectation) { r.RecordedAt = "then" },
		Prepared:  func(_ *Receipt, e *Expectation) { e.PreparedAt = "" },
		Replayed:  func(_ *Receipt, e *Expectation) { e.PreparedAt = "2026-12-01T10:00:00.001Z" },
	} {
		r, e := receipt(), expected()
		change(&r, &e)
		if got := r.Judge(e); got != want {
			t.Error(want, got)
		}
	}
}

func TestValid(t *testing.T) {
	if !receipt().Valid() {
		t.Fatal("valid")
	}
	for name, change := range map[string]func(*Receipt){
		"empty identity": func(r *Receipt) { r.TurnID = "" },
		"long identity":  func(r *Receipt) { r.WorkspaceID = strings.Repeat("a", 121) },
		"time spelling":  func(r *Receipt) { r.RecordedAt = "2026-12-01T10:00:00Z" },
		"no such day":    func(r *Receipt) { r.RecordedAt = "2026-02-30T10:00:00.000Z" },
		"schema":         func(r *Receipt) { r.Schema = 2 },
		"digest":         func(r *Receipt) { r.CallIDSHA256 = "A" },
		"count":          func(r *Receipt) { r.EntryCount = 501 },
		"epoch":          func(r *Receipt) { r.TaskEpoch = -1 },
	} {
		r := receipt()
		change(&r)
		if r.Valid() {
			t.Error(name)
		}
	}
}

func TestCleanupNamesAndClassification(t *testing.T) {
	if !Cleanup(id, id) || Cleanup(id, "x") || Cleanup("", id) {
		t.Fatal("identities")
	}
	if got := Refused(fs.ErrPermission); failure.Of(got) != failure.Refused {
		t.Fatal(got)
	}
	doubt := Doubtful(ErrMoved)
	if failure.Of(doubt) != failure.Unknown || Refused(doubt) != doubt || !errors.Is(doubt, ErrMoved) {
		t.Fatal(doubt)
	}
	if Refused(nil) != nil || Doubtful(nil) != nil {
		t.Fatal("success classified")
	}
}
