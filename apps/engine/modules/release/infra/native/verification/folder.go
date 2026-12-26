//go:build unix

package verification

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/verification"
	"github.com/legrch/farol/pkg/trace"
)

var (
	// errChanged is a folder that is no longer the one that was found.
	errChanged = errors.New("a folder on the way is not what it was")
	// errForeign is a folder that is not private to this user, or no folder.
	errForeign = errors.New("not a private folder of this user")
)

// folder is an opened private directory of this user, and which one it is.
type folder struct {
	path  string
	place lease.Place
	file  *os.File
	root  *os.Root
}

// openFolder opens the directory at a path without a link in it. exact asks for
// the mode 0700; otherwise it is enough that nobody else can enter. The error is
// that of the disk, or errForeign.
func openFolder(path string, exact bool) (*folder, error) {
	info, err := inspect(path, exact)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(path); err != nil {
		return nil, err
	} else if real != path {
		return nil, errForeign
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	file, err := root.Open(".")
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	f := &folder{path: path, place: placeOf(path, info), file: file, root: root}
	var opened unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &opened); err != nil || placeOf(path, opened) != f.place {
		f.close()
		return nil, errors.Join(errChanged, err)
	}
	return f, nil
}

func (f *folder) close() {
	// Closing what was only read says nothing.
	_ = f.file.Close()
	_ = f.root.Close()
}

// inspect is the entry at path itself, if it is a private directory.
func inspect(path string, exact bool) (unix.Stat_t, error) {
	var info unix.Stat_t
	if err := unix.Lstat(path, &info); err != nil {
		return info, err
	}
	permissions := info.Mode & 0o777
	if info.Mode&unix.S_IFMT != unix.S_IFDIR || int(info.Uid) != os.Getuid() || permissions&0o077 != 0 || (exact && permissions != 0o700) {
		return info, errForeign
	}
	return info, nil
}

func placeOf(path string, info unix.Stat_t) lease.Place {
	return lease.Place{Path: path, Device: uint64(info.Dev), Inode: info.Ino}
}

// unchanged is nil while every folder is still at its path. A folder that is gone
// was changed; any other failure to look is no evidence of a change.
func unchanged(folders ...*folder) error {
	for _, f := range folders {
		var info unix.Stat_t
		err := unix.Lstat(f.path, &info)
		real, found := "", error(nil)
		if err == nil {
			real, found = filepath.EvalSymlinks(f.path)
		}
		switch err := errors.Join(err, found); {
		case errors.Is(err, unix.ENOENT):
			return errChanged
		case err != nil:
			return err
		case info.Mode&unix.S_IFMT != unix.S_IFDIR || placeOf(f.path, info) != f.place || real != f.path:
			return errChanged
		}
	}
	return nil
}

func ended(err error) bool { return errors.Is(err, io.EOF) }

// empty removes the extraction that f is, the last of the folders. What it holds
// goes first and its lease last, so a failure on the way never makes an extraction
// with a lease into one without. Its contents are reached through the opened
// folder alone: a folder that took the name meanwhile keeps what it has.
func (e *Extractions) empty(f *folder, above ...*folder) error {
	all := append(append([]*folder{}, above...), f)
	if err := unchanged(all...); err != nil {
		return err
	}
	directory, err := f.root.Open(".")
	if err != nil {
		return err
	}
	names, err := directory.Readdirnames(-1)
	_ = directory.Close()
	if err != nil {
		return err
	}
	for _, name := range names {
		if name == lease.File {
			continue
		}
		if err := unchanged(all...); err != nil {
			return err
		}
		if err := e.system.remove(f.root, name); err != nil {
			return err
		}
	}
	if err := unchanged(all...); err != nil {
		return err
	}
	trace.Step("unlink " + lease.File)
	if err := e.system.remove(f.root, lease.File); err != nil {
		return err
	}
	if err := unchanged(all...); err != nil {
		return err
	}
	// Remove takes an empty folder only.
	trace.Step("rmdir extraction")
	return e.system.rmdir(above[len(above)-1].root, filepath.Base(f.path))
}

// PinBundle opens only the application under the extraction we just made.
// Holding its descriptor prevents inode reuse across verification and restart.
func (x *extraction) PinBundle() error {
	mismatch := download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	if x.bundle != nil || x.loose || unchanged(x.parent, x.folder) != nil {
		return mismatch
	}
	fd, err := unix.Openat(int(x.folder.file.Fd()), verification.App, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return rejection(err)
	}
	x.bundle = os.NewFile(uintptr(fd), verification.App)
	if !x.SameBundle() {
		return mismatch
	}
	return nil
}

// SameBundle rejects a link even when it points back to the held directory.
func (x *extraction) SameBundle() bool {
	if x.bundle == nil || x.loose || unchanged(x.parent, x.folder) != nil {
		return false
	}
	pinned, err := x.bundle.Stat()
	if err != nil || !pinned.IsDir() || pinned.Mode().Perm()&0022 != 0 {
		return false
	}
	named, err := x.folder.root.Lstat(verification.App)
	return err == nil && named.IsDir() && os.SameFile(pinned, named)
}

func (x *extraction) Remove() error {
	if x.bundle != nil {
		_ = x.bundle.Close()
		x.bundle = nil
	}
	if x.loose || x.empty(x.folder, x.parent) != nil {
		return download.Uncertain(download.ReasonCleanup)
	}
	x.folder.close()
	x.parent.close()
	return nil
}
