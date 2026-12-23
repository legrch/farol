// Package cli holds the inbound descriptor handling of the command-line
// transport: claiming and reading one bounded message from an inherited pipe
// or socket and owning pollable copies of the inherited standard streams. It imports only
// the standard library and kits, and each caller classifies the returned
// errors into its own refusal.
package cli

import (
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/legrch/farol/pkg/limit"
)

// ReadPipe owns descriptor fd and reads it to EOF within deadline, accepting
// at most maximum bytes. Only a pipe or socket is accepted: the descriptor is
// marked close-on-exec and nonblocking before os.NewFile, so Go registers the
// inherited stream with its poller and the deadline can cancel the read. The
// descriptor is closed on every path, and a close failure replaces any result
// with io.ErrClosedPipe. Every other refusal (wrong kind, native failure,
// read error, oversize or empty input) is io.ErrUnexpectedEOF with no data.
func ReadPipe(fd int, name string, deadline time.Time, maximum int64) (data []byte, result error) {
	var file *os.File
	defer func() {
		var err error
		if file == nil {
			err = syscall.Close(fd)
		} else {
			err = file.Close()
		}
		if err != nil {
			data, result = nil, io.ErrClosedPipe
		}
	}()
	var stat syscall.Stat_t
	if syscall.Fstat(fd, &stat) != nil || !stream(uint32(stat.Mode)) {
		return nil, io.ErrUnexpectedEOF
	}
	syscall.CloseOnExec(fd)
	if syscall.SetNonblock(fd, true) != nil {
		return nil, io.ErrUnexpectedEOF
	}
	file = os.NewFile(uintptr(fd), name)
	if file == nil || file.SetReadDeadline(deadline) != nil {
		return nil, io.ErrUnexpectedEOF
	}
	data, err := limit.Read(file, maximum)
	if err != nil || len(data) < 1 {
		return nil, io.ErrUnexpectedEOF
	}
	return data, nil
}

// Pipe is one inherited stream claimed now and read later, released exactly
// once by Read or Close.
type Pipe struct {
	fd       int
	name     string
	released bool
}

// Claim takes ownership of the inherited pipe or socket fd, so that nothing
// this process opens later can take its number. A descriptor that survived
// exec has no close-on-exec flag; one that has it was opened by this process,
// and is refused untouched, as a closed number is. An inherited descriptor of
// another kind is closed and refused. A claimed descriptor is marked
// close-on-exec.
func Claim(fd int, name string) (*Pipe, error) {
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	if errno != 0 || flags&syscall.FD_CLOEXEC != 0 {
		return nil, io.ErrUnexpectedEOF
	}
	var stat syscall.Stat_t
	if syscall.Fstat(fd, &stat) != nil || !stream(uint32(stat.Mode)) {
		if syscall.Close(fd) != nil {
			return nil, io.ErrClosedPipe
		}
		return nil, io.ErrUnexpectedEOF
	}
	syscall.CloseOnExec(fd)
	return &Pipe{fd: fd, name: name}, nil
}

// Read is ReadPipe over the claimed descriptor, which it releases. A released
// pipe is io.ErrClosedPipe.
func (p *Pipe) Read(deadline time.Time, maximum int64) ([]byte, error) {
	if p.released {
		return nil, io.ErrClosedPipe
	}
	p.released = true
	return ReadPipe(p.fd, p.name, deadline, maximum)
}

// Close releases the descriptor unread. After Read or Close it does nothing.
func (p *Pipe) Close() error {
	if p.released {
		return nil
	}
	p.released = true
	if syscall.Close(p.fd) != nil {
		return io.ErrClosedPipe
	}
	return nil
}

// BrokenPipeIsAnError notifies SIGPIPE until the returned function runs. Go
// ends a process that writes to a broken pipe on descriptor 1 or 2 with
// SIGPIPE unless the program notifies it; notified, the write returns EPIPE.
// The returned function stops the notification and drains it, restoring the
// default. The signal is notified, never ignored, so that a child of this
// process does not inherit it ignored.
func BrokenPipeIsAnError() func() {
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	return func() {
		signal.Stop(pipe)
		for {
			select {
			case <-pipe:
			default:
				return
			}
		}
	}
}

// stream reports whether a stat mode names a pipe or a socket.
func stream(mode uint32) bool {
	kind := mode & syscall.S_IFMT
	return kind == syscall.S_IFIFO || kind == syscall.S_IFSOCK
}
