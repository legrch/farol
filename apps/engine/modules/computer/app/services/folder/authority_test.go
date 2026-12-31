package folder

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

// The owner of the authority has a folder approved as the owner of the folders
// approves it, under the facts it was told.
func TestAnApprovalAnswersAsItsOwnerDid(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	picked := chosen()
	w.disk[added] = picked.Identity
	approve := func(facts capability.AuthorityFacts, asked authority.Addition) capability.AuthorityAdded {
		return must[capability.AuthorityAdded](t)(Approvals{Folders: s}.Add(ctx, facts, asked))
	}
	pending := must[*PickResult](t)(s.Pick(ctx, PickCommand{Picked: picked}))
	held := authority.Addition{SelectionID: pending.SelectionID, Access: authority.WriteAccess}
	first := approve(capability.AuthorityFacts{}, held)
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
	again := approve(capability.AuthorityFacts{}, authority.Addition{
		Picked: &authority.Picked{Answer: string(picked.Answer), Root: picked.Root, Label: picked.Label, Identity: picked.Identity}})
	if again.Status != connector.RecordDone || again.WorkspaceID != first.WorkspaceID || again.Revision != w.doc.Count("revision") {
		t.Fatalf("%+v", again)
	}
	if none := approve(capability.AuthorityFacts{}, authority.Addition{}); none.Status != connector.RecordRefused || none.Code != rules.CodeSelection {
		t.Fatalf("%+v", none)
	}
}

func TestAVerificationAnswersAsItsOwnerDid(t *testing.T) {
	w, s := opened(t, "ready")
	verified := func(facts capability.AuthorityFacts, asked authority.Verification) connector.AuthorityVerified {
		return must[connector.AuthorityVerified](t)(Approvals{Folders: s}.Verify(context.Background(), facts, asked))
	}
	if got := verified(capability.AuthorityFacts{Connecting: true}, authority.Verification{WorkspaceID: folderA}); got.Status != connector.RecordRefused || got.Code != rules.CodeConnector {
		t.Fatalf("%+v", got)
	}
	revision := w.doc.Count("revision") + 1
	for name, asked := range map[string]authority.Verification{
		"a check that is none":   {WorkspaceID: folderA, CheckID: "no check"},
		"a runtime that is none": {WorkspaceID: folderA, Runtime: strings.Repeat("r", 161)},
	} {
		if got := verified(capability.AuthorityFacts{}, asked); got.Status != connector.RecordRefused || got.Code != rules.CodeInput {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	if got := verified(capability.AuthorityFacts{}, authority.Verification{WorkspaceID: folderA, Revision: &revision}); got.Status != connector.RecordRefused {
		t.Fatalf("over another revision: %+v", got)
	}
	w.disk["/farol-folders/a"] = authority.RootIdentity{Device: "1", Inode: "3"}
	if got := verified(capability.AuthorityFacts{}, authority.Verification{WorkspaceID: folderA}); got.Status != connector.RecordDone || got.Drift != rules.Different {
		t.Fatalf("%+v", got)
	}
}

func TestGuideVerificationFollowsTheApprovalAcrossSetupRevisions(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	a := Approvals{Folders: s}
	asked := authority.Verification{WorkspaceID: folderA, Generation: new(w.doc.Count("computer.generation"))}
	w.doc = w.doc.With("revision", w.doc.Count("revision")+1)
	got := must[connector.AuthorityVerified](t)(a.Verify(ctx, capability.AuthorityFacts{}, asked))
	if got.Status != connector.RecordDone || got.Code != "" {
		t.Fatal(got)
	}
	w.doc = w.doc.With("computer.generation", w.doc.Count("computer.generation")+1).With("revision", w.doc.Count("revision")+1)
	delete(w.disk, "/farol-folders/a")
	before := w.doc
	got = must[connector.AuthorityVerified](t)(a.Verify(ctx, capability.AuthorityFacts{}, asked))
	if got.Status != connector.RecordRefused || got.Code != rules.CodeRootChanged || w.called("withdraw") != 0 || w.doc != before {
		t.Fatal(got, w.calls)
	}
}

func TestGuideAcceptsOnlyItsOwnFirstBinding(t *testing.T) {
	w, s := opened(t, "ready")
	w.doc = w.doc.With("computer.workspaces", []any{w.doc.List("computer.workspaces")[1]}).
		With("computer.filePolicy", "approved-roots-v1").With("setup.computer.verified", nil).
		With("connectors.secureMcp", document.New().With("generation", 1.0).With("credential", "missing"))
	before := w.doc
	req := access.Request{WorkspaceID: folderB, FolderIDs: []string{folderB}, BuildID: s.deps.BuildID,
		Generation: before.Count("computer.generation"), ConnectorGeneration: before.Count("connectors.secureMcp.generation"),
		Credential: before.Text("connectors.secureMcp.credential"), Commands: "workspace",
		PreviousCommands: before.Text("computer.commands"), CommandGeneration: new(before.Count("computer.commandGeneration"))}
	plan, state := access.New(req, req.BuildID, before, false)
	if state != "" {
		t.Fatal(state)
	}
	for i, kind := range []string{"verify", "git", "verify"} {
		step, end := plan.Next(w.doc)
		if end != "" || step.Kind != kind {
			t.Fatal(step, end)
		}
		before = w.doc
		if kind == "verify" {
			step.CheckID = s.deps.NewID()
			got := must[connector.AuthorityVerified](t)(Approvals{Folders: s}.Verify(t.Context(), capability.AuthorityFacts{},
				authority.Verification{WorkspaceID: folderB, CheckID: step.CheckID, Generation: step.Generation}))
			if got.Status != connector.RecordDone || got.Code != "" {
				t.Fatal(got)
			}
			step.Binding = got.Binding
		} else {
			var err error
			w.doc, err = settings.Ruled(func(state settings.State) (settings.Delta, error) {
				return settings.SetHistory(state, folderB, true)
			})(before)
			if err != nil {
				t.Fatal(err)
			}
		}
		if i == 0 {
			if step.Binding == nil {
				t.Fatal("missing binding acknowledgement")
			}
			missing := step
			missing.Binding = nil
			if end := plan.Accept(missing, before, w.doc); end != "changed" {
				t.Fatal("unacknowledged binding accepted", end)
			}
			foreign := *step.Binding
			foreign.Generation++
			missing.Binding = &foreign
			if end := plan.Accept(missing, before, w.doc); end != "changed" {
				t.Fatal("foreign binding generation accepted", end)
			}
			row := w.doc.List("computer.workspaces")[0].(*document.Object)
			other := row.With("rootIdentity.inode", "777").With("accessCheck.rootIdentity.inode", "777")
			for _, changed := range []*document.Object{
				w.doc.With("computer.workspaces", []any{other}),
				w.doc.With("computer.generation", w.doc.Count("computer.generation")+1),
				w.doc.With("computer.commands", "full"),
			} {
				if end := plan.Accept(step, before, changed); end != "changed" {
					t.Fatal("foreign change accepted", end)
				}
			}
		}
		if end := plan.Accept(step, before, w.doc); end != "" {
			t.Fatal(kind, end)
		}
	}
	if _, end := plan.Next(w.doc); end != "done" || w.called("bind") != 1 {
		t.Fatal(end, w.calls)
	}
}
