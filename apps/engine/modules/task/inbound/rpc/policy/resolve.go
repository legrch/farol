package policy

import (
	"context"

	policysvc "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var resolving = invocation.Call[wire.TaskModelPolicyRequest, *taskv1.ModelPolicyResponse]{
	Response: "TaskModelPolicyResponse",
}

// Resolve resolves one selection over the saved policy. The compiled harness list
// describes implementations, never permissions or runtime model availability.
func (s *Server) Resolve(ctx context.Context, in *taskv1.ModelPolicyRequest) (*taskv1.ModelPolicyResponse, error) {
	result, err := s.owner.ResolvePolicy(ctx, policysvc.ResolvePolicyQuery{
		Config:    in.GetConfig(),
		Selection: in.GetSelection(),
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
	out := &taskv1.ModelPolicyResponse{
		Revision: in.GetRevision(),
		Status:   string(result.Status),
	}
	if result.Status == policy.Ready {
		selected := result.Selection
		if selected == nil || len(result.ConfigSHA256) != 64 {
			return nil, errIncomplete
		}
		out.Selection = &taskv1.ModelPolicySelection{
			Harness:    selected.Harness,
			ModelAlias: selected.ModelAlias,
			Model:      selected.Model,
			Effort:     selected.Effort,
		}
		out.ConfigSha256 = &result.ConfigSHA256
	}
	return out, nil
}
