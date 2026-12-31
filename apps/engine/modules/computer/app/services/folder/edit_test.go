package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// previewed prepares and chooses one file of folder A.
func previewed(t *testing.T, s *Service) string {
	t.Helper()
	ctx := context.Background()
	admitted := must[*PrepareResult](t)(s.Prepare(ctx, PrepareCommand{WorkspaceID: folderA}))
	expect(t, admitted.Outcome, connector.RecordDone, "")
	result := must[*PreviewResult](t)(s.Preview(ctx, PreviewCommand{WorkspaceID: folderA, Answer: rules.PickChosen, Path: admitted.Root + "/a.txt"}))
	expect(t, result.Outcome, connector.RecordDone, "")
	return result.Preview.OperationID
}

func apply(t *testing.T, s *Service, id string) *ApplyResult {
	t.Helper()
	return must[*ApplyResult](t)(s.Apply(context.Background(), ApplyCommand{OperationID: id, OldText: "a", NewText: "b"}))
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
		if got := apply(t, s, id); got.Code != one.code || got.Status != connector.RecordRefused {
			t.Error(name, got.Code)
		}
		if got := apply(t, s, id); got.Code != rules.CodePreviewNotFound || w.called("edit") != 0 {
			t.Error(name, "was kept", got.Code)
		}
	}
}
