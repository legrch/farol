// Package workspacefixture supplies the controlled workspaces that the
// container tests and the integration tests share. They count calls and run one
// hook inside a call; they are no evidence of a native filesystem.
package workspacefixture

import (
	"context"
	"errors"
	"strings"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/files"
)

// Witness is the one physical directory these workspaces report.
var Witness = workspace.Root{
	Path:   "/work",
	Device: "1",
	Inode:  "2",
}

type Workspace struct {
	files.Unasked
	Calls int
	After func()
}

func (w *Workspace) Read(context.Context, clientport.ReadParams) (*clientport.ReadResponse, error) {
	w.Calls++
	if w.After != nil {
		w.After()
	}
	return &clientport.ReadResponse{
		Text:             "test",
		Bytes:            4,
		SHA256:           strings.Repeat("a", 64),
		Physical:         Witness,
		ApprovedPhysical: Witness,
	}, nil
}

func (w *Workspace) List(_ context.Context, in clientport.ListParams) (*clientport.ListResponse, error) {
	w.Calls++
	if w.After != nil {
		w.After()
	}
	return &clientport.ListResponse{Binding: &clientport.DirectoryBinding{
		RelativePath:     in.RelativePath,
		Root:             in.Workspace.Root,
		ApprovedRoot:     in.Workspace.ApprovedRoot,
		Physical:         Witness,
		ApprovedPhysical: Witness,
	}}, nil
}

// Preserve the same injected authority-change hook for discovery inspection.
func (w *Workspace) Inspect(ctx context.Context, r clientport.ListParams) (*clientport.DirectoryBinding, error) {
	out, err := w.List(ctx, r)
	if err != nil {
		return nil, err
	}
	return out.Binding, nil
}

func (w *Workspace) Search(_ context.Context, in clientport.SearchParams) (*clientport.SearchResponse, error) {
	w.Calls++
	if w.After != nil {
		w.After()
	}
	return &clientport.SearchResponse{
		Binding: &clientport.DirectoryBinding{
			Root:         in.Workspace.Root,
			RelativePath: in.RelativePath,
			ApprovedRoot: in.Workspace.ApprovedRoot,
		},
		Matches: []workspace.Match{{
			Path: "note.md",
			Line: 1,
			Text: "match",
		}},
	}, nil
}

type Settings struct {
	files.Unasked
	Calls    int
	Writable bool
	After    func()
}

func (*Settings) Read(context.Context, clientport.ReadParams) (*clientport.ReadResponse, error) {
	return nil, errors.New("unexpected read")
}

func (n *Settings) List(_ context.Context, request clientport.ListParams) (*clientport.ListResponse, error) {
	n.Calls++
	if n.After != nil {
		n.After()
	}
	return &clientport.ListResponse{
		Binding: &clientport.DirectoryBinding{
			Root:             request.Workspace.Root,
			ApprovedRoot:     request.Workspace.ApprovedRoot,
			RelativePath:     request.RelativePath,
			Physical:         Witness,
			ApprovedPhysical: Witness,
		},
		Entries: []string{"note.md", "folder/"},
	}, nil
}

// The inspection of a root also reads its Git layout; this folder has none.
func (n *Settings) GitMetadata(context.Context, clientport.GitMetadataParams) (*authority.GitMetadata, error) {
	return nil, nil
}

func (n *Settings) Inspect(_ context.Context, request clientport.ListParams) (*clientport.DirectoryBinding, error) {
	n.Calls++
	if n.After != nil {
		n.After()
	}
	return &clientport.DirectoryBinding{
		Root:             request.Workspace.Root,
		ApprovedRoot:     request.Workspace.ApprovedRoot,
		RelativePath:     request.RelativePath,
		Physical:         Witness,
		ApprovedPhysical: Witness,
		WritableByOthers: n.Writable,
	}, nil
}

func (w *Settings) Search(_ context.Context, in clientport.SearchParams) (*clientport.SearchResponse, error) {
	w.Calls++
	if w.After != nil {
		w.After()
	}
	return &clientport.SearchResponse{
		Binding: &clientport.DirectoryBinding{
			Root:         in.Workspace.Root,
			RelativePath: in.RelativePath,
			ApprovedRoot: in.Workspace.ApprovedRoot,
		},
		Matches: []workspace.Match{{
			Path: "note.md",
			Line: 1,
			Text: "match",
		}},
	}, nil
}

// Route supplies an access double for tests of the work done after admission.
// It does not check the caller or issue real authority.
type Route struct {
	Files  clientport.Workspace
	Access capabilityport.ExecutionAccessRepository
}

func (r *Route) Current() (capabilityport.ReadRoute, error) {
	return r, nil
}

func (r *Route) Native() clientport.Workspace { return r.Files }

func (r *Route) Select(context.Context, authority.Binding, authority.Capability) (capabilityport.ExecutionAccessRepository, error) {
	return r.Access, nil
}

func (r *Route) SelectCatalogue(context.Context, authority.Binding) (capabilityport.ExecutionAccessRepository, error) {
	return r.Access, nil
}
