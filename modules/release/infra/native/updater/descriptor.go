// Package updater is the native custody of the closed and live release
// updaters: their inherited descriptors, routes, admissions, installation
// runtime, clock and diagnostic log. It decides no outcome; the Release
// updater service composes it through its ports.
package updater

import (
	"os"

	"github.com/legrch/farol/modules/release/app/port"
	"github.com/legrch/farol/modules/release/infra/native/helperchannels"
	"golang.org/x/sys/unix"
)

// closedFiles is an explicit trusted-launch ABI, not descriptor discovery or
// peer authentication. Transport descriptions must be unique, with no dup or
// os.File aliases. Ownership of request/ACK/continuation transfers ON CALL,
// including failure. Lease is the caller's already exclusively locked fd5: the
// caller keeps it and its aliases unchanged through actual synchronous return.
// The closed updater never adopts, duplicates or closes it. Its only change is
// adding FD_CLOEXEC to fd5's per-process descriptor flag before any request IO
// (see takeClosed), so a later exec'd child cannot inherit the lease.
type closedFiles struct{ Request, ACK, Lease, Continuation *os.File }

// liveFiles is the live layout: fd3 request and fd4 ACK. There is no
// continuation channel and no inherited lease.
type liveFiles struct{ Request, ACK *os.File }

// The fixed trusted-launch roles of the helper's channel layout (see
// installed-update-helper.ts): fd3 request, fd4 ACK, fd5 borrowed promotion
// lease, fd6 continuation.
const (
	requestFD      = 3
	ackFD          = 4
	leaseFD        = 5
	continuationFD = 6
)

// lease is the borrowed closed-updater lease (port.UpdaterLease).
type lease struct{ file *os.File }

func (l lease) Borrow(fn func() error) error { return borrowLease(l.file, fn) }

// Explicit roles are checked only on the supplied real File owners. Native
// metadata cannot prove uniqueness of dup aliases or trusted peer provenance.
type role struct {
	file      *os.File
	number    int
	stat      unix.Stat_t
	inspected bool
}

func inspectRole(file *os.File, want int) (r role, err error) {
	r.file = file
	r.number = -1
	if file == nil {
		return r, port.UpdaterFail(false)
	}
	raw, e := file.SyscallConn()
	if e != nil {
		return r, port.UpdaterFail(true, e)
	}
	var inner error
	e = raw.Control(func(fd uintptr) {
		r.number = int(fd)
		inner = unix.Fstat(int(fd), &r.stat)
		r.inspected = inner == nil
		if int(fd) != want {
			inner = port.UpdaterJoin(false, inner, port.UpdaterFail(false))
		}
	})
	return r, port.UpdaterJoin(false, e, inner)
}

// leaseCloseOnExec adds FD_CLOEXEC to the borrowed fd5 only. Go's exec dup2s
// only Stdio and ExtraFiles, so a non-CLOEXEC lease would leak into every
// child (/bin/ps, a relaunch). The flag belongs to this process's descriptor
// table entry, so the parent's table and the shared open-file description
// (offset, status flags, flock) stay untouched.
func leaseCloseOnExec(file *os.File) error {
	if file == nil {
		return port.UpdaterFail(false)
	}
	raw, err := file.SyscallConn()
	if err != nil {
		return port.UpdaterFail(true, err)
	}
	var inner error
	err = raw.Control(func(fd uintptr) {
		if fd != leaseFD {
			inner = port.UpdaterFail(false)
			return
		}
		if e := setCloseOnExec(fd); e != nil {
			inner = port.UpdaterFail(false, e)
		}
	})
	return port.UpdaterJoin(false, err, inner)
}

// setCloseOnExec reads F_GETFD and ORs in FD_CLOEXEC; nothing else.
func setCloseOnExec(fd uintptr) error {
	flags, err := unix.FcntlInt(fd, unix.F_GETFD, 0)
	if err != nil {
		return err
	}
	if flags&unix.FD_CLOEXEC != 0 {
		return nil
	}
	_, err = unix.FcntlInt(fd, unix.F_SETFD, flags|unix.FD_CLOEXEC)
	return err
}

