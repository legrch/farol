package inspection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// StateQuery selects the profile of one native state inspection.
type StateQuery struct{ Profile recovery.RecoveryProfile }

// StateResult is the metadata of one native state inspection. It is no
// whole-profile inventory, quiescence proof or recovery authorization.
type StateResult struct {
	Computer, Chat recovery.RecoveryRoot
	Lifecycle      repo.RecoveryLifecycleInspection
	Mutations      recovery.ComputerEmptyInspection
}

// State observes two components separately under their existing locks: the
// Chat lifecycle snapshot, then Computer's empty mutation store, then a final
// recheck of both qualified roots. No normal runtime, journal constructor,
// authority publisher or executor opens. A failed profile close replaces the
// result with its error.
func (s *Service) State(ctx context.Context, query StateQuery) (*StateResult, error) {
	return s.state(ctx, query.Profile)
}

func (s *Service) state(ctx context.Context, profile recovery.RecoveryProfile) (result *StateResult, err error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.deps.Invalid
	}
	qualified, err := s.deps.Profiles.Qualify(profile)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := qualified.Close(); closeErr != nil {
			result, err = nil, closeErr
		}
	}()
	computer, chat, err := qualified.Roots()
	if err != nil {
		return nil, err
	}
	life, err := s.deps.Journals.Inspect(ctx, chat)
	if err != nil {
		return nil, err
	}
	if life == nil {
		return nil, s.deps.Unavailable
	}
	mutations, err := s.deps.Computers.InspectEmpty(ctx, recovery.ComputerRoot{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID})
	if err != nil {
		return nil, err
	}
	if mutations == nil {
		return nil, s.deps.Unavailable
	}
	currentComputer, currentChat, err := qualified.Roots()
	if err != nil || currentComputer != computer || currentChat != chat || ctx.Err() != nil {
		return nil, s.deps.Unavailable
	}
	return &StateResult{Computer: computer, Chat: chat, Lifecycle: *life, Mutations: *mutations}, nil
}
