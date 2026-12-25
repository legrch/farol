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
	refused := download.Refuse(selection.PackageMismatch, download.ReasonHandle)
	path := filepath.Join(root, folder)
	if !want.Valid() || filepath.Clean(handle) != handle || filepath.Dir(handle) != path || !retainedForm.MatchString(filepath.Base(handle)) {
		return refused
	}
	parent, err := private(root)
	if err != nil {
		return download.Uncertain(download.ReasonCleanup)
	}
	_ = parent.Close()
	directory, err := private(path)
	if err != nil {
		return download.Uncertain(download.ReasonCleanup)
	}
	name := filepath.Base(handle)
	a := &archive{system: s.system, path: path, name: name, directory: directory}
	var before unix.Stat_t
	if err := unix.Fstatat(int(directory.Fd()), name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		_ = directory.Close()
		if errors.Is(err, unix.ENOENT) {
			return refused
		}
		return download.Uncertain(download.ReasonCleanup)
	}
	if !owned(before) {
		_ = directory.Close()
		return refused
	}
	// Not to wait on a pipe that took the name since.
	fd, err := interrupted(func() (int, error) {
		return s.system.openat(int(directory.Fd()), name, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	})
	if err != nil {
		_ = directory.Close()
		return download.Uncertain(download.ReasonCleanup)
	}
	a.file = os.NewFile(uintptr(fd), handle)
	return a.reclaim(before, want)
}

func (a *archive) reclaim(before unix.Stat_t, want download.Archive) error {
	defer func() { _ = a.directory.Close() }()
	result := a.give(before, want)
	if err := a.system.close(a.file); err != nil {
		return download.Uncertain(download.ReasonCleanup)
	}
	return result
}

func (a *archive) give(before unix.Stat_t, want download.Archive) error {
	unknown := download.Uncertain(download.ReasonCleanup)
	var opened, after unix.Stat_t
	fd := int(a.file.Fd())
	if unix.Fstat(fd, &opened) != nil || !same(opened, before) || !a.holds(opened) {
		return unknown
	}
	if opened.Size == 0 {
		return nil
	}
	if opened.Size != want.Size {
		return download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	}
	digest := newDigest()
	buffer := make([]byte, 64*1024)
	for at := int64(0); at < want.Size; {
		part := buffer[:min(int64(len(buffer)), want.Size-at)]
		count, err := interrupted(func() (int, error) { return a.system.read(fd, part, at) })
		if err != nil || count < 1 {
			return unknown
		}
		_, _ = digest.Write(part[:count])
		at += int64(count)
	}
	if unix.Fstat(fd, &after) != nil || !same(after, opened) || !a.holds(after) {
		return unknown
	}
	if hex.EncodeToString(digest.Sum(nil)) != want.SHA256 {
		return download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	}
	if !a.clear() {
		return unknown
	}
	return nil
}
