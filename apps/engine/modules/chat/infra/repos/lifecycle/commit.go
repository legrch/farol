package lifecycle

import (
	"context"
	"crypto/sha256"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// CommitJournal never replays a known or uncertain write. Scope, revision, canonical
// metadata and exact queue semantics are checked before native publication.
func (r *Repo) CommitJournal(ctx context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	if r == nil || r.owner == nil || ctx == nil {
		return nil, failure(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkContext(ctx); err != nil {
		return nil, err
	}
	if !s.opened {
		return nil, s.reject(Refused, false)
	}
	visible, err := s.disk.read(s.limits.Bytes)
	if err != nil {
		return nil, s.storageFailure(err)
	}
	if sha256.Sum256(visible) != s.digest {
		return nil, s.reject(Unavailable, false)
	}
	candidate := s.current
	kept := s.current.Writes
	if undoes(kept, w) {
		kept = kept[:len(kept)-1]
	}
	candidate.Writes = append(append([]repoport.JournalWrite(nil), kept...), w)
	raw, err := encode(candidate, s.limits)
	if err != nil {
		return nil, s.reject(Refused, false)
	}
	if ctx.Err() != nil {
		return nil, s.reject(Cancelled, false)
	}
	if err = s.disk.replace(ctx, raw, s.digest, s.limits.Bytes); err != nil {
		return nil, s.storageFailure(err)
	}
	visible, err = s.disk.read(s.limits.Bytes)
	if err != nil || sha256.Sum256(visible) != sha256.Sum256(raw) || ctx.Err() != nil {
		return nil, s.reject(Unknown, true)
	}
	s.current, s.digest = candidate, sha256.Sum256(raw)
	return &repoport.JournalReceipt{Write: w}, nil
}
