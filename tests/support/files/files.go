// Package files answers, for a double of a workspace, what its test does not
// ask of it.
package files

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Unasked refuses every call. A double embeds it and declares the calls that its
// test is about.
type Unasked struct{}

var (
	_ client.Files            = Unasked{}
	_ client.MutableWorkspace = Unasked{}
)

func refused() error { return authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace") }

func (Unasked) Read(context.Context, client.ReadRequest) (*client.ReadResponse, error) {
	return nil, refused()
}

func (Unasked) List(context.Context, client.ListRequest) (*client.ListResponse, error) {
	return nil, refused()
}

func (Unasked) Inspect(context.Context, client.ListRequest) (*client.DirectoryBinding, error) {
	return nil, refused()
}

func (Unasked) Search(context.Context, client.SearchRequest) (*client.SearchResponse, error) {
	return nil, refused()
}

func (Unasked) AuthorizeReadDiagnostic(context.Context, client.ReadRequest) error { return refused() }

func (Unasked) BindReadDiagnostic(client.ReadRequest, client.ReadDiagnosticSnapshot) (string, error) {
	return "", refused()
}

func (Unasked) GitMetadata(context.Context, workspace.Root, bool) (*authority.GitMetadata, error) {
	return nil, refused()
}

func (Unasked) Mutate(context.Context, client.MutationRequest) (*mutation.Receipt, error) {
	return nil, refused()
}
