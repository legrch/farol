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

// Current answers the first cause that keeps the connector from carrying a Full
// check, by the names and in the order of a Ping. It adds what only a Full check
// waits for: a Setup step or a folder edit of unknown outcome. The message of a
// Full check carries no challenge, so whether the connector could answer one is
// not asked, and nothing is made or written.
func (o *ConnectionCheckOwner) Current(ctx context.Context, _ CurrentQuery) (*CurrentResult, error) {
	if o == nil || o.readiness == nil {
		return nil, check.CheckUnreadable
	}
	r := o.readiness
	shown := r.Records.Current(ctx)
	if shown == nil {
		return nil, check.CheckUnreadable
	}
	held, err := settings.Held(shown)
	if err != nil {
		return nil, check.CheckUnreadable
	}
	facts := check.SavedCheckFacts(held, r.BuildID)
	facts.Running = r.Process.Running(ctx)
	facts.Unresolved = facts.Unresolved || settings.Unfinished(shown) || r.Process.Unconfirmed(ctx)
	if err = facts.Refusal(); err != nil {
		return nil, err
	}
	app, _ := held.Connector.SelectedApp()
	return &CurrentResult{App: app, RuntimeGeneration: held.Connector.Runtime.RuntimeGeneration,
		ConnectorGeneration: held.Connector.Generation, ComputerGeneration: held.Computer.Generation}, nil
}
