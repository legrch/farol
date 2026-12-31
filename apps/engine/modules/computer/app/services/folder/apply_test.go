package folder

import (
	"context"
	"testing"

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
		if got := apply(t, s, id); got.Code != one.code || got.Status != connector.RecordRefused {
			t.Error(name, got.Code)
		}
		if got := apply(t, s, id); got.Code != folder.CodePreviewNotFound || w.called("edit") != 0 {
			t.Error(name, "was kept", got.Code)
		}
	}
}
