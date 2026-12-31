// Package conversation publishes only the ChatGPT outcome and its lifetime.
package conversation

import "context"

type observer interface {
	Observe(context.Context) (bool, <-chan struct{}, error)
}

type Contract struct{ owner observer }

func New(owner observer) *Contract {
	return &Contract{owner: owner}
}

type ObserveRequest struct{}

type ObserveResponse struct {
	OutcomeUnknown bool
	Changed        <-chan struct{}
}

func (c *Contract) Observe(ctx context.Context, _ ObserveRequest) (*ObserveResponse, error) {
	unknown, changed, err := c.owner.Observe(ctx)
	if err != nil {
		return nil, err
	}
	return &ObserveResponse{OutcomeUnknown: unknown, Changed: changed}, nil
}
