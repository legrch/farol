package folder

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestWhatCannotBePreviewed(t *testing.T) {
	ctx := context.Background()
	for document, code := range map[string]string{"ready": rules.CodeWriteApproval, "pending": rules.CodeResultPending} {
		_, s := opened(t, document)
		expect(t, must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA})).Outcome, Refused, code)
	}
	w, s := opened(t, "write")
	expect(t, must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA, Facts: Facts{Closed: true}})).Outcome,
		Refused, rules.CodeAuthority)
	// A file that was not asked for is no preview.
	expect(t, must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: rules.PickChosen, Path: "/farol-folders/a/x"})).Outcome,
		Refused, rules.CodePreviewNotFound)
	for answer, code := range map[PickAnswer]string{rules.PickCancelled: rules.CodeFileCancelled, rules.PickChosen: rules.CodeFileInvalid, pickInvalid: rules.CodeFileInvalid} {
		must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA}))
		expect(t, must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: answer, Path: "/farol-folders/b/x"})).Outcome, Refused, code)
	}
	if w.called("snapshot") != 0 {
		t.Fatal(w.calls)
	}
	id := previewed(t, s)
	expect(t, must[*CancelResult](t)(s.Cancel(ctx, CancelCommand{OperationID: "other"})).Outcome, Refused, rules.CodePreviewNotFound)
	expect(t, must[*CancelResult](t)(s.Cancel(ctx, CancelCommand{OperationID: id})).Outcome, Done, "")
	expect(t, apply(t, s, id).Outcome, Refused, rules.CodePreviewNotFound)
}
