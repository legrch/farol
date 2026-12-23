package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/modules/computer/domain/folder"
)

func TestOnlyAVerifiedFolderIsRead(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	for id, code := range map[string]string{"absent": rules.CodeNotFound, folderC: rules.CodeUnverified} {
		expect(t, must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: id})).Outcome, Refused, code)
		expect(t, must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: id})).Outcome, Refused, code)
	}
	if len(w.calls) != 0 {
		t.Fatal(w.calls)
	}
	list := must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA, RelativePath: "."}))
	found := must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: folderA, RelativePath: ".", Pattern: "x"}))
	if len(list.Entries) != 1 || len(found.Matches) != 1 {
		t.Fatal(list.Code, found.Code)
	}
}

func TestAReadOfAnotherRootShowsNothing(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	w.found = capability.FolderRoot{Path: "/farol-folders/b", Device: "1", Inode: "2"}
	list := must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: folderA}))
	found := must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: folderA}))
	expect(t, list.Outcome, Refused, rules.CodeRootChanged)
	expect(t, found.Outcome, Refused, rules.CodeRootChanged)
	if list.Entries != nil || found.Matches != nil {
		t.Fatal("another root was shown")
	}
}
