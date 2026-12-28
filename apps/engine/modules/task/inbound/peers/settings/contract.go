// Package settings publishes a pure Task comparison with no authority.
package settings

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
)

type Request struct{ Before, Candidate []byte }
type Response struct{ Changed bool }
type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

// comparer is what this contract asks of the settings service.
type comparer interface {
	Compare(context.Context, app.CompareQuery) (*app.CompareResult, error)
}

type Contract struct{ service comparer }

func New(service comparer) *Contract {
	// A nil service must stay absent so that Compare refuses it.
	if service == (*app.Service)(nil) {
		return &Contract{}
	}
	return &Contract{service: service}
}

func (c *Contract) Compare(ctx context.Context, in Request) (*Response, error) {
	if c == nil || c.service == nil || ctx == nil || ctx.Err() != nil {
		return nil, &Failure{Code: app.Unavailable}
	}
	if len(in.Before) > app.MaxSnapshotBytes || len(in.Candidate) > app.MaxSnapshotBytes {
		return nil, &Failure{Code: app.Invalid}
	}
	before := append([]byte(nil), in.Before...)
	candidate := append([]byte(nil), in.Candidate...)
	result, err := c.service.Compare(ctx, app.CompareQuery{Before: before, Candidate: candidate})
	if ctx.Err() != nil {
		return nil, &Failure{Code: app.Unavailable}
	}
	if err != nil {
		if failure, ok := err.(*app.Failure); ok && failure.Code == app.Invalid {
			return nil, &Failure{Code: app.Invalid}
		}
		return nil, &Failure{Code: app.Unavailable}
	}
	return &Response{Changed: result.Changed}, nil
}