func borrowLease(file *os.File, fn func() error) error {
	if file == nil {
		return port.UpdaterFail(false)
	}
	raw, err := file.SyscallConn()
	if err != nil {
		return port.UpdaterFail(true, err)
	}
	// RawConn.Control pins this exact descriptor only through its synchronous
	// callback (Go syscall.RawConn). Keep the original bounded scope, including
	// entered observer Join and cleanup, inside it; never retain fd afterward.
	var result error
	err = raw.Control(func(fd uintptr) {
		if fd != leaseFD {
			result = port.UpdaterFail(false)
			return
		}
		// takeClosed already added FD_CLOEXEC before any request IO. Borrow
		// only re-observes it; a cleared flag refuses before fn or any effect.
		flags, e := unix.FcntlInt(fd, unix.F_GETFD, 0)
		if e != nil || flags&unix.FD_CLOEXEC == 0 {
			result = port.UpdaterFail(false, e)
			return
		}
		result = fn()
	})
	return port.UpdaterJoin(false, result, err)
}

func takeClosed(f closedFiles) (port.UpdaterInput, port.UpdaterChannels, error) {
	held, leaseErr := inspectRole(f.Lease, leaseFD)
	if leaseErr == nil {
		// Before any request IO: a flag failure refuses while the one-shot
		// request is still unread, and the transports below are closed by the
		// same path.
		leaseErr = leaseCloseOnExec(f.Lease)
	}
	result := port.UpdaterJoin(false, leaseErr)
	seen := map[*os.File]bool{f.Lease: true}
	transports := []*os.File{f.Request, f.ACK, f.Continuation}
	wants := []int{requestFD, ackFD, continuationFD}
	var consumed []role
	for i, file := range transports {
		if file == nil || seen[file] {
			result = port.UpdaterJoin(false, result, port.UpdaterFail(false))
			continue
		}
		seen[file] = true
		r, err := inspectRole(file, wants[i])
		result = port.UpdaterJoin(false, result, err)
		// Never transfer the borrowed role or a demonstrable alias, even in a
		// malformed trusted-launch call. No metadata check can prove dup
		// uniqueness.
		alias := r.inspected && held.inspected && r.stat.Dev == held.stat.Dev && r.stat.Ino == held.stat.Ino && r.stat.Mode&unix.S_IFMT == held.stat.Mode&unix.S_IFMT
		if r.number == leaseFD || alias {
			result = port.UpdaterJoin(false, result, port.UpdaterFail(true))
			continue
		}
		consumed = append(consumed, r)
		if !r.inspected || r.stat.Mode&unix.S_IFMT != unix.S_IFIFO && r.stat.Mode&unix.S_IFMT != unix.S_IFSOCK {
			result = port.UpdaterJoin(false, result, port.UpdaterFail(false))
		}
	}
	if result != nil {
		return nil, nil, closeConsumed(result, consumed)
	}
	input, err := helperchannels.TakeRequest(f.Request)
	channels, other := helperchannels.Take(f.ACK, f.Continuation)
	return input, channels, port.UpdaterJoin(false, err, other)
}

// takeLive applies the closed role checks to the two live descriptors: fd3
// request and fd4 ACK, each a unique FIFO or stream socket. Ownership of both
// transfers on call, including failure.
func takeLive(f liveFiles) (port.UpdaterInput, port.UpdaterAck, error) {
	var result error
	seen := map[*os.File]bool{}
	var consumed []role
	for i, file := range []*os.File{f.Request, f.ACK} {
		if file == nil || seen[file] {
			result = port.UpdaterJoin(false, result, port.UpdaterFail(false))
			continue
		}
		seen[file] = true
		r, err := inspectRole(file, []int{requestFD, ackFD}[i])
		result = port.UpdaterJoin(false, result, err)
		consumed = append(consumed, r)
		if !r.inspected || r.stat.Mode&unix.S_IFMT != unix.S_IFIFO && r.stat.Mode&unix.S_IFMT != unix.S_IFSOCK {
			result = port.UpdaterJoin(false, result, port.UpdaterFail(false))
		}
	}
	if result != nil {
		return nil, nil, closeConsumed(result, consumed)
	}
	input, err := helperchannels.TakeRequest(f.Request)
	channels, other := helperchannels.Take(f.ACK, nil)
	return input, channels, port.UpdaterJoin(false, err, other)
}

// closeConsumed closes every consumed transport through its exact supplied
// File owner, never by integer reconstruction or a detached Close. Stream
// constructors also disable owned socket linger on failure.
func closeConsumed(result error, consumed []role) error {
	for _, r := range consumed {
		owner, err := helperchannels.TakeRequest(r.file)
		result = port.UpdaterJoin(false, result, err)
		if owner != nil {
			result = port.UpdaterJoin(false, result, owner.Close())
		}
	}
	return result
}
