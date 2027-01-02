// Package files answers, for a double of a workspace, what its test does not
// ask of it.
package files

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Unasked refuses every call. A double embeds it and declares the calls that its
// test is about.
type Unasked struct{}

var (
	_ clientport.Files            = Unasked{}
	_ clientport.MutableWorkspace = Unasked{}
)

func refused() error { return authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace") }

func (Unasked) Read(context.Context, clientport.ReadRequest) (*clientport.ReadResponse, error) {
	return nil, refused()
}

func (Unasked) List(context.Context, clientport.ListRequest) (*clientport.ListResponse, error) {
	return nil, refused()
}

func (Unasked) Inspect(context.Context, clientport.ListRequest) (*clientport.DirectoryBinding, error) {
	return nil, refused()
}

func (Unasked) Search(context.Context, clientport.SearchRequest) (*clientport.SearchResponse, error) {
	return nil, refused()
}

func (Unasked) AuthorizeReadDiagnostic(context.Context, clientport.ReadRequest) error {
	return refused()
}

func (Unasked) BindReadDiagnostic(clientport.ReadRequest, clientport.ReadDiagnosticSnapshot) (string, error) {
	return "", refused()
}

func (Unasked) GitMetadata(context.Context, workspace.Root, bool) (*authority.GitMetadata, error) {
	return nil, refused()
}

func (Unasked) Mutate(context.Context, clientport.MutationRequest) (*mutation.Receipt, error) {
	return nil, refused()
}
