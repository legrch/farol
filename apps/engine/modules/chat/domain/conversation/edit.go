package conversation

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// Rename sets a task's label, trimmed.
func (r Registry) Rename(id, label string) (Registry, error) {
	return r.change(id, func(e *entry) (uint64, error) {
		renamed := e.task
		renamed.Label = label
		renamed, err := renamed.normalized()
		if err != nil {
			return 0, err
		}
		if renamed == e.task {
			return 0, nil
		}
		e.task = renamed
		return 1, nil
	})
}

// Pin pins or unpins a task. A change puts the pinned tasks first and otherwise
// keeps their order.
func (r Registry) Pin(id string, pinned bool) (Registry, error) {
	i := r.find(id)
	if i < 0 {
		return r, domain.ErrConversationMissing
	}
	if r.entries[i].task.Pinned == pinned {
		return r, nil
	}
	entries := slices.Clone(r.entries)
	entries[i].task.Pinned = pinned
	slices.SortStableFunc(entries, func(a, b entry) int { return rank(a) - rank(b) })
	return r.advance(Registry{
		revision: r.revision + 1,
		entries:  entries,
	})
}

func rank(e entry) int {
	if e.task.Pinned {
		return 0
	}
	return 1
}
