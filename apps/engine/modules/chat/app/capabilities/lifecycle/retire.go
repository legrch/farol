package lifecycle

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Retire freezes admission, records the turns that were never started, then
// checks the actual live registry. Busy or incomplete cleanup performs no
// retirement IO; the frozen owner can finish only its existing settlement. Once
// publication starts, every failed/late reply is sticky uncertainty and cannot
// be retried or replaced by a new incarnation.
func (s *Capability) Retire(ctx context.Context) (repoport.CleanRetirement, error) {
	if s == nil || ctx == nil {
		return nil, domain.ErrLifecycleInvalid
	}
	if err := s.settleNeverStarted(ctx); err != nil {
		return nil, err
	}
	s.deps.Gate.Lock()
	if err := s.settlementAvailable(ctx); err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	if s.revision >= math.MaxUint64-1 || s.fence >= math.MaxUint64-1 {
		s.unknown = true
		s.deps.Gate.Unlock()
		return nil, domain.ErrLifecycleUnsettled
	}
	if s.root.Device == 0 || s.root.Inode == 0 {
		s.deps.Gate.Unlock()
		return nil, domain.ErrLifecycleUnavailable
	}
	turns, err := s.retirementTurns()
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	write := journal.RetirementWrite{
		Scope:            s.scope,
		Root:             s.root,
		PreviousRevision: s.revision,
		Revision:         s.revision + 1,
		Turns:            turns,
	}
	retained := make([]retirementResult, 0, len(turns))
	for _, item := range turns {
		if item.ResultPublication != (journal.ResultPublication{}) {
			h := s.handles[item.Binding.OperationID]
			retained = append(retained, retirementResult{
				receipt: *h.retained,
				text:    h.output.Text(),
			})
		}
	}
	s.fence++
	fence := s.fence
	s.retiring = true
	s.deps.Gate.Unlock()

	// Durable bytes must still be readable at their exact physical publication
	// before a clean retirement can describe them. IO never holds the live gate;
	// the monotonic retiring state prevents new observation or result mutation.
	if err := s.verifyRetirementResults(ctx, retained); err != nil {
		s.deps.Gate.Lock()
		s.unknown = true
		s.deps.Gate.Unlock()
		return nil, domain.ErrLifecycleUnsettled
	}
	s.deps.Gate.Lock()
	current := ctx.Err() == nil && !s.unknown && s.retiring && s.pending == nil && s.fence == fence && s.revision == write.PreviousRevision
	if !current {
		s.unknown = true
	}
	s.deps.Gate.Unlock()
	if !current {
		return nil, domain.ErrLifecycleUnsettled
	}

	// The journal receives its own copy; a port cannot mutate the owner's proof.
	receipt, err := s.deps.Journal.RetireJournal(ctx, journal.CopyRetirement(write))
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil || s.unknown || !s.retiring || s.pending != nil || s.fence != fence || s.revision != write.PreviousRevision || err != nil || receipt == nil || !journal.SameRetirement(receipt.Write, write) || receipt.PublicationDigest == ([32]byte{}) {
		s.unknown = true
		return nil, domain.ErrLifecycleUnsettled
	}
	if write.Revision == math.MaxUint64 || fence == math.MaxUint64 {
		s.unknown = true
		return nil, domain.ErrLifecycleUnsettled
	}
	known := *receipt
	known.Write = journal.CopyRetirement(write)
	s.revision, s.retiring = write.Revision, false
	s.retired = &retirementProof{
		owner:   s,
		receipt: known,
	}
	return s.retired, nil
}

