// Package continuity publishes the execution fence conclusion to Computer.
package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// owner is what this contract asks of the recovery of one launch.
type owner interface {
	Concluded() (session.Fence, bool)
}

// Server is the context of one launch.
type Server struct {
	owner owner
}

// New publishes the recovery of one launch.
func New(recovery owner) *Server {
	return &Server{owner: recovery}
}

type ConclusionRequest struct{}

// ConclusionResponse is what the recovery concluded of the execution fence.
// Without Concluded there is nothing else.
type ConclusionResponse struct {
	Concluded bool
	Status    string
	Code      string
	Held      bool
}

// Conclusion answers without waiting for a recovery under way.
func (c *Server) Conclusion(_ context.Context, _ ConclusionRequest) (*ConclusionResponse, error) {
	fence, concluded := c.owner.Concluded()
	if !concluded {
		return &ConclusionResponse{}, nil
	}
	return &ConclusionResponse{
		Concluded: true,
		Status:    string(fence.Status),
		Code:      fence.Code,
		Held:      fence.Held,
	}, nil
}
