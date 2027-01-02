package lifecycle

import (
	"context"
	"errors"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Observe takes ONE bounded page with ONE semantic event. There is no background
// poller, clock, loop or replacement executor. Existing events/result are read
// separately; a lost observation never dispatches another Send. Publication of
// domain metadata, semantic state and each complete frame group is fenced.
// Busy takes nothing that is not already written: the next observation asks for
// the same event. A sent turn that was released, or whose end is not known, has
// nothing more to show: another observation may have come first.
func (c *liveConversation) Observe(ctx context.Context, deadline uint64) error {
	return known(busy(c.observe(ctx, deadline)), domain.ErrLifecycleUnavailable, clientport.ErrNotHandedOut)
}

func (c *liveConversation) observe(ctx context.Context, deadline uint64) error {
	if c == nil || c.owner == nil || c.handle == nil || ctx == nil || deadline == 0 {
		return domain.ErrLifecycleInvalid
	}
	s, h := c.owner, c.handle
	s.deps.Gate.Lock()
	if err := s.settlementAvailable(ctx); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	if !c.member() {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleMismatch
	}
	before, err := s.queue.Snapshot(h.fixed.Identity())
	if err == nil && before.SendIntent && (before.Phase == turn.Unknown || h.releasedRevision != 0) {
		s.deps.Gate.Unlock()
		return nil
	}
	if err != nil || !before.Bound || !before.SendIntent {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleUnsettled
	}
	if h.observing {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleBusy
	}
	request := browser.ObserveCommand{
		Binding:        before.Binding,
		AfterSequence:  h.sourceSequence,
		Limit:          1,
		DeadlineMillis: deadline,
	}
	h.observing = true
	s.deps.Gate.Unlock()
	defer func() { s.deps.Gate.Lock(); h.observing = false; s.deps.Gate.Unlock() }()
	reply, err := s.deps.Browser.Observe(request)
	// No browser was asked, so nothing was read.
	if errors.Is(err, clientport.ErrNotHandedOut) {
		return domain.ErrLifecycleUnavailable
	}
	// A read that the end of the pipe cut leaves what is known as it is, and
	// does not stand in the way of a Send that still has to be written.
	if errors.Is(err, clientport.ErrPageGone) {
		return domain.ErrLifecycleUnsettled
	}
	if err != nil {
		return h.observationFailure()
	}
	if err := browser.ValidateObserveResponse(request, reply); err != nil {
		return h.observationFailure()
	}
	s.deps.Gate.Lock()
	if !c.member() {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleMismatch
	}
	current, snapshotErr := s.queue.Snapshot(h.fixed.Identity())
	if s.unknown || s.retiring || s.retired != nil || snapshotErr != nil || current.Binding != before.Binding || h.sourceSequence != request.AfterSequence {
		s.unknown = true
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleUnsettled
	}
	if ctx.Err() != nil {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleCancelled
	}
	// The event was only read, so another writer or a turn that moved under the
	// read leaves nothing uncertain.
	if s.pending != nil || current != before {
		s.deps.Gate.Unlock()
		return domain.ErrLifecycleBusy
	}
	state, frames, quiescence := h.output, h.frames.Clone(), h.quiescence
	s.deps.Gate.Unlock()
	if len(reply.Events) == 0 {
		return nil
	}
	event := reply.Events[0]
	internal := context.WithValue(context.WithValue(ctx, observationKey{}, h), rereadKey{}, h)
	duplicate := false
	// Stage the complete semantic/event candidate before journal IO. Overflow or
	// changed content is sticky and never turns into retryable provider work.
	switch event.Kind {
	case browser.Accepted:
		state, duplicate, err = state.Accept(event.UserTurnID)
		if err == nil && !duplicate {
			err = h.responses(frames).Created(h.output)
		}
	case browser.AnswerDelta:
		state, duplicate, err = state.Block(event.UserTurnID, event.ReplyID, event.SegmentID, event.Text)
		if err == nil && !duplicate {
			err = h.responses(frames).Delta(h.output, state, event.Text)
		}
	case browser.Completed:
		duplicate = state.Repeats(event.UserTurnID, event.ReplyID)
		if !duplicate {
			state, err = state.Finish(event.UserTurnID, event.ReplyID)
		}
		if err == nil && !duplicate {
			err = h.responses(frames).Completed(state)
		}
	case browser.Quiescent:
		if !before.HasResult || !state.Names(event.UserTurnID, event.ReplyID) {
			err = domain.ErrLifecycleMismatch
		}
	case browser.Refused, browser.OutcomeUnknown:
		if !state.Ends(event.UserTurnID, event.ReplyID) {
			err = domain.ErrLifecycleMismatch
			break
		}
		code := "PROVIDER_REFUSED"
		if event.Kind == browser.OutcomeUnknown {
			code = "PROVIDER_OUTCOME_UNKNOWN"
		}
		err = h.responses(frames).Failed(h.output, code)
	case browser.AwaitingOwner:
	case browser.Status, browser.Commentary:
		// No fabricated reasoning/token/tool events or private Activity text.
	default:
		err = domain.ErrLifecycleInvalid
	}
	if err != nil {
		return h.observationFailure()
	}
	view := &before
	switch event.Kind {
	case browser.Accepted:
		if !duplicate {
			if before.Binding.Document.EffectiveProviderState() == turn.ProviderHome {
				view, err = h.acceptProvider(internal, before.Binding, event.ProviderConversationID)
			} else {
				view, err = h.transition(internal, accept(before.Binding))
			}
		}
	case browser.AnswerDelta:
		if !duplicate {
			view, err = h.transition(internal, delta(before.Binding, event.Sequence))
		}
	case browser.Completed:
		if !duplicate {
			view, err = h.finish(internal, before.Binding, turn.Result{
				ID:      h.fixed.OperationID,
				Outcome: turn.Completed,
				Code:    "PROVIDER_COMPLETED",
			}, []byte(state.Text()), &state)
		}
	case browser.Refused, browser.OutcomeUnknown:
		outcome, code := turn.Refused, "PROVIDER_REFUSED"
		if event.Kind == browser.OutcomeUnknown {
			outcome, code = turn.UnknownOutcome, "PROVIDER_OUTCOME_UNKNOWN"
		}
		view, err = h.finish(internal, before.Binding, turn.Result{
			ID:      h.fixed.OperationID,
			Outcome: outcome,
			Code:    code,
		}, []byte(state.Text()), &state)
	case browser.AwaitingOwner:
		if before.Phase != turn.AwaitingOwner {
			view, err = h.transition(internal, awaitOwner(before.Binding))
		}
	case browser.Quiescent:
		// This event's settlement is already written when its release found the
		// journal held.
		evidence := turn.QuiescenceEvidence{
			Binding:   before.Binding,
			ResultID:  before.Result.ID,
			Sequence:  event.Sequence,
			Confirmed: true,
		}
		if quiescence != evidence {
			view, err = h.transition(internal, settle(evidence))
		}
	}
	if err == nil && event.Kind == browser.Quiescent {
		err = h.releaseIfReady(internal, *view)
	}
	// Only stage answers Busy, ahead of its journal write.
	if errors.Is(err, domain.ErrLifecycleBusy) {
		return domain.ErrLifecycleBusy
	}
	if err != nil {
		return h.observationFailure()
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	// The event is written by now, so another writer's pending entry does not
	// keep it from being published.
	if !c.member() {
		return domain.ErrLifecycleMismatch
	}
	if s.unknown || ctx.Err() != nil || s.retiring || s.retired != nil {
		s.unknown = true
		return domain.ErrLifecycleUnsettled
	}
	h.output, h.frames, h.sourceSequence = state, frames, event.Sequence
	return nil
}

// rereadKey marks the write of one browser event. The browser serves that event
// again until it is taken, so a write that finds the journal held has nothing to
// fence.
type rereadKey struct{}

func (h *handle) observationFailure() error {
	s := h.owner
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if s.handles[h.fixed.OperationID] == h {
		s.unknown = true
	}
	return domain.ErrLifecycleUnsettled
}

// Only Observe's correlated Accepted branch can adopt a provider identity.
// The exact old physical binding is retained in Before; After binds CID once.
func (h *handle) acceptProvider(ctx context.Context, b turn.Binding, cid string) (*turn.Snapshot, error) {
	s := h.owner
	if h.target.Mode != conversation.NewSaved || !opaque.Valid(cid) {
		return nil, domain.ErrLifecycleMismatch
	}
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repoport.JournalEntry, error) {
		if _, exists := s.providerOwners[cid]; exists {
			return repoport.JournalEntry{}, domain.ErrLifecycleMismatch
		}
		after, err := q.AcceptConversation(b, cid)
		return repoport.JournalEntry{
			Binding: h.fixed,
			Kind:    journal.Accept,
			Before:  before,
			After:   after,
		}, err
	})
	if err != nil {
		return nil, err
	}
	if err = s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	view := m.entry.After
	return &view, nil
}
