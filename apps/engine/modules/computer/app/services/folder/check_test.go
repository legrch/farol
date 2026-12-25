package folder

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestARefusedCheckIsRecordedAndAnswered(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome, Done, "")
	w.failed = &rules.Failure{Code: "WORKSPACE_PATH_REFUSED"}
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome, Done, rules.CodePathRefused)
	if w.called("check") != 2 {
		t.Fatal(w.calls)
	}
	w.recorded["check"] = capability.Recorded{Status: Unknown, Code: rules.CodeWriteFailed}
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome, Unknown, rules.CodeWriteFailed)
}

func TestWhatCannotBeChecked(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	for id, code := range map[string]string{"absent": rules.CodeNotFound, folderB: rules.CodeUnverified} {
		expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: id})).Outcome, Refused, code)
	}
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA, CheckID: "x"})).Outcome, Refused, rules.CodeInput)
	w.doc = nil
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome, Refused, rules.CodeUnavailable)
}

func TestAFailedMeasurementRecordsNoCheck(t *testing.T) {
	w, s := opened(t, "ready")
	w.failing["/farol-folders/a"] = errors.New("SYNTHETIC_IO")
	expect(t, must[*CheckResult](t)(s.Check(context.Background(), CheckCommand{WorkspaceID: folderA})).Outcome, Refused, rules.CodeReadFailed)
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
}

// A read that the approval refused says nothing about the folder: the check that
// passed before it stays as it was.
func TestARefusedApprovalKeepsTheLastCheck(t *testing.T) {
	ctx := context.Background()
	for refused, shown := range map[string]string{
		"COMPUTER_APPROVAL_NOT_FOUND": rules.CodeUnavailable, "AUTHORITY_EXPIRED": rules.CodeUnavailable, rules.CodePathExcluded: rules.CodePathExcluded,
	} {
		w, s := opened(t, "ready")
		expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome, Done, "")
		before := string(document.File(w.doc))
		w.now = w.now.Add(time.Minute)
		w.failed = &rules.Failure{Code: refused}
		expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome, Refused, shown)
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
	w.failed = &rules.Failure{Code: "WORKSPACE_PATH_REFUSED"}
	w.recorded["check"] = capability.Recorded{Status: Done, Code: held}
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome, Done, held)

	w, s = opened(t, "ready")
	delete(w.disk, "/farol-folders/a")
	w.recorded["withdraw"] = capability.Recorded{Status: Done, Code: held}
	expect(t, verify(t, s, VerifyCommand{WorkspaceID: folderA}).Outcome, Done, held)
}
