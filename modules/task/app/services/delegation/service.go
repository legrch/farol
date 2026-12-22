// Package delegation judges which admission applies to one selected coding task.
package delegation

import (
	"context"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Service holds the one scope trusted composition selected; no request can
// replace it.
type Service struct{ selected port.CurrentBinding }

func New(selected port.CurrentBinding) *Service { return &Service{selected} }

// AdmitQuery carries the owner's current admission, nil when absent or revoked.
// Active requires one, as observing a running task does.
type AdmitQuery struct {
	Current *port.CurrentBinding
	Active  bool
}
type AdmitResult struct{}

// Admit allows an absent admission unless Active, and refuses any admission that
// is not the selected one. It runs inside the owner's gate and performs no IO.
func (s *Service) Admit(_ context.Context, q AdmitQuery) (*AdmitResult, error) {
	if q.Current == nil {
		if q.Active {
			return nil, task.ErrState
		}
		return &AdmitResult{}, nil
	}
	if *q.Current != s.selected {
		return nil, task.ErrIdentity
	}
	return &AdmitResult{}, nil
}
