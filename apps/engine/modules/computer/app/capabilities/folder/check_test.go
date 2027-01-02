package folder

import (
	"context"
	"errors"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestARefusedCheckIsRecordedAndAnswered(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckCommand{WorkspaceID: folderA})).Outcome, connector.RecordDone, "")
	w.failed = &domain.FolderFailure{Code: "WORKSPACE_PATH_REFUSED"}
	expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckCommand{WorkspaceID: folderA})).Outcome, connector.RecordDone, folder.CodePathRefused)
	if w.called("check") != 2 {
		t.Fatal(w.calls)
	}
	w.recorded["check"] = connector.Recorded{
		Status: connector.RecordUnknown,
		Code:   folder.CodeWriteFailed,
	}
	expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckCommand{WorkspaceID: folderA})).Outcome, connector.RecordUnknown, folder.CodeWriteFailed)

	// The inspection can return the original identity after the path has
	// already changed. No successful check can survive this substitution.
	w, s = opened(t, "ready")
	w.during = func() {
		w.disk["/farol-folders/a"] = authority.RootIdentity{
			Device: "1",
			Inode:  "3",
		}
	}
	expect(t, checkOf(t, s), connector.RecordDone, folder.CodeRootChanged)
	state, shown := s.state(ctx)
	if saved := state.Folder(folderA); !shown || saved == nil || saved.AccessCheck != nil || w.called("inspect") != 1 || w.called("check") != 1 {
		t.Fatal(w.calls)
	}
}

func TestAFailedMeasurementRecordsNoCheck(t *testing.T) {
	w, s := opened(t, "ready")
	w.failing["/farol-folders/a"] = errors.New("SYNTHETIC_IO")
	expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(context.Background(), capabilityport.FolderCheckCommand{WorkspaceID: folderA})).Outcome, connector.RecordRefused, folder.CodeReadFailed)
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
	w, s = opened(t, "ready")
	w.during = func() { w.failing["/farol-folders/a"] = errors.New("SYNTHETIC_IO") }
	expect(t, checkOf(t, s), connector.RecordRefused, folder.CodeReadFailed)
	if w.called("inspect") != 1 || w.writes() != 0 {
		t.Fatal(w.calls)
	}
}

// A read that the approval refused says nothing about the folder: the check that
// passed before it stays as it was.
func TestARefusedApprovalKeepsTheLastCheck(t *testing.T) {
	ctx := context.Background()
	for refused, shown := range map[string]string{
		"COMPUTER_APPROVAL_NOT_FOUND": folder.CodeUnavailable,
		"AUTHORITY_EXPIRED":           folder.CodeUnavailable,
		folder.CodePathExcluded:       folder.CodePathExcluded,
	} {
		w, s := opened(t, "ready")
		expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckCommand{WorkspaceID: folderA})).Outcome, connector.RecordDone, "")
		before := string(document.File(w.doc))
		w.now = w.now.Add(time.Minute)
		w.failed = &domain.FolderFailure{Code: refused}
		expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckCommand{WorkspaceID: folderA})).Outcome, connector.RecordRefused, shown)
		if w.called("check") != 1 || string(document.File(w.doc)) != before {
			t.Error(refused, w.calls)
		}
	}
}

// A record saved over access that is still held answers that, over what the
// folder itself came to: the check and the verification that withdraws.
func TestAHeldSaveIsSaidOverTheFoldersOwnCode(t *testing.T) {
	const held = "SETTINGS_SAVED_ACCESS_HELD"
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.failed = &domain.FolderFailure{Code: "WORKSPACE_PATH_REFUSED"}
	w.recorded["check"] = connector.Recorded{
		Status: connector.RecordDone,
		Code:   held,
	}
	expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckCommand{WorkspaceID: folderA})).Outcome, connector.RecordDone, held)

	w, s = opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.recorded["withdraw"] = connector.Recorded{
		Status: connector.RecordDone,
		Code:   held,
	}
	expect(t, verify(t, s, authority.Verification{WorkspaceID: folderA}).Outcome(), connector.RecordDone, held)
}

func TestSubstitutionClearsInheritedCheck(t *testing.T) {
	w, s := opened(t, "ready")
	legacy := w.doc.List("computer.workspaces")[0].(*document.Object).Without("accessCheck")
	w.doc = w.doc.With("computer.workspaces", []any{legacy})
	if !settings.Assess(w.doc, s.deps.BuildID).Folders {
		t.Fatal("missing check did not inherit the verification")
	}
	w.during = func() {
		w.disk[legacy.Text("root")] = authority.RootIdentity{
			Device: "1",
			Inode:  "3",
		}
	}
	expect(t, checkOf(t, s), connector.RecordDone, folder.CodeRootChanged)
	saved := w.doc.List("computer.workspaces")[0].(*document.Object)
	if check, present := saved.Member("accessCheck"); !present || check != nil || settings.Assess(w.doc, s.deps.BuildID).Folders {
		t.Fatal("failed check must explicitly clear the inherited verification")
	}
}

