package resume

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	start "github.com/legrch/farol/modules/computer/app/services/start"
)

// errUnconfirmed is a drain whose stop is not confirmed.
var errUnconfirmed = errors.New("CONNECTOR_STOP_UNCONFIRMED")

// Connector is the connector's start owner as the resume uses it.
type Connector struct{ Owner *start.Service }

var _ capability.ResumeConnector = Connector{}

// State answers from memory. One that does not answer is taken as open.
func (c Connector) State() capability.ResumeState {
	held, err := c.Owner.State(context.Background(), start.StateQuery{})
	if err != nil {
		return capability.ResumeState{Unresolved: true}
	}
	return capability.ResumeState{Running: held.Running, Unresolved: held.Unresolved, Starting: held.Starting}
}

// Start runs one start under its own admissions. Ending ctx withdraws it: the
// owner still records what it sent before it answers.
func (c Connector) Start(ctx context.Context, repair, resume bool) capability.ResumeAnswer {
	result, err := c.Owner.Start(ctx, start.StartCommand{Repair: repair, Resume: resume})
	if err != nil {
		// The owner answers every outcome as a result: no answer says nothing
		// about what was sent.
		return capability.ResumeAnswer{Status: capability.RecordUnknown, Code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"}
	}
	return capability.ResumeAnswer{Status: result.Status, Code: result.Code}
}

// Stop is the owner's drain under the holds the resume has.
func (c Connector) Stop(ctx context.Context) error {
	result, err := c.Owner.Drain(ctx, start.DrainCommand{})
	if err != nil || result.Status != capability.RecordDone {
		return errUnconfirmed
	}
	return nil
}
