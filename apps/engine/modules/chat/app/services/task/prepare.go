package task

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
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
	prepareResult, err := s.parts.Prepared.Prepare(ctx, capabilityport.PrepareTaskParams{
		ID:        cmd.ID,
		Shown:     cmd.Shown,
		Kind:      cmd.Kind,
		Workspace: cmd.Workspace,
		Facts:     cmd.Facts,
		Paths:     cmd.Paths,
	})
	if err != nil {
		return nil, err
	}
	until, files := prepareResult.Until, prepareResult.Files
	return &PrepareResult{
		Until: until,
		Files: files,
	}, nil
}
