package access

import (
	"context"
	"time"
)

// Participant retention (doc 39, approved 2026-11-27). A revoked participant is
// a durable record that only reads and revokes ever touch, yet the
// 256-participant write bound makes Admit and Delegate refuse once the store
// holds that many. Retain drops whole revoked subtrees so the bound measures
// live participants, not history.
//
//   - Only revoked participants are pruned, and only when every member of the
//     subtree is revoked. An expired participant that was never revoked is kept:
//     the execution service reissues a task grant from the current approval
//     (execution/service.go:58-75,133-157), so expiry alone is not final and
//     such a participant can come back.
//   - Age is Grant.ExpiresAt, because no revocation time is stored and the
//     snapshot format does not change. A subtree is old enough when its newest
//     member expired more than retentionAge ago. A revoked participant with a
//     later expiry stays until then, so none is dropped within 7 days of its
//     grant ending.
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
//     (boot/readintent.go:125,168; workspace/service.go:84), and
//     Store.WithSnapshot already reports a revoked participant as absent
//     (store.go:169), so a pruned one is refused exactly as it was. An
//     unresolved turn therefore needs no exclusion. The access Revision is an
//     in-lifetime compare-and-swap token (see Retain), never a stored binding.
//   - A pruned ID can be admitted again only by presenting that same ID. The
//     connector and chat mint fresh IDs, so this guard is time-bounded too.
//   - Retain never writes a snapshot the normal writer would refuse. It encodes
//     with encodeNextState, so what it writes keeps every bound the other writers
//     keep (256 participants and 1 MiB when the previous snapshot met them, which
//     the 0.5.24 reader needs; builds from 0.5.29 on read any count up to 16 MiB).
//     When no prune fits, it skips and reports Eligible > Dropped.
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

// prunable names every participant in a dead subtree: all members revoked and
// expired before the cutoff. It reads only the state and the clock and never
// reaches a live, recently ended or unrevoked participant.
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
		if top == "" || !p.Revoked || !p.Value.Grant.ExpiresAt.Before(cutoff) {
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
// unresolved custody or because no write the normal writer accepts was possible
// (a result over its bounds, or a staging probe that failed); a later start
// retries.
type Retention struct{ Eligible, Dropped int }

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
// Retain is best effort. The commit path poisons the owner on a failure while
// staging the temporary snapshot, even though nothing was published, so Retain
// first stages and removes a probe file of the exact size. A failure there, a
// result the writer would refuse, or a refusal that published nothing leave the
// Store usable with Eligible > Dropped. Only an unusable Store (poisoned, or
// cancelled) returns an error.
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
	raw, err := encodeNextState(s.binding, s.current, n)
	if err != nil {
		return out, nil
	}
	if _, err = decodeState(s.binding, raw); err != nil {
		return out, nil
	}
	if s.disk.probe(raw) != nil {
		return out, nil
	}
	if err = s.commit(ctx, n); err != nil {
		if s.poisoned || ctx.Err() != nil {
			return out, err
		}
		return out, nil
	}
	out.Dropped = len(drop)
	return out, nil
}
