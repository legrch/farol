//go:build darwin || linux

package conversation

import (
	"context"
	"errors"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/pkg/descriptor"
)

// DeleteConversation removes a private record file; anything else at the name is left.
// Finding none is written too, once the directory is synced: an earlier removal
// may not have been made durable.
func (r *Repo) DeleteConversation(ctx context.Context) repoport.SavedConversationWrite {
	if ctx.Err() != nil {
		return repoport.SavedConversationRefused
	}
	records, err := r.changing()
	if err != nil {
		return unopened(err)
	}
	defer records.file.Close()
	// The record stays open over the removal, so that it can be told apart.
	fd, err := r.system.openat(records.descriptor(), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	switch {
	case errors.Is(err, unix.ENOENT):
		return r.settle(records)
	case err != nil:
		return repoport.SavedConversationRefused
	}
	defer unix.Close(fd)
	entry, err := descriptor.Stat(fd)
	if err != nil || !r.private(entry) {
		return repoport.SavedConversationRefused
	}
	if err := r.system.unlinkat(records.descriptor(), name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		// The same file still at the name proves that nothing was removed.
		if _, ok := descriptor.Named(records.descriptor(), name, fd); !ok {
			return repoport.SavedConversationUnproven
		}
		return repoport.SavedConversationRefused
	}
	return r.settle(records)
}
