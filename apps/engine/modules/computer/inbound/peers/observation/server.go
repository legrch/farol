// Package observation accepts a retained page result from Chat.
package observation

import (
	"context"
	"time"
)

type Request struct {
	State     string
	Code      string
	Partition string
	Updated   time.Time
}

type Response struct{}

type saver interface {
	SaveObservation(ctx context.Context, state, code, partition string, updated time.Time) error
}

type Server struct {
	owner saver
}

func New(owner saver) *Server {
	return &Server{owner: owner}
}

func (c *Server) Save(ctx context.Context, in Request) (*Response, error) {
	if err := c.owner.SaveObservation(ctx, in.State, in.Code, in.Partition, in.Updated); err != nil {
		return nil, err
	}
	return &Response{}, nil
}
