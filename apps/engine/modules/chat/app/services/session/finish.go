package session

// One compaction that an earlier version left in a task's context. Nothing
// starts one any more: a start and the close of a task bring what is stored to
// where it can stay or be deleted. Every step of the session is durable before
// the next one.

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	AdmissionConflict Code = "CONTEXT_ADMISSION_CONFLICT"
	BindingConflict   Code = "CONTEXT_BINDING_CONFLICT"
	InProgress        Code = "CONTEXT_OPERATION_IN_PROGRESS"
	RepositoryFailed  Code = "CONTEXT_REPOSITORY_FAILED"
	TransitionFailed  Code = "CONTEXT_TRANSITION_FAILED"
	StoreFailed       Code = "CHECKPOINT_STORE_FAILED"
)

// CompactionDependencies are what a compaction reads, writes and asks of the
// outside.
type CompactionDependencies struct {
	Store      repo.ContextStore
	Summarizer client.ContextSummarizer
	Clock      client.ContextClock
	IDs        client.ContextIDs
	// MaximumContent bounds the content of a checkpoint, in bytes.
	MaximumContent int
	// Persisted, when set, hears of each durable state.
	Persisted func(session.Session)
}

// Compaction ends compactions.
type Compaction struct{ deps CompactionDependencies }

func NewCompaction(deps CompactionDependencies) *Compaction { return &Compaction{deps: deps} }

// CompactCommand names a context and the compaction of it.
type CompactCommand struct {
	Binding session.Binding
	Request session.Request
}

// Settle brings a compaction to where the next event can meet it: one of which
// nothing was asked is taken back, and one whose summary is complete is stored
// as its checkpoint. What it cannot read or prove stays as it is, for the next
// event to try.
func (c *Compaction) Settle(ctx context.Context, cmd CompactCommand) {
	current, err := c.load(ctx, cmd.Binding)
	if err != nil || (current.Phase != session.Quiescing && current.Phase != session.CheckpointRequested) {
		return
	}
	_ = c.locked(ctx, cmd, func(current session.Session, grant session.Grant) error {
		save := c.persist(ctx, &current, grant)
		if current.Phase == session.Quiescing {
			// The ask is recorded before it is made: nothing was asked. Only
			// the active session this ends in is stored.
			requested, err := current.RequestCheckpoint()
			if err != nil {
				return TransitionFailed
			}
			return save(requested.RestoreActiveBeforeSummaryDispatch())
		}
		ask, ok := summaryAsk(current)
		if !ok || current.Phase != session.CheckpointRequested {
			return nil
		}
		receipt, known, err := c.deps.Summarizer.Known(ctx, ask)
		switch {
		case err != nil || !known:
			return err
		case receipt.Outcome == session.ReceiptNotSubmitted:
			return save(current.WithdrawUnsent())
		case receipt.Outcome == session.ReceiptCompleted:
			return c.summarized(ctx, &current, grant, receipt)
		}
		return nil
	})
}

// Retired takes a compaction the host confirmed to its next epoch, for a closed
// task: the conversation its retirement would leave went with the task, and
// what was made for its summary is concluded here.
func (c *Compaction) Retired(ctx context.Context, cmd CompactCommand) error {
	return c.locked(ctx, cmd, func(current session.Session, grant session.Grant) error {
		save := c.persist(ctx, &current, grant)
		if resumed, err := current.ResumeSourceRetirementCleanup(); err == nil {
			if err := save(resumed, nil); err != nil {
				return err
			}
		}
		if current.Phase != session.HostContextConfirmed && current.Phase != session.OldEpochRetired {
			return nil
		}
		// Before the session lets the operation go, as in GiveUp.
		ask, ok := summaryAsk(current)
		if !ok {
			return TransitionFailed
		}
		if c.deps.Summarizer.Conclude(context.WithoutCancel(ctx), ask) != nil {
			return RepositoryFailed
		}
		if current.Phase == session.HostContextConfirmed {
			if err := save(current.MarkOldEpochRetired()); err != nil {
				return err
			}
		}
		return save(current.ActivateNextEpoch())
	})
}

// locked runs a step on the session of a compaction under its lease, read again
// once the lease is taken.
func (c *Compaction) locked(ctx context.Context, cmd CompactCommand, step func(session.Session, session.Grant) error) (err error) {
	current, err := c.load(ctx, cmd.Binding)
	if err != nil {
		return err
	}
	admitted, err := c.admit(ctx, cmd, current)
	if err != nil {
		return err
	}
	grant := *admitted.Grant
	// A release that fails is taken back by the next admission.
	defer func() {
		if c.deps.Store.Release(context.WithoutCancel(ctx), grant) != nil {
			err = RepositoryFailed
		}
	}()
	if current, err = c.load(ctx, cmd.Binding); err != nil {
		return err
	}
	if current.Binding != cmd.Binding || current.Operation == nil || current.Operation.Request != cmd.Request {
		return TransitionFailed
	}
	return step(current, grant)
}

