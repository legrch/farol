package model

import (
	"context"
	"encoding/json"

	contract "github.com/legrch/farol/apps/engine/modules/task/contracts/policy"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// describe is the pure catalogue read. It accepts observations, not account or
// execution authority: the Task owner validates the saved policy and Electron
// supplies no decision. It needs no native runtime and activates no Task
// lifecycle, so it may run concurrently.
func describe(catalogue *contract.CatalogueContract) desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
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
	}}
}

func unavailable() (*desktop.Outcome, error) {
	return &desktop.Outcome{Status: "unavailable", Code: "TASK_MODEL_CATALOGUE_UNAVAILABLE"}, nil
}
