package operation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// PrepareCommand admits a preview. An attempt's ID is that of its journal.
type PrepareCommand struct {
	Journal operation.Journal
	ID      string
	Kind    operation.Kind
}

type PrepareResult struct{ Record operation.Record }

// Prepare records that a preview may be sent. A new deep-test attempt is taken
// only while the history stays readable.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	c := change{
		journal: cmd.Journal, leased: true,
		rule: func(held operation.Record, found bool, at time.Time) (operation.Record, bool, error) {
			return operation.Prepare(cmd.Journal, held, found, cmd.ID, cmd.Kind, at)
		},
	}
	if cmd.Journal.Deep() {
		c.admit = s.room
	}
	record, _, err := s.apply(ctx, cmd.ID, c)
	if err != nil {
		return nil, err
	}
	return &PrepareResult{record}, nil
}

func (s *Service) room(ctx context.Context) error {
	history, err := s.parts.Records.History(ctx)
	if err != nil || !history.Room() {
		return ErrHistory
	}
	return nil
}