// settleNeverStarted freezes the owner and records as cancelled and acknowledged
// every conversation turn that nothing will start, so that its outcome is known:
// one whose creator was refused the queueing, one that no browser was given, and
// one still queued without a page, which the freeze keeps from getting one. A
// turn whose creator is still at it is left alone. Each step is one durable
// write, in operation ID order, and a write that is not confirmed leaves the
// owner unknown, so none is repeated.
func (s *Capability) settleNeverStarted(ctx context.Context) error {
	type never struct {
		h    *handle
		view turn.Snapshot
	}
	s.deps.Gate.Lock()
	s.frozen = true
	err := s.settlementAvailable(ctx)
	var turns []never
	for _, h := range s.handles {
		if err != nil {
			break
		}
		if h.conversation == nil || h.unqueued == domain.ErrLifecycleBusy {
			continue
		}
		var view turn.Snapshot
		view, err = s.queue.Snapshot(h.fixed.Identity())
		// Another writer can take the journal after the cancel commits. Only
		// the published snapshot can authorize resuming its missing ACK.
		resume := h.retirementCancel && view.Phase == turn.Cancelled && view.HasResult && !view.DeliveryAcknowledged
		if h.unqueued == nil && !resume && (view.Phase != turn.Pending || view.Reserved) {
			continue
		}
		turns = append(turns, never{h, view})
	}
	s.deps.Gate.Unlock()
	if err != nil {
		return err
	}
	slices.SortFunc(turns, func(a, b never) int { return strings.Compare(a.h.fixed.OperationID, b.h.fixed.OperationID) })
	for _, item := range turns {
		h, resultID := item.h, item.view.Result.ID
		if !item.view.HasResult {
			resultID = h.fixed.OperationID
			if err := h.cancelUnstarted(ctx); err != nil {
				return err
			}
		}
		// The turn never had a view, so no release follows.
		if !item.view.DeliveryAcknowledged {
			if _, err := h.transition(ctx, acknowledge(resultID)); err != nil {
				return err
			}
		}
	}
	return nil
}

type retirementResult struct {
	receipt repoport.RetainReceipt
	text    string
}

func (s *Capability) verifyRetirementResults(ctx context.Context, retained []retirementResult) error {
	if len(retained) == 0 {
		return nil
	}
	for _, item := range retained {
		expected := item.receipt
		if !expected.Publication.Valid() || expected.Publication.Root != s.root {
			return domain.ErrLifecycleMismatch
		}
		read, err := s.deps.Results.ReadResult(ctx, repoport.ReadResultParams{
			Binding:     expected.Binding,
			Result:      expected.Result,
			Publication: expected.Publication,
		})
		if err != nil || ctx.Err() != nil || read == nil || read.Binding != expected.Binding || read.Result != expected.Result || read.Conversation != expected.Conversation || len(read.Payload) != expected.Bytes || !read.Conversation.Valid(read.Result, read.Payload) {
			return domain.ErrLifecycleUnsettled
		}
		if expected.Conversation != (conversation.Retained{}) && string(read.Payload) != item.text {
			return domain.ErrLifecycleMismatch
		}
	}
	return nil
}

func (s *Capability) retirementTurns() ([]journal.RetirementTurn, error) {
	ids := make([]string, 0, len(s.handles))
	for id := range s.handles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]journal.RetirementTurn, 0, len(ids))
	for _, id := range ids {
		h := s.handles[id]
		if h.observing {
			return nil, domain.ErrLifecycleBusy
		}
		view, err := s.queue.Snapshot(h.fixed.Identity())
		item := journal.RetirementTurn{
			Binding:              h.fixed,
			Snapshot:             view,
			AcknowledgedRevision: h.ackRevision,
			SettledRevision:      h.settledRevision,
			ReleasedRevision:     h.releasedRevision,
			Quiescence:           h.quiescence,
		}
		if err != nil || !h.closed || !item.Settled() {
			return nil, domain.ErrLifecycleUnsettled
		}
		if h.retained != nil {
			item.ResultPublication = h.retained.Publication
			if item.ResultPublication != (journal.ResultPublication{}) && view.Result.Outcome == turn.Completed {
				metadata := h.retained.Conversation
				if h.conversation == nil || !metadata.Complete || metadata.ProviderConversationID != view.Binding.Document.ConversationID {
					return nil, domain.ErrLifecycleUnsettled
				}
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// Retirement can wait for an occupied writer. It ends a never-started turn
// with its terminal frame in the same publication.
func (h *handle) cancelUnstarted(ctx context.Context) error {
	s := h.owner
	var frames *stream.Buffer
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repoport.JournalEntry, error) {
		if before.Reserved || before.SendIntent {
			return repoport.JournalEntry{}, domain.ErrTurnTransition
		}
		after, err := q.Cancel(h.fixed.Identity(), h.fixed.OperationID)
		if err == nil {
			frames = h.frames.Clone()
			err = h.responses(frames).Failed(h.output, after.Result.Code)
		}
		if err == nil {
			h.closed, h.retirementCancel = true, true
		}
		return repoport.JournalEntry{
			Binding: h.fixed,
			Kind:    journal.Cancel,
			Before:  before,
			After:   after,
			Closed:  true,
		}, err
	})
	if err != nil {
		return err
	}
	m.frames = frames
	return s.commit(ctx, m, true)
}
