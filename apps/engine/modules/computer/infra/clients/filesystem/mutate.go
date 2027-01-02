package filesystem

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/change"
)

// Mutate writes, edits or removes one file.
func (m *Mutable) Mutate(ctx context.Context, request clientport.MutateParams) (*mutation.Receipt, error) {
	var work *change.Mutable
	// A producer that was never made refuses.
	if m != nil {
		work = m.change
	}
	return work.Mutate(ctx, request)
}
