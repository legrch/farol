//go:build unix

package verification

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

var errFile = errors.New("not the file it has to be")

func sum(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// create writes a new file whole.
func create(root *os.Root, name string, mode os.FileMode, data []byte, write func(*os.File, []byte) (int, error)) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = write(file, data)
	return errors.Join(err, file.Close())
}

// pinned is the extractor, if it is the reviewed one and only its owner can have
// written it.
func pinned(path, digest string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, errFile
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	data, err := steady(root, filepath.Base(path), maxExtractorBytes, func(info unix.Stat_t) bool {
		return info.Nlink == 1 && info.Mode&0o022 == 0
	})
	if err != nil {
		return nil, err
	}
	if sum(data) != digest {
		return nil, errFile
	}
	return data, nil
}

// document reads a file of a package. No folder on the way may be a link.
func document(root *os.Root, name string, limit int64) ([]byte, error) {
	at := ""
	for part := range strings.SplitSeq(filepath.Dir(name), "/") {
		at = filepath.Join(at, part)
		if info, err := root.Lstat(at); err != nil {
			return nil, err
		} else if !info.IsDir() {
			return nil, errFile
		}
	}
	return steady(root, name, limit, func(info unix.Stat_t) bool { return info.Size >= 2 })
}

// steady reads a regular file of at most limit bytes that nothing changed while
// it was read, neither the file nor its name.
func steady(root *os.Root, name string, limit int64, admit func(unix.Stat_t) bool) (data []byte, err error) {
	named, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !named.Mode().IsRegular() {
		return nil, errFile
	}
	file, err := root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		// A file that could not be closed cleanly is not trusted either.
		if closed := file.Close(); closed != nil {
			data, err = nil, errors.Join(err, closed)
		}
	}()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	var before, after unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &before); err != nil {
		return nil, err
	}
	if !os.SameFile(named, opened) || before.Size < 1 || before.Size > limit || !admit(before) {
		return nil, errFile
	}
	// One byte more shows a file that grew.
	data, err = io.ReadAll(io.LimitReader(file, before.Size+1))
	if err != nil {
		return nil, err
	}
	if err := unix.Fstat(int(file.Fd()), &after); err != nil {
		return nil, err
	}
	again, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != before.Size || !os.SameFile(again, opened) || !untouched(before, after) {
		return nil, errFile
	}
	return data, nil
}

func untouched(before, after unix.Stat_t) bool {
	return before.Dev == after.Dev && before.Ino == after.Ino && before.Mode == after.Mode && before.Nlink == after.Nlink &&
		before.Uid == after.Uid && before.Gid == after.Gid && before.Size == after.Size && before.Mtim == after.Mtim && before.Ctim == after.Ctim
}
