package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

type ReadQuery struct{}

// ReadResult has what the journal holds, if Found.
type ReadResult struct {
	Record operation.Record
	Found  bool
}

// Read answers the stored record. It permits nothing: a record that only could
// be read may not survive a crash.
func (s *Service) Read(ctx context.Context, _ ReadQuery) (*ReadResult, error) {
	record, err := s.parts.Ledger.FindRecord(ctx)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return &ReadResult{}, nil
	}
	return &ReadResult{
		Record: *record,
		Found:  true,
	}, nil
}
