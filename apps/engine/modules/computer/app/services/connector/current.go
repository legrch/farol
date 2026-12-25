package connector

import (
	"context"

	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// CurrentQuery asks which connection a Full check would go over now.
type CurrentQuery struct{}

// CurrentResult is that connection. Two equal ones are the same start of the
// same connector over the same Computer, for the same ChatGPT app.
type CurrentResult struct {
	App                                     string
	RuntimeGeneration                       string
	ConnectorGeneration, ComputerGeneration uint64
}

// Current judges a Full check as a Ping is judged, and answers its first cause. It
// adds what only a Full check waits for: a Setup step or a folder edit of unknown
// outcome. Nothing is recorded, held or made for a check.
func (o *ConnectionCheckOwner) Current(ctx context.Context, _ CurrentQuery) (*CurrentResult, error) {
	if o == nil || o.readiness == nil {
		return nil, check.CheckUnreadable
	}
	shown := o.readiness.Records.Current(ctx)
	held, err := o.judged(ctx, shown, shown != nil && settings.Unfinished(shown))
	if err != nil {
		return nil, err
	}
	app, _ := held.Connector.SelectedApp()
	return &CurrentResult{App: app, RuntimeGeneration: held.Connector.Runtime.RuntimeGeneration,
		ConnectorGeneration: held.Connector.Generation, ComputerGeneration: held.Computer.Generation}, nil
}
