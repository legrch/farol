package conversation

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// Close removes a task and frees its place. An unknown outcome does not hold it:
// the owner may close it, as today.
func (r Registry) Close(id string) (Registry, error) {
	i := r.find(id)
	if i < 0 {
		return r, domain.ErrConversationMissing
	}
	entries := slices.Delete(slices.Clone(r.entries), i, i+1)
	return r.advance(Registry{
		revision: r.revision + 1,
		entries:  entries,
	})
}
