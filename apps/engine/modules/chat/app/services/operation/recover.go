package operation

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// RecoverCommand reads the journal back at the start of the app. Fresh is
// a start that keeps the history of an earlier one as it is.
type RecoverCommand struct {
	Fresh     bool
	Partition string
}

// RecoverResult has the result that still waits for delivery, if Outstanding.
type RecoverResult struct {
	ObservationUnknown bool
	Record             operation.Record
	Outstanding        bool
}

// Recover opens the shared journal for changes, once, at the start of the app.
func (s *Service) Recover(ctx context.Context, cmd RecoverCommand) (*RecoverResult, error) {
	recovered, err := s.parts.Ledger.Recover(ctx, capabilityport.RecoverLedgerParams{
		Fresh:     cmd.Fresh,
		Partition: cmd.Partition,
	})
	if err != nil {
		return nil, err
	}
	return &RecoverResult{
		ObservationUnknown: recovered.ObservationUnknown,
		Record:             recovered.Record,
		Outstanding:        recovered.Outstanding,
	}, nil
}
