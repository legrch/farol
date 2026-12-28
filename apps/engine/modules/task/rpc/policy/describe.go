package policy

import (
	"context"
	"encoding/json"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var describing = invocation.Call[wire.TaskModelCatalogueRequest, *taskv1.ModelCatalogueResponse]{
	Request: "TaskModelCatalogueRequest", Response: "TaskModelCatalogueResponse", Ended: ended[wire.TaskModelCatalogueRequest],
}

// Describe holds the configured models of one harness against the observed
// catalogue. The Task owner validates both; the caller supplies no decision.
func (s *Server) Describe(ctx context.Context, in *taskv1.ModelCatalogueRequest) (*taskv1.ModelCatalogueResponse, error) {
	result, err := s.owner.Describe(ctx, app.DescribeQuery{Config: in.GetConfig(), Harness: in.GetHarness(), Catalogue: in.GetCatalogue()})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errIncomplete
	}
	view, err := json.Marshal(viewed(result))
	if err != nil {
		return nil, err
	}
	// A caller that left while the view was built is shown nothing.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &taskv1.ModelCatalogueResponse{Revision: in.GetRevision(), View: view}, nil
}
