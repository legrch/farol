package continuity

// One compaction that an earlier version left in a task's context. Nothing
// starts one any more: a start and the close of a task bring what is stored to
// where it can stay or be deleted. Every step of the session is durable before
// the next one.

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	admissionConflict failureCode = "CONTEXT_ADMISSION_CONFLICT"
	bindingConflict   failureCode = "CONTEXT_BINDING_CONFLICT"
	inProgress        failureCode = "CONTEXT_OPERATION_IN_PROGRESS"
	repositoryFailed  failureCode = "CONTEXT_REPOSITORY_FAILED"
	transitionFailed  failureCode = "CONTEXT_TRANSITION_FAILED"
	storeFailed       failureCode = "CHECKPOINT_STORE_FAILED"

	// contentBytes bounds a checkpoint's content, in bytes.
	contentBytes = 256 * 1024
)

// settleLeft settles the compaction a thread is left in, if it can be, so that
// what comes next meets a phase with a rule of its own.
func (c *Capability) settleLeft(ctx context.Context, binding session.Binding) {
	current, err := c.deps.Store.FindSession(ctx, binding)
	if err != nil || current == nil {
		return
	}
	if ask, ok := current.SummaryAsk(); ok && ask.Binding == binding {
		c.settle(ctx, compactCommand(ask))
	}
}

// closed ends what the compaction of a closed task left, before its context is
// deleted. No host is left to confirm or to be offered anything, and nothing is
// sent: one of which nothing was asked is taken back, one never confirmed is
// given up, and a confirmed one counts as retired. What cannot be ended is
// answered by the deletion.
func (c *Capability) closed(ctx context.Context, binding session.Binding) {
	c.settleLeft(ctx, binding)
	current, err := c.deps.Store.FindSession(ctx, binding)
	if err != nil || current == nil {
		return
	}
	ask, ok := current.SummaryAsk()
	if !ok || ask.Binding != binding {
		return
	}
	cmd := compactCommand(ask)
	switch {
	case current.Unconfirmed():
		_ = c.giveUp(context.WithoutCancel(ctx), cmd)
	case current.ConfirmedByHost():
		_ = c.retired(context.WithoutCancel(ctx), cmd)
	}
}

// compactCommand names a context and the compaction of it.
type compactCommand session.SummaryAsk

