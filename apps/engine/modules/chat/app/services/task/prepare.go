package task

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// PrepareCommand holds a preview under the facts it was begun with. A read-only
// one names its workspace; an attachment one its selected files. Shown is the
// preview the desktop still shows, empty when it shows none.
type PrepareCommand struct {
	ID        string
	Shown     string
	Kind      operation.Kind
	Workspace string
	Facts     task.Facts
	Paths     []string
}

// PrepareResult has what the preview shows. Until is when it can no longer be
// sent; Files are the private copies the page is given.
type PrepareResult struct {
	Until time.Time
	Files []task.File
}

// Prepare holds one task.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	until, files, err := s.parts.Prepared.Prepare(ctx, cmd.ID, cmd.Shown, cmd.Kind, cmd.Workspace, cmd.Facts, cmd.Paths)
	if err != nil {
		return nil, err
	}
	return &PrepareResult{
		Until: until,
		Files: files,
	}, nil
}
