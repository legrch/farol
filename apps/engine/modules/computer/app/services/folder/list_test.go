package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestAReadOfAnotherRootShowsNothing(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.found = capability.FolderRoot{Path: "/farol-folders/b", Device: "1", Inode: "2"}
	list := must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA}))
	found := must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: folderA}))
	expect(t, list.Outcome, connector.RecordRefused, rules.CodeRootChanged)
	expect(t, found.Outcome, connector.RecordRefused, rules.CodeRootChanged)
	if list.Entries != nil || found.Matches != nil {
		t.Fatal("another root was shown")
	}
}
