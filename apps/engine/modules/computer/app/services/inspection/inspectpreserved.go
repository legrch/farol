package inspection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

// An empty BeforeBootSession selects the ordinary preserved inspection; any
// other value selects the machine-restart variant with that pinned session.
type InspectPreservedQuery struct {
	Root              inspection.MutationRoot
	Selection         inspection.MutationSelection
	Expected          []inspection.PreservedRecord
	BeforeBootSession string
	Visit             func(inspection.PreservedInspection) error
}

type InspectPreservedResult struct{}

func (s *Service) InspectPreserved(ctx context.Context, q InspectPreservedQuery) (*InspectPreservedResult, error) {
	if !s.available() {
		return nil, ErrUnavailable
	}
	var err error
	if q.BeforeBootSession == "" {
		err = s.mutation.InspectPreserved(ctx, q.Root, q.Selection, q.Expected, q.Visit)
	} else {
		err = s.mutation.InspectPreservedAfterRestart(ctx, q.Root, q.Selection, q.Expected, q.BeforeBootSession, q.Visit)
	}
	if err != nil {
		return nil, err
	}
	return &InspectPreservedResult{}, nil
}
