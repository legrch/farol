package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/chat/domain/operation"
)

// IntentCommand asks for the durable mark that must precede a Send.
type IntentCommand struct {
	Journal operation.Journal
	ID      string
}

type IntentResult struct{ Record operation.Record }

// Intent marks that a Send may follow. Only a result allows it. One that could
// not be proven is never answered as done later in this process, whatever can be
// read: a repeated sync does not prove what a failed one lost.
func (s *Service) Intent(ctx context.Context, cmd IntentCommand) (*IntentResult, error) {
	record, err := s.apply(ctx, cmd.ID, change{
		journal: cmd.Journal, leased: true, allows: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Intend(held, found, cmd.ID, at)
		},
	})
	if err != nil {
		return nil, err
	}
	return &IntentResult{record}, nil
}
