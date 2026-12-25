//go:build unix

package stage

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

var retainedForm = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.zip$`)

// Reclaim empties a file that a record of an earlier process names. The name,
// the owner, the size and the digest must all be the archive's; a file that is
// already empty was given up before and is left as it is. Any other file is
// refused with nothing changed.
func (s *Stage) Reclaim(root, handle string, want download.Archive) error {
	a, before, err := s.admit(root, handle, want, unix.O_RDWR)
	if err != nil {
		return err
	}
	defer func() { _ = a.directory.Close() }()
	result := a.give(before, want)
	if err := a.system.close(a.file); err != nil {
		return download.Uncertain(download.ReasonCleanup)
	}
	return result
}

// Held is a kept archive that was read to its end through this very descriptor
// and is the one that was asked for.
type Held struct {
	archive *archive
	want    download.Archive
	state   unix.Stat_t
}

// Open holds a kept archive for reading. It changes nothing.
func (s *Stage) Open(root, handle string, want download.Archive) (*Held, error) {
	a, before, err := s.admit(root, handle, want, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	held := &Held{archive: a, want: want, state: before}
	if err := a.judge(before, want); err != nil {
		held.Close()
		return nil, err
	}
	return held, nil
}

// Path is the only name of the archive.
func (h *Held) Path() string { return filepath.Join(h.archive.path, h.archive.name) }

// Archive is what was read.
func (h *Held) Archive() download.Archive { return h.want }

// Unchanged is whether that name still leads to the file held here, and neither
// of them was touched since it was opened.
func (h *Held) Unchanged() bool { return h.archive.is(h.state) }

// Close lets the archive go. It was only read, so its close says nothing.
func (h *Held) Close() {
	_ = h.archive.file.Close()
	_ = h.archive.directory.Close()
}

// admit opens the file that a handle names, once it can be an archive of this
// user in this folder at all.
func (s *Stage) admit(root, handle string, want download.Archive, access int) (*archive, unix.Stat_t, error) {
	var before unix.Stat_t
	refused := download.Refuse(selection.PackageMismatch, download.ReasonHandle)
	path := filepath.Join(root, folder)
	if !want.Valid() || filepath.Clean(handle) != handle || filepath.Dir(handle) != path || !retainedForm.MatchString(filepath.Base(handle)) {
		return nil, before, refused
	}
	parent, err := private(root)
	if err != nil {
		return nil, before, download.Uncertain(download.ReasonCleanup)
	}
	_ = parent.Close()
	directory, err := private(path)
	if err != nil {
		return nil, before, download.Uncertain(download.ReasonCleanup)
	}
	name := filepath.Base(handle)
	if err := unix.Fstatat(int(directory.Fd()), name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		_ = directory.Close()
		if errors.Is(err, unix.ENOENT) {
			return nil, before, refused
		}
		return nil, before, download.Uncertain(download.ReasonCleanup)
	}
	if !owned(before) {
		_ = directory.Close()
		return nil, before, refused
	}
	// Not to wait on a pipe that took the name since.
	fd, err := interrupted(func() (int, error) {
		return s.system.openat(int(directory.Fd()), name, access|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	})
	if err != nil {
		_ = directory.Close()
		return nil, before, download.Uncertain(download.ReasonCleanup)
	}
	return &archive{system: s.system, path: path, name: name, directory: directory, file: os.NewFile(uintptr(fd), handle)}, before, nil
}

func (a *archive) give(before unix.Stat_t, want download.Archive) error {
	if before.Size == 0 {
		if !a.is(before) {
			return download.Uncertain(download.ReasonCleanup)
		}
		return nil
	}
	if err := a.judge(before, want); err != nil {
		return err
	}
	if !a.clear() {
		return download.Uncertain(download.ReasonCleanup)
	}
	return nil
}

// is is whether the opened file is still the one seen before, under its name.
func (a *archive) is(before unix.Stat_t) bool {
	var now unix.Stat_t
	return unix.Fstat(int(a.file.Fd()), &now) == nil && same(now, before) && a.holds(now)
}

// judge reads the opened file to its end; nil says that it is the archive.
func (a *archive) judge(before unix.Stat_t, want download.Archive) error {
	unknown := download.Uncertain(download.ReasonCleanup)
	if !a.is(before) {
		return unknown
	}
	if before.Size != want.Size {
		return download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	}
	digest := newDigest()
	buffer := make([]byte, 64*1024)
	for at := int64(0); at < want.Size; {
		part := buffer[:min(int64(len(buffer)), want.Size-at)]
		count, err := interrupted(func() (int, error) { return a.system.read(int(a.file.Fd()), part, at) })
		if err != nil || count < 1 {
			return unknown
		}
		_, _ = digest.Write(part[:count])
		at += int64(count)
	}
	if !a.is(before) {
		return unknown
	}
	if hex.EncodeToString(digest.Sum(nil)) != want.SHA256 {
		return download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	}
	return nil
}
