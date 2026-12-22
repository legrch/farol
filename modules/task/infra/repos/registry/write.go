package registry

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/registry"
)

// Save writes a temporary file beside the target and renames it over the target.
// The hold is verified between the two, after everything that takes time. A
// temporary file that a killed process left stays: no reader looks at it.
func (r *Repository) Save(ctx context.Context, state registry.Stored, at time.Time, hold repo.Hold) error {
	data, err := encode(state, at)
	if err != nil {
		return unsaved(err)
	}
	r.saves.Lock()
	defer r.saves.Unlock()
	if err := ctx.Err(); err != nil {
		return unsaved(err)
	}
	held, err := r.open(r.directory)
	if err != nil {
		return unsaved(err)
	}
	// Closing a directory that was only read and synced loses nothing.
	defer held.close()

	before, found, err := look(held, fileName)
	if err != nil {
		return unsaved(err)
	}
	if found && !before.private {
		return unsaved(repo.ErrRegistryUnsafe)
	}
	name, err := temporaryName()
	if err != nil {
		return unsaved(err)
	}
	created, err := held.create(name)
	if err != nil {
		return unsaved(err)
	}
	// After the rename there is nothing under this name, and a failure to remove
	// leaves only a stray file.
	defer held.remove(name)
	written, err := fill(held, created, name, data)
	if err != nil {
		return unsaved(err)
	}
	if hold != nil {
		if err := hold.Verify(); err != nil {
			return unsaved(err)
		}
	}
	// The last moment at which a caller that gave up is certain of the answer.
	if err := ctx.Err(); err != nil {
		return unsaved(err)
	}

	if err := held.rename(name, fileName); err != nil {
		if landed(held, data) {
			return nil
		}
		// Not saved needs both: the target is as it was, and our file is still
		// under its temporary name, so it never was the target.
		now, present, targetErr := look(held, fileName)
		ours, waiting, temporaryErr := look(held, name)
		if targetErr == nil && temporaryErr == nil && present == found && now == before &&
			waiting && ours.device == written.device && ours.inode == written.inode {
			return unsaved(err)
		}
		return unknown(err)
	}
	if err := held.sync(); err != nil {
		// The rename happened, so the old state is no longer a possible answer.
		if landed(held, data) {
			return nil
		}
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
		return entry{}, errors.Join(repo.ErrRegistryUnreadable, err)
	}
	return held.stat(name)
}

// landed reports that the new state is the target and, synced once more, is
// durable.
func landed(held folder, data []byte) bool {
	got, err := held.read(fileName)
	return err == nil && bytes.Equal(got, data) && held.sync() == nil
}

// look is stat with the absent name as a value.
func look(held folder, name string) (entry, bool, error) {
	found, err := held.stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return entry{}, false, nil
	}
	return found, err == nil, err
}

func unsaved(cause error) error { return errors.Join(repo.ErrRegistryUnsaved, cause) }

func unknown(cause error) error { return errors.Join(repo.ErrRegistryUnknown, cause) }

// temporaryName spells a random UUID, as the TypeScript store does.
func temporaryName() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6], id[8] = id[6]&0x0F|0x40, id[8]&0x3F|0x80
	return fmt.Sprintf(".%s.%x-%x-%x-%x-%x.tmp", fileName, id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
}
