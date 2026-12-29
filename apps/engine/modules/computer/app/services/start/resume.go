package start

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Resumes is the connector's start owner as the automatic resume uses it.
type Resumes struct{ Owner *Service }

var _ capability.ResumeConnector = Resumes{}

// State answers from memory. One that does not answer is taken as open.
func (r Resumes) State() capability.ResumeState {
	held, err := r.Owner.State(context.Background(), StateQuery{})
	if err != nil {
		return capability.ResumeState{Unresolved: true}
	}
	return capability.ResumeState{Running: held.Running, Unresolved: held.Unresolved, Starting: held.Starting}
}

// Start runs one start under its own admissions. Ending ctx withdraws it: the
// owner still records what it sent before it answers.
func (r Resumes) Start(ctx context.Context, repair, resume bool) capability.ResumeAnswer {
	result, err := r.Owner.Start(ctx, StartCommand{Intent: resumeIntent(repair, resume)})
	if err != nil {
		// The owner answers every outcome as a result: no answer says nothing
		// about what was sent.
		return capability.ResumeAnswer{Status: connector.RecordUnknown, Code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"}
	}
	return capability.ResumeAnswer{Status: result.Status, Code: result.Code}
}

func resumeIntent(repair, resume bool) connector.StartIntent {
	switch {
	case resume && repair:
		return connector.RepairAtLaunch
	case resume:
		return connector.ResumeAtLaunch
	case repair:
		return connector.RepairByOwner
	default:
		return connector.StartByOwner
	}
}

// Stop is the owner's drain under the holds the resume has.
func (r Resumes) Stop(ctx context.Context) capability.ResumeAnswer {
	result, err := r.Owner.Drain(ctx, DrainCommand{})
	if err != nil {
		return capability.ResumeAnswer{Status: connector.RecordUnknown, Code: "CONNECTOR_STOP_UNCONFIRMED"}
	}
	return capability.ResumeAnswer{Status: result.Status, Code: result.Code}
}
