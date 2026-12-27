//go:build darwin || linux

package preservation

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

// fingerprint measures only the files admitted by preflight. A final fresh
// listing also detects an earlier sibling changing while a later file is read.
func fingerprint(ctx context.Context, root *os.File, path string, expected []entry) (string, error) {
	d := newDigest()
	index := 0
	buf := make([]byte, 1<<20)
	seen, err := walkInventory(ctx, root, path, &budget{}, func(chain []inventoryFrame, item entry) error {
		if index >= len(expected) || !sameEntry(expected[index], item) {
			return errInventory
		}
		index++
		mode := uint32(item.stat.Mode)
		switch mode & unix.S_IFMT {
		case unix.S_IFDIR:
			return d.directory(item.path, mode)
		case unix.S_IFLNK:
			return d.link(item.path, mode, item.link)
		case unix.S_IFREG:
			sum, err := readFile(ctx, chain, item, buf, nil)
			if err != nil {
				return err
			}
			return d.file(item.path, mode, sum)
		}
		return errInventory
	})
	if err != nil || !sameInventory(expected, seen) {
		return "", errors.Join(errInventory, err)
	}
	final, err := inventory(ctx, root, path, &budget{})
	if err != nil || !sameInventory(expected, final) || ctx.Err() != nil {
		return "", errors.Join(errInventory, err, ctx.Err())
	}
	return d.finish(), nil
}

// readFile streams a regular file through the observed parent. Both the
// descriptor and name must still identify the original after the last byte.
func readFile(ctx context.Context, chain []inventoryFrame, item entry, buf []byte, output io.Writer) (sum [32]byte, err error) {
	if len(chain) == 0 || len(buf) == 0 || item.stat.Mode&unix.S_IFMT != unix.S_IFREG ||
		item.stat.Nlink != 1 || item.stat.Size < 0 || item.stat.Size > inventoryFileBytes {
		return sum, errInventory
	}
	if err = checkInventoryFrames(ctx, chain); err != nil {
		return sum, err
	}
	dir := int(chain[len(chain)-1].file.Fd())
	name := filepath.Base(item.path)
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return sum, errInventory
	}
	f := os.NewFile(uintptr(fd), "preserved file")
	defer func() { err = errors.Join(err, f.Close()) }()
	current := func() bool {
		held, err := descriptor.Stat(fd)
		return err == nil && currentFile(dir, name, held, item.stat)
	}
	if !current() {
		return sum, errInventory
	}
	h := sha256.New()
	for left := item.stat.Size; left > 0; {
		if err = checkInventoryFrames(ctx, chain); err != nil {
			return sum, err
		}
		chunk := buf[:min(int64(len(buf)), left)]
		if _, err := io.ReadFull(f, chunk); err != nil {
			return sum, errInventory
		}
		_, _ = h.Write(chunk)
		if output != nil {
			if err := checkInventoryFrames(ctx, chain); err != nil {
				return sum, err
			}
			if !current() {
				return sum, errInventory
			}
			n, err := output.Write(chunk)
			if err != nil {
				return sum, errors.Join(errInventory, err)
			}
			if n != len(chunk) {
				return sum, errors.Join(errInventory, io.ErrShortWrite)
			}
		}
		left -= int64(len(chunk))
	}
	if n, err := f.Read(buf[:1]); n != 0 || err != io.EOF || !current() {
		return sum, errInventory
	}
	if err = checkInventoryFrames(ctx, chain); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

// The second observation can see new metadata even on the same inode.
func currentFile(dir int, name string, held, expected unix.Stat_t) bool {
	var named unix.Stat_t
	return stableInventory(held, expected) &&
		unix.Fstatat(dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		stableInventory(named, expected)
}
