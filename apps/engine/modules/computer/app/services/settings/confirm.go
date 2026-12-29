package settings

import (
	"context"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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

// Confirm writes the confirmation where the saved connector is that of this
// generation and none stands yet. What it cannot write now is left to the next
// call.
func (r Confirmations) Confirm(ctx context.Context, connectorGeneration string) {
	if r.Settings == nil {
		return
	}
	writer := r.Settings()
	if writer == nil {
		return
	}
	called := func(d *document.Object) bool {
		return strconv.FormatUint(d.Count("connectors.secureMcp.generation"), 10) == connectorGeneration
	}
	current := presented(ctx, writer)
	if current == nil || !called(current) {
		return
	}
	if held, err := settings.Held(current); err != nil || held.Connector.Confirmed() {
		return
	}
	release, ok := r.Hold(ctx)
	if !ok {
		return
	}
	defer release()
	at := stamp(r.Now())
	command := rule(func(s connector.Settings) (connector.Delta, error) { return connector.Confirm(s, at) })
	command.SkipUnchanged, command.Require = true, called
	made(ctx, writer, command, sourced)
}
