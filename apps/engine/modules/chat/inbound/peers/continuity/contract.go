// Package continuity publishes the execution fence conclusion to Computer.
package continuity

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/continuity"
)

// owner is what this contract asks of the recovery of one launch.
type owner interface {
	Concluded(context.Context, app.ConcludedQuery) (*app.ConcludedResult, error)
}

// Contract is the context of one launch.
type Contract struct{ owner owner }

// New publishes the recovery of one launch.
func New(recovery owner) *Contract { return &Contract{owner: recovery} }

type ConclusionRequest struct{}

// ConclusionResponse is what the recovery concluded of the execution fence.
// Without Concluded there is nothing else.
type ConclusionResponse struct {
	Concluded    bool
	Status, Code string
	Held         bool
}

// Conclusion answers without waiting for a recovery under way.
func (c *Contract) Conclusion(ctx context.Context, _ ConclusionRequest) (*ConclusionResponse, error) {
	concluded, err := c.owner.Concluded(ctx, app.ConcludedQuery{})
	if err != nil {
		return nil, err
	}
	fence := concluded.Fence
	if fence == nil {
		return &ConclusionResponse{}, nil
	}
	return &ConclusionResponse{Concluded: true, Status: string(fence.Status), Code: fence.Code, Held: fence.Held}, nil
}
