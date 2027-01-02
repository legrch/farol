package lifecycle

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// PrepareNext names the turn that the reserved page belongs to. Only the refusal
// of the preparation itself precedes the reservation, its journal write and the
// page, so only there are a full house and a held journal known.
func (s *Capability) PrepareNext(ctx context.Context, deadline uint64) (*turn.TurnBinding, error) {
	prepared, err := s.prepareNext(ctx, deadline)
	if err != nil {
		if prepared != nil {
			return &prepared.Withdrawn, known(err, domain.ErrLifecycleUnavailable, clientport.ErrNotHandedOut)
		}
		return nil, busy(known(err, domain.ErrTurnCapacity, capabilityport.ErrFull))
	}
	return &prepared.Named, nil
}

// preparation accompanies Unavailable too: then Withdrawn is the turn that ended
// because its preparation was never handed out. Otherwise Named is the turn that
// was given the page of Binding.
type preparation struct {
	Binding   turn.Binding
	Named     turn.TurnBinding
	Withdrawn turn.TurnBinding
}

// prepareNext reserves only the queue's next eligible route. Ordinal is never
// used as a route lookup. The journal records the exact lease before one Prepare;
// positive admission stays withdrawn until exact document settlement is committed.
func (s *Capability) prepareNext(ctx context.Context, deadlineMillis uint64) (*preparation, error) {
	if s == nil || ctx == nil || deadlineMillis == 0 {
		return nil, domain.ErrLifecycleInvalid
	}
	if s.deps.Browser == nil {
		return nil, domain.ErrLifecycleUnavailable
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
		return nil, domain.ErrLifecycleMismatch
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
	m := s.begin(candidate, h, repoport.JournalEntry{
		Binding: h.fixed,
		Kind:    journal.Reserve,
		Before:  before,
		After:   after,
		Effect:  "prepare",
	})
	s.deps.Gate.Unlock()
	if err := s.commit(ctx, m, false); err != nil {
		return nil, err
	}
	// A reservation can yield before the browser receives its lease. A freeze
	// here is a known non-dispatch.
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
	reply, err := s.deps.Browser.Prepare(browser.PrepareCommand{
		Target:         h.target,
		Lease:          reservation,
		DeadlineMillis: deadlineMillis,
	})
	if errors.Is(err, clientport.ErrNotHandedOut) {
		return s.withdrawPrepare(ctx, m, queued)
	}
	if errors.Is(err, clientport.ErrPageGone) {
		// The pipe to the desktop ended while this step still waited for the
		// page. As after a passed deadline nothing is settled: the intent stays
		// pending, in the journal and here, so no other write can follow. It is
		// not the owner's fault state, because everything that had to be
		// written is written.
		return nil, domain.ErrLifecycleUnsettled
	}
	if err != nil || reply == nil || reply.Binding.Reservation != reservation {
		return nil, s.fail(m)
	}
	if reply.Readiness != clientport.Ready && reply.Readiness != clientport.OwnerRequired {
		return nil, s.fail(m)
	}
	binding := reply.Binding
	if (h.target.Mode == conversation.NewSaved && (reply.Saved || binding.Document.ProviderState != turn.ProviderHome || binding.Document.ConversationID != "")) || (h.target.Mode == conversation.OwnedSaved && (!reply.Saved || binding.Document.ProviderState != turn.ProviderBound || binding.Document.ConversationID != h.target.ConversationID)) {
		return nil, s.fail(m)
	}
	err = s.settle(ctx, m, func(q *turn.Queue, before turn.Snapshot) (repoport.JournalEntry, error) {
		if h.target.Mode == conversation.OwnedSaved {
			owned, exists := s.providerOwners[binding.Document.ConversationID]
			if !exists || !conversation.SameOwner(owned, h.fixed) {
				return repoport.JournalEntry{}, domain.ErrLifecycleMismatch
			}
		}
		after, err := q.Bind(reservation, binding.Document)
		if err == nil && reply.Readiness == clientport.OwnerRequired {
			after, err = q.AwaitOwner(after.Binding)
		}
		return repoport.JournalEntry{
			Binding: h.fixed,
			Kind:    journal.Prepared,
			Before:  before,
			After:   after,
		}, err
	})
	if err != nil {
		return nil, err
	}
	return &preparation{
		Binding: binding,
		Named:   h.fixed,
	}, nil
}

// withdrawPrepare ends the turn of a preparation that no browser was given. The
// pending intent had no effect and nobody saw its lease, so one durable write puts
// the turn's cancellation in its place, over the queue as it was before. The
// frame that ends the turn is built ahead of that write, so that commit publishes
// it together with the terminal state.
func (s *Capability) withdrawPrepare(ctx context.Context, m *mutation, before *turn.Queue) (*preparation, error) {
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
		return nil, domain.ErrLifecycleUnsettled
	}
	m.candidate, m.frames, m.undoes, h.closed = candidate, frames, true, true
	m.entry = repoport.JournalEntry{
		Binding: h.fixed,
		Kind:    journal.Cancel,
		Before:  m.entry.Before,
		After:   after,
		Closed:  true,
	}
	s.deps.Gate.Unlock()
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return &preparation{Withdrawn: h.fixed}, domain.ErrLifecycleUnavailable
}
