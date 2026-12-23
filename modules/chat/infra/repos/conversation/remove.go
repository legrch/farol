//go:build darwin || linux

package conversation

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"golang.org/x/sys/unix"
)

// Clear removes a private record file; anything else at the name is left.
func (r *Repository) Clear(ctx context.Context) repo.SavedConversationWrite {
	if ctx.Err() != nil {
		return repo.SavedConversationRefused
	}
	records, err := r.directory()
	if err != nil {
		return repo.SavedConversationRefused
	}
	defer records.file.Close()
	var entry unix.Stat_t
	err = unix.Fstatat(records.descriptor(), name, &entry, unix.AT_SYMLINK_NOFOLLOW)
	switch {
	case errors.Is(err, unix.ENOENT):
		return repo.SavedConversationWritten
	case err != nil || !r.private(entry):
		return repo.SavedConversationRefused
	}
	if err := r.system.unlinkat(records.descriptor(), name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		// The same entry still at the name proves that nothing was removed.
		var left unix.Stat_t
		if unix.Fstatat(records.descriptor(), name, &left, unix.AT_SYMLINK_NOFOLLOW) != nil || left.Ino != entry.Ino {
			return repo.SavedConversationUnproven
		}
		return repo.SavedConversationRefused
	}
	return r.settle(records)
}
