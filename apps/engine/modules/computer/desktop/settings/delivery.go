package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Outcomes reaches the mutation owner's edit and retained reader for pending
// edit delivery, in the delivery owner's values.
type Outcomes struct {
	Edit func(context.Context, string, wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error)
	Read func(context.Context, wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error)
}

var _ delivery.Outcomes = Outcomes{}

// Execute dispatches the one edit of a saved pending publication.
func (o Outcomes) Execute(ctx context.Context, selected delivery.Selection, request delivery.EditInput) (*delivery.Outcome, error) {
	return ResponseFromWire(o.Edit(ctx, selected.OperationID, EditToWire(request)))
}

// Observe reads the outcome of the retained original edit.
func (o Outcomes) Observe(ctx context.Context, selected delivery.Selection, request delivery.Observation) (*delivery.Outcome, error) {
	return ResponseFromWire(o.Read(ctx, ReadToWire(selected, request)))
}
