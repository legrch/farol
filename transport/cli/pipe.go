// Package cli holds the inbound descriptor handling of the command-line
// transport: reading one bounded message from an inherited pipe or socket and
// owning pollable copies of the inherited standard streams. It imports only
// the standard library and kits, and each caller classifies the returned
// errors into its own refusal.
package cli

import (
	"io"
	"os"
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

// stream reports whether a stat mode names a pipe or a socket.
func stream(mode uint32) bool {
	kind := mode & syscall.S_IFMT
	return kind == syscall.S_IFIFO || kind == syscall.S_IFSOCK
}
