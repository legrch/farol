package prepared

import (
	"context"
	"errors"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// Prepare holds one task. Of two that race, one is held and the other copies
// nothing. An attachment task is recorded in the ledger before it is held; a
// read-only one has its record with the Computer's read intent. While the files
// are copied every other command answers: see stage.
func (c *Capability) Prepare(ctx context.Context, params capabilityport.PrepareTaskParams) (*capabilityport.PrepareResult, error) {
	unlock, err := c.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	next, err := task.New(params.ID, params.Kind)
	if err != nil {
		return nil, ErrUnavailable
	}
	if c.standing(params.Shown) != nil {
		if params.Kind == operation.Attachment {
			return nil, domain.ErrAttachmentPending
		}
		return nil, domain.ErrReadPending
	}
	// A task that expired, or that the desktop names no more because its cancel
	// never arrived, is given up here with its copies and record.
	if _, err := c.forget(ctx, false); err != nil {
		return nil, err
	}
	if err := c.admit(params.Kind, params.Workspace, params.Shown, params.Facts); err != nil {
		return nil, err
	}
	next = next.ReadFrom(task.Origin{
		Workspace:  params.Workspace,
		Account:    params.Facts.Settings.Account,
		Generation: params.Facts.Settings.Generation,
	})
	var files []task.File
	if params.Kind == operation.Attachment {
		if files, err = c.stage(ctx, params.ID, params.Paths); err != nil {
			return nil, err
		}
	}
	next = next.Preview(files, c.parts.Clock.Now())
	c.held = &next
	return &capabilityport.PrepareResult{
		Until: next.Until(),
		Files: next.Files(),
	}, nil
}

// stage copies the files and records the operation; a record that was not
// confirmed keeps no copy. The gate is held.
func (c *Capability) stage(ctx context.Context, id string, paths []string) ([]task.File, error) {
	if err := task.Selection(paths); err != nil {
		return nil, err
	}
	files, err := c.copied(ctx, id, paths)
	if err != nil {
		return nil, err
	}
	if _, err := c.parts.Ledger.Prepare(ctx, capabilityport.PrepareLedgerParams{
		ID:   id,
		Kind: operation.Attachment,
	}); err != nil {
		c.removed(ctx, id)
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
func (c *Capability) copied(ctx context.Context, id string, paths []string) ([]task.File, error) {
	reserved := &reservation{id: id}
	c.pending = reserved
	reading, stop := context.WithCancel(ctx)
	read, late := make(chan landed, 1), make(chan struct{})
	alarm := c.parts.Clock.After(clientport.AfterParams{
		Delay: copyLimit,
		Run:   func() { close(late) },
	})
	defer alarm.Stop()
	go func() {
		files, err := c.parts.Files.StageFiles(reading, repoport.StageFilesParams{
			ID:    id,
			Paths: paths,
		})
		read <- landed{files, err}
	}()
	c.parts.Gate.Unlock()
	var got landed
	var gaveUp error
	select {
	case got = <-read:
	case <-late:
		gaveUp = domain.ErrAttachmentStaging
	case <-ctx.Done():
		gaveUp = ErrUnavailable
	}
	c.parts.Gate.Lock()
	if gaveUp != nil {
		reserved.overdue = true
		stop()
		go c.discarded(context.WithoutCancel(ctx), id, read)
		return nil, gaveUp
	}
	stop()
	c.pending = nil
	c.failed(got.err)
	switch {
	case got.err != nil:
		return nil, got.err
	case reserved.abandoned:
		c.removed(ctx, id)
		return nil, domain.ErrAttachmentAbsent
	case ctx.Err() != nil:
		c.removed(ctx, id)
		return nil, ErrUnavailable
	}
	return got.files, nil
}

// discarded waits for a read that nobody else does and removes what it brought.
func (c *Capability) discarded(ctx context.Context, id string, read <-chan landed) {
	got := <-read
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	c.failed(got.err)
	if got.err == nil {
		c.removed(ctx, id)
	}
	c.pending = nil
}

// failed latches the copy that a failed staging could not take back. The gate is
// held.
func (c *Capability) failed(err error) {
	if errors.Is(err, domain.ErrAttachmentLeftover) {
		c.stayed()
	}
}
