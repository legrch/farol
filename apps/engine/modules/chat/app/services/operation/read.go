package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// ReadOperationResult has what the journal holds, if Found.
type ReadOperationResult struct {
	Record operation.Record
	Found  bool
}

// ReadOperation answers the stored record. It permits nothing: a record that only could
// be read may not survive a crash.
func (s *Service) ReadOperation(ctx context.Context) (*ReadOperationResult, error) {
	record, err := s.parts.Ledger.FindRecord(ctx)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return &ReadOperationResult{}, nil
	}
	return &ReadOperationResult{
		Record: *record,
		Found:  true,
	}, nil
}
