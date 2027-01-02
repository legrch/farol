package settings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/id"
)

// errChanged is a conditional write whose source is no longer the one expected.
var errChanged = errors.New("SETTINGS_CONDITIONAL_SOURCE_CHANGED")

// SaveDocument replaces the document.
func (f *Repo) SaveDocument(p repoport.SaveDocumentParams) (bool, error) {
	if f.unknown.Load() {
		return false, domain.ErrSettingsWriteUnknown
	}
	validated, err := document.Parse(p.Document)
	if err != nil {
		return false, err
	}
	if err := f.prepare(); err != nil {
		return false, err
	}
	raw := document.File(validated)
	if len(raw) > maximum {
		return false, domain.ErrSettingsTooLarge
	}
	switch info, err := os.Lstat(f.path()); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, err
	case !private(info):
		return false, domain.ErrSettingsUnsafe
	}
	temporary, err := f.stage(name, raw)
	if err != nil {
		return false, err
	}
	defer os.Remove(temporary)
	if err := f.current(); err != nil {
		return false, err
	}
	if p.Fence.BeforeWrite != nil {
		if err := p.Fence.BeforeWrite(); err != nil {
			return false, err
		}
	}
	if f.unknown.Load() {
		return false, domain.ErrSettingsWriteUnknown
	}
	if p.Fence.BeforePublication != nil {
		if err := p.Fence.BeforePublication(); err != nil {
			return false, err
		}
	}
	if err := os.Rename(temporary, f.path()); err != nil {
		return true, err
	}
	if err := os.Chmod(f.path(), 0o600); err != nil {
		return true, err
	}
	return true, durable.Directory(f.root)
}

// sibling creates a new private file beside the one of that name.
func (f *Repo) sibling(name string) (*os.File, error) {
	made, err := id.Random{}.New()
	if err != nil {
		return nil, err
	}
	temporary := filepath.Join(f.root, "."+name+"."+made+".tmp")
	return os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
}

// stage writes the synced sibling the rename publishes under that name.
func (f *Repo) stage(name string, raw []byte) (string, error) {
	file, err := f.sibling(name)
	if err != nil {
		return "", err
	}
	if err := durable.Write(file, raw, file.Sync); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// The publication's state beside the settings may grow this large.
const room = 1 << 20

// CheckRoom writes and syncs a private sibling of that size.
func (f *Repo) CheckRoom() error {
	if err := f.prepare(); err != nil {
		return err
	}
	file, err := f.nameless()
	if err != nil {
		return err
	}
	return durable.Write(file, make([]byte, room), file.Sync)
}

// nameless is an open sibling that no name leads to any more, so a process that
// ends while it is written leaves nothing behind.
func (f *Repo) nameless() (*os.File, error) {
	file, err := f.sibling(name)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(file.Name()); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// holds reports that the file is exactly the document.
func (f *Repo) holds(expected *document.Object) error {
	saved, err := f.LoadDocument()
	if err != nil {
		return err
	}
	if saved == nil || !document.Same(saved, expected) {
		return errChanged
	}
	return nil
}

// ReplaceDocument replaces exactly expected with next, one revision later. It
// is a replacement under the one writer, not a compare-and-swap of the file
// system against strangers. Once the replacement was submitted, a failure is
// unknown and no later write of this store is admitted.
func (f *Repo) ReplaceDocument(p repoport.ReplaceDocumentParams) repoport.DocumentWrite {
	if f.unknown.Load() {
		return repoport.DocumentWrite{Written: document.Unknown}
	}
	refused := repoport.DocumentWrite{Written: document.NotWritten}
	before, err := document.Parse(p.Expected)
	if err != nil {
		return refused
	}
	candidate, err := document.Parse(p.Next)
	if err != nil || candidate.Count("revision") != before.Count("revision")+1 || f.holds(before) != nil {
		return refused
	}
	attempted, err := f.SaveDocument(repoport.SaveDocumentParams{
		Document: candidate,
		Fence: repoport.DocumentFence{
			BeforeWrite: func() error {
				if err := f.holds(before); err != nil {
					return err
				}
				if p.Fence.BeforeWrite != nil {
					return p.Fence.BeforeWrite()
				}
				return nil
			},
			BeforePublication: p.Fence.BeforePublication,
		},
	})
	if err == nil {
		var saved *document.Object
		if saved, err = f.LoadDocument(); err == nil && saved != nil && document.Same(saved, candidate) {
			return repoport.DocumentWrite{
				Written:  document.Committed,
				Document: saved,
			}
		}
	} else if !attempted {
		return refused
	}
	f.FenceDocument()
	return repoport.DocumentWrite{Written: document.Unknown}
}
