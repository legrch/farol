// Package files answers, for a double of a workspace, what its test does not
// ask of it.
package files

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Unasked refuses every call. A double embeds it and declares the calls that its
// test is about.
type Unasked struct{}

var (
	_ store.Files            = Unasked{}
	_ store.ScratchWorkspace = Unasked{}
)

func refused() error { return authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace") }

func (Unasked) Read(context.Context, store.ReadRequest) (*store.ReadResponse, error) {
	return nil, refused()
}

func (Unasked) List(context.Context, store.ListRequest) (*store.ListResponse, error) {
	return nil, refused()
}

func (Unasked) Inspect(context.Context, store.ListRequest) (*store.DirectoryBinding, error) {
	return nil, refused()
}

func (Unasked) Search(context.Context, store.SearchRequest) (*store.SearchResponse, error) {
	return nil, refused()
}

func (Unasked) AuthorizeReadDiagnostic(context.Context, store.ReadRequest) error { return refused() }

func (Unasked) BindReadDiagnostic(store.ReadRequest, store.ReadDiagnosticSnapshot) (string, error) {
	return "", refused()
}

func (Unasked) GitMetadata(context.Context, port.Root, bool) (*authority.GitMetadata, error) {
	return nil, refused()
}

func (Unasked) ReadScratch(context.Context, store.ReadRequest, store.ScratchReadBinding) (*store.ReadResponse, error) {
	return nil, refused()
}

func (Unasked) ListScratch(context.Context, store.ListRequest, store.ScratchReadBinding) (*store.ListResponse, error) {
	return nil, refused()
}

func (Unasked) SearchScratch(context.Context, store.SearchRequest, store.ScratchReadBinding) (*store.SearchResponse, error) {
	return nil, refused()
}

func (Unasked) Mutate(context.Context, store.MutationRequest) (*store.MutationReceipt, error) {
	return nil, refused()
}

func (Unasked) CreateStagedScratch(context.Context, store.MutationRequest, int, port.Root) (*store.MutationReceipt, error) {
	return nil, refused()
}

func (Unasked) MutateScratch(context.Context, store.MutationRequest, mutation.ScratchCleanupBinding) (*store.MutationReceipt, error) {
	return nil, refused()
}

func (Unasked) RemoveEmptyScratch(context.Context, store.ScratchCleanupRequest) error {
	return refused()
}

func (Unasked) RemoveScratchFile(context.Context, store.ScratchFileCleanupRequest) error {
	return refused()
}
