package connection

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// AdmitQuery asks whether the runtime the window shows may be checked.
type AdmitQuery struct{ Runtime string }

// AdmitResult is the code that refuses the check, empty where it may be taken.
type AdmitResult struct{ Refused string }

// Admit judges a health check of the owner before anything is sampled.
func (s *Service) Admit(ctx context.Context, query AdmitQuery) (*AdmitResult, error) {
	held, readable := s.saved(ctx)
	if !readable {
		return &AdmitResult{Refused: codeUnavailable}, nil
	}
	return &AdmitResult{Refused: refusalOf(connector.AdmitHealth(held, s.deps.BuildID, query.Runtime))}, nil
}
