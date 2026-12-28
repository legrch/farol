package container

// Common framed desktop transport, actual Chat parent and retained Go Task
// profile/facades. Storage, host authority and Codex net.Pipe remain CPU doubles;
// these tests do not qualify native startup, an account or a live provider.
import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/desktop/delegation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// TaskSurface pairs the delegation surface with the profile it was composed
// over and the address map it retains its selections in.
type TaskSurface struct {
	*delegation.Surface[capability.ProfileTurn]
	profile *TaskProfile
	handles map[string]*delegation.Ingress
}

func NewTaskSurface(profile *TaskProfile) (*TaskSurface, error) {
	handles := make(map[string]*delegation.Ingress)
	surface, err := delegation.NewSurface[capability.ProfileTurn](profile, handles)
	if err != nil {
		return nil, err
	}
	return &TaskSurface{surface, profile, handles}, nil
}

func (s *TaskSurface) SelectCodex(ctx context.Context, in CodexTaskTurn) (*wire.TaskHandle, error) {
	return s.Surface.SelectCodex(ctx, in.turn())
}
