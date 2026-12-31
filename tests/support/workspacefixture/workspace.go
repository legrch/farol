// Package workspacefixture supplies the controlled workspaces that the
// container tests and the integration tests share. They count calls and run one
// hook inside a call; they are no evidence of a native filesystem.
package workspacefixture

import (
	"context"
	"errors"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/tests/support/files"
)

// Witness is the one physical directory these workspaces report.
var Witness = port.Root{Path: "/work", Device: "1", Inode: "2"}

type Workspace struct {
	files.Unasked
	Calls int
	After func()
}

func (w *Workspace) Read(context.Context, computerclient.ReadRequest) (*computerclient.ReadResponse, error) {
	w.Calls++
	if w.After != nil {
		w.After()
	}
	return &computerclient.ReadResponse{Text: "test", Bytes: 4, SHA256: strings.Repeat("a", 64), Physical: Witness, ApprovedPhysical: Witness}, nil
}

func (w *Workspace) List(_ context.Context, in computerclient.ListRequest) (*computerclient.ListResponse, error) {
	w.Calls++
	if w.After != nil {
		w.After()
	}
	return &computerclient.ListResponse{Binding: &computerclient.DirectoryBinding{RelativePath: in.RelativePath, Root: in.Workspace.Root, ApprovedRoot: in.Workspace.ApprovedRoot, Physical: Witness, ApprovedPhysical: Witness}}, nil
}

// Preserve the same injected authority-change hook for discovery inspection.
func (w *Workspace) Inspect(ctx context.Context, r computerclient.ListRequest) (*computerclient.DirectoryBinding, error) {
	out, err := w.List(ctx, r)
	if err != nil {
		return nil, err
	}
	return out.Binding, nil
}

func (w *Workspace) Search(_ context.Context, in computerclient.SearchRequest) (*computerclient.SearchResponse, error) {
	w.Calls++
	if w.After != nil {
		w.After()
	}
	return &computerclient.SearchResponse{Binding: &computerclient.DirectoryBinding{Root: in.Workspace.Root, RelativePath: in.RelativePath, ApprovedRoot: in.Workspace.ApprovedRoot}, Matches: []computerclient.SearchMatch{{Path: "note.md", Line: 1, Text: "match"}}}, nil
}

type Settings struct {
	files.Unasked
	Calls    int
	Writable bool
	After    func()
}

func (*Settings) Read(context.Context, computerclient.ReadRequest) (*computerclient.ReadResponse, error) {
	return nil, errors.New("unexpected read")
}

func (n *Settings) List(_ context.Context, request computerclient.ListRequest) (*computerclient.ListResponse, error) {
	n.Calls++
	if n.After != nil {
		n.After()
	}
	return &computerclient.ListResponse{Binding: &computerclient.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: Witness, ApprovedPhysical: Witness}, Entries: []string{"note.md", "folder/"}}, nil
}

// The inspection of a root also reads its Git layout; this folder has none.
func (n *Settings) GitMetadata(context.Context, port.Root, bool) (*authority.GitMetadata, error) {
	return nil, nil
}

func (n *Settings) Inspect(_ context.Context, request computerclient.ListRequest) (*computerclient.DirectoryBinding, error) {
	n.Calls++
	if n.After != nil {
		n.After()
	}
	return &computerclient.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: Witness, ApprovedPhysical: Witness, WritableByOthers: n.Writable}, nil
}

func (w *Settings) Search(_ context.Context, in computerclient.SearchRequest) (*computerclient.SearchResponse, error) {
	w.Calls++
	if w.After != nil {
		w.After()
	}
	return &computerclient.SearchResponse{Binding: &computerclient.DirectoryBinding{Root: in.Workspace.Root, RelativePath: in.RelativePath, ApprovedRoot: in.Workspace.ApprovedRoot}, Matches: []computerclient.SearchMatch{{Path: "note.md", Line: 1, Text: "match"}}}, nil
}
