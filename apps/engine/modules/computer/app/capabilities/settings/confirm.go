package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Prepare captures the tunnel, generation and app before the socket disclosure,
// for the record that ChatGPT called Farol, made in one turn of the document's
// writer. A later choice can only be confirmed by a call made under that choice.
// An absent owner records nothing, nor does one that is not assembled yet: both
// connector slots hold an empty one while the settings start.
func (s *Capability) Prepare(ctx context.Context, connectorGeneration string) func() {
	if s == nil || s.deps.Reservation == nil {
		return nil
	}
	current := s.Current(ctx)
	if current == nil {
		return nil
	}
	held, err := settings.Held(current)
	if err != nil {
		return nil
	}
	call := connection.Capture(held.Connector, connectorGeneration)
	if call == nil {
		return nil
	}
	return func() {
		release := s.deps.Reservation.HoldChange(ctx)
		if release == nil {
			return
		}
		defer release()
		s.Record(ctx, request.Confirmed(*call, s.deps.Now()))
	}
}
