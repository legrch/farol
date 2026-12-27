// Package admission binds a selected coding-task owner's inspection contract.
// It holds an immutable route identity, never a positive admission cache.
package admission

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Capability inspects the current admission of the one selected binding.
type Capability struct {
	owner    repo.CurrentTaskAdmission
	selected task.CurrentBinding
}

// The role a consumer of the current admission asks of the capability.
var _ repo.CurrentTaskAdmission = (*Capability)(nil)

// New is trusted composition, not request dispatch. The existing lifecycle owner
// supplies this exact selection; a caller cannot select its own task or turn.
func New(owner repo.CurrentTaskAdmission, selected task.CurrentBinding) (*Capability, error) {
	if owner == nil {
		return nil, task.ErrUnavailable
	}
	if !valid(selected) {
		return nil, task.ErrInvalid
	}
	return &Capability{owner, selected}, nil
}

func valid(b task.CurrentBinding) bool {
	return task.ID(b.OwnerID) && task.ID(b.SessionID) && task.ID(b.TaskID) && b.TaskEpoch != 0 && task.ID(b.ParticipantID) && task.ID(b.TurnID)
}
