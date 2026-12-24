package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// IntentCommand asks for the durable mark that must precede a Send.
type IntentCommand struct {
	Journal operation.Journal
	ID      string
}

// IntentResult has the stored mark. Granted permits the one Send: it is true for
// the call that itself stored the intent over the preview and proved it durable.
// A repeat, after a lost answer or by a second caller, finds the intent stored
// and is not granted, since the Send may already be on its way.
type IntentResult struct {
	Record  operation.Record
	Granted bool
}

// Intent marks that a Send may follow. One that could not be proven is never
// answered as done later in this process, whatever can be read: a repeated sync
// does not prove what a failed one lost.
func (s *Service) Intent(ctx context.Context, cmd IntentCommand) (*IntentResult, error) {
	record, wrote, err := s.apply(ctx, cmd.ID, change{
		journal: cmd.Journal, leased: true, intent: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Intend(held, found, cmd.ID, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &IntentResult{Record: record, Granted: wrote}, nil
}
