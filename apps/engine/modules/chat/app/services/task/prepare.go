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

// Prepare holds one task. Of two that race, one is held and the other copies
// nothing. An attachment task is recorded in the ledger before it is held; a
// read-only one has its record with the Computer's read intent. While the files
// are copied every other command answers: see stage.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !operation.Identifier(cmd.ID) || cmd.Kind != operation.Readonly && cmd.Kind != operation.Attachment {
		return nil, ErrUnavailable
	}
	if s.standing(cmd.Shown) != nil {
		if cmd.Kind == operation.Attachment {
			return nil, task.ErrAttachmentPending
		}
		return nil, task.ErrReadPending
	}
	// A task that expired, or that the desktop names no more because its cancel
	// never arrived, is given up here with its copies and record.
	if _, err := s.forget(ctx, false); err != nil {
		return nil, err
	}
	if err := s.admit(cmd.Kind, cmd.Workspace, cmd.Shown, cmd.Facts); err != nil {
		return nil, err
	}
	next := task.Task{
		ID: cmd.ID, Kind: cmd.Kind, Workspace: cmd.Workspace,
		Account: cmd.Facts.Settings.Account, Generation: cmd.Facts.Settings.Generation,
	}
	if cmd.Kind == operation.Attachment {
		if next.Files, err = s.stage(ctx, cmd.ID, cmd.Paths); err != nil {
			return nil, err
		}
	}
	next.Until = s.parts.Clock.Now().Add(task.Lifetime)
	s.held = &next
	return &PrepareResult{Until: next.Until, Files: next.Files}, nil
}

// stage copies the files and records the operation; a record that was not
// confirmed keeps no copy. The gate is held.
func (s *Service) stage(ctx context.Context, id string, paths []string) ([]task.File, error) {
	if err := task.Selection(paths); err != nil {
		return nil, err
	}
	files, err := s.copied(ctx, id, paths)
	if err != nil {
		return nil, err
	}
	if err := s.parts.Ledger.Prepare(ctx, id); err != nil {
		s.removed(ctx, id)
		return nil, err
	}
	return files, nil
}
