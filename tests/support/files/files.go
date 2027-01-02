// Package files answers, for a double of a workspace, what its test does not
// ask of it.
package files

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Unasked refuses every call. A double embeds it and declares the calls that its
// test is about.
type Unasked struct{}

var (
	_ clientport.Files            = Unasked{}
	_ clientport.MutableWorkspace = Unasked{}
)

func refused() error { return authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace") }

func (Unasked) Read(context.Context, clientport.ReadParams) (*clientport.ReadResponse, error) {
	return nil, refused()
}

func (Unasked) List(context.Context, clientport.ListParams) (*clientport.ListResponse, error) {
	return nil, refused()
}

func (Unasked) Inspect(context.Context, clientport.ListParams) (*clientport.DirectoryBinding, error) {
	return nil, refused()
}

func (Unasked) Search(context.Context, clientport.SearchParams) (*clientport.SearchResponse, error) {
	return nil, refused()
}

func (Unasked) AuthorizeReadDiagnostic(context.Context, clientport.ReadParams) error {
	return refused()
}

func (Unasked) BindReadDiagnostic(clientport.BindReadDiagnosticParams) (string, error) {
	return "", refused()
}

func (Unasked) GitMetadata(context.Context, clientport.GitMetadataParams) (*authority.GitMetadata, error) {
	return nil, refused()
}

func (Unasked) Mutate(context.Context, clientport.MutateParams) (*mutation.Receipt, error) {
	return nil, refused()
}
