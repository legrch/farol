//go:build darwin || linux

package conversation

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/pkg/descriptor"
)

// SaveConversation replaces the record: a synced temporary file takes its name, and the
// directory is synced. The context is observed only before the work starts: a
// started write is finished, never abandoned.
func (r *Repo) SaveConversation(ctx context.Context, record conversation.Record) repoport.SavedConversationWrite {
	if ctx.Err() != nil || !record.Valid() {
		return repoport.SavedConversationRefused
	}
	records, err := r.changing()
	if err != nil {
		return unopened(err)
	}
	defer records.file.Close()
	// Anything else at the name is not replaced.
	var entry unix.Stat_t
	err = unix.Fstatat(records.descriptor(), name, &entry, unix.AT_SYMLINK_NOFOLLOW)
	if !errors.Is(err, unix.ENOENT) && (err != nil || !r.private(entry)) {
		return repoport.SavedConversationRefused
	}
	temporary, staged, err := r.stage(records, encode(record))
	if err != nil {
		return repoport.SavedConversationRefused
	}
	defer unix.Close(staged)
	if r.system.renameat(records.descriptor(), temporary, records.descriptor(), name) != nil {
		// Our own file still under the temporary name proves that nothing moved.
		if !r.discard(records, temporary, staged) {
			return repoport.SavedConversationUnproven
		}
		return repoport.SavedConversationRefused
	}
	return r.settle(records)
}

// stage writes the content to a temporary file of mode 0600 and syncs it. It
// returns the name and a descriptor of the file, which the caller closes. On a
// failure the file is removed; the record was never touched.
func (r *Repo) stage(records directory, content []byte) (string, int, error) {
	temporary, err := descriptor.Name("."+name+".", 16, ".tmp")
	if err != nil {
		return "", -1, err
	}
	fd, err := r.system.openat(records.descriptor(), temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return "", -1, err
	}
	// A second descriptor keeps the file known after the writing one is closed.
	staged, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		r.discard(records, temporary, fd)
		return "", -1, errors.Join(err, unix.Close(fd))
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
		r.discard(records, temporary, staged)
		return "", -1, errors.Join(err, unix.Close(staged))
	}
	return temporary, staged, nil
}

// discard removes the staged file if the temporary name still holds it, and says
// whether it did. An entry that is not ours is left.
func (r *Repo) discard(records directory, temporary string, staged int) bool {
	if _, ok := descriptor.Named(records.descriptor(), temporary, staged); !ok {
		return false
	}
	_ = r.system.unlinkat(records.descriptor(), temporary, 0)
	return true
}

// settle makes a changed directory durable. After the change, a failure here
// proves nothing either way.
func (r *Repo) settle(records directory) repoport.SavedConversationWrite {
	if r.system.sync(records.file) != nil || !records.current() {
		return repoport.SavedConversationUnproven
	}
	return repoport.SavedConversationWritten
}
