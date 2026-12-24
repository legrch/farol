package model

import (
	"context"
	"encoding/json"

	contract "github.com/legrch/farol/apps/engine/modules/task/contracts/policy"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// describe is the pure catalogue read. It accepts observations, not account or
// execution authority: the Task owner validates the saved policy and Electron
// supplies no decision. It needs no native runtime and activates no Task
// lifecycle, so it may run concurrently.
func describe(catalogue *contract.CatalogueContract) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var body wire.TaskModelCatalogueRequest
		if !envelope.DecodeRead(request, "TaskModelCatalogueRequest", &body) {
			return envelope.InvalidRequest()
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
		return &envelope.Outcome{Status: "ok", Data: raw}, nil
	}}
}

func unavailable() (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "unavailable", Code: "TASK_MODEL_CATALOGUE_UNAVAILABLE"}, nil
}
