package access

import (
	"context"
	"time"
)

// Participant retention (doc 39, approved 2026-11-27). A participant is a
// durable record of a grant that only reads and revokes ever touch; once its
// grant expired it can never authorize anything again, yet the 256-participant
// write bound would make Admit and Delegate refuse forever. Retain drops whole
// dead subtrees so the bound measures live participants, not history.
//
//   - Age is Grant.ExpiresAt. No revocation time is stored, and the snapshot
//     format does not change, so a subtree is dead only when its newest member
//     expired more than retentionAge ago. A revoked member with a later expiry
//     stays at least until then.
//   - A pass starts only above retentionFloor participants, so a small store is
//     never rewritten, and takes every eligible subtree at once.
//   - Only whole subtrees go: a child without its parent refuses the snapshot.
//   - Nothing durable names a participant outside this snapshot. The stop
//     ledger, the continuity journal and the connection-check journal carry no
//     participant identity; a mutation record carries one only as binding data
//     that readers compare with the live caller. Every authority path asks
//     WithSnapshot, which already treats a revoked participant as absent, so a
//     pruned one is observed exactly as a revoked one. The access Revision is an
//     in-lifetime compare-and-swap token (see Retain), never a stored binding.
//   - A pruned ID can be admitted again only by presenting that same ID. The
//     connector and chat mint fresh IDs, so this guard is time-bounded too.
const (
	retentionAge   = 7 * 24 * time.Hour
	retentionFloor = 128
)

// subtreeRoot is the topmost ancestor of id, or "" when the parent chain is
// broken or cyclic; a decoded snapshot has neither, so such a chain is kept.
func subtreeRoot(s state, id string) string {
	seen := map[string]bool{id: true}
	for top := id; ; {
		parent := s.Participants[top].Value.ParentParticipantID
		if parent == "" {
			return top
		}
		if _, ok := s.Participants[parent]; !ok || seen[parent] {
			return ""
		}
		seen[parent] = true
		top = parent
	}
}

// prunable names every participant in a dead subtree: all members expired
// before the cutoff. It reads only the state and the clock and never reaches a
// live or recently expired participant, whatever its revoked flag.
func prunable(s state, now time.Time) map[string]bool {
	if len(s.Participants) <= retentionFloor {
		return nil
	}
	cutoff := now.Add(-retentionAge)
	tops := make(map[string]string, len(s.Participants))
	keep := map[string]bool{}
	for id, p := range s.Participants {
		top := subtreeRoot(s, id)
		tops[id] = top
		if top == "" || !p.Value.Grant.ExpiresAt.Before(cutoff) {
			keep[top] = true
		}
	}
	out := map[string]bool{}
	for id, top := range tops {
		if top != "" && !keep[top] {
			out[id] = true
		}
	}
	return out
}

// Retain prunes dead participant subtrees through the Store's own protected
// commit, so the bytes keep the existing schema and the revision advances by
// exactly one. It returns how many participants it dropped.
//
// It is meant for startup, before any publish or admission of the lifetime: the
// revision is a compare-and-swap token used only inside one lifetime (the
// publish-then-admit chain reads Status afresh and expects revision+1; the
// desktop holds its receipt in memory), and the continuity withdrawal
// acknowledgement that embeds a revision is journaled but never recomputed.
// Retain does nothing while an original continuity transition or Stop is
// unresolved, so custody that is still in flight keeps its exact state.
//
// A refused write that published nothing is fail-open: the participants stay
// and a later start retries. Only an unusable Store returns an error.
func (s *Store) Retain(ctx context.Context) (int, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return 0, err
	}
	if s.journalPresent && s.journal.Unresolved() || s.stopPresent && s.stops.Pending() {
		return 0, nil
	}
	now, err := s.now()
	if err != nil {
		return 0, err
	}
	drop := prunable(s.current, now)
	if len(drop) == 0 {
		return 0, nil
	}
	n, err := s.nextState(s.current.Revision)
	if err != nil {
		return 0, err
	}
	for id := range drop {
		delete(n.Participants, id)
	}
	if err = s.commit(ctx, n); err != nil {
		if s.poisoned || ctx.Err() != nil {
			return 0, err
		}
		return 0, nil
	}
	return len(drop), nil
}
