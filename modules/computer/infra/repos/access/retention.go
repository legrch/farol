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
//   - No durable record grants through a participant ID outside this snapshot.
//     The stop ledger, the continuity journal and the connection-check journal
//     carry no participant identity. A mutation record and a chat TurnBinding
//     (modules/chat/app/port/turn.go:18, persisted by the chat lifecycle codec)
//     do carry one, but only as binding data that is compared with the live
//     caller (boot/readintent.go:121,165; mutation/service.go:87) and is never
//     read back to mint authority: the only object that authorizes a read is the
//     in-memory capturedReadIntent that Admit builds in this lifetime
//     (boot/computeringress.go:284-299), and a restart never rebuilds it from the
//     journal. Authorization asks the Store for the live participant
//     (boot/readintent.go:125,168; workspace/service.go:84), and an expired grant
//     is refused before that (execution/lease.go:31-33 through
//     authority/lifetime.go:71-74, and authorize.go:18). A pruned participant has been expired
//     for 7 days, so it is refused exactly as it was, whether the stored flag was
//     revoked or not. An unresolved turn therefore needs no exclusion. The access
//     Revision is an in-lifetime compare-and-swap token (see Retain), never a
//     stored binding.
//   - A pruned ID can be admitted again only by presenting that same ID. The
//     connector and chat mint fresh IDs, so this guard is time-bounded too.
//   - Readability. Every build from 0.5.29 on reads a snapshot of any count up to
//     16 MiB (state.go maxReadStateBytes, identical in v0.5.29 and v0.5.30); the
//     older 0.5.24 reader refuses more than 256 participants or 1 MiB. Retain
//     writes with the Store's own bounds whenever the previous snapshot met them,
//     and only a snapshot that already exceeded them (so 0.5.24 could not read it
//     before) is rewritten without those two bounds, always smaller than before
//     and under 16 MiB, so the prune makes progress instead of being refused.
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

// Retention reports one pass: Eligible participants were dead, Dropped were
// removed. Eligible > Dropped means work was left undone, either held back by
// unresolved custody or refused by the write; a later start retries.
type Retention struct{ Eligible, Dropped int }

// encodeRetained encodes a prune. It prefers the writer's own bounds; only when
// the previous snapshot already exceeded the 0.5.24 bounds does it accept the
// read bound alone (a prune never grows the snapshot, and decodeState still
// validates the result in commit).
func encodeRetained(b Binding, previous, next state) ([]byte, error) {
	raw, err := encodeNextState(b, previous, next)
	if err == nil {
		return raw, nil
	}
	before, e := marshalDocument(stateDocument(b, previous))
	if e != nil || len(previous.Participants) <= maxParticipants && len(before) <= maxStateBytes {
		return nil, err
	}
	return marshalDocument(stateDocument(b, next))
}

// Retain prunes dead participant subtrees through the Store's own protected
// commit, so the bytes keep the existing schema and the revision advances by
// exactly one.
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
// and the result shows Eligible > Dropped. Only an unusable Store returns an
// error.
func (s *Store) Retain(ctx context.Context) (Retention, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return Retention{}, err
	}
	now, err := s.now()
	if err != nil {
		return Retention{}, err
	}
	drop := prunable(s.current, now)
	out := Retention{Eligible: len(drop)}
	if len(drop) == 0 || s.journalPresent && s.journal.Unresolved() || s.stopPresent && s.stops.Pending() {
		return out, nil
	}
	n, err := s.nextState(s.current.Revision)
	if err != nil {
		return out, err
	}
	for id := range drop {
		delete(n.Participants, id)
	}
	if err = s.commitEncoded(ctx, n, nil, encodeRetained); err != nil {
		if s.poisoned || ctx.Err() != nil {
			return out, err
		}
		return out, nil
	}
	out.Dropped = len(drop)
	return out, nil
}
