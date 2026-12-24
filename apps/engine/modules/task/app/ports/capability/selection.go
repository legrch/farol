package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
)

// SelectedSelection is what selecting from an opened source produced.
// Unattempted states that a refusal preceded any provider client attempt.
type SelectedSelection struct {
	Reader      client.SelectedReader
	Unattempted bool
}

type SelectedSource interface {
	Select(context.Context, store.SelectedScratch) (SelectedSelection, error)
	Close(context.Context) error
}

// SelectedProfiles opens the source of a selected read. A source returned beside
// an error is still retained and closed by the caller.
type SelectedProfiles interface {
	OpenSelected(context.Context) (SelectedSource, error)
}
