//go:build unix

package stage

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// local holds the selected archive until the private copy has been checked.
// A user-selected archive need not have the private mode of an update stage.
type local struct {
	ctx      context.Context
	system   system
	file     *os.File
	original unix.Stat_t
	offset   int64
}

func (l *local) named() bool {
	path := l.file.Name()
	real, err := filepath.EvalSymlinks(path)
	var current unix.Stat_t
	return err == nil && real == path && unix.Lstat(path, &current) == nil && l.same(current)
}

func (l *local) same(st unix.Stat_t) bool {
	old := l.original
	return st.Mode == old.Mode && st.Nlink == 1 && st.Uid == old.Uid && st.Gid == old.Gid && st.Dev == old.Dev && st.Ino == old.Ino &&
		st.Size == old.Size && st.Mtim == old.Mtim && st.Ctim == old.Ctim
}

func (l *local) current() bool {
	var st unix.Stat_t
	return unix.Fstat(int(l.file.Fd()), &st) == nil && l.same(st) && l.named()
}

// OpenLocal pins the caller's selected source before any destination is opened.
func (s *Stage) OpenLocal(ctx context.Context, path string, size int64) (client.ArchiveBody, error) {
	invalid := download.Refuse(selection.PackageMismatch, download.ReasonHandle)
	if ctx.Err() != nil {
		return nil, download.Refuse(selection.Interrupted, download.ReasonCancelled)
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || size <= 0 || size > selection.MaxArchiveBytes {
		return nil, invalid
	}
	real, err := filepath.EvalSymlinks(path)
	var st unix.Stat_t
	if err != nil || real != path || unix.Lstat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || int(st.Uid) != os.Geteuid() || st.Mode&0022 != 0 {
		return nil, invalid
	}
	if st.Size != size {
		return nil, download.Refuse(selection.PackageMismatch, download.ReasonLength)
	}
	fd, err := interrupted(func() (int, error) {
		return s.system.openat(unix.AT_FDCWD, path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	})
	if err != nil {
		return nil, invalid
	}
	l := &local{ctx: ctx, system: s.system, file: os.NewFile(uintptr(fd), path), original: st}
	if !l.current() {
		if err := l.Close(); err != nil {
			return nil, err
		}
		return nil, invalid
	}
	return l, nil
}

func (l *local) Read(buf []byte) (int, bool, error) {
	if l.ctx.Err() != nil {
		return 0, false, download.Refuse(selection.Interrupted, download.ReasonCancelled)
	}
	if !l.current() {
		return 0, false, download.Uncertain(download.ReasonHandle)
	}
	left := l.original.Size - l.offset
	if left == 0 {
		return 0, true, nil
	}
	if len(buf) == 0 {
		return 0, false, download.Refuse(selection.Interrupted, download.ReasonStream)
	}
	part := buf[:min(int64(len(buf)), left)]
	n, err := interrupted(func() (int, error) { return l.system.read(int(l.file.Fd()), part, l.offset) })
	if err != nil || n < 1 || n > len(part) {
		return 0, false, download.Refuse(selection.Interrupted, download.ReasonStream)
	}
	l.offset += int64(n)
	if l.offset == l.original.Size && !l.current() {
		return 0, false, download.Uncertain(download.ReasonHandle)
	}
	return n, l.offset == l.original.Size, nil
}

func (l *local) Close() error {
	current := l.current()
	if l.system.close(l.file) != nil || !current || !l.named() {
		return download.Uncertain(download.ReasonCleanup)
	}
	return nil
}

// CheckLocal verifies a selected archive without creating or changing files.
func (s *Stage) CheckLocal(ctx context.Context, path string, want download.Archive) error {
	if s == nil || ctx == nil || !want.Valid() {
		return download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	}
	body, err := s.OpenLocal(ctx, path, want.Size)
	if err != nil {
		return err
	}
	digest := newDigest()
	buffer := make([]byte, 64*1024)
	var size int64
	for {
		n, whole, readErr := body.Read(buffer)
		if readErr != nil {
			err = readErr
			break
		}
		_, _ = digest.Write(buffer[:n])
		size += int64(n)
		if whole {
			break
		}
	}
	if closeErr := body.Close(); closeErr != nil {
		return closeErr
	}
	if ctx.Err() != nil && err == nil {
		err = download.Refuse(selection.Interrupted, download.ReasonCancelled)
	}
	if err != nil {
		return err
	}
	if mismatch := want.Mismatch(download.Archive{Size: size, SHA256: hex.EncodeToString(digest.Sum(nil))}); mismatch != nil {
		return mismatch
	}
	return nil
}
