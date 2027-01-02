// Package prepared is the one owner of the prepared ChatGPT task: whether a preview
// may be made, how long it lives, whether it is still current, whether it may be
// sent and what is kept of it. The task is held in memory only. The desktop app
// shows the preview, picks the files and drives the page.
//
// At most one task is held. A failure of kind failure.Refused wrote and sent
// nothing; one of kind failure.Unknown may have written the intent.
package prepared

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

var (
	// ErrUnavailable: nothing was done, and no more is known.
	ErrUnavailable = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_FAILED")
	// errUnconfirmed: an intent may be stored, so no Send follows.
	errUnconfirmed = failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED")
	// errDependencies refuses a capability without one of its ports.
	errDependencies = errors.New("the prepared task capability needs all its ports")
)

// Deps are a Capability's ports; all are required.
type Deps struct {
	// Gate is held for one whole command, its ledger step included, and let go
	// while files are copied: see Prepare.
	Gate   owner.Gate
	Ledger capabilityport.Ledger
	// Saved keeps the conversation a finished task leaves.
	Saved capabilityport.Retainer
	Files repoport.Staging
	Clock clientport.Clock
	Log   clientport.Log
}

// reservation is the one copy under way, from before its first read until its
// files are taken or removed.
type reservation struct {
	id string
	// abandoned: nothing of it is to be held or recorded.
	abandoned bool
	// overdue: its preparation was answered and the read has not returned.
	overdue bool
}

// Capability holds the prepared task of one running core.
type Capability struct {
	parts Deps
	// The gate guards the fields below.
	held *task.Task
	// pending is the one copy under way.
	pending *reservation
	// broken: a copy could not be removed, so no further file is taken in.
	broken bool
}

// New is inert: it calls no port.
func New(parts Deps) (*Capability, error) {
	if parts.Gate == nil || parts.Ledger == nil || parts.Saved == nil || parts.Files == nil || parts.Clock == nil || parts.Log == nil {
		return nil, errDependencies
	}
	return &Capability{parts: parts}, nil
}

var _ capabilityport.Prepared = (*Capability)(nil)

// lock takes the gate for a command that is still wanted.
func (c *Capability) lock(ctx context.Context) (unlock func(), err error) {
	c.parts.Gate.Lock()
	if ctx.Err() != nil {
		c.parts.Gate.Unlock()
		return nil, ErrUnavailable
	}
	return c.parts.Gate.Unlock, nil
}

// removed deletes the copies of one operation and reports whether they are
// gone. A removal that fails ends the taking in of files. The gate is held.
func (c *Capability) removed(ctx context.Context, id string) bool {
	// What was started to be deleted is deleted also for a caller that left.
	if err := c.parts.Files.RemoveFiles(context.WithoutCancel(ctx), id); err != nil {
		c.stayed()
		return false
	}
	return true
}

// stayed ends the taking in of files: a copy could not be removed. The gate is
// held.
func (c *Capability) stayed() {
	c.broken = true
	// The log names no file and no operation.
	c.parts.Log.Println("ChatGPT attachment copies were not removed")
}

// preparing reports a preparation that is still waiting for its files. The gate
// is held.
func (c *Capability) preparing() bool {
	return c.pending != nil && !c.pending.overdue
}

// cancel gives up the task of one valid operation ID. The gate is held.
func (c *Capability) cancel(ctx context.Context, id string, keepRecord bool) *capabilityport.PreparedCancellation {
	// A copy under way cannot be deleted from under its own writing: nothing of
	// it is held or recorded, and its files go when it ends.
	if c.pending != nil && c.pending.id == id {
		c.pending.abandoned = true
		return &capabilityport.PreparedCancellation{Removed: true}
	}
	if c.held == nil || c.held.ID() != id {
		return &capabilityport.PreparedCancellation{Removed: c.removed(ctx, id)}
	}
	removed, err := c.forget(ctx, keepRecord)
	return &capabilityport.PreparedCancellation{
		Removed: removed,
		Discard: err,
	}
}

// forget ends the held task, if there is one. It is gone also where its record
// could not be discarded: the next start does that. The gate is held.
func (c *Capability) forget(ctx context.Context, keepRecord bool) (removed bool, err error) {
	held := c.held
	if held == nil {
		return true, nil
	}
	c.held = nil
	if held.Kind() != operation.Attachment {
		return true, nil
	}
	removed = c.removed(ctx, held.ID())
	if keepRecord || held.Sent() {
		return removed, nil
	}
	_, err = c.parts.Ledger.Discard(ctx, held.ID())
	return removed, err
}

// standing is the held task that a new preview may not take the place of: one
// that the desktop still shows within its time, or one whose Send was granted.
// The time is that of a preview: a page may run longer, and how it ended is kept
// only while its task is held. The gate is held.
func (c *Capability) standing(shown string) *task.Task {
	held := c.held
	if held == nil || held.Sent() {
		return held
	}
	if held.ID() != shown || held.Expired(c.parts.Clock.Now()) {
		return nil
	}
	return held
}

// admit is why no preview of this kind may be made now. The gate is held.
func (c *Capability) admit(kind operation.Kind, workspace, shown string, facts task.Facts) error {
	attachment := kind == operation.Attachment
	// While files are being copied no other preview is made.
	if c.preparing() {
		if attachment {
			return domain.ErrAttachmentPending
		}
		return domain.ErrReadPending
	}
	// A copy that is still out after its preparation was answered takes in no
	// other one.
	if attachment && (c.broken || c.pending != nil) {
		return domain.ErrAttachmentStaging
	}
	if held := c.standing(shown); held != nil && held.Kind() != kind {
		if attachment {
			return domain.ErrAttachmentPending
		}
		return domain.ErrReadPending
	}
	return task.Admit(kind, workspace, facts)
}

// verdict judges the named task and, of one that may be sent, its copies. The
// gate is held.
func (c *Capability) verdict(ctx context.Context, kind operation.Kind, id string, facts task.Facts) task.Verdict {
	if kind == operation.Attachment && c.preparing() && c.pending.id == id {
		return task.Refused(domain.ErrAttachmentPending, false)
	}
	if c.held == nil || c.held.ID() != id || c.held.Kind() != kind {
		if kind == operation.Attachment {
			return task.Refused(domain.ErrAttachmentAbsent, true)
		}
		return task.Refused(domain.ErrReadAbsent, true)
	}
	verdict := c.held.Current(facts, c.parts.Clock.Now())
	if verdict.Code != "" || kind != operation.Attachment {
		return verdict
	}
	if err := c.parts.Files.VerifyFiles(ctx, c.held.Files()); err != nil {
		why := domain.ErrAttachmentStaging
		var own *failure.Error
		if errors.As(err, &own) {
			why = own
		}
		verdict.Code, verdict.Drop = why.Code(), true
	}
	return verdict
}
