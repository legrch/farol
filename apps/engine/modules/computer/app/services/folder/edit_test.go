package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// previewed prepares and chooses one file of folder A.
func previewed(t *testing.T, s *Service) string {
	t.Helper()
	ctx := context.Background()
	admitted := must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA}))
	expect(t, admitted.Outcome, Done, "")
	result := must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: PickChosen, Path: admitted.Root + "/a.txt"}))
	expect(t, result.Outcome, Done, "")
	return result.Preview.OperationID
}

func apply(t *testing.T, s *Service, id string) *ApplyResult {
	t.Helper()
	return must[*ApplyResult](t)(s.Apply(context.Background(), ApplyCommand{OperationID: id, OldText: "a", NewText: "b"}))
}

func TestAPreviewSendsOneEdit(t *testing.T) {
	w, s := opened(t, "write")
	w.offered = completed
	id := previewed(t, s)
	expect(t, apply(t, s, id).Outcome, Done, "")
	expect(t, apply(t, s, id).Outcome, Refused, rules.CodePreviewNotFound)
	if w.called("edit") != 1 || w.called("release") != 1 {
		t.Fatal(w.calls)
	}
}

func TestALostAnswerIsUnknownAndNotRepeated(t *testing.T) {
	w, s := opened(t, "write")
	id := previewed(t, s)
	expect(t, apply(t, s, id).Outcome, Unknown, rules.CodeMutationUnknown)
	expect(t, apply(t, s, id).Outcome, Refused, rules.CodePreviewNotFound)
	if w.called("edit") != 1 {
		t.Fatal(w.calls)
	}
}

func TestAPreviewEnds(t *testing.T) {
	for name, one := range map[string]struct {
		ends func(*world)
		code string
	}{
		"time":     {func(w *world) { w.now = w.now.Add(rules.PreviewLifetime) }, rules.CodePreviewExpired},
		"no owner": {func(w *world) { w.notReady = context.Canceled }, rules.CodeMutationFailed},
		"the folder": {func(w *world) {
			w.Add(context.Background(), settings.AddCommand{WorkspaceID: "00000000-0000-4000-8000-0000000000aa",
				Root: "/farol-folders/other", Label: "other", Home: "/farol-folders/home", Access: authority.ReadAccess,
				RootIdentity: &authority.RootIdentity{Device: "1", Inode: "50"}})
		}, rules.CodeUnverified},
	} {
		w, s := opened(t, "write")
		w.offered = completed
		id := previewed(t, s)
		one.ends(w)
		if got := apply(t, s, id); got.Code != one.code || got.Status != Refused {
			t.Error(name, got.Code)
		}
		if got := apply(t, s, id); got.Code != rules.CodePreviewNotFound || w.called("edit") != 0 {
			t.Error(name, "was kept", got.Code)
		}
	}
}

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
	expect(t, must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: PickChosen, Path: "/farol-folders/a/x"})).Outcome,
		Refused, rules.CodePreviewNotFound)
	for answer, code := range map[PickAnswer]string{PickCancelled: rules.CodeFileCancelled, PickChosen: rules.CodeFileInvalid, PickInvalid: rules.CodeFileInvalid} {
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

func TestAnEditIsBoundByPathAndNotByTheSavedPair(t *testing.T) {
	for _, now := range []authority.RootIdentity{{Device: "9", Inode: "2"}, {Device: "1", Inode: "3"}} {
		w, s := opened(t, "write")
		w.offered = completed
		w.disk["/farol-folders/a"] = now
		expect(t, apply(t, s, previewed(t, s)).Outcome, Done, "")
		if w.called("edit") != 1 {
			t.Fatal(w.calls)
		}
	}
}
