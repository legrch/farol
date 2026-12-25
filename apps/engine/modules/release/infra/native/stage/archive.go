//go:build unix

package stage

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func newDigest() hash.Hash { return sha256.New() }

// archive is the open file of one download, and the folder it was made in.
type archive struct {
	system     system
	path, name string
	directory  *os.File
	file       *os.File
	digest     hash.Hash
	size       int64
}

// Write puts every byte down or fails. What it wrote is then given up by Empty.
func (a *archive) Write(p []byte) (int, error) {
	for done := 0; done < len(p); {
		count, err := interrupted(func() (int, error) { return a.system.write(int(a.file.Fd()), p[done:]) })
		switch {
		case full(err):
			return done, download.Refuse(selection.DiskFull, download.ReasonDisk)
		case err != nil || count < 1:
			return done, download.Refuse(selection.Interrupted, download.ReasonStream)
		}
		// hash.Hash never returns an error.
		_, _ = a.digest.Write(p[done : done+count])
		done += count
		a.size += int64(count)
	}
	return len(p), nil
}

func (a *archive) Got() download.Archive {
	return download.Archive{Size: a.size, SHA256: hex.EncodeToString(a.digest.Sum(nil))}
}

func (a *archive) Sync() error {
	switch err := a.system.sync(a.file); {
	case full(err):
		return download.Refuse(selection.DiskFull, download.ReasonDisk)
	case err != nil:
		return download.Refuse(selection.Interrupted, download.ReasonStream)
	}
	return nil
}

// Keep names the file only if the name still leads to it, unchanged since it
// was made durable. Otherwise somebody else was in the folder: whatever is there
// is left alone.
func (a *archive) Keep() (string, error) {
	defer func() { _ = a.directory.Close() }()
	var kept unix.Stat_t
	statted := unix.Fstat(int(a.file.Fd()), &kept)
	if err := a.system.close(a.file); err != nil || statted != nil {
		return "", download.Uncertain(download.ReasonCleanup)
	}
	if kept.Size != a.size || !a.holds(kept) {
		return "", download.Uncertain(download.ReasonState)
	}
	return filepath.Join(a.path, a.name), nil
}

// Empty gives the bytes up and keeps the name.
func (a *archive) Empty() error {
	defer func() { _ = a.directory.Close() }()
	emptied := a.clear()
	if err := a.system.close(a.file); err != nil || !emptied {
		return download.Uncertain(download.ReasonCleanup)
	}
	return nil
}

// clear empties the opened file, never a path: a file that took its name
// meanwhile keeps its bytes.
func (a *archive) clear() bool {
	fd := int(a.file.Fd())
	_, err := interrupted(func() (struct{}, error) { return struct{}{}, a.system.truncate(fd, 0) })
	if err != nil || a.system.sync(a.file) != nil {
		return false
	}
	var empty unix.Stat_t
	return unix.Fstat(fd, &empty) == nil && empty.Size == 0 && a.holds(empty)
}

// holds is whether the folder is still the one the file was made in and the
// name in it is still this file.
func (a *archive) holds(file unix.Stat_t) bool {
	current, err := private(a.path)
	if err != nil {
		return false
	}
	defer func() { _ = current.Close() }()
	var now, held, entry unix.Stat_t
	return unix.Fstat(int(current.Fd()), &now) == nil && unix.Fstat(int(a.directory.Fd()), &held) == nil &&
		now.Dev == held.Dev && now.Ino == held.Ino &&
		unix.Fstatat(int(current.Fd()), a.name, &entry, unix.AT_SYMLINK_NOFOLLOW) == nil && same(entry, file)
}

// same is whether both are one file of this user alone, with nothing changed
// in between.
func same(now, before unix.Stat_t) bool {
	return owned(now) && owned(before) &&
		now.Dev == before.Dev && now.Ino == before.Ino && now.Size == before.Size &&
		now.Mode == before.Mode && now.Mtim == before.Mtim && now.Ctim == before.Ctim
}

func owned(file unix.Stat_t) bool {
	return file.Mode&unix.S_IFMT == unix.S_IFREG && file.Mode&0o077 == 0 && file.Nlink == 1 && int(file.Uid) == os.Getuid()
}
