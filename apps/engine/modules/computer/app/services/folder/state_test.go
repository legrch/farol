package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestWhatCannotBeChecked(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	for id, code := range map[string]string{"absent": rules.CodeNotFound, folderB: rules.CodeUnverified} {
		expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: id})).Outcome, connector.RecordRefused, code)
	}
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA, CheckID: "x"})).Outcome, connector.RecordRefused, rules.CodeInput)
	w.doc = nil
	expect(t, must[*CheckResult](t)(s.Check(ctx, CheckCommand{WorkspaceID: folderA})).Outcome, connector.RecordRefused, rules.CodeUnavailable)
}

func TestOnlyAVerifiedFolderIsRead(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "ready")
	for id, code := range map[string]string{"absent": rules.CodeNotFound, folderC: rules.CodeUnverified} {
		expect(t, must[*ListResult](t)(s.List(ctx, ListQuery{WorkspaceID: id})).Outcome, connector.RecordRefused, code)
		expect(t, must[*SearchResult](t)(s.Search(ctx, SearchQuery{WorkspaceID: id})).Outcome, connector.RecordRefused, code)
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
