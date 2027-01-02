package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// Staging keeps the private copies that an attachment task is sent from. Its
// failures are those of domain/task.
type Staging interface {
	// StageFiles copies the selected files; on a failure it leaves nothing of them,
	// and answers domain.ErrAttachmentLeftover where it could not.
	StageFiles(context.Context, StageFilesParams) ([]task.File, error)
	// VerifyFiles reads the copies again and refuses one that changed.
	VerifyFiles(ctx context.Context, files []task.File) error
	// RemoveFiles deletes the copies of one operation; none is no failure.
	RemoveFiles(ctx context.Context, id string) error
	// SweepFiles deletes the copies of every operation.
	SweepFiles(ctx context.Context) error
}

type StageFilesParams struct {
	ID    string
	Paths []string
}
