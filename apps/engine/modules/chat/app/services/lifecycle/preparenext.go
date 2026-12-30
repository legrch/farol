package lifecycle

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// PrepareNextCommand bounds the one preparation of the next eligible route.
type PrepareNextCommand struct{ DeadlineMillis uint64 }

// PrepareNextResult accompanies Unavailable too: then Withdrawn is the turn that
// ended because its preparation was never handed out.
type PrepareNextResult struct {
	Binding   browser.Binding
	Withdrawn turn.TurnBinding
}

// PrepareNext reserves only the queue's next eligible route. Ordinal is never
// used as a route lookup. The journal records the exact lease before one Prepare;
// positive admission stays withdrawn until exact document settlement is committed.
func (s *Service) PrepareNext(ctx context.Context, cmd PrepareNextCommand) (*PrepareNextResult, error) {
	deadlineMillis := cmd.DeadlineMillis
	if s == nil || ctx == nil || deadlineMillis == 0 {
		return nil, Invalid
	}
	if s.deps.Browser == nil {
		return nil, Unavailable
	}
	s.deps.Gate.Lock()
	if err := s.available(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	queued := s.queue
	candidate := queued.Clone()
	reservation, err := candidate.Reserve()
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	h := s.handles[reservation.Identity.OperationID]
	if h == nil || h.closed || h.fixed.Identity() != reservation.Identity {
		s.deps.Gate.Unlock()
		return nil, errMismatch
	}
	before, err := s.queue.Snapshot(reservation.Identity)
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	after, err := candidate.Snapshot(reservation.Identity)
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	m := s.begin(candidate, h, repo.JournalEntry{Binding: h.fixed, Kind: "reserve", Before: before, After: after, Effect: "prepare"})
	s.deps.Gate.Unlock()
	if err := s.commit(ctx, m, false); err != nil {
		return nil, err
	}
	if h.conversation != nil {
		if err := h.conversation.retained.current(ctx); err != nil {
			// Retain the original reservation/operation. No Prepare has run and
			// no replacement admission may turn a withdrawn witness into work.
			return nil, s.fail(m)
		}
	}
	// A reservation and a retained witness can both yield before the
	// browser receives its lease. A freeze here is a known non-dispatch.
	s.deps.Gate.Lock()
	err = s.current(ctx, m)
	frozen := s.frozen
	s.deps.Gate.Unlock()
	if err != nil {
		return nil, err
	}
	if frozen {
		return s.withdrawPrepare(ctx, m, queued)
	}
	lease := browserLease(reservation)
	reply, err := s.deps.Browser.Prepare(client.PrepareRequest{Target: h.target, Lease: lease, DeadlineMillis: deadlineMillis})
	if errors.Is(err, client.ErrNotHandedOut) {
		return s.withdrawPrepare(ctx, m, queued)
	}
	if errors.Is(err, client.ErrPageGone) {
		return nil, pageGone()
	}
	if err != nil || reply == nil || reply.Binding.Lease != lease {
		return nil, s.fail(m)
	}
	if reply.Readiness != client.Ready && reply.Readiness != client.OwnerRequired {
		return nil, s.fail(m)
	}
	binding := reply.Binding
	if (h.target.Mode == conversation.NewSaved && (reply.Saved || binding.ProviderState != browser.ProviderHome || binding.ConversationID != "")) || (h.target.Mode == conversation.OwnedSaved && (!reply.Saved || binding.ProviderState != browser.ProviderBound || binding.ConversationID != h.target.ConversationID)) {
		return nil, s.fail(m)
	}
	err = s.settle(ctx, m, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		if h.target.Mode == conversation.OwnedSaved {
			owned, exists := s.providerOwners[binding.ConversationID]
			if !exists || !conversation.SameOwner(owned, h.fixed) {
				return repo.JournalEntry{}, errMismatch
			}
		}
		after, err := q.Bind(reservation, turn.Document{ProviderState: turn.ProviderState(binding.ProviderState), ViewID: binding.ViewID, ViewGeneration: binding.ViewGeneration, DocumentGeneration: binding.DocumentGeneration, ConversationID: binding.ConversationID})
		if err == nil && reply.Readiness == client.OwnerRequired {
			after, err = q.AwaitOwner(after.Binding)
		}
		return repo.JournalEntry{Binding: h.fixed, Kind: "prepared", Before: before, After: after}, err
	})
	if err != nil {
		return nil, err
	}
	return &PrepareNextResult{Binding: binding}, nil
}

// withdrawPrepare ends the turn of a preparation that no browser was given. The
// pending intent had no effect and nobody saw its lease, so one durable write puts
// the turn's cancellation in its place, over the queue as it was before. The
// frame that ends the turn is built ahead of that write, so that commit publishes
// it together with the terminal state.
func (s *Service) withdrawPrepare(ctx context.Context, m *mutation, before *turn.Queue) (*PrepareNextResult, error) {
	h := m.handle
	s.deps.Gate.Lock()
	if err := s.current(ctx, m); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	candidate := before.Clone()
	after, err := candidate.Cancel(h.fixed.Identity(), h.fixed.OperationID)
	frames := h.frames
	if err == nil && h.conversation != nil {
		frames = h.frames.Clone()
		err = h.responses(frames).Failed(h.output, after.Result.Code)
	}
	if err != nil {
		s.unknown = true
		s.deps.Gate.Unlock()
		return nil, Unsettled
	}
	m.candidate, m.frames, m.undoes, h.closed = candidate, frames, true, true
	m.entry = repo.JournalEntry{Binding: h.fixed, Kind: "cancel", Before: m.entry.Before, After: after, Closed: true}
	s.deps.Gate.Unlock()
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return &PrepareNextResult{Withdrawn: h.fixed}, Unavailable
}

// pageGone ends a step that was still waiting for the page when the pipe to the
// desktop ended. As after a passed deadline nothing is settled: the intent stays
// pending, in the journal and here, so no other write can follow. It is not the
// owner's fault state, because everything that had to be written is written.
func pageGone() error { return Unsettled }
