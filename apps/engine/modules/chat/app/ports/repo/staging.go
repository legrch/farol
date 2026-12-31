package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// Staging keeps the private copies that an attachment task is sent from. Its
// failures are those of domain/task.
type Staging interface {
	// Stage copies the selected files; on a failure it leaves nothing of them,
	// and answers domain.ErrAttachmentLeftover where it could not.
	Stage(context.Context, StageParams) ([]task.File, error)
	// Verify reads the copies again and refuses one that changed.
	Verify(ctx context.Context, files []task.File) error
	// Remove deletes the copies of one operation; none is no failure.
	Remove(ctx context.Context, id string) error
	// Sweep deletes the copies of every operation.
	Sweep(ctx context.Context) error
}

type StageParams struct {
	ID    string
	Paths []string
}
