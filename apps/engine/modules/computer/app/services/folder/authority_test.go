package folder

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// The owner of the authority has a folder approved as the owner of the folders
// approves it, under the facts it was told.
func TestAnApprovalAnswersAsItsOwnerDid(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	picked := chosen()
	w.disk[added] = picked.Identity
	approve := func(facts capability.AuthorityFacts, asked capability.AuthorityAddition) capability.AuthorityAdded {
		return must[capability.AuthorityAdded](t)(Approvals{Folders: s}.Add(ctx, facts, asked))
	}
	pending := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: picked}))
	held := capability.AuthorityAddition{SelectionID: pending.SelectionID, Access: authority.WriteAccess}
	if got := approve(capability.AuthorityFacts{Agent: true}, held); got.Status != Refused || got.Code != rules.CodeAgent || got.WorkspaceID != "" {
		t.Fatalf("%+v", got)
	}
	first := approve(capability.AuthorityFacts{}, held)
	if first.Status != Done || first.Code != "" || first.WorkspaceID == "" {
		t.Fatalf("%+v", first)
	}
	state, _ := s.state(ctx)
	if saved := find(state, first.WorkspaceID); saved == nil || saved.Access != authority.WriteAccess || saved.Root != added {
		t.Fatalf("%+v", saved)
	}
	// What the desktop picked just now names the same folder.
	again := approve(capability.AuthorityFacts{}, capability.AuthorityAddition{
		Picked: &capability.AuthorityPicked{Answer: string(picked.Answer), Root: picked.Root, Label: picked.Label, Identity: picked.Identity}})
	if again.Status != Done || again.WorkspaceID != first.WorkspaceID {
		t.Fatalf("%+v", again)
	}
	if none := approve(capability.AuthorityFacts{}, capability.AuthorityAddition{}); none.Status != Refused || none.Code != rules.CodeSelection {
		t.Fatalf("%+v", none)
	}
}

func TestAVerificationAnswersAsItsOwnerDid(t *testing.T) {
	w, s := opened(t, "ready")
	verified := func(facts capability.AuthorityFacts, asked capability.AuthorityVerification) capability.AuthorityVerified {
		return must[capability.AuthorityVerified](t)(Approvals{Folders: s}.Verify(context.Background(), facts, asked))
	}
	if got := verified(capability.AuthorityFacts{Connecting: true}, capability.AuthorityVerification{WorkspaceID: folderA}); got.Status != Refused || got.Code != rules.CodeConnector {
		t.Fatalf("%+v", got)
	}
	revision := w.doc.Count("revision") + 1
	for name, asked := range map[string]capability.AuthorityVerification{
		"a check that is none":   {WorkspaceID: folderA, CheckID: "no check"},
		"a runtime that is none": {WorkspaceID: folderA, Runtime: strings.Repeat("r", 161)},
	} {
		if got := verified(capability.AuthorityFacts{}, asked); got.Status != Refused || got.Code != rules.CodeInput {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	if got := verified(capability.AuthorityFacts{}, capability.AuthorityVerification{WorkspaceID: folderA, Revision: &revision}); got.Status != Refused {
		t.Fatalf("over another revision: %+v", got)
	}
	w.disk["/farol-folders/a"] = authority.RootIdentity{Device: "1", Inode: "3"}
	if got := verified(capability.AuthorityFacts{}, capability.AuthorityVerification{WorkspaceID: folderA}); got.Status != Done || got.Drift != rules.Different {
		t.Fatalf("%+v", got)
	}
}
