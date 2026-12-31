package folder

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func verify(t *testing.T, s *Service, command VerifyCommand) *VerifyResult {
	t.Helper()
	return must[*VerifyResult](t)(s.Verify(context.Background(), command))
}

func TestAFolderThatChangedDuringTheInspectionIsNotVerified(t *testing.T) {
	w, s := opened(t, "ready")
	w.during = func() { w.disk["/farol-folders/a"] = authority.RootIdentity{Device: "1", Inode: "3"} }
	expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome, connector.RecordDone, rules.CodeRootChanged)
	if w.called("verify") != 0 || w.called("withdraw") != 1 {
		t.Fatal(w.calls)
	}
}

// A check that began before a file effect of unknown outcome says nothing about
// it: the mark stays until a check that began after it.
func TestACheckEndsNoMarkThatWasMadeDuringIt(t *testing.T) {
	w, s := opened(t, "ready")
	w.during = func() { w.MarkUnknown(context.Background(), folderA) }
	expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome, connector.RecordRefused, rules.CodeVerification)
	if !w.doc.Flag("setup.computer.outcomeUnknown") || w.called("withdraw") != 0 {
		t.Fatal("the mark went", w.calls)
	}
	w.during = nil
	expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome, connector.RecordDone, "")
	if w.doc.Flag("setup.computer.outcomeUnknown") {
		t.Fatal("the mark stands after a check that began under it")
	}
}

func TestTheAdmissionIsAskedAgainBeforeTheWrite(t *testing.T) {
	w, s := opened(t, "ready")
	w.during = func() { w.running = true }
	expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome, connector.RecordRefused, rules.CodeConnector)
	if w.called("verify") != 0 {
		t.Fatal(w.calls)
	}
}

func TestNothingIsWithdrawnUnderAHolder(t *testing.T) {
	for name, one := range map[string]struct {
		facts   rules.Facts
		running bool
	}{
		"connecting": {facts: rules.Facts{Connecting: true}},
		"running":    {running: true},
	} {
		w, s := opened(t, "ready")
		w.running = one.running
		delete(w.disk, "/farol-folders/a")
		expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA, Facts: one.facts}).Outcome, connector.RecordRefused, rules.CodeVerification)
		if w.called("withdraw") != 0 {
			t.Error(name, w.calls)
		}
	}
}

func TestAFailedWithdrawalIsAnsweredInsteadOfTheRefusal(t *testing.T) {
	w, s := opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.recorded["withdraw"] = connector.Recorded{Status: connector.RecordUnknown, Code: rules.CodeWriteFailed}
	expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome, connector.RecordUnknown, rules.CodeWriteFailed)
}

func TestACheckThatIsSavedWithACaveatCarriesIt(t *testing.T) {
	w, s := opened(t, "ready")
	w.recorded["verify"] = connector.Recorded{Status: connector.RecordDone, Code: "SETTINGS_SAVED_ACCESS_HELD"}
	expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome, connector.RecordDone, "SETTINGS_SAVED_ACCESS_HELD")
}

func TestARefusalAfterABindingSaysSomethingWasWritten(t *testing.T) {
	w, s := opened(t, "ready")
	revision := w.doc.Count("revision")
	expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderB, ExpectedRevision: &revision}).Outcome, connector.RecordDone, "AUTHORITY_CHANGE_IN_PROGRESS")
}

type changedAfterBind struct{ *world }

func (w changedAfterBind) Bind(ctx context.Context, command settings.BindCommand) connector.Recorded {
	bound := w.world.Bind(ctx, command)
	w.doc = w.doc.With("computer.generation", w.doc.Count("computer.generation")+1).With("revision", w.doc.Count("revision")+1)
	return bound
}

func TestGuideVerificationFollowsOnlyItsOwnBinding(t *testing.T) {
	for _, moved := range []bool{false, true} {
		w, s := opened(t, "ready")
		generation := w.doc.Count("computer.generation")
		if moved {
			s.deps.Records = changedAfterBind{w}
		}
		got := verify(t, s, VerifyCommand{WorkspaceID: folderB, Generation: &generation})
		if moved {
			expect(t, got.Outcome, connector.RecordDone, rules.CodeRootChanged)
			if w.called("inspect") != 0 || w.called("verify") != 0 {
				t.Fatal(w.calls)
			}
		} else {
			expect(t, got.Outcome, connector.RecordDone, "")
			if w.called("verify") != 1 || w.doc.Count("computer.generation") == generation {
				t.Fatal(w.calls)
			}
		}
	}
}

func TestAChangedDeviceIsOnlyNamed(t *testing.T) {
	w, s := opened(t, "ready")
	w.disk["/farol-folders/a"] = authority.RootIdentity{Device: "9", Inode: "2"}
	result := verify(t, s, VerifyCommand{WorkspaceID: folderA})
	expect(t, result.Outcome, connector.RecordDone, "")
	if result.Drift != rules.Renumbered {
		t.Fatal(result.Drift)
	}
	// Farol's own check has to be of the folder it measured.
	own := authority.RootIdentity{Device: "1", Inode: "2"}
	expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA, Confirms: &own}).Outcome, connector.RecordRefused, rules.CodeRootChanged)
}

func TestAFailedMeasurementVerifiesAndWithdrawsNothing(t *testing.T) {
	failure := errors.New("SYNTHETIC_IO")
	for name, fail := range map[string]func(*world){
		"before the inspection": func(w *world) { w.failing["/farol-folders/a"] = failure },
		"after it":              func(w *world) { w.during = func() { w.failing["/farol-folders/a"] = failure } },
	} {
		w, s := opened(t, "ready")
		fail(w)
		expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome, connector.RecordRefused, rules.CodeVerification)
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
		command := VerifyCommand{WorkspaceID: unbound, Confirms: &identity}
		if revision {
			command.ExpectedRevision = new(before.Count("revision"))
		}
		expect(t, verify(t, s, command).Outcome, connector.RecordRefused, rules.CodeUnverified)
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
		"lost":                       {&rules.Failure{Code: rules.CodeReadFailed, Unknown: true}, rules.CodeReadFailed},
		"a code that would withdraw": {&rules.Failure{Code: rules.CodeRootChanged, Unknown: true}, rules.CodeRootChanged},
		"unclassified":               {errors.New("SYNTHETIC_LOST"), rules.CodeReadFailed},
	} {
		w, s := opened(t, "ready")
		w.failed = row.failed
		checked := must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome
		verified := verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome
		if checked != (connector.Outcome{Status: connector.RecordUnknown, Code: row.code}) || verified != checked ||
			w.called("check") != 0 || w.called("verify") != 0 || w.called("withdraw") != 0 {
			t.Error(name, checked, verified, w.calls)
		}
		// A binding already written does not turn the unknown into an answer.
		if bound := verify(t, s, VerifyCommand{WorkspaceID: folderB}).Outcome; bound.Status != connector.RecordUnknown || w.called("bind") != 1 {
			t.Error(name, "bound", bound, w.calls)
		}
	}
}
