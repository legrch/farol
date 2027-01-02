package mutation

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Attempt implements capability.MutationEngine. It uses the existing selected lease and mutation engine.
// It neither mints a lease nor constructs a repository or a second operation key.
// Original host/call fields must come from trusted composition, never the body.
func (c *Capability) Attempt(params capabilityport.AttemptParams) (capabilityport.MutationAttempt, error) {
	selected := params.Selected

	if !selected.Valid() || selected.ComputerGeneration > mutation.MaxSafeInteger || !selected.Origin.Valid() || params.Lease == nil {
		return nil, invalid()
	}
	b, o := params.Lease.Binding(), selected.Origin
	if b.OwnerID != selected.OwnerID || b.SessionID != o.SessionID || b.TaskID != o.TaskID || b.TaskEpoch != o.TaskEpoch || b.ParticipantID != o.ParticipantID || b.TurnID != o.TurnID {
		return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	bound := &connectorMutationLease{
		Execution: params.Lease,
		selected:  selected,
	}
	engine, err := newEngine(bound, c.d.Writes.Repository, c.d.Writes.Native, c.d.Writes.Digester, c.d.Gate.NewGate(), c.clock())
	if err != nil {
		return nil, err
	}
	return &connectorService{
		selected: selected,
		engine:   engine,
	}, nil
}
