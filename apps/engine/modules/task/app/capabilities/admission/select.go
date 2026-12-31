package admission

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Select is trusted composition. It changes no lifecycle/admission state. A new
// turn must carry a strictly newer existing task-admission epoch, never a caller
// fabricated generation. Reusing any closed/revoked epoch is prohibited.
func (o *Capability) Select(b task.CurrentBinding) (*Route, error) {
	binding := task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}
	if o == nil || !binding.Valid() || binding.TaskID != o.taskID {
		return nil, domain.ErrIdentity
	}
	return &Route{o, binding}, nil
}
