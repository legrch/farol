// Package settings publishes a pure Task comparison with no authority.
package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
)

type Request struct{ Before, Candidate []byte }
type Response struct{ Changed bool }

var (
	ErrInvalid     = errors.New(settings.Invalid)
	ErrUnavailable = errors.New(settings.Unavailable)
)

// comparer is what this contract asks of the settings service.
type comparer interface {
	Compare(context.Context, settings.CompareQuery) (*settings.CompareResult, error)
}

type Server struct{ service comparer }

func New(service comparer) *Server {
	// A nil service must stay absent so that Compare refuses it.
	if service == (*settings.Service)(nil) {
		return &Server{}
	}
	return &Server{service: service}
}

func (c *Server) Compare(ctx context.Context, in Request) (*Response, error) {
	if c == nil || c.service == nil || ctx == nil || ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	if len(in.Before) > settings.MaxSnapshotBytes || len(in.Candidate) > settings.MaxSnapshotBytes {
		return nil, ErrInvalid
	}
	before := append([]byte(nil), in.Before...)
	candidate := append([]byte(nil), in.Candidate...)
	result, err := c.service.Compare(ctx, settings.CompareQuery{Before: before, Candidate: candidate})
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	if err != nil {
		if failure, ok := err.(*settings.Failure); ok && failure.Code == settings.Invalid {
			return nil, ErrInvalid
		}
		return nil, ErrUnavailable
	}
	return &Response{Changed: result.Changed}, nil
}
