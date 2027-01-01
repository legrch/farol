package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func TestALostAnswerIsUnknownAndNotRepeated(t *testing.T) {
	w, s := opened(t, "write")
	id := previewed(t, s)
	expect(t, apply(t, s, id).Outcome, connector.RecordUnknown, folder.CodeMutationUnknown)
	expect(t, apply(t, s, id).Outcome, connector.RecordRefused, folder.CodePreviewNotFound)
	if w.called("edit") != 1 {
		t.Fatal(w.calls)
	}
}

func TestAPreviewEnds(t *testing.T) {
	for name, one := range map[string]struct {
		ends func(*world)
		code string
	}{
		"time":     {func(w *world) { w.now = w.now.Add(folder.PreviewLifetime) }, folder.CodePreviewExpired},
		"no owner": {func(w *world) { w.notReady = context.Canceled }, folder.CodeMutationFailed},
		"the folder": {func(w *world) {
			w.Record(context.Background(), request.Added(settings.AddCommand{WorkspaceID: "00000000-0000-4000-8000-0000000000aa",
				Root: "/farol-folders/other", Label: "other", Home: "/farol-folders/home", Access: authority.ReadAccess,
				RootIdentity: &authority.RootIdentity{Device: "1", Inode: "50"}}))
		}, folder.CodeUnverified},
	} {
		w, s := opened(t, "write")
		w.offered = completed
		id := previewed(t, s)
		one.ends(w)
		if got := apply(t, s, id); got.Offered != "" || got.Code != one.code || got.Status != connector.RecordRefused {
			t.Error(name, got.Code)
		}
		if got := apply(t, s, id); got.Offered != "" || got.Code != folder.CodePreviewNotFound || w.called("edit") != 0 {
			t.Error(name, "was kept", got.Code)
		}
	}
}

// An edit runs as one entry, left after the hold of the writer and the end of the
// edit; where that is refused nothing is consumed or sent.
func TestAnEditRunsUnderItsEntry(t *testing.T) {
	w, s := opened(t, "write")
	w.offered = completed
	id := previewed(t, s)
	w.full = true
	refused := apply(t, s, id)
	checkOffer(t, context.Background(), s, id, refused.Offered, false)
	expect(t, refused.Outcome, connector.RecordRefused, folder.CodeInProgress)
	if w.asked != 1 || w.called("edit") != 0 || w.called("release") != 0 || s.entered || s.preview == nil {
		t.Fatal(w.asked, w.calls)
	}
	w.full = false
	left := 0
	w.left = func() {
		left++
		if !w.entries[id] || w.called("edit") != 1 || w.called("release") != 1 || s.editing || !s.entered {
			t.Error("left early", w.entries, w.calls)
		}
	}
	apply(t, s, id)
	if w.asked != 2 || left != 1 || len(w.entries) != 0 || s.entered {
		t.Fatal(w.asked, left, w.entries)
	}
}

// No other command enters anything.
func TestOnlyApplyEnters(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "write")
	id := previewed(t, s)
	must[*CancelResult](t)(s.Cancel(ctx, CancelCommand{OperationID: id}))
	must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA, RelativePath: "."}))
	must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: folderA, RelativePath: ".", Pattern: "x"}))
	must[*ObserveResult](t)(s.Observe(ctx, ObserveCommand{OperationID: pendedA}))
	must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA}))
	if w.asked != 0 {
		t.Fatal(w.asked)
	}
}

// slow is a delivery whose edit lasts until it is told to end.
type slow struct {
	*world
	begun, end chan struct{}
}

func (a *slow) Apply(ctx context.Context, edit capability.FolderEdit) (*capability.FolderOffer, error) {
	close(a.begun)
	<-a.end
	return a.world.Apply(ctx, edit)
}

// The host keeps one entry for one operation, so a repeated request may neither
// enter nor leave while the edit runs.
func TestARepeatedEditLeavesTheEntryOfTheFirst(t *testing.T) {
	w, s := opened(t, "write")
	w.offered = completed
	id := previewed(t, s)
	edits := &slow{world: w, begun: make(chan struct{}), end: make(chan struct{})}
	s.deps.Edits = edits
	first := make(chan *ApplyResult, 1)
	go func() {
		out, _ := s.Apply(context.Background(), ApplyCommand{OperationID: id, OldText: "a", NewText: "b"})
		first <- out
	}()
	<-edits.begun
	refused := apply(t, s, id)
	checkOffer(t, context.Background(), s, id, refused.Offered, false)
	expect(t, refused.Outcome, connector.RecordRefused, folder.CodeInProgress)
	if w.asked != 1 || !w.entries[id] {
		t.Fatal("the edit under way lost its entry", w.asked, w.entries)
	}
	close(edits.end)
	// The offer names another operation than the preview; only its end matters.
	if out := <-first; out == nil || out.Status != connector.RecordDone {
		t.Fatal(out)
	}
	if len(w.entries) != 0 {
		t.Fatal("the edit stayed entered")
	}
}
