package operation

import (
	"context"
	"errors"
	"io/fs"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/operation"
	"github.com/legrch/farol/pkg/descriptor"
)

// Save writes a temporary file beside the target, makes it durable, renames it
// over the target, syncs the directory and checks that its path still names it.
// The hold is verified between the
// write and the rename, after everything that takes time. A temporary file that
// a killed process left stays: no reader looks at it. It is nil only when the
// record is durable.
func (r *Repository) Save(ctx context.Context, journal operation.Journal, next operation.Record, hold repo.OperationHold) error {
	data, err := encode(next)
	if err != nil {
		return unsaved(err)
	}
	if !journal.Holds(next.ID, next.Kind) {
		return unsaved(errJournal)
	}
	held, name, err := r.hold(ctx, journal)
	if err != nil {
		return unsaved(err)
	}
	defer held.close()
	// Before anything is replaced, so that a failure here is a refusal.
	if err := r.link(journal); err != nil {
		return unsaved(err)
	}

	// Only an absent target or a private file of this user is replaced.
	target, err := held.stat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return unsaved(err)
	case !target.private:
		return unsaved(repo.ErrOperationUnsafe)
	}
	temporary, err := descriptor.Name("."+name+".", 16, ".tmp")
	if err != nil {
		return unsaved(err)
	}
	created, err := held.create(temporary)
	if err != nil {
		return unsaved(err)
	}
	// After the rename there is nothing under this name, and a failure to remove
	// leaves only a stray file.
	defer held.remove(temporary)
	written, err := fill(held, created, temporary, data)
	if err != nil {
		return unsaved(err)
	}
	if hold != nil {
		if err := hold.Verify(); err != nil {
			return unsaved(err)
		}
	}
	// The last moment at which a caller that gave up is certain of the answer.
	if err := errors.Join(ctx.Err(), held.named()); err != nil {
		return unsaved(err)
	}

	if err := held.rename(temporary, name); err != nil {
		// Only our file still waiting under its temporary name proves that it
		// never became the target.
		waiting, statErr := held.stat(temporary)
		if statErr == nil && waiting.device == written.device && waiting.inode == written.inode {
			return unsaved(err)
		}
		return unknown(err)
	}
	// A directory that was moved during the commit took the record with it.
	if err := errors.Join(held.sync(), held.named()); err != nil {
		return unknown(err)
	}
	return nil
}

// fill writes the whole temporary file, makes it durable and closes it.
func fill(held folder, created file, name string, data []byte) (entry, error) {
	_, err := created.Write(data)
	if err == nil {
		err = created.Sync()
	}
	if closed := created.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return entry{}, err
	}
	return held.stat(name)
}
