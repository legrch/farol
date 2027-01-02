package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// ObserveTurnCommand asks one turn for its progress. DeadlineMillis bounds the look at
// its page, and is zero where there is no time for one; the steps of a Send have
// their own bounds.
type ObserveTurnCommand struct {
	Handle         string
	DeadlineMillis uint64
}

// ObserveTurn takes the one next step of the turn: the Send of a queued one, or a look
// at the page of one that was sent. capability.ErrNoTime says that nothing was
// asked.
func (s *Service) ObserveTurn(ctx context.Context, cmd ObserveTurnCommand) error {
	return s.parts.Turns.Observe(ctx, capabilityport.ObserveParams{
		Handle:         cmd.Handle,
		DeadlineMillis: cmd.DeadlineMillis,
	})
}