// admit takes the lease of the session for one compaction.
func (c *Compaction) admit(ctx context.Context, cmd CompactCommand, current session.Session) (session.Admitted, error) {
	admitted, err := c.deps.Store.Admit(ctx, cmd.Binding, sourceEpoch(current), cmd.Request)
	switch {
	case err != nil:
		return admitted, RepositoryFailed
	case admitted.Conflict == session.BindingConflict:
		return admitted, BindingConflict
	case admitted.Conflict != "":
		return admitted, AdmissionConflict
	case admitted.Grant == nil:
		return admitted, InProgress
	}
	return admitted, nil
}

// GiveUp ends a compaction the host was never heard to take. What its summary
// left goes before the session lets it go, so a run that ends between the two
// gives it up again.
func (c *Compaction) GiveUp(ctx context.Context, cmd CompactCommand) error {
	return c.locked(ctx, cmd, func(current session.Session, grant session.Grant) error {
		ask, ok := summaryAsk(current)
		if !ok || !current.Unconfirmed() {
			return TransitionFailed
		}
		if c.deps.Summarizer.Conclude(context.WithoutCancel(ctx), ask) != nil {
			return RepositoryFailed
		}
		if id := current.Operation.CheckpointID; id != nil &&
			c.deps.Store.DeleteCheckpoint(context.WithoutCancel(ctx), cmd.Binding, *id) != nil {
			return StoreFailed
		}
		return c.persist(ctx, &current, grant)(current.GiveUpUnconfirmed())
	})
}

func (c *Compaction) load(ctx context.Context, binding session.Binding) (session.Session, error) {
	current, found, err := c.deps.Store.Load(ctx, binding)
	switch {
	case err != nil:
		return session.Session{}, RepositoryFailed
	case !found:
		return session.New(binding), nil
	}
	return current, nil
}

func sourceEpoch(s session.Session) int64 {
	if s.Operation != nil {
		return s.Operation.SourceEpoch
	}
	return s.Epoch
}

// persist records a step of the session, which a transition of it gave.
func (c *Compaction) persist(ctx context.Context, current *session.Session, grant session.Grant) func(session.Session, error) error {
	return func(next session.Session, refusal error) error {
		if refusal != nil {
			return TransitionFailed
		}
		if c.deps.Store.Save(context.WithoutCancel(ctx), next, &grant) != nil {
			return RepositoryFailed
		}
		*current = next
		if c.deps.Persisted != nil {
			c.deps.Persisted(next)
		}
		return nil
	}
}

func summaryAsk(s session.Session) (session.SummaryAsk, bool) {
	if s.Operation == nil {
		return session.SummaryAsk{}, false
	}
	return session.SummaryAsk{Binding: s.Binding, Request: s.Operation.Request}, true
}

// summarized stores the result of a complete summary as its checkpoint.
func (c *Compaction) summarized(ctx context.Context, current *session.Session, grant session.Grant, receipt session.SummaryReceipt) error {
	save := c.persist(ctx, current, grant)
	if current.Operation != nil && current.Operation.SummaryDispatch == session.NotObserved {
		if err := save(current.MarkSummaryDispatchObserved()); err != nil {
			return err
		}
	}
	content, err := session.ValidateContent(receipt.Content, c.deps.MaximumContent)
	if err != nil {
		return save(current.BlockContext(err.Error()))
	}
	id, err := c.deps.IDs.Checkpoint()
	if err != nil {
		return StoreFailed
	}
	checkpoint, err := session.NewEnvelope(*current, content, session.Metadata{
		CheckpointID: id, ProviderOperationID: receipt.ProviderOperationID, ParentCheckpointID: current.LastCheckpointID,
		SourceCursor: receipt.SourceCursor, CreatedAt: float64(c.deps.Clock.Now().UnixMilli()),
	})
	if err != nil {
		return TransitionFailed
	}
	if checkpoint, err = session.AttachSummarizer(checkpoint, receipt.Summarizer, c.deps.MaximumContent); err != nil {
		return save(current.BlockContext(err.Error()))
	}
	if err := save(current.RecordValidatedCheckpoint(checkpoint.Identity())); err != nil {
		return err
	}
	if c.deps.Store.PutCheckpoint(context.WithoutCancel(ctx), checkpoint) != nil {
		return StoreFailed
	}
	return save(current.MarkCheckpointStored())
}
