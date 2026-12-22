package boot

import (
	"context"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/app/services/profile"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/transport/desktop"
)

// CodexTaskSource comes from trusted current host/settings composition. It has
// no caller-selected coding Task identity or epoch. Missing host/schema/current
// authority remains unavailable; this value is not provider qualification.
type CodexTaskSource struct {
	Selection  codexclient.Selection
	Followup   codexclient.FollowupQualification
	Authority  port.Authority
	Delivery   port.Delivery
	ChatHandle string
	Parent     controlct.Parent
}

// TaskSelector addresses Task's selector over the delegation surface.
type TaskSelector struct {
	surface  *TaskSurface
	selector *profile.Selector
}

func NewTaskSelector(surface *TaskSurface) (*TaskSelector, error) {
	if surface == nil || surface.profile == nil {
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_OWNER_UNAVAILABLE")
	}
	selector, err := profile.NewSelector(surface.profile.lifetime, profile.SelectorDependencies{
		Gate: &sync.Mutex{}, NewID: desktop.NewID, ValidID: desktop.ValidID,
		Surface: func(ctx context.Context, turn port.ProfileTurn) (string, error) {
			selected := codexclient.SelectedProfile(turn.Selection)
			handle, err := surface.SelectCodex(ctx, CodexTaskTurn{Scope: turn.Scope, Selection: selected.Selection, Followup: selected.Followup,
				Authority: turn.Authority, Delivery: turn.Delivery, ChatHandle: turn.ChatHandle, Parent: controlct.Parent(turn.Parent)})
			if err != nil {
				return "", err
			}
			return handle.HandleId, nil
		},
	})
	if err != nil {
		return nil, err
	}
	return &TaskSelector{surface: surface, selector: selector}, nil
}

// constructed refuses a selector that composition never built.
func (s *TaskSelector) constructed() (*profile.Selector, error) {
	if s == nil || s.selector == nil {
		return nil, taskRuntimeUnavailable("TASK_RUNTIME_INPUT_INVALID")
	}
	return s.selector, nil
}

func (s *TaskSelector) BeginCodex(ctx context.Context, source CodexTaskSource) (*wire.TaskHandle, error) {
	selector, err := s.constructed()
	if err != nil {
		return nil, err
	}
	begun, err := selector.Begin(ctx, profile.BeginCommand{Selection: codexclient.ProfileSelection{Selection: source.Selection, Followup: source.Followup},
		Authority: source.Authority, Delivery: source.Delivery, ChatHandle: source.ChatHandle, Parent: task.Parent(source.Parent)})
	if err != nil {
		return nil, err
	}
	return &wire.TaskHandle{HandleId: begun.HandleID}, nil
}

func (s *TaskSelector) ContinueCodex(ctx context.Context, prior wire.TaskHandle, dispatchID, chatHandle string) (*wire.TaskHandle, error) {
	selector, err := s.constructed()
	if err != nil {
		return nil, err
	}
	next, err := selector.Continue(ctx, profile.ContinueCommand{HandleID: prior.HandleId, DispatchID: dispatchID, ChatHandle: chatHandle})
	if err != nil {
		return nil, err
	}
	return &wire.TaskHandle{HandleId: next.HandleID}, nil
}
