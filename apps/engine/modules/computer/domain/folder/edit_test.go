package folder

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestEditOwnsTheExpectedVersionAndReplacements(t *testing.T) {
	before := strings.Repeat("a", 64)
	hash := before
	write, err := NewEdit("work", mutation.Write{RelativePath: "note", ExpectedSHA256: &hash, Content: "new"})
	if err != nil {
		t.Fatal(err)
	}
	hash = strings.Repeat("b", 64)
	*write.Operation().(mutation.Write).ExpectedSHA256 = hash
	if mutation.CheckPrecondition(write.Operation(), &before) != nil || mutation.CheckPrecondition(write.Operation(), &hash) == nil {
		t.Fatal("write lost its original precondition")
	}
	changes := []mutation.TextEdit{{OldText: "old", NewText: "new"}}
	edit, err := NewEdit("work", mutation.Edit{RelativePath: "note", ExpectedSHA256: before, Edits: changes})
	if err != nil {
		t.Fatal(err)
	}
	changes[0].NewText = "changed"
	edit.Operation().(mutation.Edit).Edits[0].OldText = "other"
	if got := edit.Operation().(mutation.Edit).Edits[0]; got.OldText != "old" || got.NewText != "new" {
		t.Fatal(got)
	}
}

func TestEditKeepsItsFolderAndBinding(t *testing.T) {
	path := "folder/check.txt"
	edit, err := NewEdit("work", mutation.Write{RelativePath: path})
	if err != nil {
		t.Fatal(err)
	}
	id := mutation.Identity{OperationID: "op"}
	origin := mutation.ConnectorOrigin{Operation: mutation.WriteKind}
	digest := strings.Repeat("a", 64)
	if b := edit.Binding(id, 7, origin, digest); b.Identity != id || b.WorkspaceID != "work" || b.RelativePath != path || b.ComputerGeneration != 7 || b.Connector != origin || b.RequestDigest != digest {
		t.Fatal(b)
	}
	for _, op := range []mutation.Operation{nil, mutation.Edit{}, mutation.Remove{RelativePath: "file"}} {
		if _, err := NewEdit("work", op); err == nil {
			t.Fatalf("accepted %T", op)
		}
	}
}

func TestAChoiceHoldsOnlyItsPathAndGeneration(t *testing.T) {
	asked := Choice{WorkspaceID: "w", Root: "/a", Generation: 3}
	for name, one := range map[string]struct {
		folder     *snapshot.Workspace
		generation uint64
		want       bool
	}{
		"held":          {&snapshot.Workspace{Root: "/a"}, 3, true},
		"gone":          {nil, 3, false},
		"another path":  {&snapshot.Workspace{Root: "/b"}, 3, false},
		"another grant": {&snapshot.Workspace{Root: "/a"}, 4, false},
	} {
		if got := asked.Holds(one.folder, one.generation); got != one.want {
			t.Error(name, got)
		}
	}
}

func TestThePendingEditIsReadFromTheDocument(t *testing.T) {
	saved := document.New().With("computer", document.New())
	for _, none := range []*document.Object{nil, saved} {
		if held, found := PendingOf(none); found || held != (Pending{}) {
			t.Fatal(held)
		}
	}
	held, found := PendingOf(saved.With("computer.pendingEdit", document.New().With("backend", "go").With("operationId", "o").
		With("computerGeneration", 2.0)))
	if !found || held != (Pending{Backend: "go", OperationID: "o", ComputerGeneration: 2}) {
		t.Fatal(held)
	}
}

func TestOnlyAPreparedOrUnknownRecordIsUnsettled(t *testing.T) {
	for phase, want := range map[string]bool{"prepared": true, "outcome_unknown": true, "completed": false, "failed": false, "": false} {
		if Unsettled(phase) != want {
			t.Error(phase)
		}
	}
}
