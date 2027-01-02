package folder

import (
	"context"
	"errors"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestAFolderThatChangedDuringTheInspectionIsNotVerified(t *testing.T) {
	w, s := opened(t, "ready")
	w.during = func() {
		w.disk["/farol-folders/a"] = authority.RootIdentity{
			Device: "1",
			Inode:  "3",
		}
	}
	expect(t, verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome(), connector.RecordDone, folder.CodeRootChanged)
	if w.called("verify") != 0 || w.called("withdraw") != 1 {
		t.Fatal(w.calls)
	}
}

// A check that began before a file effect of unknown outcome says nothing about
// it: the mark stays until a check that began after it.
func TestACheckEndsNoMarkThatWasMadeDuringIt(t *testing.T) {
	w, s := opened(t, "ready")
	w.during = func() { w.Record(context.Background(), request.Uncertain(folderA)) }
	expect(t, verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome(), connector.RecordRefused, folder.CodeVerification)
	if !w.doc.Flag("setup.computer.outcomeUnknown") || w.called("withdraw") != 0 {
		t.Fatal("the mark went", w.calls)
	}
	w.during = nil
	expect(t, verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome(), connector.RecordDone, "")
	if w.doc.Flag("setup.computer.outcomeUnknown") {
		t.Fatal("the mark stands after a check that began under it")
	}
}

func TestTheAdmissionIsAskedAgainBeforeTheWrite(t *testing.T) {
	w, s := opened(t, "ready")
	w.during = func() { w.running = true }
	expect(t, verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome(), connector.RecordRefused, folder.CodeConnector)
	if w.called("verify") != 0 {
		t.Fatal(w.calls)
	}
}

func TestNothingIsWithdrawnUnderAHolder(t *testing.T) {
	for name, one := range map[string]struct {
		facts   folder.Facts
		running bool
	}{
		"connecting": {facts: folder.Facts{Connecting: true}},
		"running":    {running: true},
	} {
		w, s := opened(t, "ready")
		w.running = one.running
		delete(w.disk, "/farol-folders/a")
		expect(t, verify(t, s, authority.Verification{WorkspaceID: folderA}, one.facts).Outcome(), connector.RecordRefused, folder.CodeVerification)
		if w.called("withdraw") != 0 {
			t.Error(name, w.calls)
		}
	}
}

func TestAFailedWithdrawalIsAnsweredInsteadOfTheRefusal(t *testing.T) {
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.recorded["withdraw"] = connector.Recorded{
		Status: connector.RecordUnknown,
		Code:   folder.CodeWriteFailed,
	}
	expect(t, verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome(), connector.RecordUnknown, folder.CodeWriteFailed)
}

func TestACheckThatIsSavedWithACaveatCarriesIt(t *testing.T) {
	w, s := opened(t, "ready")
	w.recorded["verify"] = connector.Recorded{
		Status: connector.RecordDone,
		Code:   "SETTINGS_SAVED_ACCESS_HELD",
	}
	expect(t, verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome(), connector.RecordDone, "SETTINGS_SAVED_ACCESS_HELD")
}

func TestARefusalAfterABindingSaysSomethingWasWritten(t *testing.T) {
	w, s := opened(t, "ready")
	revision := w.doc.Count("revision")
	expect(t, verify(t, s, authority.Verification{
		WorkspaceID: folderB,
		Revision:    &revision,
	}).Outcome(), connector.RecordDone, "AUTHORITY_CHANGE_IN_PROGRESS")
}

type changedAfterBind struct {
	*world
}

func (w changedAfterBind) Record(ctx context.Context, change request.Change) connector.Recorded {
	recorded := w.world.Record(ctx, change)
	if change.Kind == "bind" {
		w.doc = w.doc.With("computer.generation", w.doc.Count("computer.generation")+1).With("revision", w.doc.Count("revision")+1)
	}
	return recorded
}

func TestGuideVerificationFollowsOnlyItsOwnBinding(t *testing.T) {
	for _, moved := range []bool{false, true} {
		w, s := opened(t, "ready")
		generation := w.doc.Count("computer.generation")
		if moved {
			s.deps.Records = changedAfterBind{w}
		}
		got := verify(t, s, authority.Verification{
			WorkspaceID: folderB,
			Generation:  &generation,
		})
		if moved {
			expect(t, got.Outcome(), connector.RecordDone, folder.CodeRootChanged)
			if w.called("inspect") != 0 || w.called("verify") != 0 {
				t.Fatal(w.calls)
			}
		} else {
			expect(t, got.Outcome(), connector.RecordDone, "")
			if w.called("verify") != 1 || w.doc.Count("computer.generation") == generation {
				t.Fatal(w.calls)
			}
		}
	}
}

func TestAChangedDeviceIsOnlyNamed(t *testing.T) {
	w, s := opened(t, "ready")
	w.disk["/farol-folders/a"] = authority.RootIdentity{
		Device: "9",
		Inode:  "2",
	}
	result := verify(t, s, authority.Verification{WorkspaceID: folderA})
	expect(t, result.Outcome(), connector.RecordDone, "")
	if result.Drift != folder.Renumbered {
		t.Fatal(result.Drift)
	}
	// Farol's own check has to be of the folder it measured.
	own := authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	expect(t, verify(t, s, authority.Verification{
		WorkspaceID: folderA,
		Confirms:    &own,
	}).Outcome(), connector.RecordRefused, folder.CodeRootChanged)
}

func TestAFailedMeasurementVerifiesAndWithdrawsNothing(t *testing.T) {
	failure := errors.New("SYNTHETIC_IO")
	for name, fail := range map[string]func(*world){
		"before the inspection": func(w *world) { w.failing["/farol-folders/a"] = failure },
		"after it":              func(w *world) { w.during = func() { w.failing["/farol-folders/a"] = failure } },
	} {
		w, s := opened(t, "ready")
		fail(w)
		expect(t, verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome(), connector.RecordRefused, folder.CodeVerification)
		if w.called("verify") != 0 || w.called("withdraw") != 0 {
			t.Error(name, w.calls)
		}
	}
}

// Binding a folder is the owner's act: an unattended check confirms a saved
// identity and never creates one.
func TestAnUnattendedCheckNeverBinds(t *testing.T) {
	const unbound = "00000000-0000-4000-8000-00000000000b"
	for _, revision := range []bool{false, true} {
		w, s := opened(t, "ready")
		before := w.doc
		identity := w.disk["/farol-folders/b"]
		command := authority.Verification{
			WorkspaceID: unbound,
			Confirms:    &identity,
		}
		if revision {
			command.Revision = new(before.Count("revision"))
		}
		expect(t, verify(t, s, command).Outcome(), connector.RecordRefused, folder.CodeUnverified)
		if w.called("bind") != 0 || w.called("verify") != 0 || w.doc != before {
			t.Error(revision, w.calls)
		}
	}
}

// A read that may have written a renewal of the approval ends the command as
// unknown, whatever code it carries: nothing is recorded or withdrawn over it.
func TestAnUnknownInspectionRecordsAndWithdrawsNothing(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		failed error
		code   string
	}{
		"lost": {&domain.FolderFailure{
			Code:    folder.CodeReadFailed,
			Unknown: true,
		}, folder.CodeReadFailed},
		"a code that would withdraw": {&domain.FolderFailure{
			Code:    folder.CodeRootChanged,
			Unknown: true,
		}, folder.CodeRootChanged},
		"unclassified": {errors.New("SYNTHETIC_LOST"), folder.CodeReadFailed},
	} {
		w, s := opened(t, "ready")
		w.failed = row.failed
		checked := must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckParams{WorkspaceID: folderA})).Outcome
		verified := verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome()
		if checked != (connector.Outcome{
			Status: connector.RecordUnknown,
			Code:   row.code,
		}) || verified != checked ||
			w.called("check") != 0 || w.called("verify") != 0 || w.called("withdraw") != 0 {
			t.Error(name, checked, verified, w.calls)
		}
		// A binding already written does not turn the unknown into an answer.
		if bound := verify(t, s, authority.Verification{WorkspaceID: folderB}).Outcome(); bound.Status != connector.RecordUnknown || w.called("bind") != 1 {
			t.Error(name, "bound", bound, w.calls)
		}
	}
}

