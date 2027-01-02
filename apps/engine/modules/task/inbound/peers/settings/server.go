// Package settings publishes a pure Task comparison with no authority.
package settings

import (
	"context"
	"errors"

	settingssvc "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
)

type Request struct {
	Before    []byte
	Candidate []byte
}
type Response struct {
	Changed bool
}

var (
	ErrInvalid     = errors.New(settingssvc.Invalid)
	ErrUnavailable = errors.New(settingssvc.Unavailable)
)

type snapshots interface {
	CompareSettings(context.Context, settingssvc.CompareSettingsQuery) (*settingssvc.CompareSettingsResult, error)
}

type Server struct {
	snapshots snapshots
}

func New(snapshots snapshots) *Server {
	return &Server{snapshots: snapshots}
}

func (c *Server) Compare(ctx context.Context, in Request) (*Response, error) {
	if c == nil || c.snapshots == nil || ctx == nil || ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	if len(in.Before) > settingssvc.MaxSnapshotBytes || len(in.Candidate) > settingssvc.MaxSnapshotBytes {
		return nil, ErrInvalid
	}
	before := append([]byte(nil), in.Before...)
	candidate := append([]byte(nil), in.Candidate...)
	result, err := c.snapshots.CompareSettings(ctx, settingssvc.CompareSettingsQuery{
		Before:    before,
		Candidate: candidate,
	})
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	if err != nil {
		if failure, ok := err.(*settingssvc.Failure); ok && failure.Code == settingssvc.Invalid {
			return nil, ErrInvalid
		}
		return nil, ErrUnavailable
	}
	return &Response{Changed: result.Changed}, nil
}
