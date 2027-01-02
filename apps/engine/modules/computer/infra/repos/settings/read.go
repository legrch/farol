package settings

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/pkg/descriptor"
)

// LoadDocument reads the document, answering nil where none is saved.
func (f *Repo) LoadDocument() (*document.Object, error) {
	if err := f.prepare(); err != nil {
		return nil, err
	}
	// Without O_NONBLOCK a pipe in the file's place would hold the reader.
	file, err := os.OpenFile(f.path(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, opening(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !private(info) {
		return nil, domain.ErrSettingsUnsafe
	}
	if info.Size() > maximum {
		return nil, domain.ErrSettingsCorrupt
	}
	raw, err := bounded(file)
	if err != nil {
		return nil, err
	}
	return parsed(document.Replaced(raw))
}

// bounded reads the whole text, and never more than one byte past the limit: a
// file can grow after its size was seen.
func bounded(source io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(source, maximum+1))
	switch {
	case err != nil:
		return nil, err
	case len(raw) > maximum:
		return nil, domain.ErrSettingsCorrupt
	}
	return raw, nil
}

// opening reads why the file could not be opened; no file is no document.
func opening(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case errors.Is(err, syscall.ELOOP):
		return domain.ErrSettingsUnsafe
	}
	return err
}

func parsed(raw []byte) (*document.Object, error) {
	value, err := document.Read(raw)
	if err != nil {
		return nil, domain.ErrSettingsCorrupt
	}
	return value, nil
}

// Existing reads only a settled private document, for recovery: it creates,
// repairs and migrates nothing.
func (f *Repo) Existing() (*document.Object, error) {
	before, err := f.qualify()
	if err != nil {
		return nil, err
	}
	same := func() error {
		after, err := f.qualify()
		if err != nil {
			return err
		}
		if !os.SameFile(before, after) {
			return domain.ErrSettingsUnsafe
		}
		return nil
	}
	if err := f.current(); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(f.path(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if err = opening(err); err != nil {
			return nil, err
		}
		return nil, same()
	}
	defer file.Close()
	var held, after, named unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &held); err != nil {
		return nil, err
	}
	if held.Mode&unix.S_IFMT != unix.S_IFREG || int(held.Uid) != os.Geteuid() || held.Nlink != 1 || held.Mode&0o7777 != 0o600 {
		return nil, domain.ErrSettingsUnsafe
	}
	if held.Size > maximum {
		return nil, domain.ErrSettingsCorrupt
	}
	raw := make([]byte, maximum+1)
	read, err := file.ReadAt(raw, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if f.afterRead != nil {
		f.afterRead()
	}
	if err := unix.Fstat(int(file.Fd()), &after); err != nil {
		return nil, err
	}
	if err := unix.Lstat(f.path(), &named); err != nil {
		return nil, err
	}
	if int64(read) != held.Size || !unchanged(held, after) || !unchanged(held, named) {
		return nil, domain.ErrSettingsUnsafe
	}
	if err := same(); err != nil {
		return nil, err
	}
	if err := f.current(); err != nil {
		return nil, err
	}
	raw = raw[:read]
	if !utf8.Valid(raw) {
		return nil, domain.ErrSettingsCorrupt
	}
	if len(raw) >= 3 && string(raw[:3]) == "\ufeff" {
		raw = raw[3:]
	}
	return parsed(raw)
}

type Reader struct{}

// SavedComputer is the Computer the document of a state folder names, or none
// where no document is saved. It reads as Existing does, and answers
// domain.ErrProfileStorage where there is no state folder.
func (Reader) SavedComputer(directory string) (string, error) {
	f, err := Open(directory)
	if err != nil {
		return "", err
	}
	saved, err := f.Existing()
	if errors.Is(err, fs.ErrNotExist) {
		return "", domain.ErrProfileStorage
	}
	if err != nil || saved == nil {
		return "", err
	}
	return saved.Text("computer.computerId"), nil
}

func unchanged(a, b unix.Stat_t) bool {
	return descriptor.Same(a, b) && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid &&
		a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// qualify accepts the state folder only as it was made: owned, mode 0700 and
// named by its own path.
func (f *Repo) qualify() (os.FileInfo, error) {
	info, err := os.Lstat(f.root)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !owned(info) || permissions(info) != 0o700 || resolved != f.root {
		return nil, domain.ErrSettingsUnsafe
	}
	return info, nil
}
