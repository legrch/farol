package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// RetainedQuery asks for the whole log under Labels, without the stored counts
// of Writer, whose owner holds newer ones.
type RetainedQuery struct {
	Writer string
	Labels []audit.Label
}

// RetainedResult is the retained log: its settled entries, what nobody could
// record and whether the read lost anything.
type RetainedResult struct{ Read audit.Read }

// Retained reads the log once for a reader that names the workspaces itself. It
// keeps no page and never prunes.
func (s *Service) Retained(ctx context.Context, query RetainedQuery) (*RetainedResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	return &RetainedResult{Read: s.read(query.Labels, query.Writer)}, nil
}
