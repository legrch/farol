// Package settings publishes a pure Task comparison with no authority.
package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
)

type Request struct{ Before, Candidate []byte }
type Response struct{ Changed bool }
type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

// comparer is what this contract asks of the settings service.
type comparer interface {
	Compare(context.Context, settings.CompareQuery) (*settings.CompareResult, error)
}

type Contract struct{ service comparer }

func New(service comparer) *Contract {
	// A nil service must stay absent so that Compare refuses it.
	if service == (*settings.Service)(nil) {
		return &Contract{}
	}
	return &Contract{service: service}
}

func (c *Contract) Compare(ctx context.Context, in Request) (*Response, error) {
	if c == nil || c.service == nil || ctx == nil || ctx.Err() != nil {
		return nil, &Failure{Code: settings.Unavailable}
	}
	if len(in.Before) > settings.MaxSnapshotBytes || len(in.Candidate) > settings.MaxSnapshotBytes {
		return nil, &Failure{Code: settings.Invalid}
	}
	before := append([]byte(nil), in.Before...)
	candidate := append([]byte(nil), in.Candidate...)
	result, err := c.service.Compare(ctx, settings.CompareQuery{Before: before, Candidate: candidate})
	if ctx.Err() != nil {
		return nil, &Failure{Code: settings.Unavailable}
	}
	if err != nil {
		if failure, ok := err.(*settings.Failure); ok && failure.Code == settings.Invalid {
			return nil, &Failure{Code: settings.Invalid}
		}
		return nil, &Failure{Code: settings.Unavailable}
	}
	return &Response{Changed: result.Changed}, nil
}
