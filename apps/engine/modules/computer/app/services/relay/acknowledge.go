package relay

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// AcknowledgeCommand returns the receipt of one delivered result.
type AcknowledgeCommand struct{ Receipt capability.RelayReceipt }

// AcknowledgeResult reports a settled call.
type AcknowledgeResult struct{}

// Acknowledge accepts only the exact receipt this owner issued, once, and tells
// Chat that the call returned.
func (s *Service) Acknowledge(ctx context.Context, cmd AcknowledgeCommand) (*AcknowledgeResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.deps.Unavailable()
	}
	entry, call, err := s.attemptReturn(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	if err := call.Return(ctx); err != nil {
		return nil, err
	}
	s.deps.Table.Lock()
	defer s.deps.Table.Unlock()
	// A settled call keeps its key, correlation and mutation observation owner.
	// The owner call and receipt are not needed again: another return is refused
	// by the attempted flag.
	entry.settled, entry.call, entry.receipt = true, nil, capability.RelayReceipt{}
	return &AcknowledgeResult{}, nil
}

// attemptReturn claims the one return of a receipt before Chat is called. A lost
// journal acknowledgement is never retried with another transport operation,
// even if the write actually committed.
func (s *Service) attemptReturn(receipt capability.RelayReceipt) (*record, peer.RelayCall, error) {
	s.deps.Table.Lock()
	defer s.deps.Table.Unlock()
	entry := s.calls[key{receipt.HandleID, receipt.CallID}]
	if entry == nil || entry.call == nil || entry.receipt != receipt || entry.attempted {
		return nil, nil, s.deps.Unavailable()
	}
	entry.attempted = true
	return entry, entry.call, nil
}
