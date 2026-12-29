// Package settings keeps config.json, the owner's settings document, as the
// desktop kept it: one private file of a bounded size, replaced whole through a
// synced sibling. It never treats an older preview's settings as a first run.
// Beside it is resume-held, the mark of access that was taken away and may not
// be saved.
package settings

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	name    = "config.json"
	legacy  = "product-settings.json"
	maximum = 256 * 1024
)

// errChanged is a conditional write whose source is no longer the one expected.
var errChanged = errors.New("SETTINGS_CONDITIONAL_SOURCE_CHANGED")

var errRoot = errors.New("SETTINGS_STATE_ROOT_NOT_ABSOLUTE")

// File is the store of one state folder.
type File struct {
	root string
	// unknown latches after a conditional publication whose outcome is unknown:
	// bytes that can be seen do not settle it.
	unknown   atomic.Bool
	afterRead func() // tests may change the document before the final stats
}

var _ repo.Documents = (*File)(nil)

// Open names the state folder. Nothing is read or written yet.
func Open(root string) (*File, error) {
	if !filepath.IsAbs(root) {
		return nil, errRoot
	}
	return &File{root: filepath.Clean(root)}, nil
}

// Fence refuses every later write.
func (f *File) Fence() { f.unknown.Store(true) }

func (f *File) path() string { return filepath.Join(f.root, name) }

// Load reads the document, answering nil where none is saved.
func (f *File) Load() (*document.Object, error) {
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
		return nil, settings.Unsafe
	}
	if info.Size() > maximum {
		return nil, settings.Corrupt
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
		return nil, settings.Corrupt
	}
	return raw, nil
}

// opening reads why the file could not be opened; no file is no document.
func opening(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case errors.Is(err, syscall.ELOOP):
		return settings.Unsafe
	}
	return err
}

func parsed(raw []byte) (*document.Object, error) {
	value, err := document.Read(raw)
	if err != nil {
		return nil, settings.Corrupt
	}
	return value, nil
}

// Existing reads only a settled private document, for recovery: it creates,
// repairs and migrates nothing.
func (f *File) Existing() (*document.Object, error) {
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
			return settings.Unsafe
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
		return nil, settings.Unsafe
	}
	if held.Size > maximum {
		return nil, settings.Corrupt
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
		return nil, settings.Unsafe
	}
	if err := same(); err != nil {
		return nil, err
	}
	if err := f.current(); err != nil {
		return nil, err
	}
	raw = raw[:read]
	if !utf8.Valid(raw) {
		return nil, settings.Corrupt
	}
	if len(raw) >= 3 && string(raw[:3]) == "\ufeff" {
		raw = raw[3:]
	}
	return parsed(raw)
}

// SavedComputer is the Computer the document of a state folder names, or none
// where no document is saved. It reads as Existing does.
func SavedComputer(directory string) (string, error) {
	f, err := Open(directory)
	if err != nil {
		return "", err
	}
	saved, err := f.Existing()
	if err != nil || saved == nil {
		return "", err
	}
	return saved.Text("computer.computerId"), nil
}

func unchanged(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid &&
		a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// qualify accepts the state folder only as it was made: owned, mode 0700 and
// named by its own path.
func (f *File) qualify() (os.FileInfo, error) {
	info, err := os.Lstat(f.root)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !owned(info) || permissions(info) != 0o700 || resolved != f.root {
		return nil, settings.Unsafe
	}
	return info, nil
}

func stat(info os.FileInfo) *syscall.Stat_t {
	held, _ := info.Sys().(*syscall.Stat_t)
	return held
}

func owned(info os.FileInfo) bool {
	held := stat(info)
	return held != nil && int(held.Uid) == os.Geteuid()
}

// permissions are the mode bits with set-ID and sticky.
func permissions(info os.FileInfo) uint32 { return uint32(stat(info).Mode) & 0o7777 }

// private is a regular file with one name that only its owner can reach.
func private(info os.FileInfo) bool {
	return info.Mode().IsRegular() && owned(info) && stat(info).Nlink == 1 && permissions(info)&0o077 == 0
}

// prepare makes the state folder private and refuses an older preview's file.
func (f *File) prepare() error {
	if err := os.MkdirAll(f.root, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(f.root)
	if err != nil {
		return err
	}
	if !info.IsDir() || !owned(info) {
		return settings.Unsafe
	}
	if permissions(info)&0o077 != 0 {
		if err := os.Chmod(f.root, 0o700); err != nil {
			return err
		}
	}
	return f.current()
}

// current refuses to run beside the settings of an older preview: there is no
// second reader, reset or migration of them.
func (f *File) current() error {
	_, err := os.Lstat(filepath.Join(f.root, legacy))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	}
	return settings.RenameRequired
}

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

// siblings are the names sibling gives. An engine that ends before the rename
// leaves one.
var siblings = regexp.MustCompile(`^\.(?:config\.json|` + heldName + `)\.[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.tmp$`)

// Sweep removes what writes that never ended left beside the document and the
// mark: private files of this user under exactly their names. The caller is the
// only writer of the folder and has begun no write. Where the document itself is
// not there or cannot be read, everything stays: a leftover of either then may
// be the only copy of the owner's settings. What cannot be removed stays too,
// and nothing reads it.
func (f *File) Sweep() {
	if saved, err := f.Load(); err != nil || saved == nil {
		return
	}
	entries, err := os.ReadDir(f.root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !siblings.MatchString(entry.Name()) {
			continue
		}
		if info, err := entry.Info(); err == nil && private(info) {
			_ = os.Remove(filepath.Join(f.root, entry.Name()))
		}
	}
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
