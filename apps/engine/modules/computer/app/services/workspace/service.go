// Package workspace owns read disclosure under current task and Computer
// authority. Native IO and repository lifetimes are supplied by composition.
package workspace

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type Service struct {
	access    repo.AccessRepository
	workspace store.Workspace
	clock     port.Clock
	selected  *authority.Binding
}

func New(access repo.AccessRepository, workspace store.Workspace, clock port.Clock) *Service {
	return &Service{access: access, workspace: workspace, clock: clock}
}

// NewForExecution binds composite discovery to an existing operation lease. It
// neither admits nor renews authority; no request IDs select a current task.
func NewForExecution(access capability.ExecutionAccessRepository, workspace store.Workspace, clock port.Clock) (*Service, error) {
	if access == nil || workspace == nil || clock == nil {
		return nil, authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	binding := access.Binding()
	if !mutation.Identifier(binding.OwnerID, 80) || !mutation.Identifier(binding.SessionID, 120) || !mutation.Identifier(binding.TaskID, 120) || !mutation.Identifier(binding.TurnID, 120) || !mutation.Identifier(binding.ParticipantID, 120) {
		return nil, authority.Fail("AUTHORITY_TASK_MISMATCH", "task-grant")
	}
	return &Service{access: access, workspace: workspace, clock: clock, selected: &binding}, nil
}
