package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Confirmations records that ChatGPT called Farol, in one turn of the
// document's writer. The zero value records nothing.
type Confirmations struct {
	// Settings is the document's writer, nil until the launch composed it.
	Settings func() *Service
	// Hold takes the authority where no change or stop holds it, without waiting.
	// It claims nothing of the connector's slot: a check of the connection holds
	// that one while ChatGPT calls.
	Hold func(context.Context) (release func(), ok bool)
	Now  func() time.Time
}

var _ capability.ConnectorConfirmations = Confirmations{}

// Prepare captures the tunnel, generation and app before the socket disclosure.
// A later choice can only be confirmed by a call made under that choice.
func (r Confirmations) Prepare(ctx context.Context, connectorGeneration string) func() {
	if r.Settings == nil {
		return nil
	}
	owner := r.Settings()
	if owner == nil {
		return nil
	}
	current := presented(ctx, owner)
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
		release, ok := r.Hold(ctx)
		if !ok {
			return
		}
		defer release()
		at := stamp(r.Now())
		writer := rule(func(s connector.Settings) (connector.Delta, error) {
			return call.Confirm(s, at)
		})
		writer.SkipUnchanged = true
		writer.Settings = owner
		writer.made(ctx, ChangeCommand{}, sourced)
	}
}
