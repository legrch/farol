package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// DismissCommand is the owner's reset of the conversation.
type DismissCommand struct{}

type DismissResult struct {
	Record operation.Record
	// Dismissed names the operation this call gave up, or none.
	Dismissed string
}

// Dismiss gives up the delivery of an unsettled operation of the journal,
// so that no later start takes its conversation up again. It is the owner's act,
// not the restart's, so it is made also on a journal that a fresh start keeps
// closed. It takes no lease and writes nothing when nothing is unsettled.
func (s *Service) Dismiss(ctx context.Context, _ DismissCommand) (*DismissResult, error) {
	record, dismissed, err := s.parts.Ledger.Dismiss(ctx)
	if err != nil {
		return nil, err
	}
	return &DismissResult{Record: record, Dismissed: dismissed}, nil
}
