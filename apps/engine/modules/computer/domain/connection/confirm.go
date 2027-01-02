package connection

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Call captures the identity at the start of a socket status call. The app
// choice belongs to the call only, never to the saved confirmation.
type Call struct {
	tunnel     string
	generation uint64
	app        string
	chosen     bool
}

func identified(c connector.Connector) Call {
	app, chosen := c.SelectedApp()
	return Call{
		tunnel:     *c.TunnelID,
		generation: c.Generation,
		app:        app,
		chosen:     chosen,
	}
}

// Capture returns nil when this socket has nothing to confirm.
func Capture(c connector.Connector, generation string) *Call {
	if c.TunnelID == nil || strconv.FormatUint(c.Generation, 10) != generation || c.Confirmed() {
		return nil
	}
	call := identified(c)
	return &call
}

// Confirm checks the successful call against the writer's current settings.
// Returning to the same selection is allowed, even at a later revision.
func (call Call) Confirm(current connector.Settings, at string) (connector.Delta, error) {
	if current.Connector.TunnelID == nil || identified(current.Connector) != call {
		return connector.Delta{}, domain.ErrConnectorAppChanged
	}
	return connector.Confirm(current, at)
}
