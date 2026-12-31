package settings

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// errChanged is a conditional write whose source is no longer the one expected.
var errChanged = errors.New("SETTINGS_CONDITIONAL_SOURCE_CHANGED")

// Save replaces the document.
func (f *File) Save(next *document.Object, fence repo.DocumentFence) (bool, error) {
	if f.unknown.Load() {
		return false, settings.WriteUnknown
	}
	validated, err := document.Parse(next)
	if err != nil {
		return false, err
	}
	if err := f.prepare(); err != nil {
		return false, err
	}
	raw := document.File(validated)
	if len(raw) > maximum {
		return false, settings.TooLarge
	}
	switch info, err := os.Lstat(f.path()); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, err
	case !private(info):
		return false, settings.Unsafe
	}
	temporary, err := f.stage(name, raw)
	if err != nil {
		return false, err
	}
	defer os.Remove(temporary)
	if err := f.current(); err != nil {
		return false, err
	}
	if fence.BeforeWrite != nil {
		if err := fence.BeforeWrite(); err != nil {
			return false, err
		}
	}
	if f.unknown.Load() {
		return false, settings.WriteUnknown
	}
	if fence.BeforePublication != nil {
		if err := fence.BeforePublication(); err != nil {
			return false, err
		}
	}
	if err := os.Rename(temporary, f.path()); err != nil {
		return true, err
	}
	if err := os.Chmod(f.path(), 0o600); err != nil {
		return true, err
	}
	return true, f.sync()
}

// sibling creates a new private file beside the one of that name.
func (f *File) sibling(name string) (*os.File, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	temporary := filepath.Join(f.root, fmt.Sprintf(".%s.%x-%x-%x-%x-%x.tmp", name, id[:4], id[4:6], id[6:8], id[8:10], id[10:]))
	return os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
}

// written writes and syncs an open sibling and closes it.
func written(file *os.File, raw []byte) error {
	_, err := file.Write(raw)
	if err == nil {
		err = file.Sync()
	}
	if closed := file.Close(); err == nil {
		err = closed
	}
	return err
}

// stage writes the synced sibling the rename publishes under that name.
func (f *File) stage(name string, raw []byte) (string, error) {
	file, err := f.sibling(name)
	if err != nil {
		return "", err
	}
	if err := written(file, raw); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// The publication's state beside the settings may grow this large.
const room = 1 << 20

// Room writes and syncs a private sibling of that size.
func (f *File) Room() error {
	if err := f.prepare(); err != nil {
		return err
	}
	file, err := f.nameless()
	if err != nil {
		return err
	}
	return written(file, make([]byte, room))
}

// nameless is an open sibling that no name leads to any more, so a process that
// ends while it is written leaves nothing behind.
func (f *File) nameless() (*os.File, error) {
	file, err := f.sibling(name)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(file.Name()); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func (f *File) sync() error {
	directory, err := os.OpenFile(f.root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

// holds reports that the file is exactly the document.
func (f *File) holds(expected *document.Object) error {
	saved, err := f.Load()
	if err != nil {
		return err
	}
	if saved == nil || !document.Same(saved, expected) {
		return errChanged
	}
	return nil
}

// SaveConditional replaces exactly expected with next, one revision later. It
// is a replacement under the one writer, not a compare-and-swap of the file
// system against strangers. Once the replacement was submitted, a failure is
// unknown and no later write of this store is admitted.
func (f *File) SaveConditional(expected, next *document.Object, fence repo.DocumentFence) repo.DocumentWrite {
	if f.unknown.Load() {
		return repo.DocumentWrite{Publication: settings.DocumentUnknown}
	}
	refused := repo.DocumentWrite{Publication: settings.DocumentNotWritten}
	before, err := document.Parse(expected)
	if err != nil {
		return refused
	}
	candidate, err := document.Parse(next)
	if err != nil || candidate.Count("revision") != before.Count("revision")+1 || f.holds(before) != nil {
		return refused
	}
	attempted, err := f.Save(candidate, repo.DocumentFence{
		BeforeWrite: func() error {
			if err := f.holds(before); err != nil {
				return err
			}
			if fence.BeforeWrite != nil {
				return fence.BeforeWrite()
			}
			return nil
		},
		BeforePublication: fence.BeforePublication,
	})
	if err == nil {
		var saved *document.Object
		if saved, err = f.Load(); err == nil && saved != nil && document.Same(saved, candidate) {
			return repo.DocumentWrite{Publication: settings.DocumentCommitted, Document: saved}
		}
	} else if !attempted {
		return refused
	}
	f.Fence()
	return repo.DocumentWrite{Publication: settings.DocumentUnknown}
}
