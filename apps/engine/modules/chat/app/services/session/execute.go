package session

// One compaction of one task's context. Every step of the session is durable
// before the effect it announces, so a later run knows what may have left.

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	AdmissionConflict Code = "CONTEXT_ADMISSION_CONFLICT"
	BindingConflict   Code = "CONTEXT_BINDING_CONFLICT"
	InProgress        Code = "CONTEXT_OPERATION_IN_PROGRESS"
	RepositoryFailed  Code = "CONTEXT_REPOSITORY_FAILED"
	TransitionFailed  Code = "CONTEXT_TRANSITION_FAILED"
	StoreFailed       Code = "CHECKPOINT_STORE_FAILED"
	CheckpointMissing Code = "CHECKPOINT_MISSING"
)

// CompactionDependencies are what a compaction reads, writes and asks of the
// outside.
type CompactionDependencies struct {
	Store      repo.ContextStore
	Summarizer client.ContextSummarizer
	Host       client.ContextHost
	Retirement client.ContextRetirement
	Clock      client.ContextClock
	IDs        client.ContextIDs
	// Gate guards what one process holds of its running compactions. No
	// effect or store call is made under it.
	Gate owner.Gate
	// MaximumContent bounds the content of a checkpoint, in bytes.
	MaximumContent int
	// Persisted, when set, hears of each durable state.
	Persisted func(session.Session)
}

// Compaction advances compactions. Commands for one session that arrive while
// one runs share its answer when they ask the same, and are refused otherwise.
type Compaction struct {
	deps    CompactionDependencies
	running map[[4]string]*execution
}

type execution struct {
	command CompactCommand
	done    chan struct{}
	result  *CompactResult
	err     error
}

func NewCompaction(deps CompactionDependencies) *Compaction {
	return &Compaction{deps: deps, running: map[[4]string]*execution{}}
}

// CompactCommand names a context and the compaction of it.
type CompactCommand struct {
	Binding session.Binding
	Request session.Request
}

// CompactResult is the session as left, with the checkpoint when the compaction
// reached one that can be used.
type CompactResult struct {
	Session    session.Session
	Checkpoint *session.Envelope
}

// Compact starts a compaction or takes it up where it stands. A summary or a
// handoff that may have left is only observed. The effects take ctx; what was
// learned from them is recorded even when ctx has ended by then.
func (c *Compaction) Compact(ctx context.Context, cmd CompactCommand) (*CompactResult, error) {
	if _, ok := session.ReadBinding(cmd.Binding.Value()); !ok || !cmd.Request.Valid() {
		return nil, TransitionFailed
	}
	b := cmd.Binding
	key := [4]string{b.OwnerID, b.TaskID, b.HostThreadID, b.SessionID}
	c.deps.Gate.Lock()
	if other := c.running[key]; other != nil {
		c.deps.Gate.Unlock()
		switch {
		case other.command.Binding != cmd.Binding:
			return nil, BindingConflict
		case other.command.Request != cmd.Request:
			return nil, AdmissionConflict
		}
		select {
		case <-other.done:
			return other.result, other.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	// A run that ends by a panic leaves its waiters this answer.
	own := &execution{command: cmd, done: make(chan struct{}), err: TransitionFailed}
	c.running[key] = own
	c.deps.Gate.Unlock()
	defer func() {
		c.deps.Gate.Lock()
		delete(c.running, key)
		c.deps.Gate.Unlock()
		close(own.done)
	}()
	own.result, own.err = c.execute(ctx, cmd)
	return own.result, own.err
}

func (c *Compaction) execute(ctx context.Context, cmd CompactCommand) (result *CompactResult, err error) {
	current, err := c.load(ctx, cmd.Binding)
	if err != nil {
		return nil, err
	}
	if result, done, err := c.inspect(ctx, cmd, current); done {
		return result, err
	}
	admitted, err := c.admit(ctx, cmd, current)
	if err != nil {
		return nil, err
	}
	grant := *admitted.Grant
	defer func() {
		if c.deps.Store.Release(context.WithoutCancel(ctx), grant) != nil {
			result, err = nil, RepositoryFailed
		}
	}()
	// The session may have moved before the lease was taken.
	if current, err = c.load(ctx, cmd.Binding); err != nil {
		return nil, err
	}
	if result, done, err := c.inspect(ctx, cmd, current); done {
		return result, err
	}
	if sourceEpoch(current) != admitted.Admission.SourceEpoch {
		return nil, AdmissionConflict
	}
	return c.advance(ctx, cmd, current, grant)
}

// Settle brings a compaction no run is advancing to where the next event can
// meet it: one of which nothing was asked is taken back, and one whose summary
// is complete is stored as its checkpoint. It never sends, reads a page or
// hands off, and what it cannot read or prove stays as it is, for the next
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
			_, err = c.summarized(ctx, &current, grant, receipt)
			return err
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

// inspect answers a command that needs no work: one that does not fit the
// session, or one already completed.
func (c *Compaction) inspect(ctx context.Context, cmd CompactCommand, current session.Session) (*CompactResult, bool, error) {
	if current.Binding != cmd.Binding {
		return nil, true, BindingConflict
	}
	if current.Phase != session.Active {
		switch {
		case current.Operation == nil:
			return nil, true, TransitionFailed
		case current.Operation.Request != cmd.Request:
			return nil, true, AdmissionConflict
		}
		return nil, false, nil
	}
	last := current.LastCompletedRequest
	switch {
	case last == nil:
		if id := current.LastCompletedOperationID; id != nil && *id == cmd.Request.OperationID {
			return nil, true, AdmissionConflict
		}
	case *last == cmd.Request:
		result, err := c.withCheckpoint(ctx, current, current.LastCheckpointID)
		return result, true, err
	case last.OperationID == cmd.Request.OperationID ||
		(last.Source == cmd.Request.Source && last.SourceBoundary == cmd.Request.SourceBoundary):
		return nil, true, AdmissionConflict
	}
	return nil, false, nil
}

func (c *Compaction) checkpoint(ctx context.Context, binding session.Binding, id *string) (session.Envelope, error) {
	if id == nil || *id == "" {
		return session.Envelope{}, CheckpointMissing
	}
	checkpoint, found, err := c.deps.Store.Checkpoint(context.WithoutCancel(ctx), binding, *id)
	switch {
	case err != nil:
		return session.Envelope{}, StoreFailed
	case !found:
		return session.Envelope{}, CheckpointMissing
	}
	return checkpoint, nil
}

func (c *Compaction) withCheckpoint(ctx context.Context, current session.Session, id *string) (*CompactResult, error) {
	checkpoint, err := c.checkpoint(ctx, current.Binding, id)
	if err != nil {
		return nil, err
	}
	return &CompactResult{Session: current, Checkpoint: &checkpoint}, nil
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
