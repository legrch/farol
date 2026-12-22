package update

import (
	"context"
	"github.com/legrch/farol/modules/release/app/ports/client"
	release "github.com/legrch/farol/modules/release/domain"
)

type LaterCommand struct{}
type LaterResult struct{}

func (s *Service) Later(context.Context, LaterCommand) (*LaterResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Later()
	return &LaterResult{}, nil
}

type ApplyCommand struct{}
type ApplyResult struct{}

func (s *Service) Apply(ctx context.Context, _ ApplyCommand) (*ApplyResult, error) {
	s.handoff(ctx, release.Apply)
	return &ApplyResult{}, nil
}

type RestoreAction uint8

const (
	Recover RestoreAction = iota + 1
	Rollback
)

type RestoreCommand struct{ Action RestoreAction }
type RestoreResult struct{}

func (s *Service) Restore(ctx context.Context, cmd RestoreCommand) (*RestoreResult, error) {
	var action release.Action
	switch cmd.Action {
	case Recover:
		action = release.Recover
	case Rollback:
		action = release.Rollback
	default:
		return nil, ErrInvalidAction
	}
	s.handoff(ctx, action)
	return &RestoreResult{}, nil
}

func (s *Service) handoff(ctx context.Context, action release.Action) {
	var a release.Archive
	if !s.begin(func() bool { var started bool; a, started = s.state.BeginHandoff(action); return started }) {
		return
	}
	var h *client.Handoff
	var err error
	if action == release.Apply {
		h, err = s.runtime.Apply(ctx, archivePort(a))
	} else {
		if action == release.Recover {
			h, err = s.runtime.Restore(ctx, client.ActionRecover)
		} else {
			h, err = s.runtime.Restore(ctx, client.ActionRollback)
		}
	}
	decision, code := release.Unknown, "UPDATE_HANDOFF_UNKNOWN"
	// Even a classified error after a possible dispatch is unknown. Only a
	// parsed, explicit no-effect handoff can offer another owner intention.
	if err == nil && h != nil {
		if validCode(h.Code) {
			code = h.Code
		}
		switch h.Decision {
		case client.DecisionAccepted:
			decision = release.Accepted
		case client.DecisionBlocked:
			if validCode(h.Code) {
				decision = release.Blocked
			}
		}
	}
	s.finish(func() { s.state.HandedOff(decision, code) })
}
