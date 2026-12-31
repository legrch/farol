package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// pickInvalid is an answer that no picker gives.
const pickInvalid folder.PickAnswer = "invalid"

func TestWhatCannotBePreviewed(t *testing.T) {
	ctx := context.Background()
	for document, code := range map[string]string{"ready": folder.CodeWriteApproval, "pending": folder.CodeResultPending} {
		_, s := opened(t, document)
		expect(t, must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA})).Outcome, connector.RecordRefused, code)
	}
	w, s := opened(t, "write")
	w.facts = folder.Facts{Closed: true}
	expect(t, must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA})).Outcome,
		connector.RecordRefused, folder.CodeAuthority)
	w.facts = folder.Facts{}
	// A file that was not asked for is no preview.
	expect(t, must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: folder.PickChosen, Path: "/farol-folders/a/x"})).Outcome,
		connector.RecordRefused, folder.CodePreviewNotFound)
	for answer, code := range map[folder.PickAnswer]string{folder.PickCancelled: folder.CodeFileCancelled, folder.PickChosen: folder.CodeFileInvalid, pickInvalid: folder.CodeFileInvalid} {
		must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA}))
		expect(t, must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: answer, Path: "/farol-folders/b/x"})).Outcome, connector.RecordRefused, code)
	}
	if w.called("snapshot") != 0 {
		t.Fatal(w.calls)
	}
	id := previewed(t, s)
	expect(t, must[*CancelResult](t)(s.Cancel(ctx, CancelCommand{OperationID: "other"})).Outcome, connector.RecordRefused, folder.CodePreviewNotFound)
	expect(t, must[*CancelResult](t)(s.Cancel(ctx, CancelCommand{OperationID: id})).Outcome, connector.RecordDone, "")
	expect(t, apply(t, s, id).Outcome, connector.RecordRefused, folder.CodePreviewNotFound)
}
