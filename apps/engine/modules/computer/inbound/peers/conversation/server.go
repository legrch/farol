// Package conversation publishes ChatGPT readiness and the observed outcome.
package conversation

import "context"

type observer interface {
	Ready(context.Context) bool
	Observe(context.Context) (bool, <-chan struct{}, error)
}

type Server struct {
	owner observer
}

func New(owner observer) *Server {
	return &Server{owner: owner}
}

type ObserveRequest struct{}

type ObserveResponse struct {
	OutcomeUnknown bool
	Changed        <-chan struct{}
}

func (c *Server) Observe(ctx context.Context, _ ObserveRequest) (*ObserveResponse, error) {
	unknown, changed, err := c.owner.Observe(ctx)
	if err != nil {
		return nil, err
	}
	return &ObserveResponse{
		OutcomeUnknown: unknown,
		Changed:        changed,
	}, nil
}
