package lifecycle

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// FreezeAdmissionsCommand takes nothing: the freeze covers the whole owner.
type FreezeAdmissionsCommand struct{}

type FreezeAdmissionsResult struct{}

// FreezeAdmissions is monotonic. In-flight effects may finish their original
// settlement; existing turns may finish/cancel, ACK, settle and release. New
// admission, reservation and Send are refused before any IO. There is no thaw.
func (s *Service) FreezeAdmissions(ctx context.Context, _ FreezeAdmissionsCommand) (*FreezeAdmissionsResult, error) {
	if s == nil || ctx == nil {
		return nil, Invalid
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return nil, Cancelled
	}
	s.frozen = true
	if s.unknown {
		return nil, Unsettled
	}
	return &FreezeAdmissionsResult{}, nil
}

// RetireCommand takes nothing: the retirement covers the whole owner.
type RetireCommand struct{}

type RetireResult struct{ Retirement repo.CleanRetirement }

// Retire freezes admission, records the turns that were never started, then
// checks the actual live registry. Busy or incomplete cleanup performs no
// retirement IO; the frozen owner can finish only its existing settlement. Once
// publication starts, every failed/late reply is sticky uncertainty and cannot
// be retried or replaced by a new incarnation.
func (s *Service) Retire(ctx context.Context, _ RetireCommand) (*RetireResult, error) {
	if s == nil || ctx == nil {
		return nil, Invalid
	}
	journal, ok := s.deps.Journal.(repo.RetirementJournal)
	if !ok {
		return nil, Unavailable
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
		return nil, Unsettled
	}
	if s.root.Device == 0 || s.root.Inode == 0 {
		s.deps.Gate.Unlock()
		return nil, Unavailable
	}
	turns, err := s.retirementTurns()
	if err != nil {
		s.deps.Gate.Unlock()
		return nil, err
	}
	write := domainjournal.RetirementWrite{Scope: s.scope, Root: s.root, PreviousRevision: s.revision, Revision: s.revision + 1, Turns: turns}
	retained := make([]retirementResult, 0, len(turns))
	for _, item := range turns {
		if item.ResultPublication != (domainjournal.ResultPublication{}) {
			h := s.handles[item.Binding.OperationID]
			retained = append(retained, retirementResult{receipt: *h.retained, text: h.output.Text()})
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
		return nil, Unsettled
	}
	s.deps.Gate.Lock()
	current := ctx.Err() == nil && !s.unknown && s.retiring && s.pending == nil && s.fence == fence && s.revision == write.PreviousRevision
	if !current {
		s.unknown = true
	}
	s.deps.Gate.Unlock()
	if !current {
		return nil, Unsettled
	}

	// The journal receives its own copy; a port cannot mutate the owner's proof.
	receipt, err := journal.Retire(ctx, domainjournal.CopyRetirement(write))
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil || s.unknown || !s.retiring || s.pending != nil || s.fence != fence || s.revision != write.PreviousRevision || err != nil || receipt == nil || !domainjournal.SameRetirement(receipt.Write, write) || receipt.PublicationDigest == ([32]byte{}) {
		s.unknown = true
		return nil, Unsettled
	}
	if write.Revision == math.MaxUint64 || fence == math.MaxUint64 {
		s.unknown = true
		return nil, Unsettled
	}
	known := *receipt
	known.Write = domainjournal.CopyRetirement(write)
	s.revision, s.retiring = write.Revision, false
	s.retired = &retirementProof{owner: s, receipt: known}
	return &RetireResult{Retirement: s.retired}, nil
}

// settleNeverStarted freezes the owner and records as cancelled and acknowledged
// every conversation turn that nothing will start, so that its outcome is known:
// one whose creator was refused the queueing, one that no browser was given, and
// one still queued without a page, which the freeze keeps from getting one. A
// turn whose creator is still at it is left alone. Each step is one durable
// write, in operation ID order, and a write that is not confirmed leaves the
// owner unknown, so none is repeated.
func (s *Service) settleNeverStarted(ctx context.Context) error {
	type never struct {
		h    *Handle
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
		if h.conversation == nil || h.unqueued == Busy {
			continue
		}
		var view turn.Snapshot
		view, err = s.queue.Snapshot(identity(h.fixed))
		if h.unqueued == nil && (view.Phase != turn.Pending || view.Reserved) {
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
			// Not staged as a closing transition: one that meets another write
			// closes Chat, and this one can wait for a later retirement.
			// Whoever still reads this owner sees the turn end with its frame.
			var frames *stream.Buffer
			m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
				after, err := q.Cancel(identity(h.fixed), resultID)
				if err == nil {
					frames = h.frames.Clone()
					err = failureFrames(h, after.Result.Code, frames)
				}
				h.closed = h.closed || err == nil
				return repo.JournalEntry{Binding: h.fixed, Kind: "cancel", Before: before, After: after, Closed: true}, err
			})
			if err != nil {
				return err
			}
			m.frames = frames
			if err := s.commit(ctx, m, true); err != nil {
				return err
			}
		}
		// The turn never had a view, so no release follows.
		if !item.view.DeliveryAcknowledged {
			if _, err := s.transition(ctx, h, Change{Action: Acknowledge, ResultID: resultID}); err != nil {
				return err
			}
		}
	}
	return nil
}