func TestOlderInspectionCannotClearANewerCheck(t *testing.T) {
	w, s := opened(t, "ready")
	const root = "/farol-folders/a"
	generation := w.doc.Count("computer.generation")
	wait := make(chan struct{})
	w.entered = make(chan struct{})
	w.during = func() { w.hung = map[string]chan struct{}{root: wait} }
	older := make(chan *capabilityport.FolderCheckResult, 1)
	go func() {
		result, _ := s.Check(t.Context(), capabilityport.FolderCheckCommand{WorkspaceID: folderA})
		older <- result
	}()
	select {
	case <-w.entered:
	case <-older:
		t.Fatal("first check ended before the final measurement")
	}
	w.hung = nil
	w.disk[root] = authority.RootIdentity{
		Device: "1",
		Inode:  "3",
	}
	newer, err := s.Check(t.Context(), capabilityport.FolderCheckCommand{
		WorkspaceID: folderA,
		CheckID:     "00000000-0000-4000-8000-000000000042",
	})
	saved := w.doc
	close(wait)
	result := <-older
	if err != nil || newer == nil || result == nil || saved.Count("computer.generation") != generation {
		t.Fatal(err, newer, result)
	}
	expect(t, newer.Outcome, connector.RecordDone, "")
	expect(t, result.Outcome, connector.RecordRefused, folder.CodeRootChanged)
	if w.doc != saved {
		t.Fatal("older check overwrote the newer receipt")
	}
}

func TestWhatCannotBeChecked(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	for id, code := range map[string]string{
		"absent": folder.CodeNotFound,
		folderB:  folder.CodeUnverified,
	} {
		expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckCommand{WorkspaceID: id})).Outcome, connector.RecordRefused, code)
	}
	expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckCommand{
		WorkspaceID: folderA,
		CheckID:     "x",
	})).Outcome, connector.RecordRefused, folder.CodeInput)
	w.doc = nil
	expect(t, must[*capabilityport.FolderCheckResult](t)(s.Check(ctx, capabilityport.FolderCheckCommand{WorkspaceID: folderA})).Outcome, connector.RecordRefused, folder.CodeUnavailable)
}

// The guide's side judges the answer of a check; here is what it is told.
func TestGuideStopsOnARecordedFailedCheckAndNeverRepeatsAnUnknown(t *testing.T) {
	w, s := opened(t, "ready")
	command := capabilityport.FolderCheckCommand{
		WorkspaceID: folderA,
		CheckID:     "00000000-0000-4000-8000-000000000001",
	}
	checked := func() connector.Outcome {
		return must[*capabilityport.FolderCheckResult](t)(s.Check(context.Background(), command)).Outcome
	}
	expect(t, checked(), connector.RecordDone, "")
	w.failed = &domain.FolderFailure{Code: folder.CodePathRefused}
	expect(t, checked(), connector.RecordDone, folder.CodePathRefused)
	w.recorded["check"] = connector.Recorded{
		Status: connector.RecordUnknown,
		Code:   folder.CodeWriteFailed,
	}
	if got := checked(); got.Status != connector.RecordUnknown || w.called("check") != 3 {
		t.Fatal(got, w.calls)
	}
}

func TestGuideCheckFollowsTheApprovalAcrossSetupRevisions(t *testing.T) {
	w, s := opened(t, "ready")
	command := capabilityport.FolderCheckCommand{
		WorkspaceID: folderA,
		Generation:  new(w.doc.Count("computer.generation")),
	}
	w.doc = w.doc.With("revision", w.doc.Count("revision")+1)
	checked := func() connector.Outcome {
		return must[*capabilityport.FolderCheckResult](t)(s.Check(context.Background(), command)).Outcome
	}
	expect(t, checked(), connector.RecordDone, "")
	w.doc = w.doc.With("computer.generation", w.doc.Count("computer.generation")+1).With("revision", w.doc.Count("revision")+1)
	w.failing["/farol-folders/a"] = context.Canceled
	before := w.doc
	expect(t, checked(), connector.RecordRefused, folder.CodeRootChanged)
	if w.called("inspect") != 1 || w.called("check") != 1 || w.doc != before {
		t.Fatal(w.calls)
	}
}
