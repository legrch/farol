package container

import (
	"context"

	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

func (w *computerWorkspaceFixture) Search(_ context.Context, in computerstore.SearchRequest) (*computerstore.SearchResponse, error) {
	w.calls++
	if w.after != nil {
		w.after()
	}
	return &computerstore.SearchResponse{Binding: &computerstore.DirectoryBinding{Root: in.Workspace.Root, RelativePath: in.RelativePath, ApprovedRoot: in.Workspace.ApprovedRoot}, Matches: []computerstore.SearchMatch{{Path: "note.md", Line: 1, Text: "match"}}}, nil
}

func (w *settingsNativeFixture) Search(_ context.Context, in computerstore.SearchRequest) (*computerstore.SearchResponse, error) {
	w.calls++
	if w.after != nil {
		w.after()
	}
	return &computerstore.SearchResponse{Binding: &computerstore.DirectoryBinding{Root: in.Workspace.Root, RelativePath: in.RelativePath, ApprovedRoot: in.Workspace.ApprovedRoot}, Matches: []computerstore.SearchMatch{{Path: "note.md", Line: 1, Text: "match"}}}, nil
}
