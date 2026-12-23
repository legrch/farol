//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"os"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// Save replaces the record: a synced temporary file takes its name, and the
// directory is synced. The context is observed only before the work starts: a
// started write is finished, never abandoned.
func (r *Repository) Save(ctx context.Context, record conversation.Record) repo.SavedConversationWrite {
	if ctx.Err() != nil || !record.Valid() {
		return repo.SavedConversationRefused
	}
	records, err := r.directory()
	if err != nil {
		return repo.SavedConversationRefused
	}
	defer records.file.Close()
	// Anything else at the name is not replaced.
	var entry unix.Stat_t
	err = unix.Fstatat(records.descriptor(), name, &entry, unix.AT_SYMLINK_NOFOLLOW)
	if !errors.Is(err, unix.ENOENT) && (err != nil || !r.private(entry)) {
		return repo.SavedConversationRefused
	}
	temporary, err := r.stage(records, encode(record))
	if err != nil {
		return repo.SavedConversationRefused
	}
	if r.system.renameat(records.descriptor(), temporary, records.descriptor(), name) != nil {
		// The temporary file still under its name proves that nothing moved.
		if unix.Fstatat(records.descriptor(), temporary, &entry, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return repo.SavedConversationUnproven
		}
		_ = r.system.unlinkat(records.descriptor(), temporary, 0)
		return repo.SavedConversationRefused
	}
	return r.settle(records)
}

// stage writes the content to a temporary file of mode 0600 and syncs it. On a
// failure the file is removed; the record was never touched.
func (r *Repository) stage(records directory, content []byte) (string, error) {
	temporary, err := descriptor.Name("."+name+".", 16, ".tmp")
	if err != nil {
		return "", err
	}
	fd, err := r.system.openat(records.descriptor(), temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return "", err
	}
	file := os.NewFile(uintptr(fd), temporary)
	// The creation mode is subject to the umask; the file's mode is not.
	err = file.Chmod(0o600)
	if err == nil {
		_, err = r.system.write(file, content)
	}
	if err == nil {
		err = r.system.sync(file)
	}
	if err = errors.Join(err, r.system.close(file)); err != nil {
		_ = r.system.unlinkat(records.descriptor(), temporary, 0)
		return "", err
	}
	return temporary, nil
}

// settle makes a changed directory durable. After the change, a failure here
// proves nothing either way.
func (r *Repository) settle(records directory) repo.SavedConversationWrite {
	if r.system.sync(records.file) != nil || !records.current() {
		return repo.SavedConversationUnproven
	}
	return repo.SavedConversationWritten
}
