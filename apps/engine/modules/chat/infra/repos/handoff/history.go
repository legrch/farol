package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Validate the request before storage IO. The exact anchor is still compared
// with the fully qualified current head; well-formed values supply no authority.
func validHistoryAnchor(a repo.HistoryAnchor) bool {
	c := a.Consumption
	b := c.NextBinding
	for _, id := range []string{c.AttemptID, c.Next.ProfileID, c.Next.BackendGeneration,
		b.ProfileID, b.BackendGeneration, b.BuildID, b.HostLifetimeID, b.ChildLaunchID} {
		if !opaque.Valid(id) {
			return false
		}
	}
	return a.HeadDigest != ([32]byte{}) && c.PreviousHostDrainConfirmed &&
		c.Next == (journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}) &&
		b.ParentRoot.Device != 0 && b.ParentRoot.Inode != 0 && b.ChatRoot.Inode != 0 &&
		b.ChatRoot.Device == b.ParentRoot.Device && b.ChatRoot.OwnerUID == b.ParentRoot.OwnerUID &&
		b.ChatRoot != b.ParentRoot
}

func (r *Repository) historyInput(ctx context.Context, a repo.HistoryAnchor, ownerID string) error {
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
func (s *owner) historyScan(ctx context.Context, a repo.HistoryAnchor, ownerID string, selectTurn func(repo.HistoryMatch, uint32)) (uint32, error) {
	if err := s.check(ctx); err != nil {
		return 0, err
	}
	keys := make(map[repo.HistoryKey]struct{})
	var total uint32
	head, _, _, err := s.scanEach(ctx, func(r handoff.Record) error {
		if r.Stage != handoff.Consumed {
			return nil
		}
		for _, v := range r.Receipt.Write.Turns {
			if v.Snapshot.Result.Outcome != turn.Completed {
				continue
			}
			key := repo.HistoryKey{BackendGeneration: v.Binding.BackendGeneration, OperationID: v.Binding.OperationID}
			if _, duplicate := keys[key]; duplicate || len(keys) >= journal.MaxRetainedResults {
				return s.uncertain()
			}
			keys[key] = struct{}{}
			if v.Binding.OwnerID == ownerID {
				selectTurn(repo.HistoryMatch{Anchor: a, Origin: r.Publication,
					PreviousRevision: r.Receipt.Write.PreviousRevision, Turn: v}, total)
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

// HistoryPage returns independent value projections in immutable consumed-chain
// order, then the operation order already required by Record.Validate.
func (r *Repository) HistoryPage(ctx context.Context, a repo.HistoryAnchor, ownerID string, offset uint32) (*repo.HistoryPage, error) {
	if err := r.historyInput(ctx, a, ownerID); err != nil {
		return nil, err
	}
	if offset > journal.MaxRetainedResults {
		return nil, fail(Refused, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	page := &repo.HistoryPage{Anchor: a, Offset: offset, Entries: make([]repo.HistoryMatch, 0, repo.HistoryPageSize)}
	total, err := s.historyScan(ctx, a, ownerID, func(m repo.HistoryMatch, index uint32) {
		if index >= offset && len(page.Entries) < repo.HistoryPageSize {
			page.Entries = append(page.Entries, m)
		}
	})
	if err != nil {
		return nil, err
	}
	if offset > total {
		return nil, fail(Refused, false)
	}
	page.Total = total
	return page, nil
}

// HistoryFind must validate even records after a match, and the exact current
// anchor, before returning it. A missing owner/key pair returns nil,nil.
func (r *Repository) HistoryFind(ctx context.Context, a repo.HistoryAnchor, ownerID string, key repo.HistoryKey) (*repo.HistoryMatch, error) {
	if err := r.historyInput(ctx, a, ownerID); err != nil {
		return nil, err
	}
	if !opaque.Valid(key.BackendGeneration) || !opaque.Valid(key.OperationID) {
		return nil, fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	var match *repo.HistoryMatch
	_, err := s.historyScan(ctx, a, ownerID, func(m repo.HistoryMatch, _ uint32) {
		if m.Turn.Binding.BackendGeneration == key.BackendGeneration && m.Turn.Binding.OperationID == key.OperationID {
			match = &m
		}
	})
	if err != nil {
		return nil, err
	}
	return match, nil
}

// HistoryTail selects history only, never a live provider tail or Send authority.
// The existing scan validates the full chain and exact current anchor before
// exposing even a missing match. Empty/later unrelated cycles preserve the last
// matching ancestor; release revisions are local to that ancestor's journal.
func (r *Repository) HistoryTail(ctx context.Context, a repo.HistoryAnchor, ownerID, conversationID string) (*repo.HistoryMatch, error) {
	if err := r.historyInput(ctx, a, ownerID); err != nil {
		return nil, err
	}
	if !opaque.Valid(conversationID) {
		return nil, fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	var match *repo.HistoryMatch
	ambiguous := false
	_, err := s.historyScan(ctx, a, ownerID, func(m repo.HistoryMatch, _ uint32) {
		if m.Turn.Snapshot.Binding.Document.ConversationID != conversationID {
			return
		}
		if match == nil || m.Origin != match.Origin {
			match = &m
			return
		}
		// Record.Validate already rejects conflicting revision/turn evidence.
		// Keep selection itself closed if equal releases ever reach this seam.
		if m.Turn.ReleasedRevision == match.Turn.ReleasedRevision {
			ambiguous = true
		} else if m.Turn.ReleasedRevision > match.Turn.ReleasedRevision {
			match = &m
		}
	})
	if err != nil {
		return nil, err
	}
	if ambiguous {
		return nil, fail(Refused, false)
	}
	return match, nil
}
