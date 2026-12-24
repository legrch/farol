//go:build darwin || linux

package pipe

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// DeadlineStreams returns pollable streams for the inherited standard streams.
// Inherited stdin/stdout may be blocking descriptors that os.NewFile did not
// register with the Go poller. Own duplicates of ONLY pipe/socket streams in
// this private child. The original handles remain owned by the caller; no
// descriptors or process identities are borrowed from another lifetime. The
// returned func closes the duplicates only. Darwin and Linux give the same
// guarantees: a duplicate shares the open stream, and the Go poller honours a
// deadline on a nonblocking pipe or socket.
func DeadlineStreams(in io.Reader, out io.Writer) (io.Reader, io.Writer, func() error, error) {
	var owned []*os.File
	closeOwned := func() error {
		var result error
		for _, f := range owned {
			result = errors.Join(result, f.Close())
		}
		owned = nil
		return result
	}
	duplicate := func(value any) (any, error) {
		f, ok := value.(*os.File)
		if !ok {
			return value, nil // Pure peers must still supply both deadline methods.
		}
		raw, err := f.SyscallConn()
		if err != nil {
			return nil, err
		}
		fd := -1
		var nativeErr error
		err = raw.Control(func(original uintptr) {
			var s syscall.Stat_t
			nativeErr = syscall.Fstat(int(original), &s)
			if nativeErr != nil {
				return
			}
			if !stream(uint32(s.Mode)) {
				nativeErr = os.ErrInvalid
				return
			}
			fd, nativeErr = syscall.Dup(int(original))
			if nativeErr == nil {
				syscall.CloseOnExec(fd)
				nativeErr = syscall.SetNonblock(fd, true)
			}
		})
		if err != nil || nativeErr != nil {
			if fd >= 0 {
				nativeErr = errors.Join(nativeErr, syscall.Close(fd))
			}
			return nil, errors.Join(err, nativeErr)
		}
		pollable := os.NewFile(uintptr(fd), "empty-recovery-owned-pipe")
		if pollable == nil {
			return nil, errors.Join(os.ErrInvalid, syscall.Close(fd))
		}
		owned = append(owned, pollable)
		return pollable, nil
	}
	r, err := duplicate(in)
	if err != nil {
		return nil, nil, nil, errors.Join(err, closeOwned())
	}
	w, err := duplicate(out)
	if err != nil {
		return nil, nil, nil, errors.Join(err, closeOwned())
	}
	return r.(io.Reader), w.(io.Writer), closeOwned, nil
}
