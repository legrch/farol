package container

// The selector uses real Root/Chat/Task owners with existing memory journal and
// net.Pipe Codex doubles. This does not qualify saved settings or native startup.
import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// TaskSelector drives the composed selector with plain arguments, beside the
// surface it selects into.
type TaskSelector struct {
	surface  *TaskSurface
	selector *profile.Selector
}

func newTaskSelector(surface *TaskSurface) (*TaskSelector, error) {
	selector, err := NewTaskSelector(surface.Surface, surface.profile)
	if err != nil {
		return nil, err
	}
	return &TaskSelector{surface: surface, selector: selector}, nil
}

func taskSelectorHandle(out *profile.BeginResult, err error) (*wire.TaskHandle, error) {
	if err != nil {
		return nil, err
	}
	return &wire.TaskHandle{HandleId: out.HandleID}, nil
}

// CodexTaskSource comes from trusted current host/settings composition. It has
// no caller-selected coding Task identity or epoch.
type CodexTaskSource struct {
	Selection  codexclient.Selection
	Followup   codexclient.FollowupQualification
	Authority  peer.Authority
	Delivery   peer.Delivery
	ChatHandle string
	Parent     controlct.Parent
}

func (s *TaskSelector) BeginCodex(ctx context.Context, source CodexTaskSource) (*wire.TaskHandle, error) {
	return taskSelectorHandle(s.selector.Begin(ctx, profile.BeginCommand{Selection: codexclient.ProfileSelection{Selection: source.Selection, Followup: source.Followup},
		Authority: source.Authority, Delivery: source.Delivery, ChatHandle: source.ChatHandle, Parent: task.Parent(source.Parent)}))
}

func (s *TaskSelector) ContinueCodex(ctx context.Context, prior wire.TaskHandle, dispatchID, chatHandle string) (*wire.TaskHandle, error) {
	next, err := s.selector.Continue(ctx, profile.ContinueCommand{HandleID: prior.HandleId, DispatchID: dispatchID, ChatHandle: chatHandle})
	if err != nil {
		return nil, err
	}
	return &wire.TaskHandle{HandleId: next.HandleID}, nil
}

// CurrentCodexTaskSource is trusted Root composition, not a renderer or wire
// grant. Its current reader must read the actual settings owner on every call.
type CurrentCodexTaskSource struct {
	Authority  codexclient.SelectionAuthorityOptions
	Delivery   peer.Delivery
	ChatHandle string
	Parent     controlct.Parent
}

func (s *TaskSelector) BeginCurrentCodex(ctx context.Context, input CurrentCodexTaskSource) (*wire.TaskHandle, error) {
	selection, authority := codexclient.ProfileCurrent(input.Authority)
	return taskSelectorHandle(s.selector.Current(ctx, profile.CurrentCommand{Authority: authority, Selection: selection,
		Delivery: input.Delivery, ChatHandle: input.ChatHandle, Parent: task.Parent(input.Parent)}))
}
