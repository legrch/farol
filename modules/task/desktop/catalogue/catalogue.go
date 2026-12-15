// Package catalogue is the Task desktop adapter for the model catalogue read.
// It accepts observations, not account or execution authority: the Task owner
// validates the saved policy and Electron supplies no decision.
package catalogue

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	contract "github.com/legrch/farol/modules/task/contracts/modelpolicy"
	"github.com/legrch/farol/transport/desktop"
)

// Methods exposes the one pure catalogue read. It needs no native runtime and
// activates no Task lifecycle, so it may run concurrently.
func Methods(catalogue *contract.CatalogueContract) map[string]desktop.Method {
	return map[string]desktop.Method{"task.models.describe": {Concurrent: true, Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		var body wire.TaskModelCatalogueRequest
		if !desktop.DecodeRead(request, "TaskModelCatalogueRequest", &body) {
			return desktop.InvalidRequest()
		}
		result, err := catalogue.Describe(ctx, contract.CatalogueRequest{Config: body.Config, Catalogue: body.Catalogue, Harness: body.Harness})
		if err != nil {
			return unavailable()
		}
		view, err := json.Marshal(result)
		if err != nil || ctx.Err() != nil {
			return unavailable()
		}
		raw, err := json.Marshal(wire.TaskModelCatalogueResponse{Revision: body.Revision, View: view})
		if err != nil {
			return nil, err
		}
		return &desktop.Outcome{Status: "ok", Data: raw}, nil
	}}}
}

func unavailable() (*desktop.Outcome, error) {
	return &desktop.Outcome{Status: "unavailable", Code: "TASK_MODEL_CATALOGUE_UNAVAILABLE"}, nil
}
