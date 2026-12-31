package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// pickInvalid is an answer that no picker gives.
const pickInvalid rules.PickAnswer = "invalid"

func TestWhatCannotBePreviewed(t *testing.T) {
	ctx := context.Background()
	for document, code := range map[string]string{"ready": rules.CodeWriteApproval, "pending": rules.CodeResultPending} {
		_, s := opened(t, document)
		expect(t, must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA})).Outcome, connector.RecordRefused, code)
	}
	w, s := opened(t, "write")
	expect(t, must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA, Facts: rules.Facts{Closed: true}})).Outcome,
		connector.RecordRefused, rules.CodeAuthority)
	// A file that was not asked for is no preview.
	expect(t, must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: rules.PickChosen, Path: "/farol-folders/a/x"})).Outcome,
		connector.RecordRefused, rules.CodePreviewNotFound)
	for answer, code := range map[rules.PickAnswer]string{rules.PickCancelled: rules.CodeFileCancelled, rules.PickChosen: rules.CodeFileInvalid, pickInvalid: rules.CodeFileInvalid} {
		must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA}))
		expect(t, must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: answer, Path: "/farol-folders/b/x"})).Outcome, connector.RecordRefused, code)
	}
	if w.called("snapshot") != 0 {
		t.Fatal(w.calls)
	}
	id := previewed(t, s)
	expect(t, must[*CancelResult](t)(s.Cancel(ctx, CancelCommand{OperationID: "other"})).Outcome, connector.RecordRefused, rules.CodePreviewNotFound)
	expect(t, must[*CancelResult](t)(s.Cancel(ctx, CancelCommand{OperationID: id})).Outcome, connector.RecordDone, "")
	expect(t, apply(t, s, id).Outcome, connector.RecordRefused, rules.CodePreviewNotFound)
}
