//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"os"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// Load returns the saved record, or nil when there is none. It creates the
// directory and changes nothing else: a file it cannot use stays as it is.
func (r *Repository) Load(ctx context.Context) (*conversation.Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	records, err := r.directory()
	if err != nil {
		return nil, err
	}
	defer records.file.Close()
	// A pipe at the name is not waited for.
	fd, err := r.system.openat(records.descriptor(), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, nil
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.EACCES):
		return nil, repo.ErrSavedConversationUnsafe
	case err != nil:
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	entry, err := descriptor.Stat(fd)
	if err != nil {
		return nil, err
	}
	if !r.private(entry) {
		return nil, repo.ErrSavedConversationUnsafe
	}
	content, err := limit.Read(file, maximum)
	if errors.Is(err, limit.ErrTooLarge) {
		return nil, repo.ErrSavedConversationCorrupt
	}
	if err != nil {
		return nil, err
	}
	record, ok := decode(content)
	if !ok {
		return nil, repo.ErrSavedConversationCorrupt
	}
	return &record, nil
}
