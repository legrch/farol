package operation

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// RecoverOperationsCommand reads the journal back at the start of the app. Fresh is
// a start that keeps the history of an earlier one as it is.
type RecoverOperationsCommand struct {
	Fresh     bool
	Partition string
}

// RecoverOperationsResult has the result that still waits for delivery, if Outstanding.
type RecoverOperationsResult struct {
	ObservationUnknown bool
	Record             operation.Record
	Outstanding        bool
}

// RecoverOperations opens the shared journal for changes, once, at the start of the app.
func (s *Service) RecoverOperations(ctx context.Context, cmd RecoverOperationsCommand) (*RecoverOperationsResult, error) {
	recovered, err := s.parts.Ledger.Recover(ctx, capabilityport.RecoverLedgerParams{
		Fresh:     cmd.Fresh,
		Partition: cmd.Partition,
	})
	if err != nil {
		return nil, err
	}
	return &RecoverOperationsResult{
		ObservationUnknown: recovered.ObservationUnknown,
		Record:             recovered.Record,
		Outstanding:        recovered.Outstanding,
	}, nil
}
