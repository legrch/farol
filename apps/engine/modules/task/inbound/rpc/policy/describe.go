package policy

import (
	"context"
	"encoding/json"

	policysvc "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var describing = invocation.Call[wire.TaskModelCatalogueRequest, *task.ModelCatalogueResponse]{
	Response: "TaskModelCatalogueResponse",
}

// Describe holds the configured models of one harness against the observed
// catalogue. The Task owner validates both; the caller supplies no decision.
func (s *Server) Describe(ctx context.Context, in *task.ModelCatalogueRequest) (*task.ModelCatalogueResponse, error) {
	result, err := s.owner.DescribePolicy(ctx, policysvc.DescribePolicyQuery{
		Config:    in.GetConfig(),
		Harness:   in.GetHarness(),
		Catalogue: in.GetCatalogue(),
	})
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
	return &task.ModelCatalogueResponse{
		Revision: in.GetRevision(),
		View:     view,
	}, nil
}
