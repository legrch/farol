package lifecycle

import (
	"context"
	"math"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type mutation struct {
	retained       *store.RetainReceipt
	readWithdrawal bool
	promotion      *stagedConversation
	candidate      *turn.Queue
	handle         *handle
	fence          uint64
	entry          repo.JournalEntry
	// undoes: the entry takes the place of this mutation's own pending intent.
	undoes bool
	// frames is the turn's buffer with its terminal frame, published by a cancel.
	frames *stream.Buffer
}

// stage derives a private candidate under Gate and withdraws ALL positive views
// before unlocked persistence/effects. This initial owner has one journal writer
// in flight, retaining coherent global queue/slot ownership without partial merge.
func (s *Capability) stage(ctx context.Context, h *handle, closing bool, derive func(*turn.Queue, turn.Snapshot) (repo.JournalEntry, error)) (*mutation, error) {
	if s == nil || ctx == nil || h == nil || h.owner != s {
		return nil, domainlifecycle.Invalid
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if s.handles[h.fixed.OperationID] != h {
		return nil, domainlifecycle.Mismatch
	}
	// Refused ahead of any closure: an Enqueue here would reserve and Send the
	// turn past its check, and a Cancel would settle what its consumer holds.
	if h.staged != nil {
		if s.unknown {
			return nil, domainlifecycle.Unsettled
		}
		return nil, turn.Transition
	}
	// A terminal turn has nothing left to close. Its late cancellation must
	// not fence the next turn's writer. An in-flight close is still pending.
	if closing && h.closed && !s.unknown {
		if view, err := s.queue.Snapshot(h.fixed.Identity()); err == nil && view.HasResult {
			return nil, turn.Transition
		}
	}
	if h.observing && ctx.Value(observationKey{}) != h {
		if closing {
			h.closed = true
			s.unknown = true
			return nil, domainlifecycle.Unsettled
		}
		return nil, domainlifecycle.Busy
	}
	if closing && s.pending != nil && ctx.Value(rereadKey{}) != h {
		h.closed = true
		s.unknown = true
		// Pointer plus monotonic closure invalidates the exact candidate even at
		// counter saturation. No late success may publish it or re-open the route.
		return nil, domainlifecycle.Unsettled
	}
	if err := s.settlementAvailable(ctx); err != nil {
		return nil, err
	}
	before, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil {
		return nil, err
	}
	candidate := s.queue.Clone()
	entry, err := derive(candidate, before)
	if err != nil {
		return nil, err
	}
	if h.replaced && entry.Kind == journal.Enqueue {
		return nil, turn.Transition
	}
	if s.frozen && !entry.Kind.Settles() {
		return nil, domainlifecycle.Frozen
	}
	if closing {
		h.closed = true
	}
	return s.begin(candidate, h, entry), nil
}

func (s *Capability) begin(q *turn.Queue, h *handle, entry repo.JournalEntry) *mutation {
	s.fence++ // available checks exhaustion before any candidate/IO
	m := &mutation{candidate: q, handle: h, fence: s.fence, entry: entry}
	s.pending = m
	return m
}

func (s *Capability) available(ctx context.Context) error {
	if err := s.settlementAvailable(ctx); err != nil {
		return err
	}
	if s.frozen {
		return domainlifecycle.Frozen
	}
	return nil
}

func (s *Capability) settlementAvailable(ctx context.Context) error {
	if ctx.Err() != nil {
		return domainlifecycle.Cancelled
	}
	if s.unknown || s.revision == math.MaxUint64 || s.fence == math.MaxUint64 {
		s.unknown = true
		return domainlifecycle.Unsettled
	}
	if s.pending != nil || s.retiring {
		return domainlifecycle.Busy
	}
	if s.retired != nil {
		return domainlifecycle.Frozen
	}
	return nil
}

// commit checks the same pending object, route, fence and revision BOTH before
// and after unlocked journal IO. A cancelled/late/mismatched reply never commits
// live positive state. A successful effect-intent commit stays pending until its
// separate effect settlement has also been durably acknowledged.
// Bare read withdrawal likewise retains its writer through the required ACK.
func (s *Capability) commit(ctx context.Context, m *mutation, publish bool) error {
	s.deps.Gate.Lock()
	if err := s.current(ctx, m); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	if m.retained != nil {
		if (m.entry.Kind != journal.Finish && m.entry.Kind != journal.SendSettled) || !m.entry.After.HasResult || m.entry.After.Result != m.retained.Result || m.entry.Binding != m.retained.Binding {
			s.unknown = true
			s.deps.Gate.Unlock()
			return domainlifecycle.Unsettled
		}
		m.entry.ResultPublication = m.retained.Publication
	}
	at := s.revision
	write := repo.JournalWrite{Scope: s.scope, PreviousRevision: at, Revision: at + 1, Entry: m.entry}
	if m.undoes {
		write.PreviousRevision, write.Revision = at-1, at
	}
	s.deps.Gate.Unlock()
	receipt, err := s.deps.Journal.Commit(ctx, write)
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if currentErr := s.current(ctx, m); currentErr != nil {
		return currentErr
	}
	if err != nil || receipt == nil || receipt.Write != write || s.revision != at {
		s.unknown = true
		return domainlifecycle.Unsettled
	}
	s.revision, s.queue = write.Revision, m.candidate
	if s.revision == math.MaxUint64 || s.fence == math.MaxUint64 {
		s.unknown = true
		return domainlifecycle.Unsettled
	}
	if publish {
		switch m.entry.Kind {
		case journal.Enqueue:
			m.handle.unqueued = nil
		case journal.Finish, journal.SendSettled:
			if m.retained != nil {
				copy := *m.retained
				m.handle.retained = &copy
			}
		case journal.Cancel:
			if m.readWithdrawal {
				return s.stageReadWithdrawalACK(m)
			}
			if m.undoes {
				// Nothing will start it, as if its queueing had been refused.
				m.handle.unqueued, m.handle.prompt = domainlifecycle.Unavailable, ""
			}
			if m.frames != nil {
				m.handle.prompt, m.handle.frames = "", m.frames
			}
			// A withdrawn promotion publishes its handle as the cancelled turn it is.
			if m.promotion != nil {
				m.publishPromotion()
			}
		case journal.PromoteConversation:
			m.publishPromotion()
		case journal.Admit:
			s.handles[m.handle.fixed.OperationID] = m.handle
			if c := m.handle.conversation; c != nil {
				// A latest turn that c does not follow was never queued.
				if c.previous != nil && c.root.latest != c.previous {
					c.root.latest.handle.replaced = true
				}
				c.root.latest = c
			}
		case journal.Prepared, journal.Accept:
			if c := m.handle.conversation; c != nil {
				if cid := m.entry.After.Binding.Document.ConversationID; cid != "" {
					c.providerID = cid
					s.providerOwners[cid] = m.handle.fixed
				}
			}
		case journal.Acknowledge:
			if m.handle.ackRevision == 0 {
				m.handle.ackRevision = write.Revision
			}
		case journal.Settle:
			if m.handle.settledRevision == 0 {
				m.handle.quiescence, m.handle.settledRevision = m.entry.Quiescence, write.Revision
			}
		case journal.Release:
			m.handle.releasedRevision = write.Revision
		}
		s.pending = nil
	}
	return nil
}

func (s *Capability) current(ctx context.Context, m *mutation) error {
	if ctx.Err() != nil {
		s.unknown = true
		return domainlifecycle.Cancelled
	}
	// Admission alone starts with an empty slot. Every later write must
	// still own the original handle, even after an unlocked call.
	want := m.handle
	if m.entry.Kind == journal.Admit {
		want = nil
	}
	if s.unknown || s.pending != m || s.fence != m.fence || s.revision == math.MaxUint64 ||
		m.handle.owner != s || m.handle.fixed != m.entry.Binding || s.handles[m.entry.Binding.OperationID] != want {
		s.unknown = true
		return domainlifecycle.Unsettled
	}
	return nil
}

func (s *Capability) fail(m *mutation) error {
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if s.pending == m {
		s.unknown = true
	}
	return domainlifecycle.Unsettled
}

func (s *Capability) effectCurrent(ctx context.Context, m *mutation) error {
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	return s.current(ctx, m)
}

// This is not a public arbitrary-effect callback. Only the two narrow browser
// methods above can settle their own already committed intent.
func (s *Capability) settle(ctx context.Context, m *mutation, derive func(*turn.Queue, turn.Snapshot) (repo.JournalEntry, error)) error {
	s.deps.Gate.Lock()
	if err := s.current(ctx, m); err != nil {
		s.deps.Gate.Unlock()
		return err
	}
	candidate := s.queue.Clone()
	entry, err := derive(candidate, m.entry.After)
	if err != nil {
		s.unknown = true
		s.deps.Gate.Unlock()
		return domainlifecycle.Unsettled
	}
	m.candidate, m.entry = candidate, entry
	if entry.Closed {
		m.handle.closed = true
	}
	s.deps.Gate.Unlock()
	return s.commit(ctx, m, true)
}
