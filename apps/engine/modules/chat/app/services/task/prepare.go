package task

import (
	"context"
	"errors"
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
	next, err := task.New(cmd.ID, cmd.Kind)
	if err != nil {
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
	next.Workspace = cmd.Workspace
	next.Account, next.Generation = cmd.Facts.Settings.Account, cmd.Facts.Settings.Generation
	var files []task.File
	if cmd.Kind == operation.Attachment {
		if files, err = s.stage(ctx, cmd.ID, cmd.Paths); err != nil {
			return nil, err
		}
	}
	next = next.Preview(files, s.parts.Clock.Now())
	s.held = &next
	return &PrepareResult{Until: next.Until, Files: next.Files()}, nil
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
	if _, err := s.parts.Ledger.Prepare(ctx, id, operation.Attachment); err != nil {
		s.removed(ctx, id)
		return nil, err
	}
	return files, nil
}

// copyLimit is how long a preparation waits for its files: half of the eight
// seconds the desktop waits for the answer.
const copyLimit = 4 * time.Second

// landed is what a copy ends with.
type landed struct {
	files []task.File
	err   error
}

// copied reads the selected files with the gate let go, so that a slow disk
// delays no other command. It waits at most copyLimit, and not for a caller that
// left: a read that is still out then is not waited for, its files go when it
// returns and no other file is taken in until then. The gate is held on entry
// and on return.
func (s *Service) copied(ctx context.Context, id string, paths []string) ([]task.File, error) {
	reserved := &reservation{id: id}
	s.pending = reserved
	reading, stop := context.WithCancel(ctx)
	read, late := make(chan landed, 1), make(chan struct{})
	alarm := s.parts.Clock.After(copyLimit, func() { close(late) })
	defer alarm.Stop()
	go func() {
		files, err := s.parts.Files.Stage(reading, id, paths)
		read <- landed{files, err}
	}()
	s.parts.Gate.Unlock()
	var got landed
	var gaveUp error
	select {
	case got = <-read:
	case <-late:
		gaveUp = task.ErrStaging
	case <-ctx.Done():
		gaveUp = ErrUnavailable
	}
	s.parts.Gate.Lock()
	if gaveUp != nil {
		reserved.overdue = true
		stop()
		go s.discarded(context.WithoutCancel(ctx), id, read)
		return nil, gaveUp
	}
	stop()
	s.pending = nil
	s.failed(got.err)
	switch {
	case got.err != nil:
		return nil, got.err
	case reserved.abandoned:
		s.removed(ctx, id)
		return nil, task.ErrAttachmentAbsent
	case ctx.Err() != nil:
		s.removed(ctx, id)
		return nil, ErrUnavailable
	}
	return got.files, nil
}

// discarded waits for a read that nobody else does and removes what it brought.
func (s *Service) discarded(ctx context.Context, id string, read <-chan landed) {
	got := <-read
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.failed(got.err)
	if got.err == nil {
		s.removed(ctx, id)
	}
	s.pending = nil
}

// failed latches the copy that a failed staging could not take back. The gate is
// held.
func (s *Service) failed(err error) {
	if errors.Is(err, task.ErrLeftover) {
		s.stayed()
	}
}