type retirementResult struct {
	receipt storeport.RetainReceipt
	text    string
}

func (s *Service) verifyRetirementResults(ctx context.Context, retained []retirementResult) error {
	if len(retained) == 0 {
		return nil
	}
	store, ok := s.deps.Results.(storeport.DurableResults)
	if !ok {
		return Unavailable
	}
	for _, item := range retained {
		expected := item.receipt
		if !expected.Publication.Valid() || expected.Publication.Root != s.root {
			return Mismatch
		}
		read, err := store.Read(ctx, storeport.ResultRead{Binding: expected.Binding, Result: expected.Result, Publication: expected.Publication})
		if err != nil || ctx.Err() != nil || read == nil || read.Binding != expected.Binding || read.Result != expected.Result || read.Conversation != expected.Conversation || len(read.Payload) != expected.Bytes || !read.Conversation.Valid(read.Result, read.Payload) {
			return Unsettled
		}
		if expected.Conversation != (conversation.Retained{}) && string(read.Payload) != item.text {
			return Mismatch
		}
	}
	return nil
}

func (s *Service) retirementTurns() ([]domainjournal.RetirementTurn, error) {
	ids := make([]string, 0, len(s.handles))
	for id := range s.handles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]domainjournal.RetirementTurn, 0, len(ids))
	for _, id := range ids {
		h := s.handles[id]
		if h.observing {
			return nil, Busy
		}
		view, err := s.queue.Snapshot(identity(h.fixed))
		if err != nil || !h.closed || !view.HasResult || view.Phase == turn.Unknown || view.Result.Outcome == turn.UnknownOutcome || !view.DeliveryAcknowledged || !view.LifecycleSettled || view.OutstandingCallID != "" || h.unresolvedCallID != "" || h.ackRevision == 0 {
			return nil, Unsettled
		}
		if view.Reserved {
			if h.releasedRevision == 0 || h.settledRevision == 0 {
				return nil, Unsettled
			}
			if view.Bound {
				if !h.quiescence.Confirmed || h.quiescence.Binding != view.Binding || h.quiescence.ResultID != view.Result.ID || h.quiescence.Sequence <= view.LastSequence || h.disposal != (turn.DisposalEvidence{}) {
					return nil, Unsettled
				}
			} else if !h.disposal.Confirmed || h.disposal.Reservation != view.Reservation || h.disposal.ResultID != view.Result.ID || h.quiescence != (turn.QuiescenceEvidence{}) {
				return nil, Unsettled
			}
		} else if view.SendIntent || view.Result.Outcome != turn.CancelledOutcome || view.Result.Code != "NOT_DISPATCHED" || h.settledRevision != 0 || h.releasedRevision != 0 || h.quiescence != (turn.QuiescenceEvidence{}) || h.disposal != (turn.DisposalEvidence{}) {
			return nil, Unsettled
		}
		var publication domainjournal.ResultPublication
		if h.retained != nil {
			publication = h.retained.Publication
			if publication != (domainjournal.ResultPublication{}) && view.Result.Outcome == turn.Completed {
				metadata := h.retained.Conversation
				if h.conversation == nil || !metadata.Complete || metadata.ProviderConversationID != view.Binding.Document.ConversationID {
					return nil, Unsettled
				}
			}
		}
		out = append(out, domainjournal.RetirementTurn{Binding: h.fixed, Snapshot: view, AcknowledgedRevision: h.ackRevision, SettledRevision: h.settledRevision, ReleasedRevision: h.releasedRevision, Quiescence: h.quiescence, Disposal: h.disposal, ResultPublication: publication})
	}
	return out, nil
}

type retirementProof struct {
	owner   *Service
	receipt domainjournal.RetirementReceipt
}

var _ repo.CleanRetirement = (*retirementProof)(nil)

func (p *retirementProof) WithRetirement(ctx context.Context, inspect func(*domainjournal.RetirementReceipt) error) error {
	if p == nil || p.owner == nil || ctx == nil || inspect == nil {
		return Invalid
	}
	s := p.owner
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return Cancelled
	}
	if s.retired != p || s.unknown || s.retiring || s.pending != nil {
		return Unsettled
	}
	copy := p.receipt
	copy.Write = domainjournal.CopyRetirement(copy.Write)
	if err := inspect(&copy); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return Cancelled
	}
	return nil
}

// Retirer retires one fresh lifecycle owner for a closed-profile recovery: it
// builds the owner over the gate and journal and retires it at once.
type Retirer struct{}

// Retire returns New's error or the owner's retirement.
func (Retirer) Retire(ctx context.Context, scope domainjournal.Scope, gate domainowner.Gate, journal repo.Journal) (repo.CleanRetirement, error) {
	owner, err := New(ctx, scope, Dependencies{Gate: gate, Journal: journal})
	if err != nil {
		return nil, err
	}
	result, err := owner.Retire(ctx, RetireCommand{})
	if err != nil {
		return nil, err
	}
	return result.Retirement, nil
}

var _ capability.RecoveryRetirement = Retirer{}
