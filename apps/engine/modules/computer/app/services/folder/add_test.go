package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestAPickIsUsedOnceAndMeasuredAgain(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.disk[added] = chosen().Identity
	picked := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: chosen()}))
	expect(t, picked.Outcome, connector.RecordDone, "")
	first := must[*AddResult](t)(s.Add(ctx, AddCommand{SelectionID: picked.SelectionID}))
	expect(t, first.Outcome, connector.RecordDone, "")
	g := NewGuide(s)
	if g.NewlyAdded(folderA, s.addedGeneration) || g.NewlyAdded(first.WorkspaceID, s.addedGeneration+1) ||
		!g.NewlyAdded(first.WorkspaceID, s.addedGeneration) || g.NewlyAdded(first.WorkspaceID, s.addedGeneration) {
		t.Fatal("addition did not bind one guide")
	}
	if first.WorkspaceID == "" {
		t.Fatal("the folder is not named")
	}
	expect(t, must[*AddResult](t)(s.Add(ctx, AddCommand{SelectionID: picked.SelectionID})).Outcome, connector.RecordRefused, rules.CodeSelection)
	// Approving it again names the same folder.
	state, shown := s.state(ctx)
	if saved := state.Folder(first.WorkspaceID); !shown || saved == nil || saved.Access != authority.ReadAccess {
		t.Fatal("a new pick did not start read-only")
	}
	again := chosen()
	again.Label = "Another label"
	second := must[*AddResult](t)(s.Add(ctx, AddCommand{Picked: &again}))
	if second.WorkspaceID != first.WorkspaceID {
		t.Fatal(second.WorkspaceID, first.WorkspaceID)
	}
	// A second pick of an abandoned addition does not take that one up.
	s.addedID = first.WorkspaceID
	must[*AddResult](t)(s.Add(ctx, AddCommand{Picked: &again}))
	if g.NewlyAdded(first.WorkspaceID, s.addedGeneration) {
		t.Fatal("the second pick inherits the first addition")
	}
	w.disk[added] = authority.RootIdentity{Device: "1", Inode: "41"}
	writes := w.called("add")
	expect(t, must[*AddResult](t)(s.Add(ctx, AddCommand{Picked: &again})).Outcome, connector.RecordRefused, rules.CodeRootChanged)
	if w.called("add") != writes {
		t.Fatal("a replaced folder reached the writer")
	}
}
