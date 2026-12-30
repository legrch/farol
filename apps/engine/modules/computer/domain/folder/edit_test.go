package folder

import (
	"strings"
	"testing"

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

func TestEditKeepsItsFolderAndScratchOwner(t *testing.T) {
	run := "00000000-0000-4000-8000-000000000001"
	path := mutation.ScratchPath(run) + "/check.txt"
	edit, err := NewEdit("work", mutation.Write{RelativePath: path})
	if err != nil {
		t.Fatal(err)
	}
	if !edit.ScratchFile("work", run) || edit.ScratchFile("other", run) || edit.ScratchFile("work", run+"0") {
		t.Fatal("scratch target changed")
	}
	id := mutation.Identity{OperationID: "op"}
	origin := mutation.ConnectorOrigin{Operation: mutation.WriteKind}
	digest := strings.Repeat("a", 64)
	if b := edit.Binding(id, 7, origin, digest); b.Identity != id || b.WorkspaceID != "work" || b.RelativePath != path || b.ComputerGeneration != 7 || b.Connector != origin || b.RequestDigest != digest {
		t.Fatal(b)
	}
	for _, op := range []mutation.Operation{nil, mutation.Edit{}, mutation.Remove{RelativePath: "file"}, mutation.Scratch{}} {
		if _, err := NewEdit("work", op); err == nil {
			t.Fatalf("accepted %T", op)
		}
	}
}
