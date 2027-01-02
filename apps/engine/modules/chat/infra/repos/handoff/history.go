package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Validate the request before storage IO. The exact anchor is still compared
// with the fully qualified current head; well-formed values supply no authority.
func validHistoryAnchor(a repoport.HistoryAnchor) bool {
	c := a.Consumption
	b := c.NextBinding
	for _, id := range []string{c.AttemptID, c.Next.ProfileID, c.Next.BackendGeneration,
		b.ProfileID, b.BackendGeneration, b.BuildID, b.HostLifetimeID, b.ChildLaunchID} {
		if !opaque.Valid(id) {
			return false
		}
	}
	return a.HeadDigest != ([32]byte{}) && c.PreviousHostDrainConfirmed &&
		c.Next == (journal.Scope{
			ProfileID:         b.ProfileID,
			BackendGeneration: b.BackendGeneration,
		}) &&
		b.ParentRoot.Device != 0 && b.ParentRoot.Inode != 0 && b.ChatRoot.Inode != 0 &&
		b.ChatRoot.Device == b.ParentRoot.Device && b.ChatRoot.OwnerUID == b.ParentRoot.OwnerUID &&
		b.ChatRoot != b.ParentRoot
}

func (r *Repo) historyInput(ctx context.Context, a repoport.HistoryAnchor, ownerID string) error {
	if r == nil || r.owner == nil || ctx == nil || !validHistoryAnchor(a) || !opaque.Valid(ownerID) {
		return fail(Invalid, false)
	}
	b, roots := a.Consumption.NextBinding, r.owner.roots
	if b.ProfileID != roots.ProfileID || b.ParentRoot != roots.Parent.Identity || b.ChatRoot != roots.Chat.Identity {
		return fail(Refused, false)
	}
	return nil
}

// historyScan runs under the repository IO mutex and retains only bounded key
// projections in addition to the scanner's replay projections and one receipt.
// Record.Validate already closes completed versus never-dispatched evidence.
// Selection adds no weaker completion policy and reads no result payload file.
func (s *holder) historyScan(ctx context.Context, a repoport.HistoryAnchor, ownerID string, selectTurn func(repoport.HistoryMatch, uint32)) (uint32, error) {
	if err := s.check(ctx); err != nil {
		return 0, err
	}
	keys := make(map[handoff.HistoryKey]struct{})
	var total uint32
	head, _, _, err := s.scanEach(ctx, func(r handoff.Record) error {
		if r.Stage != handoff.Consumed {
			return nil
		}
		for _, v := range r.Receipt.Write.Turns {
			if v.Snapshot.Result.Outcome != turn.Completed {
				continue
			}
			key := handoff.HistoryKey{
				BackendGeneration: v.Binding.BackendGeneration,
				OperationID:       v.Binding.OperationID,
			}
			if _, duplicate := keys[key]; duplicate || len(keys) >= journal.MaxRetainedResults {
				return s.uncertain()
			}
			keys[key] = struct{}{}
			if v.Binding.OwnerID == ownerID {
				selectTurn(repoport.HistoryMatch{
					Anchor:           a,
					Origin:           r.Publication,
					PreviousRevision: r.Receipt.Write.PreviousRevision,
					Turn:             v,
				}, total)
				total++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if ctx.Err() != nil {
		return 0, s.uncertain()
	}
	if head.Record == nil || head.Digest != a.HeadDigest || head.Record.Stage != handoff.Consumed ||
		head.Record.Consumption == nil || *head.Record.Consumption != a.Consumption {
		return 0, fail(Refused, false)
	}
	return total, nil
}

// ReadHistoryPage returns independent value projections in immutable consumed-chain
// order, then the operation order already required by Record.Validate.
func (r *Repo) ReadHistoryPage(ctx context.Context, p repoport.ReadHistoryPageParams) (*repoport.HistoryPage, error) {
	if err := r.historyInput(ctx, p.Anchor, p.OwnerID); err != nil {
		return nil, err
	}
	if p.Offset > journal.MaxRetainedResults {
		return nil, fail(Refused, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	page := &repoport.HistoryPage{
		Anchor:  p.Anchor,
		Offset:  p.Offset,
		Entries: make([]repoport.HistoryMatch, 0, repoport.HistoryPageSize),
	}
	total, err := s.historyScan(ctx, p.Anchor, p.OwnerID, func(m repoport.HistoryMatch, index uint32) {
		if index >= p.Offset && len(page.Entries) < repoport.HistoryPageSize {
			page.Entries = append(page.Entries, m)
		}
	})
	if err != nil {
		return nil, err
	}
	if p.Offset > total {
		return nil, fail(Refused, false)
	}
	page.Total = total
	return page, nil
}

// FindHistory must validate even records after a match, and the exact current
// anchor, before returning it. A missing owner/key pair returns nil,nil.
func (r *Repo) FindHistory(ctx context.Context, p repoport.FindHistoryParams) (*repoport.HistoryMatch, error) {
	if err := r.historyInput(ctx, p.Anchor, p.OwnerID); err != nil {
		return nil, err
	}
	if !opaque.Valid(p.Key.BackendGeneration) || !opaque.Valid(p.Key.OperationID) {
		return nil, fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	var match *repoport.HistoryMatch
	_, err := s.historyScan(ctx, p.Anchor, p.OwnerID, func(m repoport.HistoryMatch, _ uint32) {
		if m.Turn.Binding.BackendGeneration == p.Key.BackendGeneration && m.Turn.Binding.OperationID == p.Key.OperationID {
			match = &m
		}
	})
	if err != nil {
		return nil, err
	}
	return match, nil
}
