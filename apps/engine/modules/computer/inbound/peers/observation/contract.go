// Package observation accepts a retained page result from Chat.
package observation

import (
	"context"
	"time"
)

type Request struct {
	State, Code, Partition string
	Updated                time.Time
}

type Response struct{}

type saver interface {
	SaveObservation(ctx context.Context, state, code, partition string, updated time.Time) error
}

type Contract struct{ owner saver }

func New(owner saver) *Contract {
	return &Contract{owner: owner}
}

func (c *Contract) Save(ctx context.Context, in Request) (*Response, error) {
	if err := c.owner.SaveObservation(ctx, in.State, in.Code, in.Partition, in.Updated); err != nil {
		return nil, err
	}
	return &Response{}, nil
}
