package session

import (
	"cmp"
	"os"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// expired are the checkpoints past the budget, newest kept first and equal
// times by the larger id. A protected one always stays and counts.
func expired(stored []storedCheckpoint, protected map[string]bool, maximum int) []storedCheckpoint {
	ordered := slices.Clone(stored)
	slices.SortStableFunc(ordered, func(a, b storedCheckpoint) int {
		return cmp.Or(cmp.Compare(b.envelope.CreatedAt, a.envelope.CreatedAt),
			cmp.Compare(b.envelope.CheckpointID, a.envelope.CheckpointID))
	})
	kept := 0
	unprotected := ordered[:0:0]
	for _, checkpoint := range ordered {
		if protected[checkpoint.envelope.CheckpointID] {
			kept++
		} else {
			unprotected = append(unprotected, checkpoint)
		}
	}
	return unprotected[min(len(unprotected), max(0, maximum-kept)):]
}

// prune removes checkpoints past retention, never the one just written, one a
// publication names or one the session points at.
func (s *Repo) prune(binding session.Binding, written string) error {
	protected := map[string]bool{written: true}
	publications, err := s.publications(binding)
	if err != nil {
		return err
	}
	for _, publication := range publications {
		protected[publication.Checkpoint.CheckpointID] = true
	}
	current, found, err := s.load(binding)
	if err != nil {
		return err
	}
	if found {
		if id := current.LastCheckpointID(); id != nil {
			protected[*id] = true
		}
		if o := current.Operation(); o != nil && o.CheckpointID != nil {
			protected[*o.CheckpointID] = true
		}
	}
	stored, err := s.checkpoints(binding)
	if err != nil {
		return err
	}
	removed := expired(stored, protected, s.limits.Retention)
	for _, checkpoint := range removed {
		if err := os.Remove(checkpoint.path); err != nil {
			return err
		}
	}
	if len(removed) == 0 {
		return nil
	}
	return s.disk.Sync(s.layout.Checkpoints(binding))
}
