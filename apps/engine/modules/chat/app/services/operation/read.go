package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

type ReadQuery struct{ Journal operation.Journal }

// ReadResult has what the journal holds, if Found.
type ReadResult struct {
	Record operation.Record
	Found  bool
}

// Read answers the stored record. It permits nothing: a record that only could
// be read may not survive a crash.
func (s *Service) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	switch {
	case ctx.Err() != nil:
		return nil, ErrUnavailable
	case !query.Journal.Valid():
		return nil, operation.ErrValue
	}
	record, found, err := s.parts.Records.Load(ctx, query.Journal)
	if err != nil {
		return nil, unread(err)
	}
	return &ReadResult{record, found}, nil
}