// settle brings a compaction to where the next event can meet it: one of which
// nothing was asked is taken back, and one whose summary is complete is stored
// as its checkpoint. What it cannot read or prove stays as it is, for the next
// event to try.
func (c *Capability) settle(ctx context.Context, cmd compactCommand) {
	current, err := c.load(ctx, cmd.Binding)
	if err != nil || (current.Phase() != session.Quiescing && current.Phase() != session.CheckpointRequested) {
		return
	}
	_ = c.locked(ctx, cmd, func(current session.Session, grant session.Grant) error {
		save := c.persist(ctx, &current, grant)
		if current.Phase() == session.Quiescing {
			// The ask is recorded before it is made: nothing was asked. Only
			// the active session this ends in is stored.
			requested, err := current.RequestCheckpoint()
			if err != nil {
				return transitionFailed
			}
			return save(requested.RestoreActiveBeforeSummaryDispatch())
		}
		if current.Phase() != session.CheckpointRequested {
			return nil
		}
		receipt, known, err := c.known(ctx, session.SummaryAsk(cmd))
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

// retired takes a compaction the host confirmed to its next epoch, for a closed
// task: the conversation its retirement would leave went with the task, and
// what was made for its summary is concluded here.
func (c *Capability) retired(ctx context.Context, cmd compactCommand) error {
	return c.locked(ctx, cmd, func(current session.Session, grant session.Grant) error {
		save := c.persist(ctx, &current, grant)
		if resumed, err := current.ResumeSourceRetirementCleanup(); err == nil {
			if err := save(resumed, nil); err != nil {
				return err
			}
		}
		if !current.ConfirmedByHost() {
			return nil
		}
		// Before the session lets the operation go, as in giveUp.
		if c.concludeSummary(context.WithoutCancel(ctx), session.SummaryAsk(cmd)) != nil {
			return repositoryFailed
		}
		if current.Phase() == session.HostContextConfirmed {
			if err := save(current.MarkOldEpochRetired()); err != nil {
				return err
			}
		}
		return save(current.ActivateNextEpoch())
	})
}

// locked runs a step on the session of a compaction under its lease, read again
// once the lease is taken.
func (c *Capability) locked(ctx context.Context, cmd compactCommand, step func(session.Session, session.Grant) error) (err error) {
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
		if c.deps.Store.ReleaseGrant(context.WithoutCancel(ctx), grant) != nil {
			err = repositoryFailed
		}
	}()
	if current, err = c.load(ctx, cmd.Binding); err != nil {
		return err
	}
	if ask, ok := current.SummaryAsk(); !ok || compactCommand(ask) != cmd {
		return transitionFailed
	}
	return step(current, grant)
}

// admit takes the lease of the session for one compaction.
func (c *Capability) admit(ctx context.Context, cmd compactCommand, current session.Session) (session.Admitted, error) {
	admitted, err := c.deps.Store.AdmitAttempt(ctx, session.Admission{
		Binding:     cmd.Binding,
		SourceEpoch: current.SourceEpoch(),
		Request:     cmd.Request,
	})
	switch {
	case err != nil:
		return admitted, repositoryFailed
	case admitted.Conflict == session.BindingConflict:
		return admitted, bindingConflict
	case admitted.Conflict != "":
		return admitted, admissionConflict
	case admitted.Grant == nil:
		return admitted, inProgress
	}
	return admitted, nil
}

// giveUp ends a compaction the host was never heard to take. What its summary
// left goes before the session lets it go, so a run that ends between the two
// gives it up again.
func (c *Capability) giveUp(ctx context.Context, cmd compactCommand) error {
	return c.locked(ctx, cmd, func(current session.Session, grant session.Grant) error {
		if !current.Unconfirmed() {
			return transitionFailed
		}
		if c.concludeSummary(context.WithoutCancel(ctx), session.SummaryAsk(cmd)) != nil {
			return repositoryFailed
		}
		if id := current.Operation().CheckpointID; id != nil &&
			c.deps.Store.DeleteCheckpoint(context.WithoutCancel(ctx), repoport.DeleteCheckpointParams{
				Binding: cmd.Binding,
				ID:      *id,
			}) != nil {
			return storeFailed
		}
		return c.persist(ctx, &current, grant)(current.GiveUpUnconfirmed())
	})
}

func (c *Capability) load(ctx context.Context, binding session.Binding) (session.Session, error) {
	current, err := c.deps.Store.FindSession(ctx, binding)
	switch {
	case err != nil:
		return session.Session{}, repositoryFailed
	case current == nil:
		return session.New(binding), nil
	}
	return *current, nil
}

// persist records a step of the session, which a transition of it gave.
func (c *Capability) persist(ctx context.Context, current *session.Session, grant session.Grant) func(session.Session, error) error {
	return func(next session.Session, refusal error) error {
		if refusal != nil {
			return transitionFailed
		}
		if c.deps.Store.SaveSession(context.WithoutCancel(ctx), repoport.SaveSessionParams{
			Next:  next,
			Grant: &grant,
		}) != nil {
			return repositoryFailed
		}
		*current = next
		return nil
	}
}

// summarized stores the result of a complete summary as its checkpoint.
func (c *Capability) summarized(ctx context.Context, current *session.Session, grant session.Grant, receipt session.SummaryReceipt) error {
	save := c.persist(ctx, current, grant)
	if current.Operation() != nil && current.Operation().SummaryDispatch == session.NotObserved {
		if err := save(current.MarkSummaryDispatchObserved()); err != nil {
			return err
		}
	}
	content, err := session.ValidateContent(receipt.Content, contentBytes)
	if err != nil {
		return save(current.BlockContext(err.Error()))
	}
	id, err := c.deps.IDs.Checkpoint()
	if err != nil {
		return storeFailed
	}
	checkpoint, err := session.NewEnvelope(*current, content, session.Metadata{
		CheckpointID:        id,
		ProviderOperationID: receipt.ProviderOperationID,
		ParentCheckpointID:  current.LastCheckpointID(),
		SourceCursor:        receipt.SourceCursor,
		CreatedAt:           float64(c.deps.Clock.Now().UnixMilli()),
	})
	if err != nil {
		return transitionFailed
	}
	if checkpoint, err = session.AttachSummarizer(checkpoint, receipt.Summarizer, contentBytes); err != nil {
		return save(current.BlockContext(err.Error()))
	}
	if err := save(current.RecordValidatedCheckpoint(checkpoint.Identity())); err != nil {
		return err
	}
	if c.deps.Store.PutCheckpoint(context.WithoutCancel(ctx), checkpoint) != nil {
		return storeFailed
	}
	return save(current.MarkCheckpointStored())
}
