//go:build darwin || linux

package preservation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

func validWriteName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00") && utf8.ValidString(name) && !strings.ContainsRune(name, '\ufffd')
}

func checkWrite(ctx context.Context, check func() error) error {
	if ctx == nil || check == nil {
		return errInventory
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return check()
}

type checkedWriter struct {
	ctx     context.Context
	check   func() error
	file    *os.File
	current func() bool
	hash    io.Writer
	size    int64
	limit   int64
}

func (w *checkedWriter) Write(p []byte) (int, error) {
	if err := checkWrite(w.ctx, w.check); err != nil {
		return 0, err
	}
	if !w.current() || int64(len(p)) > w.limit-w.size {
		return 0, errInventory
	}
	n, err := w.file.Write(p)
	if n > 0 {
		_, _ = w.hash.Write(p[:n])
		w.size += int64(n)
	}
	if err != nil {
		return n, err
	}
	if n != len(p) {
		return n, io.ErrShortWrite
	}
	return n, nil
}

func writeFile(ctx context.Context, parent int, name string, source entry, check func() error, stream func(io.Writer) ([32]byte, error)) (result unix.Stat_t, sum [32]byte, err error) {
	if !validWriteName(name) || stream == nil || source.stat.Mode&unix.S_IFMT != unix.S_IFREG || source.stat.Nlink != 1 || source.stat.Size < 0 || source.stat.Size > inventoryFileBytes {
		return result, sum, errInventory
	}
	if err = checkWrite(ctx, check); err != nil {
		return
	}
	fd, e := unix.Openat(parent, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		err = errors.Join(errInventory, e)
		return
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { err = errors.Join(err, f.Close()) }()
	held, e := descriptor.Stat(fd)
	if e != nil || held.Mode&unix.S_IFMT != unix.S_IFREG || held.Uid != uint32(os.Getuid()) || held.Nlink != 1 || held.Size != 0 || held.Mode&07777 != 0600 {
		err = errInventory
		return
	}
	current := func() bool {
		var named, now unix.Stat_t
		return unix.Fstat(fd, &now) == nil && unix.Fstatat(parent, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && descriptor.Same(held, now) && descriptor.Same(now, named) && now.Mode&unix.S_IFMT == unix.S_IFREG && now.Uid == uint32(os.Getuid()) && now.Nlink == 1 && named.Nlink == 1 && stableInventory(now, named)
	}
	if !current() {
		err = errInventory
		return
	}
	h := sha256.New()
	w := &checkedWriter{ctx: ctx, check: check, file: f, current: current, hash: h, limit: source.stat.Size}
	expected, e := stream(w)
	if e != nil {
		err = e
		return
	}
	copy(sum[:], h.Sum(nil))
	if w.size != source.stat.Size || sum != expected {
		err = errInventory
		return
	}
	if err = checkWrite(ctx, check); err != nil {
		return
	}
	if !current() {
		err = errInventory
		return
	}
	if e = unix.Fchmod(fd, uint32(source.stat.Mode&07777)); e != nil {
		err = errors.Join(errInventory, e)
		return
	}
	if e = f.Sync(); e != nil {
		err = errors.Join(errInventory, e)
		return
	}
	if err = checkWrite(ctx, check); err != nil {
		return
	}
	if !current() {
		err = errInventory
		return
	}
	result, e = descriptor.Stat(fd)
	if e != nil || result.Size != source.stat.Size || result.Mode&07777 != source.stat.Mode&07777 {
		err = errInventory
		return
	}
	return
}

func writeLink(ctx context.Context, parent int, name string, source entry, check func() error) (result unix.Stat_t, err error) {
	if !validWriteName(name) || source.stat.Mode&unix.S_IFMT != unix.S_IFLNK || len(source.link) == 0 || len(source.link) > inventoryPathBytes || bytes.IndexByte(source.link, 0) >= 0 {
		return result, errInventory
	}
	if err = checkWrite(ctx, check); err != nil {
		return
	}
	if e := unix.Symlinkat(string(source.link), parent, name); e != nil {
		return result, errors.Join(errInventory, e)
	}
	if err = checkWrite(ctx, check); err != nil {
		return
	}
	if unix.Fstatat(parent, name, &result, unix.AT_SYMLINK_NOFOLLOW) != nil || result.Mode&unix.S_IFMT != unix.S_IFLNK || result.Uid != uint32(os.Getuid()) || result.Nlink != 1 {
		return result, errInventory
	}
	if result.Mode&07777 != source.stat.Mode&07777 {
		if e := unix.Fchmodat(parent, name, uint32(source.stat.Mode&07777), unix.AT_SYMLINK_NOFOLLOW); e != nil {
			return result, errors.Join(errInventory, e)
		}
	}
	if err = checkWrite(ctx, check); err != nil {
		return
	}
	var after unix.Stat_t
	buf := make([]byte, inventoryPathBytes+1)
	n, e := unix.Readlinkat(parent, name, buf)
	if e != nil || n != len(source.link) || !bytes.Equal(buf[:n], source.link) || unix.Fstatat(parent, name, &after, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(result, after) || after.Mode&unix.S_IFMT != unix.S_IFLNK || after.Uid != uint32(os.Getuid()) || after.Nlink != 1 || after.Mode&07777 != source.stat.Mode&07777 {
		return result, errInventory
	}
	return after, nil
}