func TestAVerificationAnswersAsItsOwnerDid(t *testing.T) {
	w, s := opened(t, "ready")
	verified := func(facts folder.Facts, asked authority.Verification) connector.AuthorityVerified {
		return must[connector.AuthorityVerified](t)(s.Verify(context.Background(), capabilityport.FolderVerifyParams{
			Facts:        facts,
			Verification: asked,
		}))
	}
	if got := verified(folder.Facts{Connecting: true}, authority.Verification{WorkspaceID: folderA}); got.Status != connector.RecordRefused || got.Code != folder.CodeConnector {
		t.Fatalf("%+v", got)
	}
	revision := w.doc.Count("revision") + 1
	for name, asked := range map[string]authority.Verification{
		"a check that is none":   {WorkspaceID: folderA, CheckID: "no check"},
		"a runtime that is none": {WorkspaceID: folderA, Runtime: strings.Repeat("r", 161)},
	} {
		if got := verified(folder.Facts{}, asked); got.Status != connector.RecordRefused || got.Code != folder.CodeInput {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	if got := verified(folder.Facts{}, authority.Verification{
		WorkspaceID: folderA,
		Revision:    &revision,
	}); got.Status != connector.RecordRefused {
		t.Fatalf("over another revision: %+v", got)
	}
	w.disk["/farol-folders/a"] = authority.RootIdentity{
		Device: "1",
		Inode:  "3",
	}
	if got := verified(folder.Facts{}, authority.Verification{WorkspaceID: folderA}); got.Status != connector.RecordDone || got.Drift != folder.Different {
		t.Fatalf("%+v", got)
	}
}

func TestGuideVerificationFollowsTheApprovalAcrossSetupRevisions(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	a := s
	asked := authority.Verification{
		WorkspaceID: folderA,
		Generation:  new(w.doc.Count("computer.generation")),
	}
	w.doc = w.doc.With("revision", w.doc.Count("revision")+1)
	got := must[connector.AuthorityVerified](t)(a.Verify(ctx, capabilityport.FolderVerifyParams{
		Facts:        folder.Facts{},
		Verification: asked,
	}))
	if got.Status != connector.RecordDone || got.Code != "" {
		t.Fatal(got)
	}
	w.doc = w.doc.With("computer.generation", w.doc.Count("computer.generation")+1).With("revision", w.doc.Count("revision")+1)
	delete(w.disk, "/farol-folders/a")
	before := w.doc
	got = must[connector.AuthorityVerified](t)(a.Verify(ctx, capabilityport.FolderVerifyParams{
		Facts:        folder.Facts{},
		Verification: asked,
	}))
	if got.Status != connector.RecordRefused || got.Code != folder.CodeRootChanged || w.called("withdraw") != 0 || w.doc != before {
		t.Fatal(got, w.calls)
	}
}

func TestGuideAcceptsOnlyItsOwnFirstBinding(t *testing.T) {
	w, s := opened(t, "ready")
	w.doc = w.doc.With("computer.workspaces", []any{w.doc.List("computer.workspaces")[1]}).
		With("computer.filePolicy", "approved-roots-v1").With("setup.computer.verified", nil).
		With("connectors.secureMcp", document.New().With("generation", 1.0).With("credential", "missing"))
	before := w.doc
	req := access.Request{
		WorkspaceID:         folderB,
		FolderIDs:           []string{folderB},
		BuildID:             s.deps.BuildID,
		Generation:          before.Count("computer.generation"),
		ConnectorGeneration: before.Count("connectors.secureMcp.generation"),
		Credential:          before.Text("connectors.secureMcp.credential"),
		Commands:            "workspace",
		PreviousCommands:    before.Text("computer.commands"),
		CommandGeneration:   new(before.Count("computer.commandGeneration")),
	}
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
			step.CheckID = s.deps.IDs.NewID()
			got := must[connector.AuthorityVerified](t)(s.Verify(t.Context(), capabilityport.FolderVerifyParams{
				Facts: folder.Facts{},
				Verification: authority.Verification{
					WorkspaceID: folderB,
					CheckID:     step.CheckID,
					Generation:  step.Generation,
				},
			}))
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
