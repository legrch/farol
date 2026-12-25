package updater

import (
	"io"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// write performs the single terminal write on stdout with Python's
// emit_terminal semantics: non-blocking, SIGPIPE ignored, one attempt, any
// error or short write ignored and never retried. The line is far below
// PIPE_BUF, so a short write only happens when the observer is gone.
func write(out io.Writer, line []byte) {
	file, ok := out.(*os.File)
	if !ok {
		_, _ = out.Write(line)
		return
	}
	raw, err := file.SyscallConn()
	if err != nil {
		return
	}
	// A vanished observer must surface as EPIPE, not as a fatal signal.
	signal.Ignore(syscall.SIGPIPE)
	_ = raw.Control(func(fd uintptr) {
		_ = unix.SetNonblock(int(fd), true)
		_, _ = unix.Write(int(fd), line)
	})
}
