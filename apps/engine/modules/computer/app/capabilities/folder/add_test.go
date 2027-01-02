package folder

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestAPickIsUsedOnceAndMeasuredAgain(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.disk[added] = chosen().Identity
	picked := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: chosen()}))
	expect(t, picked.Outcome, connector.RecordDone, "")
	first := must[capabilityport.AuthorityAdded](t)(s.Add(ctx, capabilityport.AddParams{
		Facts:    folder.Facts{},
		Addition: authority.Addition{SelectionID: picked.SelectionID},
	}))
	expect(t, first.Outcome(), connector.RecordDone, "")
	if s.NewlyAdded(capabilityport.NewlyAddedParams{
		WorkspaceID: folderA,
		Generation:  s.addedGeneration,
	}) || s.NewlyAdded(capabilityport.NewlyAddedParams{
		WorkspaceID: first.WorkspaceID,
		Generation:  s.addedGeneration + 1,
	}) ||
		!s.NewlyAdded(capabilityport.NewlyAddedParams{
			WorkspaceID: first.WorkspaceID,
			Generation:  s.addedGeneration,
		}) || s.NewlyAdded(capabilityport.NewlyAddedParams{
		WorkspaceID: first.WorkspaceID,
		Generation:  s.addedGeneration,
	}) {
		t.Fatal("addition did not bind one guide")
	}
	if first.WorkspaceID == "" {
		t.Fatal("the folder is not named")
	}
	expect(t, must[capabilityport.AuthorityAdded](t)(s.Add(ctx, capabilityport.AddParams{
		Facts:    folder.Facts{},
		Addition: authority.Addition{SelectionID: picked.SelectionID},
	})).Outcome(), connector.RecordRefused, folder.CodeSelection)
	// Approving it again names the same folder.
	state, shown := s.state(ctx)
	if saved := state.Folder(first.WorkspaceID); !shown || saved == nil || saved.Access != authority.ReadAccess {
		t.Fatal("a new pick did not start read-only")
	}
	again := chosen()
	again.Label = "Another label"
	second := must[capabilityport.AuthorityAdded](t)(s.Add(ctx, capabilityport.AddParams{
		Facts:    folder.Facts{},
		Addition: authority.Addition{Picked: measured(again)},
	}))
	if second.WorkspaceID != first.WorkspaceID {
		t.Fatal(second.WorkspaceID, first.WorkspaceID)
	}
	// A second pick of an abandoned addition does not take that one up.
	s.addedID = first.WorkspaceID
	must[capabilityport.AuthorityAdded](t)(s.Add(ctx, capabilityport.AddParams{
		Facts:    folder.Facts{},
		Addition: authority.Addition{Picked: measured(again)},
	}))
	if s.NewlyAdded(capabilityport.NewlyAddedParams{
		WorkspaceID: first.WorkspaceID,
		Generation:  s.addedGeneration,
	}) {
		t.Fatal("the second pick inherits the first addition")
	}
	w.disk[added] = authority.RootIdentity{
		Device: "1",
		Inode:  "41",
	}
	writes := w.called("add")
	expect(t, must[capabilityport.AuthorityAdded](t)(s.Add(ctx, capabilityport.AddParams{
		Facts:    folder.Facts{},
		Addition: authority.Addition{Picked: measured(again)},
	})).Outcome(), connector.RecordRefused, folder.CodeRootChanged)
	if w.called("add") != writes {
		t.Fatal("a replaced folder reached the writer")
	}
}

// measured is what the desktop sends of a pick it made just now.
func measured(p folder.Picked) *authority.Picked {
	return &authority.Picked{
		Answer:   string(p.Answer),
		Root:     p.Root,
		Label:    p.Label,
		Identity: p.Identity,
	}
}

// The owner of the authority has a folder approved as the owner of the folders
// approves it, under the facts it was told.
func TestAnApprovalAnswersAsItsOwnerDid(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	picked := chosen()
	w.disk[added] = picked.Identity
	approve := func(facts folder.Facts, asked authority.Addition) capabilityport.AuthorityAdded {
		return must[capabilityport.AuthorityAdded](t)(s.Add(ctx, capabilityport.AddParams{
			Facts:    facts,
			Addition: asked,
		}))
	}
	pending := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: picked}))
	held := authority.Addition{
		SelectionID: pending.SelectionID,
		Access:      authority.WriteAccess,
	}
	first := approve(folder.Facts{}, held)
	if first.Status != connector.RecordDone || first.Code != "" || first.WorkspaceID == "" {
		t.Fatalf("%+v", first)
	}
	state, _ := s.state(ctx)
	if first.Revision != state.Revision {
		t.Fatalf("approval revision %d, saved %d", first.Revision, state.Revision)
	}
	if saved := state.Folder(first.WorkspaceID); saved == nil || saved.Access != authority.WriteAccess || saved.Root != added {
		t.Fatalf("%+v", saved)
	}
	// What the desktop picked just now names the same folder.
	again := approve(folder.Facts{}, authority.Addition{
		Picked: &authority.Picked{
			Answer:   string(picked.Answer),
			Root:     picked.Root,
			Label:    picked.Label,
			Identity: picked.Identity,
		}})
	if again.Status != connector.RecordDone || again.WorkspaceID != first.WorkspaceID || again.Revision != w.doc.Count("revision") {
		t.Fatalf("%+v", again)
	}
	if none := approve(folder.Facts{}, authority.Addition{}); none.Status != connector.RecordRefused || none.Code != folder.CodeSelection {
		t.Fatalf("%+v", none)
	}
}
